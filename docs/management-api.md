# Management API

Enrollment approval and rejection, native monitoring
configuration administration, and native connector
configuration and credential administration are supported
administrative mutations.

Device, inventory, and performance operations are read-only.

Enrollment approval and rejection and native monitoring
configuration administration are supported administrative
mutations.

A separate administrator authentication API provides login, logout, session inspection, and session activity renewal.

## Connection

Default base URL:

    https://127.0.0.1:8080

The listening address is configured through the `RACKOS_HTTP_ADDR` environment variable.

Only explicit loopback IP addresses are permitted.

Management HTTPS using TLS 1.3 is mandatory. The appliance generates a dedicated management certificate authority at `management-pki/ca.crt` within its data directory.

Clients must verify the management server certificate using the appliance management CA.

Public health, readiness, and version endpoints do not require authentication.

All other management endpoints require a valid administrator session, except the explicitly public POST login endpoint.

Authentication, enrollment decision, monitoring
configuration, and connector administrative mutations
require same-origin CSRF protection.

Remote management access is not supported. Do not expose the API through a reverse proxy or port forwarding.

See [Management Authentication](management-authentication.md) for the authentication policy, administrator setup, session behavior, and security requirements.

## Endpoints


| Method | Endpoint | Description |
| --- | --- | --- |
| GET | `/healthz` | Appliance liveness |
| GET | `/readyz` | Appliance readiness |
| GET | `/api/v1/version` | Appliance version |
| GET | `/api/v1/devices` | List registered devices |
| GET | `/api/v1/devices/{id}` | Retrieve a device |
| GET | `/api/v1/devices/summary` | Device status counts |
| GET | `/api/v1/devices/{id}/inventory` | Retrieve hardware inventory |
| GET | `/api/v1/devices/{id}/performance/latest` | Latest performance snapshot |
| GET | `/api/v1/devices/{id}/performance/history` | Paginated historical performance |
| GET | `/api/v1/enrollments` | List enrollment requests |
| GET | `/api/v1/enrollments/{id}` | Retrieve an enrollment request |
| POST | `/api/v1/enrollments/{id}/approve` | Approve an eligible enrollment |
| POST | `/api/v1/enrollments/{id}/reject` | Reject an eligible enrollment |
| GET | `/api/v1/monitoring/checks` | List monitoring checks and current status |
| POST | `/api/v1/monitoring/checks` | Create a disabled monitoring check |
| GET | `/api/v1/monitoring/checks/{id}` | Retrieve a monitoring check |
| PUT | `/api/v1/monitoring/checks/{id}` | Replace monitoring configuration |
| DELETE | `/api/v1/monitoring/checks/{id}` | Delete a monitoring check and its history |
| GET | `/api/v1/monitoring/checks/{id}/history` | Retrieve paginated execution history |
| POST | `/api/v1/monitoring/checks/{id}/enable` | Enable a monitoring check |
| POST | `/api/v1/monitoring/checks/{id}/disable` | Disable a monitoring check |
| GET | `/api/v1/connectors` | List native connectors |
| GET | `/api/v1/connectors/{id}` | Retrieve connector configuration and observation |
| GET | `/api/v1/connectors/{id}/history` | Retrieve retained collection history |
| POST | `/api/v1/connectors` | Create a disabled, unprovisioned connector |
| PUT | `/api/v1/connectors/{id}` | Replace connector configuration |
| POST | `/api/v1/connectors/{id}/enable` | Enable connector collection |
| POST | `/api/v1/connectors/{id}/disable` | Disable connector collection |
| DELETE | `/api/v1/connectors/{id}` | Permanently delete a connector |
| PUT | `/api/v1/connectors/{id}/credentials` | Provision or replace connector credentials |
| DELETE | `/api/v1/connectors/{id}/credentials` | Remove connector credentials |


GET routes also support HEAD through the standard
Go HTTP router.

## Administrator Authentication Endpoints

The authenticated management router provides the following endpoints:

| Method | Endpoint | Description |
| --- | --- | --- |
| POST | `/api/v1/auth/login` | Authenticate and create an administrator session |
| POST | `/api/v1/auth/logout` | Revoke the current administrator session |
| GET, HEAD | `/api/v1/auth/session` | Inspect the current authenticated session |
| POST | `/api/v1/auth/activity` | Explicitly renew session activity |

