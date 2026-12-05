package database

const migration020AgentCertificates = `
CREATE TABLE agent_certificates (
    device_id TEXT PRIMARY KEY NOT NULL,

    generation INTEGER NOT NULL
        CHECK(
            typeof(generation) = 'integer'
            AND generation > 0
        ),

    current_certificate BLOB NOT NULL
        CHECK(
            typeof(current_certificate) = 'blob'
            AND length(current_certificate)
                BETWEEN 1 AND 8192
        ),

    current_csr_hash BLOB NOT NULL
        CHECK(
            typeof(current_csr_hash) = 'blob'
            AND length(current_csr_hash) = 32
        ),

    previous_certificate BLOB
        CHECK(
            previous_certificate IS NULL
            OR (
                typeof(previous_certificate) = 'blob'
                AND length(previous_certificate)
                    BETWEEN 1 AND 8192
            )
        ),

    CHECK(
        (generation = 1 AND previous_certificate IS NULL)
        OR
        (generation > 1 AND previous_certificate IS NOT NULL)
    ),

    FOREIGN KEY(device_id)
        REFERENCES agent_credentials(device_id)
        ON DELETE CASCADE
);
`
