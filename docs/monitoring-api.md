
# Appliance-Native Monitoring Management API

Status: Implemented, including authenticated web console
integration.

The appliance-native monitoring subsystem is operational
within the RackOS appliance daemon.

Authenticated monitoring management endpoints provide
configuration administration, current health information,
and retained execution history.

This document defines the implemented authenticated
management API contract for appliance-native health
checks.


## Design Objectives

- Provide authenticated access to monitoring configuration.
- Expose authoritative effective health state.
- Provide bounded execution history retrieval.
- Support explicit administrator configuration mutations.
- Prevent stale configuration updates.
- Preserve existing destination security restrictions.
- Record administrative changes transactionally.
- Preserve monitoring scheduler independence.
- Provide stable response representations for the web console.

## Connection and Authentication

Monitoring management endpoints use the existing
local-only management HTTPS server.

The default management base URL is:

    https://127.0.0.1:8080

All monitoring management endpoints require a valid
administrator session.

No monitoring endpoint is publicly accessible.

Existing management TLS, Host, Origin, Fetch Metadata,
session authentication, and security header requirements
remain applicable.

Monitoring queries and administrative mutations do
not renew administrator session activity.

Management mutations require:

- A valid administrator session.
- Same-origin request validation.
- The X-RackOS-CSRF header with the value 1.
- Canonical request paths.
- Transaction-bound persistent session authorization.
- Transactional administrative audit recording.

Monitoring management access does not grant permission
to modify the appliance destination network policy.

## Endpoints

| Method | Endpoint | Purpose |
| --- | --- | --- |
| GET | /api/v1/monitoring/checks | List monitoring checks |
| GET | /api/v1/monitoring/checks/{id} | Retrieve check status |
| GET | /api/v1/monitoring/checks/{id}/history | Retrieve execution history |
| POST | /api/v1/monitoring/checks | Create a disabled check |
| PUT | /api/v1/monitoring/checks/{id} | Replace check configuration |
| POST | /api/v1/monitoring/checks/{id}/enable | Enable a check |
| POST | /api/v1/monitoring/checks/{id}/disable | Disable a check |
| DELETE | /api/v1/monitoring/checks/{id} | Delete a check |

Read endpoints also support HEAD requests.

Unsupported methods return HTTP 405 after successful
management security and authentication validation.

Unsupported method responses include an appropriate
Allow header.


### Canonical Request Paths

Monitoring paths must use their canonical literal
representation.

Percent-encoded path aliases, repeated separators,
trailing separators, and dot segments are rejected
rather than redirected.

The appliance identifies noncanonical paths targeting
the monitoring namespace before the HTTP router can
normalize them.

Management security and administrator authentication
precede monitoring path validation.

Authenticated requests using noncanonical monitoring
paths return HTTP 400.

Alternate path representations do not bypass
authentication or authorize monitoring operations.


## Monitoring Identity

Monitoring check identities use canonical lowercase
UUID version 4 representations.

Monitoring identities are independent of registered
agent and device identities.

Clients must not infer monitoring identity from
target addresses, display names, or ports.

Execution result identities also use canonical
lowercase UUID version 4 representations.

Malformed resource identities return HTTP 400.

Valid identities without a corresponding resource
return HTTP 404.

## JSON Representation

Responses use JSON with explicit snake_case field
names.

Internal Go structures are not serialized directly
as public API responses.

Configuration revisions and execution publication
sequences are positive signed 64-bit integers
represented as canonical decimal JSON strings.

String representation preserves precision in
JavaScript and other environments that cannot
represent every signed 64-bit integer exactly.

Integer strings do not permit leading zeros,
signs, whitespace, or exponent notation.

Execution intervals and timeouts use integer
seconds.

Execution durations use integer milliseconds.

TCP ports and HTTP status codes use JSON numbers.

Timestamps use UTC RFC 3339 representations with
at most millisecond precision.

Unavailable optional results use explicit JSON null
values.

Empty collections use JSON arrays rather than null.

## Check Status Representation

A monitoring check status includes the persisted
configuration and its current effective health.

Example:

```json id="wrpdxn"
{
  "id": "e2a104d8-9c72-4b31-8fa2-63001b24c9e8",
  "revision": "3",
  "name": "NAS HTTPS",
  "type": "https",
  "address": "192.168.1.10",
  "port": 443,
  "path": "/health",
  "server_name": "nas.home.arpa",
  "interval_seconds": 60,
  "timeout_seconds": 5,
  "enabled": true,
  "created_at": "2026-11-30T12:00:00Z",
  "updated_at": "2026-11-30T12:05:00Z",
  "state": "healthy",
  "latest_result": {
    "id": "684f5a92-10a8-4cf2-b60e-0c5664ad8a12",
    "check_id": "e2a104d8-9c72-4b31-8fa2-63001b24c9e8",
    "revision": "3",
    "sequence": "42",
    "started_at": "2026-11-30T12:05:01Z",
    "completed_at": "2026-11-30T12:05:01.024Z",
    "duration_millis": 24,
    "classification": "success",
    "http_status": 200
  }
}
```

All documented response fields are present.

The path and server_name fields use empty strings
when not applicable.

The latest_result field is null when no execution
result exists for the current configuration revision.

A stale result may remain present in latest_result
even when effective health has become unknown.

A result from an earlier configuration revision
must not appear as the latest applicable result.

## Effective Health State

| State | Meaning |
| --- | --- |
| unknown | No current trustworthy execution result |
| healthy | Current execution result succeeded |
| unhealthy | Current execution result detected target failure |
| disabled | Check execution is administratively disabled |

The appliance is authoritative for effective health
state calculation.

Clients must not substitute result classification
for effective health state.

Effective health considers:

- Current configuration revision.
- Administrative enabled status.
- Latest applicable execution result.
- Execution result classification.
- Execution completion timestamp.
- Configured interval and timeout.
- Appliance wall clock.

The initial result freshness threshold is twice
the configured interval plus the execution timeout.

Results reaching or exceeding the freshness
threshold establish unknown health.

Future-dated results establish unknown health.

Destination policy rejection and internal monitoring
failures establish unknown health rather than
unhealthy target status.

## List Monitoring Checks

    GET /api/v1/monitoring/checks

Returns all configured monitoring checks and their
effective health state.

The initial maximum configured check count is 128.

The list endpoint does not require pagination.

No query parameters are supported.

Checks are ordered by ascending creation timestamp
and then ascending check identity.

Configuration, latest applicable results, and
effective health are obtained using a consistent
database transaction snapshot and a shared health
evaluation timestamp.

Successful responses return HTTP 200.

Response structure:

```json id="ut9vkg"
{
  "checks": [],
  "total": 0
}
```

Each entry in checks uses the complete check status
representation.

The total field equals the number of returned checks.

The checks field is an empty array when no monitoring
checks are configured.

## Retrieve Monitoring Check

    GET /api/v1/monitoring/checks/{id}

Returns the complete check status representation.

No query parameters are supported.

The configuration and latest applicable result
are obtained from a single database transaction
snapshot.

Successful responses return HTTP 200.

## Execution Result Representation

Each execution result contains:

| Field | Representation |
| --- | --- |
| id | UUID version 4 string |
| check_id | Monitoring check identity |
| revision | Positive decimal integer string |
| sequence | Positive decimal integer string |
| started_at | UTC RFC 3339 timestamp |
| completed_at | UTC RFC 3339 timestamp |
| duration_millis | Nonnegative integer |
| classification | Bounded result classification |
| http_status | Integer or null |

The execution duration represents elapsed execution
time measured using a monotonic clock.

It must not be recalculated from wall-clock
timestamps.

The http_status field is null when no HTTP response
status was obtained.

Successful TCP results have a null HTTP status.

Successful HTTP and HTTPS results contain a 2xx
HTTP response status.

## Result Classifications

| Classification | Meaning |
| --- | --- |
| success | Successful target verification |
| connection_refused | TCP connection refused |
| timeout | Configured execution deadline exceeded |
| network_failure | Target network connection failure |
| http_status_failure | Unsuccessful HTTP response status |
| tls_verification_failure | TLS certificate or identity verification failure |
| policy_denied | Destination authorization rejected |
| internal_failure | Internal monitoring execution failure |

Execution responses do not expose:

- Raw operating system errors.
- Raw SQL diagnostics.
- Remote response bodies.
- Remote response headers.
- Certificate contents.
- Authentication credentials.
- Arbitrary diagnostic messages.

## Execution History

    GET /api/v1/monitoring/checks/{id}/history

Returns retained execution results across all
configuration revisions of the requested check.

Results are ordered by descending publication
sequence.