These endpoints require HTTPS.

All authentication mutations require same-origin CSRF protection.

See [Management Authentication](management-authentication.md) for complete request and response contracts, cookie behavior, rate limiting, and security requirements.

## Enrollment Management

Enrollment management endpoints require a valid administrator
session and verified local management HTTPS.

Enrollment information describes agent requests independently
of registered device records.

All enrollment responses exclude invitation identities,
plaintext credentials, and credential hashes.

### List Enrollments

    GET /api/v1/enrollments

Returns a bounded page of enrollment requests ordered by
submission timestamp descending, followed by request
identity descending.

| Parameter | Required | Description |
| --- | --- | --- |
| state | No | Effective enrollment state |
| limit | No | Page size between 1 and 100 |
| cursor | No | Continuation cursor from the previous response |

The default limit is 50.

Supported state values:

- pending
- approved
- rejected
- expired
- completed

Omit the state parameter to include every enrollment state.

Unknown parameters, duplicate parameters, empty values,
and malformed values return HTTP 400.

Example response:

```json
{
  "enrollments": [
    {
      "id": "00000000000000000000000000000001",
      "hostname": "workstation.local",
      "os": "darwin",
      "architecture": "arm64",
      "agent_version": "0.1.0-dev",
      "state": "pending",
      "created_at": "2026-11-29T12:00:00Z",
      "expires_at": "2026-11-30T12:00:00Z"
    }
  ],
  "next_cursor": null
}
```

An empty result returns:

```json
{
  "enrollments": [],
  "next_cursor": null
}
```

Pagination uses a keyset cursor corresponding to the final
returned enrollment record.

Clients must treat cursors as opaque values and preserve
the original state filter when requesting subsequent pages.

A null next_cursor indicates that no further page exists.

Pagination does not establish snapshot isolation across
requests. Enrollment state transitions may affect subsequent
pages.

### Retrieve an Enrollment

    GET /api/v1/enrollments/{id}

Enrollment request identities contain exactly 32 lowercase
hexadecimal characters.

The endpoint returns a single enrollment object using
the same representation as the list endpoint.

Query parameters are not accepted.

Invalid request identities return HTTP 400.

Unknown enrollment identities return HTTP 404.

Both listing and individual retrieval support HEAD requests.

### Enrollment Representation

| Field | Description |
| --- | --- |
| id | Original enrollment request identity |
| hostname | Self-reported agent hostname |
| os | Self-reported operating system |
| architecture | Self-reported processor architecture |
| agent_version | Self-reported agent version |
| state | Effective enrollment state |
| created_at | Appliance submission timestamp |
| expires_at | Original enrollment deadline |
| decision_by | Administrator identity, when a decision exists |
| decision_at | Decision timestamp, when a decision exists |
| completed_device_id | Registered device identity, when completed |
| completed_at | Completion timestamp, when completed |

Enrollment timestamps use UTC RFC3339 representations.

Decision and completion fields are omitted when not
applicable.

An expired request may retain its earlier approval
information.

A completed enrollment preserves its historical device
identity even when the registered device has subsequently
been removed.

Agent metadata is unverified and must not be treated as
authenticated hardware or host identity.

### Effective Enrollment State

Pending requests have a 24-hour enrollment lifetime from
successful submission.

Approval does not extend the original deadline.

The appliance computes effective enrollment state using its
persistent enrollment clock.

Pending and approved requests become effectively expired
when their deadline is reached.

Rejected and completed records retain their terminal states.

Enrollment queries may advance the persistent clock watermark,
but do not change stored decisions, register devices, or
activate monitoring credentials.

### Approve an Enrollment

    POST /api/v1/enrollments/{id}/approve

Approves a pending, unexpired enrollment request.

Approval permits the original agent to complete enrollment.
The decision does not itself register a device or activate
a monitoring credential.

### Reject an Enrollment

    POST /api/v1/enrollments/{id}/reject

Rejects a pending, unexpired enrollment request.

Rejection is terminal and prevents subsequent enrollment
completion.

### Decision Request Requirements

Approval and rejection require:

- Verified management HTTPS.
- A valid administrator session.
- A canonical endpoint path.
- An explicit same-origin Origin header.
- The X-RackOS-CSRF header with the value 1.

