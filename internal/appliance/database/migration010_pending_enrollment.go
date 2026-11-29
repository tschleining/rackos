package database

const migration010PendingEnrollment = `
	CREATE TABLE pending_enrollments (
		id TEXT PRIMARY KEY NOT NULL
			CHECK(
				length(id) = 32
				AND length(CAST(id AS BLOB)) = 32
				AND id NOT GLOB '*[^0-9a-f]*'
			),

		invitation_id TEXT UNIQUE NOT NULL,

		pending_token_hash BLOB UNIQUE NOT NULL
			CHECK(
				typeof(pending_token_hash) = 'blob'
				AND length(pending_token_hash) = 32
			),

		hostname TEXT NOT NULL
			CHECK(
				length(CAST(hostname AS BLOB))
					BETWEEN 1 AND 255
			),

		os TEXT NOT NULL
			CHECK(
				length(CAST(os AS BLOB))
					BETWEEN 1 AND 64
			),

		architecture TEXT NOT NULL
			CHECK(
				length(CAST(architecture AS BLOB))
					BETWEEN 1 AND 64
			),

		agent_version TEXT NOT NULL
			CHECK(
				length(CAST(agent_version AS BLOB))
					BETWEEN 1 AND 64
			),

		state TEXT NOT NULL
			CHECK(
				state IN (
					'pending',
					'approved',
					'rejected',
					'completed'
				)
			),

		created_at INTEGER NOT NULL
			CHECK(
				typeof(created_at) = 'integer'
				AND created_at > 0
			),

		expires_at INTEGER NOT NULL
			CHECK(
				typeof(expires_at) = 'integer'
				AND expires_at = created_at + 86400000
			),

		decision_by TEXT
			CHECK(
				decision_by IS NULL
				OR length(decision_by) = 36
			),

		decision_at INTEGER
			CHECK(
				decision_at IS NULL
				OR (
					typeof(decision_at) = 'integer'
					AND decision_at >= created_at
					AND decision_at < expires_at
				)
			),

		completed_device_id TEXT UNIQUE
			CHECK(
				completed_device_id IS NULL
				OR length(completed_device_id) = 36
			),

		completed_at INTEGER
			CHECK(
				completed_at IS NULL
				OR (
					typeof(completed_at) = 'integer'
					AND completed_at >= created_at
					AND completed_at < expires_at
				)
			),

		CHECK(
			(
				state = 'pending'
				AND decision_by IS NULL
				AND decision_at IS NULL
			)
			OR (
				state IN ('approved', 'rejected', 'completed')
				AND decision_by IS NOT NULL
				AND decision_at IS NOT NULL
			)
		),

		CHECK(
			(
				state = 'completed'
				AND completed_device_id IS NOT NULL
				AND completed_at IS NOT NULL
				AND completed_at >= decision_at
			)
			OR (
				state != 'completed'
				AND completed_device_id IS NULL
				AND completed_at IS NULL
			)
		),

		FOREIGN KEY(invitation_id)
			REFERENCES enrollment_tokens(id)
			ON DELETE RESTRICT
	);

	CREATE INDEX idx_pending_enrollments_state_expiry
		ON pending_enrollments(state, expires_at);

	CREATE INDEX idx_pending_enrollments_created
		ON pending_enrollments(created_at, id);
`
