package discovery

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"time"
)

const jobColumns = `
    id,
    network,
    state,
    started_at,
    completed_at,
    failure_reason
`

var jobIDPattern = regexp.MustCompile(
	`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`,
)

type Repository struct {
	db *sql.DB
}

func NewRepository(
	db *sql.DB,
) *Repository {
	return &Repository{db: db}
}

func IsJobID(id string) bool {
	return jobIDPattern.MatchString(id)
}

func newJobID() (string, error) {
	var b [16]byte

	if _, err := rand.Read(b[:]); err != nil {
		return "", ErrRepositoryFailure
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

func storageError(
	ctx context.Context,
) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	return ErrRepositoryFailure
}

type rowScanner interface {
	Scan(...any) error
}

func scanJob(
	row rowScanner,
	extra ...any,
) (Job, error) {
	var job Job
	var started int64
	var completed sql.NullInt64

	fields := []any{
		&job.ID,
		&job.Network,
		&job.State,
		&started,
		&completed,
		&job.FailureReason,
	}

	fields = append(fields, extra...)

	if err := row.Scan(fields...); err != nil {
		return Job{}, err
	}

	if !IsJobID(job.ID) {
		return Job{}, ErrInvalidJob
	}

	if _, err := parseJobNetwork(
		job.Network,
	); err != nil {
		return Job{}, ErrInvalidJob
	}

	job.StartedAt =
		time.UnixMilli(started).UTC()

	if completed.Valid {
		value := time.UnixMilli(
			completed.Int64,
		).UTC()

		job.CompletedAt = &value
	}

	return job, nil
}

func (r *Repository) Create(
	ctx context.Context,
	network string,
) (Job, error) {
	tx, err := r.db.BeginTx(ctx, nil)

	if err != nil {
		return Job{}, storageError(ctx)
	}
	defer tx.Rollback()

	job, err := r.createTx(
		ctx,
		tx,
		network,
	)

	if err != nil {
		return Job{}, err
	}

	if err := tx.Commit(); err != nil {
		return Job{}, storageError(ctx)
	}

	return job, nil
}

func (r *Repository) createTx(
	ctx context.Context,
	tx *sql.Tx,
	network string,
) (Job, error) {
	if _, err := parseJobNetwork(network); err != nil {
		return Job{}, err
	}

	id, err := newJobID()
	if err != nil {
		return Job{}, err
	}

	var running int

	err = tx.QueryRowContext(ctx, `
        SELECT COUNT(*)
        FROM discovery_jobs
        WHERE state = 'running'
    `).Scan(&running)

	if err != nil {
		return Job{}, storageError(ctx)
	}

	if running != 0 {
		return Job{}, ErrDiscoveryBusy
	}

	job := Job{
		ID:      id,
		Network: network,
		State:   JobRunning,
		StartedAt: time.Now().UTC().
			Truncate(time.Millisecond),
	}

	_, err = tx.ExecContext(ctx, `
        INSERT INTO discovery_jobs (
            id,
            network,
            state,
            started_at
        )
        VALUES (?, ?, 'running', ?)
    `,
		job.ID,
		job.Network,
		job.StartedAt.UnixMilli(),
	)

	if err != nil {
		return Job{}, storageError(ctx)
	}

	// Preserve the active job and retain only
	// the newest completed or terminated jobs.
	_, err = tx.ExecContext(ctx, `
        DELETE FROM discovery_jobs
        WHERE state != 'running'
          AND id NOT IN (
              SELECT id
              FROM discovery_jobs
              WHERE state != 'running'
              ORDER BY rowid DESC
              LIMIT ?
          )
    `, MaxStoredJobs-1)

	if err != nil {
		return Job{}, storageError(ctx)
	}

	return job, nil
}

func (r *Repository) Finish(
	ctx context.Context,
	id string,
	state JobState,
	reason FailureReason,
	result *ScanResult,
) error {
	if !IsJobID(id) {
		return ErrInvalidJob
	}

	switch state {
	case JobCompleted:
		if result == nil ||
			reason != FailureNone {
			return ErrInvalidJob
		}

	case JobFailed:
		if result != nil ||
			(reason != FailureTimeout &&
				reason != FailureInternal) {
			return ErrInvalidJob
		}

	case JobCancelled, JobInterrupted:
		if result != nil ||
			reason != FailureNone {
			return ErrInvalidJob
		}

	default:
		return ErrInvalidJob
	}

	tx, err := r.db.BeginTx(ctx, nil)

	if err != nil {
		return storageError(ctx)
	}
	defer tx.Rollback()

	job, err := scanJob(
		tx.QueryRowContext(
			ctx,
			"SELECT "+jobColumns+
				" FROM discovery_jobs WHERE id = ?",
			id,
		),
	)

	if errors.Is(err, sql.ErrNoRows) {
		return ErrJobNotFound
	}

	if err != nil {
		return storageError(ctx)
	}

	if job.State != JobRunning {
		return ErrJobNotRunning
	}

	var payload any

	if result != nil {
		if err := validateScanResult(
			job.Network,
			result,
		); err != nil {
			return err
		}

		encoded, err := json.Marshal(result)

		if err != nil ||
			len(encoded) > MaxResultBytes {
			return ErrInvalidScanResult
		}

		payload = encoded
	}

	completed := max(
		time.Now().UnixMilli(),
		job.StartedAt.UnixMilli(),
	)

	updated, err := tx.ExecContext(ctx, `
        UPDATE discovery_jobs
        SET state = ?,
            completed_at = ?,
            failure_reason = ?,
            result = ?
        WHERE id = ?
          AND state = 'running'
    `,
		state,
		completed,
		reason,
		payload,
		id,
	)

	if err != nil {
		return storageError(ctx)
	}

	count, err := updated.RowsAffected()

	if err != nil {
		return storageError(ctx)
	}

	if count != 1 {
		return ErrJobNotRunning
	}

	if err := tx.Commit(); err != nil {
		return storageError(ctx)
	}

	return nil
}

func (r *Repository) List(
	ctx context.Context,
) ([]Job, error) {
	rows, err := r.db.QueryContext(
		ctx,
		"SELECT "+jobColumns+
			" FROM discovery_jobs"+
			" ORDER BY rowid DESC LIMIT ?",
		MaxStoredJobs+1,
	)

	if err != nil {
		return nil, storageError(ctx)
	}
	defer rows.Close()

	jobs := make([]Job, 0)

	for rows.Next() {
		job, err := scanJob(rows)

		if err != nil {
			return nil, storageError(ctx)
		}

		jobs = append(jobs, job)
	}

	if rows.Err() != nil ||
		len(jobs) > MaxStoredJobs {
		return nil, storageError(ctx)
	}

	return jobs, nil
}

func (r *Repository) Get(
	ctx context.Context,
	id string,
) (JobDetail, error) {
	if !IsJobID(id) {
		return JobDetail{}, ErrInvalidJob
	}

	var payload []byte

	job, err := scanJob(
		r.db.QueryRowContext(
			ctx,
			"SELECT "+jobColumns+
				", result FROM discovery_jobs"+
				" WHERE id = ?",
			id,
		),
		&payload,
	)

	if errors.Is(err, sql.ErrNoRows) {
		return JobDetail{}, ErrJobNotFound
	}

	if err != nil {
		return JobDetail{}, storageError(ctx)
	}

	detail := JobDetail{
		Job: job,
	}

	if job.State != JobCompleted {
		if len(payload) != 0 {
			return JobDetail{}, ErrInvalidJob
		}

		return detail, nil
	}

	if len(payload) == 0 ||
		len(payload) > MaxResultBytes {
		return JobDetail{}, ErrInvalidScanResult
	}

	var result ScanResult

	if err := json.Unmarshal(
		payload,
		&result,
	); err != nil {
		return JobDetail{}, ErrInvalidScanResult
	}

	if err := validateScanResult(
		job.Network,
		&result,
	); err != nil {
		return JobDetail{}, err
	}

	detail.Result = &result

	return detail, nil
}

// RecoverInterrupted is called before the discovery
// service starts accepting jobs. Previous running
// jobs cannot survive a process restart.
func (r *Repository) RecoverInterrupted(
	ctx context.Context,
) error {
	_, err := r.db.ExecContext(ctx, `
        UPDATE discovery_jobs
        SET state = 'interrupted',
            completed_at = MAX(started_at, ?)
        WHERE state = 'running'
    `, time.Now().UnixMilli())

	if err != nil {
		return storageError(ctx)
	}

	return nil
}