Request bodies, query parameters, and content encodings
are not accepted.

The administrator identity is derived from the authenticated
persistent session, not from client-supplied request data.

Session authorization is revalidated within the same
SQLite transaction as the enrollment decision and audit
event.

A successful decision returns HTTP 200 with the committed
enrollment representation.

The agent may subsequently complete an approved request
before the management client performs another read.

Repeated decisions and conflicting state transitions
are rejected rather than treated as successful retries.

Following an uncertain decision outcome, clients should
retrieve the current authoritative enrollment state instead
of automatically repeating the mutation.

### Enrollment Response Status Codes

| HTTP status | Meaning |
| --- | --- |
| 200 | Successful retrieval or committed decision |
| 400 | Invalid identity, query, or mutation request |
| 401 | Missing, invalid, expired, or revoked administrator session |
| 403 | Management security or CSRF violation |
| 404 | Unknown enrollment request |
| 405 | Unsupported HTTP method |
| 409 | Enrollment is no longer eligible for the requested decision |
| 500 | Sanitized repository, persistence, or audit failure |

Enrollment repository operations use five-second deadlines.

Responses are protected by the management cache policy.

Enrollment reads and decisions do not renew administrator
session activity.

See [Agent Enrollment Approval](agent-enrollment-approval.md)
for the enrollment state machine, clock semantics, audit
behavior, agent recovery, and compatibility requirements.


## Appliance-Native Monitoring

Appliance-native monitoring endpoints provide administrative
configuration, current health information, and retained
execution history independently of registered agents.

All monitoring endpoints require a valid administrator
session over verified local management HTTPS.

Monitoring mutation requests additionally require:

- An explicit matching Origin header.
- Exactly one X-RackOS-CSRF header with value 1.
- Canonical resource paths.
- Strict request validation.
- Persistent transaction-bound session authorization.

New monitoring checks are disabled by default.

Configuration replacement preserves the persisted enabled
state. Explicit activation and deactivation are separate
administrative operations.

Configuration replacement, enabled-state changes, and
deletion require the current configuration revision.

Revisions and execution publication sequences are
represented as decimal strings to preserve signed
64-bit integer precision in JavaScript clients.

History endpoints provide bounded cursor-based pagination.

Successful configuration changes are recorded in the
administrative audit history.

Monitoring administration does not modify the appliance
destination network policy or renew administrator
session activity.

Native monitoring configuration and visualization are
implemented in the authenticated web management console.

The console supports monitoring collection retrieval,
individual configuration and health information,
paginated execution history, and all supported
administrative monitoring mutations.

See [Web Management Console](web-console.md) for
frontend behavior and administrative recovery.

See [Appliance-Native Monitoring Management API](monitoring-api.md)
for complete endpoint definitions, request examples,
response representations, revision semantics, error
handling, and security requirements.

See [Appliance-Native Monitoring](appliance-monitoring.md)
for execution behavior and destination authorization.


## List Devices

    GET /api/v1/devices

Returns all registered devices.

Example response:

```json
{
  "devices": [
    {
      "id": "12345678-1234-4000-8000-123456789abc",
      "hostname": "workstation.local",
      "os": "darwin",
      "architecture": "arm64",
      "agent_version": "0.1.0-dev",
      "status": "online",
      "created_at": "2026-11-26T12:00:00Z",
      "updated_at": "2026-11-26T12:05:00Z",
      "last_seen_at": "2026-11-26T12:05:00Z"
    }
  ],
  "total": 1
}
```

An appliance without registered devices returns:

```json
{
  "devices": [],
  "total": 0
}
```

## Retrieve Device

    GET /api/v1/devices/{id}

Returns a single device using its registered device ID.

The response uses the same device representation as
the device list endpoint.

An unknown device returns HTTP 404.

## Device Summary

    GET /api/v1/devices/summary

Returns aggregate device status counts.

Example response:

```json
{
  "total": 3,
  "online": 2,
  "offline": 1
}
```

The total always equals the sum of online and offline
devices.

## Device Status

Device status is calculated when a request is processed.

Agents normally send a heartbeat every 30 seconds.

A device is online when its most recent heartbeat is
less than 90 seconds old and is not in the future.

