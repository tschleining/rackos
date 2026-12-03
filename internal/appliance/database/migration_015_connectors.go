package database

const migration015Connectors = `
	CREATE TABLE connector_key_metadata (
		id INTEGER PRIMARY KEY NOT NULL
			CHECK(id = 1),

		fingerprint BLOB NOT NULL
			CHECK(
				typeof(fingerprint) = 'blob'
				AND length(fingerprint) = 32
				AND fingerprint != zeroblob(32)
			),

		encryption_reservations INTEGER NOT NULL DEFAULT 0
			CHECK(
				typeof(encryption_reservations) = 'integer'
				AND encryption_reservations BETWEEN 0 AND 1048576
			)
	);

	CREATE TRIGGER connector_key_metadata_prevent_replacement
		BEFORE INSERT ON connector_key_metadata
		WHEN EXISTS (
			SELECT 1 FROM connector_key_metadata
		)
	BEGIN
		SELECT RAISE(ABORT, 'connector key already initialized');
	END;

	CREATE TRIGGER connector_key_metadata_prevent_reset
		BEFORE UPDATE ON connector_key_metadata
		WHEN
			NEW.id != OLD.id
			OR NEW.fingerprint != OLD.fingerprint
			OR NEW.encryption_reservations < OLD.encryption_reservations
	BEGIN
		SELECT RAISE(ABORT, 'invalid connector key metadata transition');
	END;

	CREATE TRIGGER connector_key_metadata_prevent_delete
		BEFORE DELETE ON connector_key_metadata
	BEGIN
		SELECT RAISE(ABORT, 'connector key removal prohibited');
	END;

	CREATE TABLE connectors (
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
			CHECK(
				typeof(revision) = 'integer'
				AND revision >= 1
			),

		name TEXT NOT NULL
			CHECK(
				length(CAST(name AS BLOB)) BETWEEN 1 AND 128
			),

		type TEXT NOT NULL
			CHECK(type = 'proxmox'),

		address TEXT NOT NULL
			CHECK(
				length(address) BETWEEN 7 AND 15
				AND address NOT GLOB '*[^0-9.]*'
			),

		port INTEGER NOT NULL
			CHECK(
				typeof(port) = 'integer'
				AND port BETWEEN 1 AND 65535
			),

		server_name TEXT NOT NULL DEFAULT ''
			CHECK(
				length(CAST(server_name AS BLOB)) <= 253
			),

		interval_seconds INTEGER NOT NULL
			CHECK(
				typeof(interval_seconds) = 'integer'
				AND interval_seconds BETWEEN 30 AND 86400
			),

		timeout_seconds INTEGER NOT NULL
			CHECK(
				typeof(timeout_seconds) = 'integer'
				AND timeout_seconds BETWEEN 1 AND 30
			),

		enabled INTEGER NOT NULL DEFAULT 0
			CHECK(
				typeof(enabled) = 'integer'
				AND enabled IN (0, 1)
			),

		credential_generation INTEGER NOT NULL DEFAULT 0
			CHECK(
				typeof(credential_generation) = 'integer'
				AND credential_generation >= 0
			),

		active_credential_generation INTEGER
			CHECK(
				active_credential_generation IS NULL
				OR (
					typeof(active_credential_generation) = 'integer'
					AND active_credential_generation > 0
					AND active_credential_generation = credential_generation
				)
			),

		created_at INTEGER NOT NULL
			CHECK(
				typeof(created_at) = 'integer'
				AND created_at BETWEEN 0 AND 253402300799999
			),

		updated_at INTEGER NOT NULL
			CHECK(
				typeof(updated_at) = 'integer'
				AND updated_at BETWEEN created_at AND 253402300799999
			),

		CHECK(timeout_seconds < interval_seconds),

		CHECK(
			enabled = 0
			OR active_credential_generation IS NOT NULL
		),

		UNIQUE(id, active_credential_generation),

		FOREIGN KEY(id, active_credential_generation)
			REFERENCES connector_credentials(connector_id, generation)
			DEFERRABLE INITIALLY DEFERRED
	);

	CREATE INDEX idx_connectors_enabled
		ON connectors(enabled, id);

	CREATE TRIGGER connectors_prevent_invalid_transition
		BEFORE UPDATE ON connectors
		WHEN
			NEW.id != OLD.id
			OR NEW.type != OLD.type
			OR NEW.created_at != OLD.created_at
			OR NEW.revision < OLD.revision
			OR NEW.credential_generation < OLD.credential_generation
			OR NEW.updated_at < OLD.updated_at
	BEGIN
		SELECT RAISE(ABORT, 'invalid connector state transition');
	END;

	CREATE TABLE connector_credentials (
		connector_id TEXT PRIMARY KEY NOT NULL,

		generation INTEGER NOT NULL
			CHECK(
				typeof(generation) = 'integer'
				AND generation >= 1
			),

		key_id INTEGER NOT NULL DEFAULT 1
			CHECK(
				typeof(key_id) = 'integer'
				AND key_id = 1
			),

		trust_mode TEXT NOT NULL
			CHECK(trust_mode IN ('system', 'custom')),

		ca_bundle BLOB,

		envelope BLOB NOT NULL
			CHECK(
				typeof(envelope) = 'blob'
				AND length(envelope) BETWEEN 30 AND 4125
				AND substr(envelope, 1, 1) = x'01'
			),

		CHECK(
			(trust_mode = 'system' AND ca_bundle IS NULL)
			OR (
				trust_mode = 'custom'
				AND typeof(ca_bundle) = 'blob'
				AND length(ca_bundle) BETWEEN 1 AND 262144
			)
		),

		UNIQUE(connector_id, generation),

		FOREIGN KEY(key_id)
			REFERENCES connector_key_metadata(id)
			ON DELETE RESTRICT,

		FOREIGN KEY(connector_id, generation)
			REFERENCES connectors(id, active_credential_generation)
			ON DELETE CASCADE
			DEFERRABLE INITIALLY DEFERRED
	);
`
