package database

const migration019Discovery = `
CREATE TABLE discovery_jobs (
    id TEXT PRIMARY KEY NOT NULL
        CHECK(length(id) = 36),

    network TEXT NOT NULL
        CHECK(length(network) BETWEEN 9 AND 18),

    state TEXT NOT NULL
        CHECK(state IN (
            'running',
            'completed',
            'failed',
            'cancelled',
            'interrupted'
        )),

    started_at INTEGER NOT NULL
        CHECK(started_at > 0),

    completed_at INTEGER
        CHECK(completed_at >= started_at),

    failure_reason TEXT NOT NULL DEFAULT ''
        CHECK(failure_reason IN (
            '',
            'timeout',
            'internal_failure'
        )),

    result BLOB
        CHECK(
            result IS NULL
            OR (
                typeof(result) = 'blob'
                AND length(result) BETWEEN 1 AND 131072
            )
        ),

    CHECK(
        (state = 'running' AND completed_at IS NULL)
        OR
        (state != 'running' AND completed_at IS NOT NULL)
    ),

    CHECK(
        (state = 'completed' AND result IS NOT NULL)
        OR
        (state != 'completed' AND result IS NULL)
    ),

    CHECK(
        (state = 'failed' AND failure_reason != '')
        OR
        (state != 'failed' AND failure_reason = '')
    )
);

CREATE UNIQUE INDEX idx_discovery_single_running
    ON discovery_jobs((1))
    WHERE state = 'running';
`
