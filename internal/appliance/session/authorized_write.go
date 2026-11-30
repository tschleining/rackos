package session

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// WithAuthenticatedWrite executes an administrative
// mutation inside a session-authorized write transaction.
//
// The expected session must originate from successful
// request authentication.
//
// The operation must use the supplied transaction for
// every database operation. It must not commit or roll
// back the transaction, or perform external side effects.
//
// Session activity is not renewed.
func (r *Repository) WithAuthenticatedWrite(
	ctx context.Context,
	token string,
	expected Session,
	operation func(context.Context, *sql.Tx, Session) error,
) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	if operation == nil {
		return errors.New(
			"authenticated write operation is required",
		)
	}

	if expected.ID == "" ||
		expected.AdministratorID == "" {
		return ErrInvalidSession
	}

	digest, err := hashToken(token)
	if err != nil {
		return ErrInvalidSession
	}
	defer clear(digest[:])

	// Acquire the SQLite writer lock before
	// sampling the session clock.
	tx, err := beginWriteTransaction(ctx, r.db)
	if err != nil {
		return fmt.Errorf(
			"begin authenticated write: %w",
			err,
		)
	}
	defer tx.Rollback()

	validate := func() (Session, error) {
		now, err := r.currentTimestamp()

		if errors.Is(err, ErrClockRollback) {
			return Session{}, ErrInvalidSession
		}

		if err != nil {
			return Session{}, err
		}

		row := tx.QueryRowContext(
			ctx,
			"SELECT "+sessionColumns+
				" FROM administrator_sessions WHERE "+
				validSessionPredicate,
			digest[:],
			now,
			now,
			now-IdleTimeout.Milliseconds(),
			now,
		)

		return readValidatedSession(row)
	}

	current, err := validate()
	if err != nil {
		return err
	}

	if !sameAuthenticatedSession(
		expected,
		current,
	) {
		return ErrInvalidSession
	}

	// The session is valid while the database
	// writer lock is held.
	if err := operation(
		ctx,
		tx,
		current,
	); err != nil {
		return err
	}

	// Recheck validity before committing. This
	// catches expiration or clock rollback during
	// the administrative operation.
	final, err := validate()
	if err != nil {
		return err
	}

	if !sameAuthenticatedSession(
		current,
		final,
	) {
		return ErrInvalidSession
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf(
			"commit authenticated write: %w",
			err,
		)
	}

	return nil
}

// Session activity may have advanced between
// authentication middleware and transaction entry.
// The identity and immutable timestamps must match.
func sameAuthenticatedSession(
	expected Session,
	current Session,
) bool {
	return expected.ID == current.ID &&
		expected.AdministratorID ==
			current.AdministratorID &&
		expected.PasswordChangedAt.Equal(
			current.PasswordChangedAt,
		) &&
		expected.CreatedAt.Equal(
			current.CreatedAt,
		) &&
		expected.ExpiresAt.Equal(
			current.ExpiresAt,
		) &&
		!current.LastActivityAt.Before(
			expected.LastActivityAt,
		)
}
