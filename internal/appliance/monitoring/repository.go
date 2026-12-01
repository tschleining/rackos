package monitoring

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"time"
)

var (
	ErrCheckNotFound = errors.New(
		"monitoring check not found",
	)

	ErrInvalidCheckID = errors.New(
		"invalid monitoring check identity",
	)

	ErrCheckLimit = errors.New(
		"monitoring check capacity reached",
	)

	ErrInvalidStoredCheck = errors.New(
		"invalid stored monitoring check",
	)

	ErrInvalidClock = errors.New(
		"invalid monitoring clock",
	)

	checkIDPattern = regexp.MustCompile(
		`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`,
	)
)

const checkColumns = `
	id,
	revision,
	name,
	type,
	address,
	port,
	path,
	server_name,
	interval_seconds,
	timeout_seconds,
	enabled,
	created_at,
	updated_at
`

// Repository provides trusted internal access to
// persistent monitoring configuration.
//
// It does not authenticate management callers or
// authorize outbound network connections.
type Repository struct {
	db  *sql.DB
	now func() time.Time
}

func NewRepository(db *sql.DB) *Repository {
	return &Repository{
		db:  db,
		now: time.Now,
	}
}

func ValidCheckID(id string) bool {
	return checkIDPattern.MatchString(id)
}

func generateID() (string, error) {
	var b [16]byte

	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}

	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80

	return fmt.Sprintf(
		"%x-%x-%x-%x-%x",
		b[0:4],
		b[4:6],
		b[6:8],
		b[8:10],
		b[10:16],
	), nil
}

// validTimestamp accepts positive Unix millisecond
// timestamps within the supported calendar range.
func validTimestamp(value int64) bool {
	return value > 0 &&
		value <= 253402300799999
}

// Create persists a new monitoring configuration.
//
// This is a trusted internal operation. Future
// management handlers must use a session-authorized
// transaction that also records the audit event.
func (r *Repository) Create(
	ctx context.Context,
	cfg CheckConfig,
) (Check, error) {
	if err := cfg.Validate(); err != nil {
		return Check{}, err
	}

	tx, err := r.db.BeginTx(ctx, nil)

	if err != nil {
		return Check{}, fmt.Errorf(
			"begin monitoring creation: %w", err,
		)
	}

	defer tx.Rollback()

	check, err := r.createTx(ctx, tx, cfg)

	if err != nil {
		return Check{}, err
	}

	if err := tx.Commit(); err != nil {
		return Check{}, fmt.Errorf(
			"commit monitoring creation: %w", err,
		)
	}

	return check, nil
}

// createTx creates a check using a caller-owned
// transaction.
//
// Capacity enforcement occurs within the insertion
// statement, not in a separate preliminary query.
//
// The caller is responsible for committing or
// rolling back the transaction.
func (r *Repository) createTx(
	ctx context.Context,
	tx *sql.Tx,
	cfg CheckConfig,
) (Check, error) {
	if err := cfg.Validate(); err != nil {
		return Check{}, err
	}

	id, err := generateID()

	if err != nil {
		return Check{}, fmt.Errorf(
			"generate monitoring identity: %w", err,
		)
	}

	now := r.now().UnixMilli()

	if !validTimestamp(now) {
		return Check{}, ErrInvalidClock
	}

	enabled := 0

	if cfg.Enabled {
		enabled = 1
	}

	result, err := tx.ExecContext(
		ctx,
		`INSERT INTO monitoring_checks (
			id,
			revision,
			name,
			type,
			address,
			port,
			path,
			server_name,
			interval_seconds,
			timeout_seconds,
			enabled,
			created_at,
			updated_at
		)
		SELECT
			?, 1, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?
		WHERE (
			SELECT COUNT(*)
			FROM monitoring_checks
		) < ?`,
		id,
		cfg.Name,
		string(cfg.Type),
		cfg.Address.String(),
		int64(cfg.Port),
		cfg.Path,
		cfg.ServerName,
		int64(cfg.Interval/time.Second),
		int64(cfg.Timeout/time.Second),
		enabled,
		now,
		now,
		MaxChecks,
	)

	if err != nil {
		return Check{}, fmt.Errorf(
			"create monitoring check: %w", err,
		)
	}

	affected, err := result.RowsAffected()

	if err != nil {
		return Check{}, fmt.Errorf(
			"read monitoring insert result: %w", err,
		)
	}

	if affected == 0 {
		return Check{}, ErrCheckLimit
	}

	if affected != 1 {
		return Check{}, errors.New(
			"unexpected monitoring insert result",
		)
	}

	timestamp := time.UnixMilli(now).UTC()

	return Check{
		ID:        id,
		Revision:  1,
		Config:    cfg,
		CreatedAt: timestamp,
		UpdatedAt: timestamp,
	}, nil
}

