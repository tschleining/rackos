package database

const migration016ConnectorCollections = `
	CREATE TABLE connector_collection_results (
		sequence INTEGER PRIMARY KEY AUTOINCREMENT
			CHECK(sequence > 0),

		connector_id TEXT NOT NULL,

		revision INTEGER NOT NULL
			CHECK(
				typeof(revision) = 'integer'
				AND revision >= 1
			),

		started_at INTEGER NOT NULL
			CHECK(
				typeof(started_at) = 'integer'
				AND started_at BETWEEN 0 AND 253402300799999
			),

		completed_at INTEGER NOT NULL
			CHECK(
				typeof(completed_at) = 'integer'
				AND completed_at BETWEEN started_at AND 253402300799999
			),

		duration_ms INTEGER NOT NULL
			CHECK(
				typeof(duration_ms) = 'integer'
				AND duration_ms BETWEEN 0 AND 9223372036854
			),

		classification TEXT NOT NULL
			CHECK(
				classification IN (
					'success',
					'timeout',
					'network_failure',
					'tls_verification_failure',
					'policy_denied',
					'authentication_failed',
					'authorization_denied',
					'http_status_failure',
					'invalid_response',
					'resource_limit',
					'credential_unavailable',
					'trust_unavailable',
					'internal_failure'
				)
			),

		resource_count INTEGER,

		CHECK(
			(
				classification = 'success'
				AND typeof(resource_count) = 'integer'
				AND resource_count BETWEEN 0 AND 4096
			)
			OR (
				classification != 'success'
				AND resource_count IS NULL
			)
		),

		UNIQUE(connector_id, sequence, classification),

		FOREIGN KEY(connector_id)
			REFERENCES connectors(id)
			ON DELETE CASCADE
	);

	CREATE INDEX idx_connector_collection_results_history
		ON connector_collection_results(
			connector_id,
			sequence DESC
		);

	CREATE INDEX idx_connector_collection_results_revision
		ON connector_collection_results(
			connector_id,
			revision,
			sequence DESC
		);

	CREATE TABLE connector_resource_snapshots (
		connector_id TEXT PRIMARY KEY NOT NULL,

		collection_sequence INTEGER NOT NULL
			CHECK(
				typeof(collection_sequence) = 'integer'
				AND collection_sequence > 0
			),

		classification TEXT NOT NULL DEFAULT 'success'
			CHECK(classification = 'success'),

		UNIQUE(connector_id, collection_sequence),

		FOREIGN KEY(connector_id)
			REFERENCES connectors(id)
			ON DELETE CASCADE,

		FOREIGN KEY(
			connector_id,
			collection_sequence,
			classification
		)
			REFERENCES connector_collection_results(
				connector_id,
				sequence,
				classification
			)
			ON DELETE NO ACTION
			DEFERRABLE INITIALLY DEFERRED
	);

	CREATE TABLE connector_resources (
		connector_id TEXT NOT NULL,

		collection_sequence INTEGER NOT NULL
			CHECK(
				typeof(collection_sequence) = 'integer'
				AND collection_sequence > 0
			),

		kind TEXT NOT NULL
			CHECK(
				kind IN (
					'node',
					'virtual_machine',
					'container',
					'storage'
				)
			),

		external_id TEXT NOT NULL
			CHECK(
				typeof(external_id) = 'text'
				AND length(CAST(external_id AS BLOB))
					BETWEEN 1 AND 256
			),

		name TEXT NOT NULL
			CHECK(
				typeof(name) = 'text'
				AND length(CAST(name AS BLOB))
					BETWEEN 1 AND 128
			),

		state TEXT NOT NULL,

		node_id TEXT NOT NULL DEFAULT ''
			CHECK(
				typeof(node_id) = 'text'
				AND length(CAST(node_id AS BLOB)) <= 256
			),

		shared_storage INTEGER
			CHECK(
				shared_storage IS NULL
				OR (
					typeof(shared_storage) = 'integer'
					AND shared_storage IN (0, 1)
				)
			),

		cpu_utilization REAL
			CHECK(
				cpu_utilization IS NULL
				OR (
					typeof(cpu_utilization) IN ('real', 'integer')
					AND cpu_utilization BETWEEN 0.0 AND 1.0
				)
			),

		cpu_count INTEGER
			CHECK(
				cpu_count IS NULL
				OR (
					typeof(cpu_count) = 'integer'
					AND cpu_count >= 1
				)
			),

		memory_used_bytes INTEGER
			CHECK(
				memory_used_bytes IS NULL
				OR (
					typeof(memory_used_bytes) = 'integer'
					AND memory_used_bytes >= 0
				)
			),

		memory_total_bytes INTEGER
			CHECK(
				memory_total_bytes IS NULL
				OR (
					typeof(memory_total_bytes) = 'integer'
					AND memory_total_bytes >= 0
				)
			),

		disk_used_bytes INTEGER
			CHECK(
				disk_used_bytes IS NULL
				OR (
					typeof(disk_used_bytes) = 'integer'
					AND disk_used_bytes >= 0
				)
			),

		disk_total_bytes INTEGER
			CHECK(
				disk_total_bytes IS NULL
				OR (
					typeof(disk_total_bytes) = 'integer'
					AND disk_total_bytes >= 0
				)
			),

		uptime_seconds INTEGER
			CHECK(
				uptime_seconds IS NULL
				OR (
					typeof(uptime_seconds) = 'integer'
					AND uptime_seconds >= 0
				)
			),

		CHECK(
			state = 'unknown'
			OR (
				kind = 'node'
				AND state IN ('online', 'offline')
			)
			OR (
				kind IN ('virtual_machine', 'container')
				AND state IN ('running', 'stopped')
			)
			OR (
				kind = 'storage'
				AND state IN ('available', 'unavailable')
			)
		),

		CHECK(kind != 'node' OR node_id = ''),

		CHECK(kind = 'storage' OR shared_storage IS NULL),

		CHECK(
			kind != 'storage'
			OR (
				cpu_utilization IS NULL
				AND cpu_count IS NULL
				AND memory_used_bytes IS NULL
				AND memory_total_bytes IS NULL
				AND uptime_seconds IS NULL
			)
		),

		PRIMARY KEY(connector_id, kind, external_id),

		FOREIGN KEY(connector_id, collection_sequence)
			REFERENCES connector_resource_snapshots(
				connector_id,
				collection_sequence
			)
			ON DELETE CASCADE
	);

	CREATE INDEX idx_connector_resources_snapshot
		ON connector_resources(
			connector_id,
			collection_sequence
		);
`
