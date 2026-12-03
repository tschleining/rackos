package database

const migration017ConnectorKeyInitialization = `
	CREATE TABLE connector_key_initialization (
		id INTEGER PRIMARY KEY NOT NULL
			CHECK(id = 1),

		started INTEGER NOT NULL
			CHECK(
				typeof(started) = 'integer'
				AND started IN (0, 1)
			)
	);

	INSERT INTO connector_key_initialization (
		id,
		started
	)
	SELECT
		1,
		CASE
			WHEN EXISTS (
				SELECT 1 FROM connector_key_metadata
			)
			OR EXISTS (
				SELECT 1 FROM connectors
				WHERE credential_generation > 0
			)
			THEN 1
			ELSE 0
		END;

	CREATE TRIGGER connector_key_initialization_prevent_replacement
		BEFORE INSERT ON connector_key_initialization
		WHEN EXISTS (
			SELECT 1 FROM connector_key_initialization
		)
	BEGIN
		SELECT RAISE(ABORT, 'key initialization marker already exists');
	END;

	CREATE TRIGGER connector_key_initialization_prevent_reset
		BEFORE UPDATE ON connector_key_initialization
		WHEN
			NEW.id != OLD.id
			OR NEW.started < OLD.started
	BEGIN
		SELECT RAISE(ABORT, 'key initialization reset prohibited');
	END;

	CREATE TRIGGER connector_key_initialization_prevent_delete
		BEFORE DELETE ON connector_key_initialization
	BEGIN
		SELECT RAISE(ABORT, 'key initialization marker removal prohibited');
	END;
`