The initial retention limit is 1024 execution
results per check.

Monitoring execution history retention is independent
of agent performance retention.

### Query Parameters

| Parameter | Default | Description |
| --- | --- | --- |
| limit | 50 | Maximum returned results |
| cursor | None | Opaque continuation cursor |

The minimum page size is 1.

The maximum page size is 100.

Unknown, duplicate, empty, or malformed query
parameters are rejected.

Limit values use canonical positive decimal integer
notation.

Time-range filters are not supported by the initial
monitoring history API.

The maximum raw query length is 2048 bytes.

### Historical Response

Successful responses return HTTP 200.

Example empty response:

```json id="ymf7n0"
{
  "results": [],
  "next_cursor": null
}
```

Each entry in results uses the execution result
representation.

The next_cursor field contains an opaque continuation
string when additional retained results exist.

The next_cursor field is null when no additional
results exist.

### Cursor-Based Pagination

Continuation cursors use a versioned Base64URL
representation without padding.

The initial cursor version is 1.

The decoded cursor contains:

```json id="a8klo6"
{
  "version": 1,
  "check_id": "e2a104d8-9c72-4b31-8fa2-63001b24c9e8",
  "before_sequence": "42"
}
```

Cursors are bounded to 512 encoded bytes.

The representation must be canonical.

Unknown fields, duplicate fields, invalid identities,
unsupported versions, malformed encodings, and invalid
publication sequences are rejected.

Cursors are bound to the requested monitoring
check identity.

A cursor from one check cannot be reused for another
check.

Pagination uses an exclusive publication sequence
boundary.

Clients may change the page size between requests.

Cursors are continuation positions rather than
authentication credentials.

Cursor possession does not grant access to monitoring
history.

### Pagination Consistency

Separate historical requests do not share a
persistent database transaction snapshot.

New results may be published between requests.

Retention may remove older results between requests.

A continuation cursor remains usable when its
original boundary result has been removed by
retention.

Results with sequences newer than the continuation
boundary do not appear in subsequent older pages.

Changing a check configuration does not invalidate
its historical continuation cursors.

Deleting the associated check invalidates access
to its historical results.

## Monitoring Configuration Requests

Create and update requests use structured JSON.

The API does not accept arbitrary target URLs.

Configuration fields are:

| Field | Representation | Required |
| --- | --- | --- |
| name | String | Yes |
| type | String | Yes |
| address | String | Yes |
| port | Integer | Yes |
| path | String | Yes |
| server_name | String | Yes |
| interval_seconds | Integer | Yes |
| timeout_seconds | Integer | Yes |

All configuration fields must be explicitly
provided.

Nonapplicable path and server_name fields must
contain empty strings.

The initial API accepts TCP, HTTP, and HTTPS
check types.

Accepted type values are:

- tcp
- http
- https

### Configuration Validation

The appliance enforces the existing monitoring
configuration validation contract.

| Setting | Limit |
| --- | --- |
| Display name | 128 UTF-8 bytes |
| Target address | Canonical private IPv4 literal |
| TCP port | 1 through 65535 |
| HTTP path | 1024 bytes |
| HTTPS server name | 253 ASCII bytes |
| Execution interval | 30 through 86400 seconds |
| Execution timeout | 1 through 10 seconds |
| Configured checks | 128 |

The execution timeout must be shorter than the
execution interval.

TCP checks require empty path and server_name
fields.

HTTP checks require a valid origin-relative path
and an empty server_name field.

HTTPS checks require a valid origin-relative path.

An optional HTTPS verification identity may be
provided using a canonical lowercase ASCII DNS
name.

The HTTPS verification identity does not authorize
DNS resolution or change the outbound destination.

Certificate verification cannot be disabled.

Configuration values are not silently normalized.

Invalid configuration is rejected even when the
check is disabled.

## Create Monitoring Check

    POST /api/v1/monitoring/checks

Creates a new monitoring check.

Example request:

```json id="gekm8h"
{
  "name": "NAS HTTPS",
  "type": "https",
  "address": "192.168.1.10",
  "port": 443,
  "path": "/health",
  "server_name": "nas.home.arpa",
  "interval_seconds": 60,
  "timeout_seconds": 5
}
```

The appliance generates the check identity.

New monitoring checks begin at revision 1.

New monitoring checks are always disabled.

The enabled field is not accepted in creation
requests.

Creating a check does not initiate monitoring
connections.