A device is offline when its heartbeat is at least
90 seconds old or has an invalid future timestamp.

Stopping an agent does not remove its device
registration.

A subsequent successful heartbeat can restore online
status.

## Performance Measurements

Performance endpoints expose historical snapshots
previously submitted by authenticated RackOS agents.

Snapshots include:

- System-wide CPU utilization.
- Memory capacity and utilization.
- Mounted filesystem capacity.
- Cumulative disk activity.
- Disk throughput and operation rates.
- Network interface metadata.
- Cumulative network activity.
- Network throughput and packet rates.

Retrieving performance measurements does not initiate
a new collection on the agent.

Stored measurements remain available when an agent
is offline.

Device IDs supplied to performance endpoints must be
canonical lowercase UUID version 4 values.

## Latest Performance

    GET /api/v1/devices/{id}/performance/latest

Returns the most recently collected performance
snapshot for a registered device.

The latest record is determined by the indexed
collection timestamp, not the appliance receipt
timestamp or insertion order.

Samples with identical indexed collection timestamps
are ordered by sample ID in descending lexicographical
order.

Delayed historical reports do not replace newer
collected measurements.

This endpoint does not accept query parameters.

An unknown device returns HTTP 404.

A registered device without performance measurements
also returns HTTP 404, with a distinct error message.

Example response:

```json
{
  "device_id": "12345678-1234-4000-8000-123456789abc",
  "sample_id": "0123456789abcdef0123456789abcdef",
  "collected_at": "2026-11-26T12:05:00.123456789Z",
  "received_at": "2026-11-26T12:05:00.125Z",
  "payload_version": 1,
  "snapshot": {
    "collected_at": "2026-11-26T12:05:00.123456789Z",
    "cpu": {
      "usage_percent": 25.5,
      "sample_interval_millis": "1000"
    },
    "memory": {
      "total_bytes": "17179869184",
      "available_bytes": "6442450944",
      "used_bytes": "10737418240",
      "usage_percent": 62.5
    },
    "storage": {
      "filesystems": [],
      "disks": [],
      "disk_rates": []
    },
    "network": {
      "interfaces": [],
      "interface_rates": []
    }
  }
}
```

The example measurements are illustrative.

## Historical Performance

    GET /api/v1/devices/{id}/performance/history

Returns a bounded page of historical performance
snapshots for a registered device.

Results are ordered by:

1. Indexed collection timestamp, descending.
2. Sample ID, descending.

The same ordering is used by the latest performance
endpoint.

### Query Parameters

| Parameter | Required | Description |
| --- | --- | --- |
| `from` | No | Inclusive lower collection timestamp |
| `to` | No | Exclusive upper collection timestamp |
| `limit` | No | Maximum number of samples in the page |
| `cursor` | No | Continuation token from a previous page |

The default page size is 10 samples.

The minimum page size is 1 sample.

The maximum page size is 25 samples.

An omitted time bound leaves that side of the
historical range unrestricted.

When both time bounds are supplied, `from` must
precede `to`.

Unknown, duplicate, empty, and malformed query
parameters are rejected.

The maximum raw query string length is 4096 bytes.

### Time Range Semantics

Time bounds use RFC 3339 timestamps.

Both UTC timestamps and explicit timezone offsets
are supported.

Timezone offsets are normalized to UTC.

Time bounds must be aligned to millisecond precision.

Examples:

    2026-11-26T12:00:00Z
    2026-11-26T12:00:00.123Z
    2026-11-26T07:00:00-05:00

Sub-millisecond values are rejected rather than
silently rounded.

Additional fractional digits are accepted only
when they do not introduce sub-millisecond precision.

Time-range filtering applies to indexed Unix
millisecond collection timestamps.

The original collection timestamp remains preserved
in each returned snapshot.

The lower bound is inclusive.

The upper bound is exclusive.

### Historical Response

The response contains:

| Field | Description |
| --- | --- |
| `device_id` | Requested device identity |
| `samples` | Historical performance records |
| `count` | Number of samples in the current page |
| `has_more` | Whether another page was available |
| `next_cursor` | Continuation token or null |

Each sample uses the same representation as the
latest performance response.

The count describes the current page, not the total
number of matching records in the database.