// Get retrieves and validates one persisted check.
func (r *Repository) Get(
	ctx context.Context,
	id string,
) (Check, error) {
	if !ValidCheckID(id) {
		return Check{}, ErrInvalidCheckID
	}

	check, err := scanCheck(
		r.db.QueryRowContext(
			ctx,
			"SELECT "+checkColumns+
				" FROM monitoring_checks WHERE id = ?",
			id,
		),
	)

	if errors.Is(err, sql.ErrNoRows) {
		return Check{}, ErrCheckNotFound
	}

	if err != nil {
		return Check{}, fmt.Errorf(
			"get monitoring check: %w", err,
		)
	}

	return check, nil
}

// List returns all configured checks in deterministic
// creation order.
//
// Unexpected records beyond the configured capacity
// are treated as invalid stored state.
func (r *Repository) List(
	ctx context.Context,
) ([]Check, error) {
	return listStoredChecks(ctx, r.db)
}

// checkListQueryer supports configuration queries
// through either a database or an existing transaction.
type checkListQueryer interface {
	QueryContext(
		context.Context,
		string,
		...any,
	) (*sql.Rows, error)
}

var (
	_ checkListQueryer = (*sql.DB)(nil)
	_ checkListQueryer = (*sql.Tx)(nil)
)

// listStoredChecks retrieves validated configuration
// records without owning the database transaction.
//
// Results remain bounded by the maximum supported
// monitoring configuration capacity.
func listStoredChecks(
	ctx context.Context,
	queryer checkListQueryer,
) ([]Check, error) {
	rows, err := queryer.QueryContext(
		ctx,
		"SELECT "+checkColumns+
			` FROM monitoring_checks
			ORDER BY created_at, id
			LIMIT ?`,
		MaxChecks+1,
	)

	if err != nil {
		return nil, fmt.Errorf(
			"list monitoring checks: %w", err,
		)
	}

	defer rows.Close()

	checks := make([]Check, 0)

	for rows.Next() {
		if len(checks) >= MaxChecks {
			return nil, ErrInvalidStoredCheck
		}

		check, err := scanCheck(rows)

		if err != nil {
			return nil, fmt.Errorf(
				"scan monitoring check: %w", err,
			)
		}

		checks = append(checks, check)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf(
			"iterate monitoring checks: %w", err,
		)
	}

	if err := rows.Close(); err != nil {
		return nil, fmt.Errorf(
			"close monitoring check query: %w", err,
		)
	}

	return checks, nil
}

type scanner interface {
	Scan(dest ...any) error
}

// scanCheck treats persisted values as untrusted
// until validated against the current configuration
// contract.
//
// Integer ranges are checked before conversion to
// narrower types or time.Duration.
func scanCheck(row scanner) (Check, error) {
	var check Check

	var kind string
	var address string
	var port int64
	var interval int64
	var timeout int64
	var enabled int64
	var createdAt int64
	var updatedAt int64

	err := row.Scan(
		&check.ID,
		&check.Revision,
		&check.Config.Name,
		&kind,
		&address,
		&port,
		&check.Config.Path,
		&check.Config.ServerName,
		&interval,
		&timeout,
		&enabled,
		&createdAt,
		&updatedAt,
	)

	if err != nil {
		return Check{}, err
	}

	if !ValidCheckID(check.ID) ||
		check.Revision < 1 ||
		port < 1 ||
		port > 65535 ||
		interval < int64(MinInterval/time.Second) ||
		interval > int64(MaxInterval/time.Second) ||
		timeout < int64(MinTimeout/time.Second) ||
		timeout > int64(MaxTimeout/time.Second) ||
		(enabled != 0 && enabled != 1) ||
		!validTimestamp(createdAt) ||
		!validTimestamp(updatedAt) ||
		updatedAt < createdAt {
		return Check{}, ErrInvalidStoredCheck
	}

	target, err := ParseTargetAddress(address)

	if err != nil {
		return Check{}, ErrInvalidStoredCheck
	}

	check.Config.Type = CheckType(kind)
	check.Config.Address = target
	check.Config.Port = uint16(port)
	check.Config.Interval = time.Duration(interval) *
		time.Second
	check.Config.Timeout = time.Duration(timeout) *
		time.Second
	check.Config.Enabled = enabled == 1

	if err := check.Config.Validate(); err != nil {
		return Check{}, ErrInvalidStoredCheck
	}

	check.CreatedAt = time.UnixMilli(createdAt).UTC()
	check.UpdatedAt = time.UnixMilli(updatedAt).UTC()

	return check, nil
}
