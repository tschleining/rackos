package database

import (
	"bytes"
	"context"
	"testing"
)

func TestUpgradeFromVersionNine(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()

	oldDB, err := openRawExistingTestDatabase(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer oldDB.Close()

	for i := 0; i < 9; i++ {
		if _, err := oldDB.ExecContext(
			ctx, migrations[i],
		); err != nil {
			t.Fatalf(
				"apply historical migration %d: %v",
				i+1,
				err,
			)
		}
	}

	const deviceID = "00000000-0000-4000-8000-000000000001"

	credentialHash := bytes.Repeat([]byte{1}, 32)

	_, err = oldDB.ExecContext(
		ctx,
		`INSERT INTO devices (
			id,
			hostname,
			os,
			architecture,
			agent_version,
			created_at,
			updated_at,
			last_seen_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		deviceID,
		"existing-host",
		"linux",
		"amd64",
		"0.1.0-dev",
		1000,
		1000,
		1000,
	)

	if err != nil {
		t.Fatal(err)
	}

	_, err = oldDB.ExecContext(
		ctx,
		`INSERT INTO agent_credentials (
			device_id,
			token_hash,
			created_at
		) VALUES (?, ?, ?)`,
		deviceID,
		credentialHash,
		1000,
	)

	if err != nil {
		t.Fatal(err)
	}

	_, err = oldDB.ExecContext(
		ctx,
		`INSERT INTO enrollment_tokens (
			id,
			token_hash,
			created_at,
			expires_at
		) VALUES (?, ?, ?, ?)`,
		"00000000000000000000000000000001",
		bytes.Repeat([]byte{2}, 32),
		1000,
		2000,
	)

	if err != nil {
		t.Fatal(err)
	}

	if _, err := oldDB.ExecContext(
		ctx,
		"PRAGMA user_version = 9",
	); err != nil {
		t.Fatal(err)
	}

	if err := oldDB.Close(); err != nil {
		t.Fatal(err)
	}

	db, err := Open(ctx, dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	var version int

	err = db.QueryRowContext(
		ctx,
		"PRAGMA user_version",
	).Scan(&version)

	if err != nil {
		t.Fatal(err)
	}

	if version != len(migrations) || version < 10 {
		t.Fatalf("unexpected schema version: %d", version)
	}

	var hostname string
	var storedHash []byte

	err = db.QueryRowContext(
		ctx,
		`SELECT d.hostname, c.token_hash
		 FROM devices AS d
		 JOIN agent_credentials AS c
		   ON c.device_id = d.id
		 WHERE d.id = ?`,
		deviceID,
	).Scan(&hostname, &storedHash)

	if err != nil {
		t.Fatal(err)
	}

	if hostname != "existing-host" {
		t.Fatal("existing registration was modified")
	}

	if !bytes.Equal(storedHash, credentialHash) {
		t.Fatal("existing credential was modified")
	}

	var count int

	err = db.QueryRowContext(
		ctx,
		"SELECT COUNT(*) FROM enrollment_tokens",
	).Scan(&count)

	if err != nil {
		t.Fatal(err)
	}

	if count != 1 {
		t.Fatal("existing invitation was not preserved")
	}

	err = db.QueryRowContext(
		ctx,
		"SELECT COUNT(*) FROM pending_enrollments",
	).Scan(&count)

	if err != nil {
		t.Fatal(err)
	}

	if count != 0 {
		t.Fatal("migration created unexpected pending enrollments")
	}

	rows, err := db.QueryContext(
		ctx,
		"PRAGMA foreign_key_check",
	)

	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()

	if rows.Next() {
		t.Fatal("foreign key violation after migration")
	}

	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
}