Successful creation returns HTTP 201 and the
complete check status representation.

The response includes a Location header containing
the canonical check resource path.

Exceeding the configured check capacity returns
HTTP 409.

## Replace Monitoring Configuration

    PUT /api/v1/monitoring/checks/{id}

Replaces the complete configurable settings of an
existing monitoring check.

The request includes all configuration fields and
an expected_revision field.

Example request:

```json id="ysh6hn"
{
  "expected_revision": "3",
  "name": "NAS HTTPS",
  "type": "https",
  "address": "192.168.1.10",
  "port": 443,
  "path": "/health",
  "server_name": "nas.home.arpa",
  "interval_seconds": 120,
  "timeout_seconds": 5
}
```

The current enabled status is preserved.

The enabled field is not accepted in configuration
replacement requests.

The appliance verifies the expected revision
inside the authorized write transaction.

Successful configuration changes increment the
configuration revision.

Identical configuration replacements preserve
the existing revision and modification timestamp.

Changing configuration invalidates earlier
effective health state.

Historical results remain associated with their
original configuration revisions.

An obsolete expected revision returns HTTP 409.

Successful responses return HTTP 200 and the
complete check status representation.

## Enable Monitoring Check

    POST /api/v1/monitoring/checks/{id}/enable

Request:

```json id="u3zyqj"
{
  "expected_revision": "3"
}
```

Explicitly enables the requested monitoring check.

A successful state change increments the revision.

The scheduler discovers the new configuration
through its existing reconciliation mechanism.

The endpoint does not synchronously execute the
monitoring check.

A newly enabled check initially reports unknown
health until an applicable result establishes
current health.

If the check is already enabled and the supplied
revision matches, the operation is a no-op.

Successful responses return HTTP 200 and the
complete check status representation.

## Disable Monitoring Check

    POST /api/v1/monitoring/checks/{id}/disable

Request:

```json id="8luygy"
{
  "expected_revision": "4"
}
```

Explicitly disables the requested monitoring check.

A successful state change increments the revision.

Disabled checks report disabled health.

The scheduler reconciles the disabled configuration
and requests cancellation of obsolete executions.

The repository prevents obsolete execution results
from establishing current health.

The endpoint does not wait for outstanding network
operations to finish.

If the check is already disabled and the supplied
revision matches, the operation is a no-op.

Successful responses return HTTP 200 and the
complete check status representation.

## Delete Monitoring Check

    DELETE /api/v1/monitoring/checks/{id}?expected_revision=5

The expected_revision query parameter is required.

No additional query parameters are supported.

The request must not contain a body.

Deletion permanently removes the requested check
and its associated execution history.

The appliance verifies the expected revision
within the authorized write transaction.

The scheduler reconciles removed configurations
and requests cancellation of obsolete executions.

Outstanding executions cannot recreate deleted
configuration or result history.

Successful deletion returns HTTP 204 without a
response body.

Administrative audit records survive deletion of
the corresponding monitoring check.

The web console requires explicit deletion confirmation
before issuing this request.

The confirmation is bound to the reviewed check identity,
configuration revision, and administrative enabled state.

## Configuration Revision Enforcement

Every mutation of an existing check requires
an expected configuration revision.

Expected revisions use canonical positive signed
64-bit decimal integer strings.

Deletion represents the revision through its
required query parameter.

Configuration revision validation occurs inside
the same database write transaction as the
authorized mutation.

A stale expected revision returns HTTP 409 even
when the requested configuration or enabled state
would otherwise be unchanged.

Clients must retrieve authoritative configuration
after a revision conflict.

Clients must not automatically retry a conflicting
mutation using a newly retrieved revision.

Revision exhaustion returns HTTP 409.

No-op mutations do not increment revisions,
modify timestamps, or generate change audit events.

## Destination Security

Monitoring configuration does not grant outbound
network permissions.

The operator-controlled destination network policy
remains authoritative for outbound connections.

The management API cannot modify:

- Permitted destination network prefixes.
- Global monitoring concurrency limits.
- Execution history retention limits.
- Certificate trust configuration.
- TLS verification requirements.
- Network connection restrictions.

A syntactically valid private IPv4 target may be
configured even when it is outside the current
destination allowlist.

Such a configuration does not authorize execution
against the destination.

Enabled checks rejected by the destination policy
produce policy_denied results and unknown health.

