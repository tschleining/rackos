package database

const migration013Monitoring = `
	CREATE TABLE monitoring_checks (
		id TEXT PRIMARY KEY NOT NULL
			CHECK(
				length(id) = 36
				AND length(CAST(id AS BLOB)) = 36
				AND substr(id, 9, 1) = '-'
				AND substr(id, 14, 1) = '-'
				AND substr(id, 19, 1) = '-'
				AND substr(id, 24, 1) = '-'
				AND substr(id, 15, 1) = '4'
				AND substr(id, 20, 1) IN ('8', '9', 'a', 'b')
				AND length(replace(id, '-', '')) = 32
				AND replace(id, '-', '') NOT GLOB '*[^0-9a-f]*'
			),

		revision INTEGER NOT NULL
			CHECK(revision >= 1),

		name TEXT NOT NULL
			CHECK(
				length(CAST(name AS BLOB))
					BETWEEN 1 AND 128
			),

		type TEXT NOT NULL
			CHECK(type IN ('tcp', 'http', 'https')),

		address TEXT NOT NULL
			CHECK(
				length(address) BETWEEN 7 AND 15
				AND address NOT GLOB '*[^0-9.]*'
			),

		port INTEGER NOT NULL
			CHECK(port BETWEEN 1 AND 65535),

		path TEXT NOT NULL DEFAULT ''
			CHECK(
				length(CAST(path AS BLOB)) <= 1024
			),

		server_name TEXT NOT NULL DEFAULT ''
			CHECK(
				length(CAST(server_name AS BLOB)) <= 253
			),

		interval_seconds INTEGER NOT NULL
			CHECK(interval_seconds BETWEEN 30 AND 86400),

		timeout_seconds INTEGER NOT NULL
			CHECK(timeout_seconds BETWEEN 1 AND 10),

		enabled INTEGER NOT NULL DEFAULT 0
			CHECK(enabled IN (0, 1)),

		created_at INTEGER NOT NULL
			CHECK(created_at > 0),

		updated_at INTEGER NOT NULL
			CHECK(updated_at >= created_at),

		CHECK(timeout_seconds < interval_seconds),

		CHECK(
			(type = 'tcp' AND path = '' AND server_name = '')
			OR (
				type = 'http'
				AND substr(path, 1, 1) = '/'
				AND server_name = ''
			)
			OR (
				type = 'https'
				AND substr(path, 1, 1) = '/'
			)
		)
	) STRICT;

	CREATE TABLE monitoring_results (
		sequence INTEGER PRIMARY KEY AUTOINCREMENT,

		id TEXT UNIQUE NOT NULL
			CHECK(
				length(id) = 36
				AND length(CAST(id AS BLOB)) = 36
				AND substr(id, 9, 1) = '-'
				AND substr(id, 14, 1) = '-'
				AND substr(id, 19, 1) = '-'
				AND substr(id, 24, 1) = '-'
				AND substr(id, 15, 1) = '4'
				AND substr(id, 20, 1) IN ('8', '9', 'a', 'b')
				AND length(replace(id, '-', '')) = 32
				AND replace(id, '-', '') NOT GLOB '*[^0-9a-f]*'
			),

		check_id TEXT NOT NULL,

		revision INTEGER NOT NULL
			CHECK(revision >= 1),

		started_at INTEGER NOT NULL
			CHECK(started_at > 0),

		completed_at INTEGER NOT NULL
			CHECK(completed_at >= started_at),

		duration_millis INTEGER NOT NULL
			CHECK(duration_millis >= 0),

		classification TEXT NOT NULL
			CHECK(
				classification IN (
					'success',
					'connection_refused',
					'timeout',
					'network_failure',
					'http_status_failure',
					'tls_verification_failure',
					'policy_denied',
					'internal_failure'
				)
			),

		http_status INTEGER
			CHECK(
				http_status IS NULL
				OR http_status BETWEEN 100 AND 599
			),

		CHECK(
			(
				classification = 'success'
				AND (
					http_status IS NULL
					OR http_status BETWEEN 200 AND 299
				)
			)
			OR (
				classification = 'http_status_failure'
				AND http_status IS NOT NULL
				AND http_status NOT BETWEEN 200 AND 299
			)
			OR (
				classification NOT IN (
					'success',
					'http_status_failure'
				)
				AND http_status IS NULL
			)
		),

		FOREIGN KEY(check_id)
			REFERENCES monitoring_checks(id)
			ON DELETE CASCADE
	) STRICT;

	CREATE INDEX idx_monitoring_results_history
		ON monitoring_results(
			check_id,
			sequence DESC
		);

	CREATE INDEX idx_monitoring_results_revision
		ON monitoring_results(
			check_id,
			revision,
			sequence DESC
		);
`