A registered device without matching historical
measurements returns HTTP 200:

```json
{
  "device_id": "12345678-1234-4000-8000-123456789abc",
  "samples": [],
  "count": 0,
  "has_more": false,
  "next_cursor": null
}
```

An unknown device returns HTTP 404.

### Cursor-Based Pagination

Historical retrieval uses keyset pagination.

When additional records exist, the response includes
a continuation cursor identifying the last returned
sample.

Clients request another page by supplying the
returned `next_cursor` value.

Clients must repeat the original time bounds.

Equivalent time bounds expressed using different
timezone offsets are accepted.

The page size may change between requests.

Cursors are bound to the original device identity
and normalized time range.

Invalid, unsupported, malformed, or mismatched
cursors return HTTP 400.

Cursors use a versioned canonical JSON representation
encoded using unpadded Base64URL.

The maximum encoded cursor length is 1024 bytes.

Clients must treat cursors as opaque values and
must not construct or modify them.

Cursors are not encrypted, cryptographically signed,
or used for authentication.

A cursor remains usable after an appliance restart
provided the corresponding query remains valid.

The original cursor record does not need to remain
in the database.

### Pagination Consistency

Pagination operates against live historical storage.

It does not provide a frozen database snapshot
across multiple requests.

New samples ordered before the continuation
position are visible when a fresh query is started.

New samples ordered after the continuation position
may appear in subsequent pages.

Deleted records are omitted from subsequent pages.

An earlier response indicating additional records
does not guarantee that those records will still
exist when the next request is processed.

Clients should deduplicate samples by device ID
and sample ID when combining independent queries.


## Historical Retention

The appliance supports configurable automatic expiration
of historical performance records.

Retention is disabled by default.

Expiration is based on appliance receipt timestamps,
while historical retrieval and time-range filtering
continue to use collection timestamps.

Automatic cleanup does not modify registered device
identities or agent credentials.

The latest performance endpoint returns the latest
remaining collected sample.

If all historical samples for a registered device have
expired, latest retrieval returns HTTP 404 with:

```json
{
  "error": "no performance samples found"
}
```

Historical retrieval returns HTTP 200 with an empty
samples array when no matching measurements remain.

Existing continuation cursors remain valid after
retention removes their corresponding records.

Clients must continue to satisfy the original cursor
device identity and time-range requirements.

Retention may remove records between successive
historical page requests.

A previous response containing has_more=true does not
guarantee that additional records will still exist.

Retention configuration and storage administration
are not exposed through the Management API.

See [Historical Performance Retention](performance-retention.md)
for configuration and expiration semantics.


## Performance JSON Representation

Performance snapshots use the Protocol Buffers JSON
mapping with original protobuf field names.

Response field names use snake_case.

Signed and unsigned 64-bit integer values are
represented as decimal strings to preserve precision.

This includes cumulative counters, byte capacities,
and sampling intervals.

Example:

```json
{
  "total_bytes": "18446744073709551615",
  "available_bytes": "0",
  "used_bytes": "18446744073709551615",
  "usage_percent": 100
}
```

Floating-point utilization measurements and activity
rates are represented as JSON numbers.

Interface indexes, MTUs, and payload versions are
represented as JSON numbers.

Boolean fields use JSON boolean values.

Default-valued non-optional scalar fields are
included in responses.

Empty repeated measurement collections are
represented as empty JSON arrays.

Unavailable optional measurements are omitted.

An explicitly measured zero value is not equivalent
to an unavailable measurement.

For example:

```json
{
  "receive_dropped": "0"
}
```

This represents an available receive-drop counter
with a value of zero.

An absent `transmit_dropped` field indicates that
the measurement is unavailable.

The standalone agent metrics command uses its
existing JSON representation and is not required
to match the management API serialization format.

Unknown protobuf fields remain preserved in
historical storage but are not exposed by the
current JSON representation.

## Timestamps

Device and performance timestamps are represented
in UTC using RFC 3339 with optional fractional
seconds.

| Field | Description |
| --- | --- |
| `created_at` | Device registration time |
| `updated_at` | Last device record update |
| `last_seen_at` | Last recorded device contact |
| `collected_at` | Original performance collection time |
| `received_at` | Appliance receipt time |