Destination authorization remains enforced by the
production executor and protected outbound dialer.

The management API does not perform connectivity
tests while creating, editing, or enabling checks.

There is no execute-now or arbitrary network
request endpoint.

## Request Validation

JSON mutation requests require an application/json
Content-Type header.

An optional UTF-8 charset parameter is supported.

Compressed or transformed request bodies are
not supported.

JSON mutation bodies are limited to 16384 bytes.

JSON requests must contain exactly one object.

The appliance rejects:

- Unknown fields.
- Duplicate fields.
- Noncanonical field names.
- Missing required fields.
- Unexpected null values.
- Invalid UTF-8.
- Malformed Unicode surrogate escapes.
- Incorrect JSON value types.
- Trailing JSON documents.
- Trailing non-whitespace content.
- Out-of-range numeric values.

Integer configuration values must use canonical
integer notation rather than decimal fractions
or exponent notation.

Mutation endpoints require canonical request paths.

Encoded path aliases must not authorize mutations.

Query parameters are rejected except where
explicitly documented.

Read endpoints without supported parameters reject
nonempty query strings and bare query delimiters.

Requests must not provide administrator identities,
session identities, execution results, configuration
timestamps, or generated check identities as
configuration input.

## Transaction-Bound Authorization

Management mutations use the shared persistent
administrator session repository.

The existing authenticated write transaction
mechanism must be reused.

The authorization transaction includes:

1. Persistent session authorization.
2. Monitoring configuration revision validation.
3. Configuration mutation.
4. Administrative audit recording.
5. Final session authorization verification.
6. Transaction commit.

The administrator identity is obtained from the
authenticated session rather than request content.

A failed authorization or audit operation rolls
back the monitoring mutation.

The API must not call independently committing
trusted monitoring repository methods for
administrative mutations.

Transaction-scoped monitoring repository operations
are used within the shared authorized write
transaction.

Mutation responses are constructed from validated
transaction results and must not report success
before commit.

Mutation status responses represent the state
obtained within the mutation transaction rather
than an unrelated subsequent database read.

## Administrative Audit Events

Successful monitoring configuration changes record
structured administrator audit events.

Initial event types:

| Event | Purpose |
| --- | --- |
| monitoring.check.created | Check created |
| monitoring.check.updated | Configuration changed |
| monitoring.check.enabled | Check enabled |
| monitoring.check.disabled | Check disabled |
| monitoring.check.deleted | Check deleted |

Audit events contain:

- Generated event identity.
- Event occurrence timestamp.
- Event type.
- Administrator actor identity.
- Monitoring check target identity.
- Successful mutation outcome.

The audit target kind is monitoring_check.

The target identity is a canonical monitoring
check UUID version 4.

The existing audit storage constraints must be
extended through a new database migration.

Existing schema migrations must not be modified.

Historical audit records remain available after
monitoring check deletion.

Audit records do not include target addresses,
request paths, credentials, response bodies,
certificate details, or arbitrary messages.

No-op mutations do not generate change audit events.

Rejected mutations do not generate successful
change audit events.

Monitoring configuration changes and their associated
audit events must commit atomically.

## Response Status Codes

| Status | Meaning |
| --- | --- |
| 200 | Successful retrieval or mutation |
| 201 | Monitoring check created |
| 204 | Monitoring check deleted |
| 400 | Invalid path, identity, query, cursor, configuration, or mutation request |
| 401 | Administrator authentication required |
| 403 | Management security or CSRF violation |
| 404 | Monitoring check not found |
| 405 | Unsupported request method |
| 409 | Revision conflict, revision exhaustion, or check capacity reached |
| 413 | Request body exceeds the supported limit |
| 415 | Unsupported request media type or content encoding |
| 500 | Internal monitoring management failure |
| 503 | Administrator authentication infrastructure unavailable |


HTTP 503 indicates that administrator session validation
could not be completed.

Clients must not automatically interpret HTTP 503 as
session expiration.

Unexpected monitoring repository, mutation, transaction,
or audit failures return HTTP 500.

Internal diagnostics are not exposed.

Following an uncertain mutation outcome, clients must
retrieve the authoritative monitoring configuration
before attempting another mutation.

Canceling an HTTP request cannot undo a transaction
that has already committed.

## Web Console Client Integration

The embedded web management console consumes the
monitoring management API through the shared
TypeScript API client.

The client validates monitoring request and response
representations before exposing them to application
components.

