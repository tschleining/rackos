package database

const migration012EnrollmentClock = `
	CREATE TABLE enrollment_clock (
		id INTEGER PRIMARY KEY
			CHECK(id = 1),

		high_water INTEGER NOT NULL
			CHECK(
				typeof(high_water) = 'integer'
				AND high_water >= 0
			)
	);

	INSERT INTO enrollment_clock (
		id,
		high_water
	)
	SELECT
		1,
		COALESCE(MAX(observed_at), 0)
	FROM (
		SELECT created_at AS observed_at
		FROM enrollment_tokens

		UNION ALL

		SELECT used_at
		FROM enrollment_tokens

		UNION ALL

		SELECT revoked_at
		FROM enrollment_tokens

		UNION ALL

		SELECT created_at
		FROM pending_enrollments

		UNION ALL

		SELECT decision_at
		FROM pending_enrollments

		UNION ALL

		SELECT completed_at
		FROM pending_enrollments
	);
`