Performance collection timestamps preserve their
original protobuf precision.

Receipt timestamps are normalized to milliseconds.

Historical ordering and time-range filtering use
the indexed millisecond collection timestamp.

The envelope and snapshot collection timestamps
represent the same instant.

## Response Headers

Device and performance API JSON responses include:

    Content-Type: application/json; charset=utf-8
    Cache-Control: no-store

Performance responses are serialized before the
HTTP success status is committed.

Serialization failures do not return partially
serialized successful responses.

## Error Responses

| Status | Description |
| --- | --- |
| 200 | Successful request |
| 400 | Invalid request when detected |
| 404 | Device, sample, or endpoint not found |
| 405 | Unsupported HTTP method |
| 500 | Internal server error |

Device and performance handler errors use the
following JSON format:

```json
{
  "error": "device not found"
}
```

Performance handler error messages include:

| Message | Status |
| --- | --- |
| `invalid device ID` | 400 |
| `invalid performance query` | 400 |
| `device not found` | 404 |
| `no performance samples found` | 404 |
| `failed to retrieve device` | 500 |
| `failed to retrieve performance` | 500 |
| `failed to retrieve performance history` | 500 |
| `failed to serialize performance response` | 500 |

Corrupt stored records and unsupported payload
versions result in internal server errors.

A corrupt record within a requested historical
page causes the entire page to fail.

A corrupt latest record does not cause silent
fallback to an older sample.

Routing errors generated by the HTTP server may
use plain text.

Internal database errors are not exposed to clients.

## Request Limits

Performance handlers use a shared five-second
request context for device registration checks
and repository retrieval.

Historical queries retrieve at most the requested
page size plus one lookahead record.

The additional record determines whether another
page exists.

Its payload is decoded and validated when its
actual page is requested.

Page limits bound the number of returned samples,
not the exact serialized JSON response size.

## Usage Examples

Public appliance health information can be retrieved using the local management CA:

```bash
curl -fsS \
  --cacert ./data/management-pki/ca.crt \
  https://127.0.0.1:8080/healthz
```

Protected management requests require an administrator session.

The following interactive Bash example requires curl and Python 3. It prompts for the administrator password without echo, creates a private temporary cookie jar, retrieves protected management information, and revokes the session on exit.

```bash
(
  set -eu
  set -o pipefail

  umask 077

  BASE_URL="https://127.0.0.1:8080"
  CA_PATH="./data/management-pki/ca.crt"

  DEVICE_ID="12345678-1234-4000-8000-123456789abc"

  SESSION_DIR="$(mktemp -d)"
  COOKIE_JAR="$SESSION_DIR/cookies.txt"

  cleanup() {
    if [ -s "$COOKIE_JAR" ]; then
      curl -fsS --max-time 5 \
        --cacert "$CA_PATH" \
        --cookie "$COOKIE_JAR" \
        -H "Origin: $BASE_URL" \
        -H "X-RackOS-CSRF: 1" \
        -X POST \
        "$BASE_URL/api/v1/auth/logout" \
        >/dev/null || true
    fi

    rm -rf "$SESSION_DIR"
  }

  trap cleanup EXIT
  trap 'exit 130' INT
  trap 'exit 143' TERM

  python3 -c '
import getpass
import json
import sys

if not sys.stdin.isatty():
    sys.exit("Interactive terminal required")

json.dump({
    "username": "admin",
    "password": getpass.getpass("Administrator password: ")
}, sys.stdout)
' | curl -fsS \
    --cacert "$CA_PATH" \
    --cookie-jar "$COOKIE_JAR" \
    -H "Origin: $BASE_URL" \
    -H "X-RackOS-CSRF: 1" \
    -H "Content-Type: application/json" \
    --data-binary @- \
    "$BASE_URL/api/v1/auth/login" \
    >/dev/null

  rackos_get() {
    curl -fsS \
      --cacert "$CA_PATH" \
      --cookie "$COOKIE_JAR" \
      "$@"
  }

  rackos_get "$BASE_URL/api/v1/devices"

  rackos_get \
    "$BASE_URL/api/v1/devices/$DEVICE_ID/performance/latest"

  rackos_get \
    "$BASE_URL/api/v1/devices/$DEVICE_ID/performance/history?limit=10"

  rackos_get --get \
    "$BASE_URL/api/v1/devices/$DEVICE_ID/performance/history" \
    --data-urlencode "from=2026-11-26T12:00:00Z" \
    --data-urlencode "to=2026-11-26T13:00:00Z" \
    --data-urlencode "limit=10"
)
```