Monitoring configuration revisions and execution
publication sequences are preserved as canonical
decimal strings.

History continuation validation additionally checks
execution identity uniqueness, publication sequence
ordering, cursor progression, check identity, and
retention bounds across retrieved pages.

The console implements every documented monitoring
administrative operation.

Configuration editing and lifecycle confirmations
remain bound to the reviewed configuration revision.

The session-scoped mutation coordinator prevents
concurrent administrative submissions within the
current authenticated application generation.

Mutation outcomes are followed by authoritative
collection retrieval and individual check retrieval
where applicable.

Recovery requests retrieve state and do not replay
the original administrative mutation.

If a creation outcome cannot be confirmed, the
console requires explicit review of the complete
monitoring collection before permitting additional
administrative operations.

This session-local restriction reduces accidental
duplicate creation but is not an idempotency protocol.

Cancellation, authentication retirement, and client
cache disposal cannot undo an already committed
appliance transaction.

The appliance remains authoritative for persistent
configuration, administrative authorization, audit
records, execution history, and effective health.

See [Web Management Console](web-console.md) for
frontend architecture and browser recovery behavior.

## Error Responses

Errors use the existing management API JSON
error representation.

Example revision conflict:

```json id="7am84q"
{
  "error": "monitoring check revision conflict"
}
```

Responses use bounded, sanitized error messages.

Raw database errors, request body content,
credentials, and internal diagnostic information
are not included.

## Request Limits and Response Headers

Monitoring repository operations use a five-second
request context deadline.

Client cancellation propagates to repository
operations.

The appliance remains authoritative for validation
and resource consumption limits.

JSON responses use:

    Content-Type: application/json; charset=utf-8
    Cache-Control: no-store

Successful deletion responses contain no body
and include Cache-Control: no-store.

Existing management security response headers
remain applicable.

## Scheduler Integration

Management API handlers do not directly invoke
network executors or scheduler workers.

Committed configuration changes become visible
through the existing scheduler reconciliation
mechanism.

The initial scheduler reconciliation interval
is one second.

Configuration changes do not guarantee immediate
network execution.

Existing global concurrency and per-check
execution isolation limits remain applicable.

The repository rejects obsolete result publication
following configuration revision changes, disabling,
or deletion.

Management responses do not imply that scheduler
reconciliation has already completed.

## Testing Requirements

Regression and integration tests must verify:

- Mandatory management HTTPS and authentication.
- Anonymous access rejection.
- Same-origin mutation CSRF protection.
- Canonical mutation paths.
- Unsupported HTTP method handling.
- Strict JSON request validation.
- Bounded request bodies.
- Strict monitoring configuration validation.
- Precision-preserving integer representations.
- Empty collection and optional result semantics.
- Consistent monitoring status snapshots.
- Effective health calculation.
- Bounded execution history retrieval.
- Deterministic history ordering.
- Check-bound continuation cursors.
- Historical retention compatibility.
- Disabled-by-default check creation.
- Configuration revision conflict enforcement.
- Explicit enable and disable operations.
- Preservation of enabled state during configuration updates.
- Transaction-bound administrator authorization.
- Transactional audit recording.
- Audit failure rollback.
- Session authorization failure rollback.
- Concurrent administrator mutation handling.
- No-op mutation behavior.
- Permanent check and history deletion.
- Audit history preservation after check deletion.
- Destination policy isolation.
- Sanitized error responses.
- Scheduler reconciliation of committed changes.
- Integrated daemon monitoring management behavior.
- Shared TypeScript monitoring client validation.
- Authenticated browser monitoring administration.
- Revision-bound browser editing and confirmations.
- Authoritative frontend mutation recovery.
- Uncertain creation review enforcement.
- Session-scoped monitoring operation isolation.
- Verified HTTPS monitoring browser integration.

Tests must use isolated appliance databases and
controlled network environments.

Production destination restrictions must not be
weakened to accommodate test execution.

## Out of Scope

- Remote browser-based management.
- Arbitrary URL monitoring.
- DNS-based destination selection.
- Automatic infrastructure discovery.
- Immediate execution requests.
- Bulk monitoring configuration mutations.
- Network allowlist management through the API.
- Custom outbound certificate trust configuration.
- Alerting and notification delivery.
- Automatic remediation.
- Platform-specific connectors.
- Plugin-defined monitoring executors.