Replace the example device identity with an actual registered device ID, and adjust historical time bounds as necessary.

For subsequent historical pages, repeat the original query bounds and include the returned `next_cursor` value as the `cursor` parameter.

Administrator passwords must not be placed in command-line arguments, shell history, or environment variables.

Session cookie files contain sensitive authentication material and must not be committed, logged, or retained unnecessarily.

Ordinary management requests do not renew administrator session activity.

## Security

Device, inventory, and performance management endpoints
are read-only.

Administrator authentication endpoints modify only
the associated authentication and session state.

Enrollment approval and rejection and native monitoring
configuration administration are explicitly supported
administrative mutations.

Enrollment decisions and monitoring configuration mutations
require transactional administrator authorization and
corresponding audit recording.

Monitoring configuration administration does not grant
additional outbound network permissions.

The appliance revalidates monitoring mutation authorization
before transaction commit.

Device revocation and removal remain local CLI operations.

Agent credentials, enrollment tokens, credential
hashes, and private certificate keys are not
included in responses.

Management traffic is restricted to loopback
interfaces.

Loopback binding is not a substitute for
authentication.

Filesystem paths, storage device names, network
interface names, and device metadata may reveal
sensitive infrastructure information.

Management responses must not be exposed to
untrusted clients.

The Management API is separate from the
authenticated, TLS-protected agent gRPC service.

## Native Connector Management

Native connectors provide appliance-managed infrastructure
collection independently of registered monitoring agents.

The initial connector implementation supports read-only
Proxmox VE infrastructure observations.

Connector management operations support configuration
creation and replacement, explicit enablement and disablement,
credential provisioning and replacement, credential removal,
and permanent connector deletion.

Connector mutations enforce optimistic configuration
concurrency, persistent session authorization, same-origin
CSRF protection, and transactional administrative audit
recording.

Connector credentials are protected using the appliance
credential encryption key.

Credential values and protected credential records are never
returned through management API responses.

Outbound connector communication requires independently
authorized destinations and verified HTTPS.

Connector observations expose normalized infrastructure
resources, effective availability, snapshot freshness, and
bounded collection history.

See [Native Connector Management API](connectors-api.md)
for the complete configuration, credential, observation,
and administrative lifecycle contracts.

The machine-readable connector API specification is
available at
[api/openapi/connectors.yaml](../api/openapi/connectors.yaml).

Native connector web console integration is pending.

## Testing

Performance management coverage includes:

- Repository retrieval and ordering.
- Historical time-range filtering.
- Cursor pagination and validation.
- Stored payload integrity.
- Database restart persistence.
- JSON serialization and numeric precision.
- Optional measurement availability.
- HTTP request validation.
- Device isolation.
- Request cancellation.
- HTTP server integration.
- SQLite-backed HTTP integration.

Run the HTTP server test suite:

```bash
go test -race -count=1 ./internal/appliance/httpserver/
```

Run database-backed performance API integration tests:

```bash
go test -race -count=1 -v \
  -run '^TestPerformanceAPIIntegration$' \
  ./internal/appliance/httpserver/
```

## Current Limitations

- No remote management access.
- No device-list pagination or filtering.
- No client-selectable historical sorting.
- No device modification or deletion endpoints.
- No management API for invitation creation or revocation.
- No bulk enrollment approval.
- No automatic terminal enrollment history retention policy.
- No cross-device performance aggregation.
- No historical downsampling.
- No retention configuration API.
- No storage statistics API.
- No per-device historical retention policy.
- No real-time event subscriptions.
- No performance alerting or threshold evaluation.
- No snapshot-isolated pagination across requests.
- Device summaries are calculated from registered records.
- Remote management access remains unsupported.

See [performance-storage.md](performance-storage.md)
for historical persistence and reporting behavior.

See [performance-metrics.md](performance-metrics.md)
for native collection behavior and measurement
definitions.

See [agent-protocol.md](agent-protocol.md) for
authenticated performance reporting details.