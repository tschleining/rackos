# Native Connector Management API

Status: Backend implemented. Web console integration is pending.

RackOS native connectors provide appliance-managed infrastructure
collection independently of enrolled monitoring agents.

The initial connector implementation supports read-only Proxmox VE
infrastructure observations.

This document defines the connector management API, security requirements,
credential lifecycle, resource representation, and administrative behavior.

The machine-readable API specification is available at
[api/openapi/connectors.yaml](../api/openapi/connectors.yaml).

## Architecture

Native connectors execute within the RackOS appliance daemon.

Connector collection does not require an agent installed on the monitored
Proxmox host.

The connector subsystem includes:

- Compiled-in connector implementations.
- Independent destination network authorization.
- Verified outbound HTTPS.
- Protected credential persistence.
- Revision-bound collection scheduling.
- Normalized infrastructure resources.
- Bounded collection history.
- Retained successful resource snapshots.
- Authenticated administrative configuration.
- Transactional administrative audit recording.

Native connectors are separate from appliance-native health checks and
registered agent devices.

Connector resource identities do not establish RackOS device registration
or agent authentication.

## Supported Connectors

| Connector | Type | Capabilities |
| --- | --- | --- |
| Proxmox VE | `proxmox` | Nodes, virtual machines, containers, and storage |

The Proxmox implementation uses read-only HTTPS API requests.

RackOS does not issue infrastructure management commands through this
connector.

Virtual machine creation, deletion, migration, power operations, and other
remote infrastructure mutations are not supported.

## Appliance Configuration

Connector outbound destinations are restricted independently of native
monitoring destinations.

The connector destination allowlist is configured using:

```text
RACKOS_CONNECTOR_ALLOWED_NETWORKS
```

Example:

```bash
export RACKOS_CONNECTOR_ALLOWED_NETWORKS="192.168.1.0/24"
```

An empty connector allowlist denies outbound connector destinations.

Only permitted private IPv4 destinations are supported.

Connector management operations cannot modify the appliance destination
network policy.

A successfully saved connector configuration does not establish network
authorization or guarantee successful collection.

Destination policy is enforced when collection is attempted.

Use the narrowest destination network ranges appropriate for the managed
infrastructure.

## Credential Key Initialization

Connector credentials require an explicitly initialized appliance
credential encryption key.

Stop the appliance before initializing the key.

Using the appliance's actual data directory, run:

```bash
rackosctl connectors init-key \
  --confirm-offline \
  --data-dir /path/to/rackos-data
```

Credential key initialization is an offline administrative operation.

The appliance daemon does not automatically generate a replacement key
when credential key material is missing or inconsistent.

Credential key material must be protected using the required filesystem
ownership and permission restrictions.

Do not manually replace, truncate, or delete an initialized credential
key.

An inconsistent or unavailable key must fail closed rather than silently
invalidate the existing credential protection boundary.

Credential provisioning requires an initialized and usable key.

## Proxmox Credentials

The Proxmox connector authenticates using an API token.

Token identities use the native Proxmox representation:

```text
user@realm!token-name
```

Token secrets must satisfy the native credential validation contract.

Create a dedicated, least-privilege Proxmox account and API token with
read-only access to the resources that RackOS should observe.

The PVEAuditor role is the intended starting point for read-only access.

For privilege-separated tokens, configure the necessary token and user
permissions according to the Proxmox authorization model.

Do not grant administrative write privileges merely to enable monitoring.

Credentials are submitted only through the credential provisioning or
replacement endpoint.

Credential values must not be included in URLs, command-line arguments,
logs, diagnostic output, screenshots, or public documentation.

## Certificate Trust

Outbound connector HTTPS always requires certificate verification.

Two certificate trust modes are supported:

| Mode | Behavior |
| --- | --- |
| `system` | Uses system certificate trust. The submitted CA bundle must be empty. |
| `custom` | Uses the submitted validated CA certificate bundle. |

Custom trust is exclusive rather than an implicit addition to system trust.

Custom CA bundles use PEM-encoded CA certificates and are subject to
certificate validation, certificate count limits, and decoded size limits.

The maximum decoded CA bundle size is 256 KiB.

The configured destination address and TLS server identity must correspond
to the certificate presented by the remote endpoint.

There is no insecure TLS mode.

Certificate verification cannot be disabled through connector configuration
or credential requests.

## Management Connection

Connector endpoints use the existing RackOS local-only management HTTPS
server.

The default management base URL is:

```text
https://127.0.0.1:8080
```

All connector endpoints require a valid administrator session.

Clients must verify the appliance management certificate.

Existing Host, Origin, Fetch Metadata, session authentication, and
management security restrictions apply.

Connector requests do not renew administrator session activity.

All administrative mutations additionally require:

- A valid administrator session cookie.
- An exact same-origin Origin header.
- The `X-RackOS-CSRF` header with the value `1`.
- A canonical request path.
- Persistent transaction-bound session authorization.
- Transactional administrative audit recording.

See [Management Authentication](management-authentication.md).

## Endpoints

| Method | Endpoint | Successful response |
| --- | --- | --- |
| GET | `/api/v1/connectors` | 200 |
| GET | `/api/v1/connectors/{id}` | 200 |
| GET | `/api/v1/connectors/{id}/history` | 200 |
| POST | `/api/v1/connectors` | 201 |
| PUT | `/api/v1/connectors/{id}` | 200 |
| POST | `/api/v1/connectors/{id}/enable` | 200 |
| POST | `/api/v1/connectors/{id}/disable` | 200 |
| DELETE | `/api/v1/connectors/{id}` | 204 |
| PUT | `/api/v1/connectors/{id}/credentials` | 200 |
| DELETE | `/api/v1/connectors/{id}/credentials` | 200 |

Read endpoints also support HEAD requests.

No connector endpoint is publicly accessible.

There is no credential retrieval endpoint.

Unsupported methods on registered connector endpoints return HTTP 405
with an appropriate Allow header.

## Canonical Request Paths

Connector identities use canonical lowercase UUID version 4
representations.

Percent-encoded path aliases, repeated separators, trailing separators,
and dot segments are rejected rather than redirected.

Administrator authentication precedes connector-specific path validation.

Malformed paths targeting the connector namespace cannot bypass
authentication through HTTP normalization or embedded web console
routing.

Authenticated noncanonical connector requests return HTTP 400.

## JSON Representation

Public API responses use explicit snake_case JSON fields.

Internal Go structures are not serialized directly.

Configuration revisions, credential generations, collection publication
sequences, and integer resource measurements use canonical decimal JSON
strings.

This representation preserves signed 64-bit integer precision for
JavaScript and other clients.

Configuration ports, scheduling intervals, collection durations, resource
counts, and CPU utilization use JSON numbers.

Timestamps use UTC RFC 3339 representations.

Unavailable measurements use JSON null.

An unavailable measurement must not be interpreted as a zero measurement.

Empty connector inventories and collection histories use empty arrays
rather than null.

## Configuration Fields

| Field | Type | Description |
| --- | --- | --- |
| `id` | String | Persistent connector identity |
| `revision` | Decimal string | Configuration revision |
| `name` | String | Administrative display name |
| `type` | String | Native connector implementation |
| `address` | String | Canonical private IPv4 destination |
| `port` | Integer | HTTPS destination port |
| `server_name` | String | TLS server identity |
| `interval_seconds` | Integer | Collection interval |
| `timeout_seconds` | Integer | Collection timeout |
| `enabled` | Boolean | Administrative collection state |
| `credentials_provisioned` | Boolean | Whether protected credentials exist |
| `credential_generation` | Decimal string | Highest credential generation |
| `created_at` | Timestamp | Creation time |
| `updated_at` | Timestamp | Last committed configuration change |

Configuration responses never include token identities, token secrets,
certificate bundle contents, encrypted credential envelopes, or
encryption keys.

Credential provisioning state does not establish that the remote
credentials are accepted by Proxmox.

## Create Connector

```text
POST /api/v1/connectors
```

Example request:

```json
{
  "name": "Proxmox Homelab",
  "type": "proxmox",
  "address": "192.168.1.10",
  "port": 8006,
  "server_name": "pve.home.arpa",
  "interval_seconds": 60,
  "timeout_seconds": 15
}
```

Creation returns HTTP 201 and the committed configuration.

The Location header identifies the newly created connector resource.

New connectors are always disabled and unprovisioned.

The initial configuration revision is `"1"`.

The initial credential generation is `"0"`.

Creation does not consume an encryption reservation.

The connector inventory supports a maximum of 32 configured connectors.

## Replace Connector Configuration

```text
PUT /api/v1/connectors/{id}
```

Configuration replacement requires the complete configuration field set
accepted by creation, plus an `expected_revision` decimal string.

Configuration replacement preserves:

- Connector identity.
- Connector type.
- Enabled state.
- Protected credentials.
- Highest credential generation.

An ordinary configuration replacement cannot change a provisioned
credential's endpoint binding.

Endpoint changes requiring new credential protection must use the
credential replacement endpoint.

An identical configuration submitted with the current revision is an
authorized no-op.

## Provision or Replace Credentials

```text
PUT /api/v1/connectors/{id}/credentials
```

Credential provisioning and replacement require the complete connector
configuration field set and the following additional fields:

| Field | Type | Description |
| --- | --- | --- |
| `expected_revision` | Decimal string | Current configuration revision |
| `token_id` | String | Proxmox API token identity |
| `token_secret` | String | Proxmox API token secret |
| `trust_mode` | String | `system` or `custom` |
| `ca_bundle` | String | Empty or validated PEM CA bundle |

Every field must be present.

A successful operation returns HTTP 200 and the committed connector
configuration.

Successful credential replacement:

- Advances the configuration revision.
- Advances the credential generation.
- Stores a protected credential record.
- Commits the requested endpoint binding.
- Disables the connector.
- Invalidates the retained resource snapshot.
- Preserves historical collection metadata.
- Records the administrative mutation transactionally.

Credential replacement is never a no-op.

Even identical credential replacement creates a new credential
generation.

Credential validation does not perform a live Proxmox authentication
request.

Administrators must explicitly enable collection after provisioning or
replacement.

## Remove Credentials

```text
DELETE /api/v1/connectors/{id}/credentials?expected_revision=3
```

Credential removal does not delete the connector itself.

Successful removal disables the connector, removes its protected
credential record, and invalidates its resource snapshot.

Historical collection metadata and the highest credential generation
remain persistent.

Removing already absent credentials using the current revision is an
authorized no-op.

Successful removal returns HTTP 200 with the committed configuration.

Credential removal does not require a new encryption reservation.

## Enable and Disable Collection

```text
POST /api/v1/connectors/{id}/enable
POST /api/v1/connectors/{id}/disable
```

Example request:

```json
{
  "expected_revision": "3"
}
```

Enabling requires provisioned credentials.

Disabling preserves protected credentials, historical collection
metadata, and the retained resource snapshot.

Submitting an already satisfied enabled or disabled state with the
current revision is an authorized no-op.

Both operations return HTTP 200 with committed configuration.

Collection scheduling reconciles committed connector configuration
independently of the management HTTP request.

Enabling does not synchronously execute a collection.

## Delete Connector

```text
DELETE /api/v1/connectors/{id}?expected_revision=4
```

Permanent deletion removes:

- Connector configuration.
- Protected credential records.
- Collection history.
- Retained resource snapshots.
- Normalized resources.

Administrative audit records survive deletion.

Persistent encryption reservations are not refunded.

Successful deletion returns HTTP 204 without a response body.

## Optimistic Concurrency

Administrative updates require an exact expected configuration revision.

Revision values are represented as decimal strings.

An obsolete revision returns HTTP 409, including when the requested
operation would otherwise be a no-op.

Clients must retrieve authoritative current connector configuration
before retrying a conflicting mutation.

Clients must not automatically overwrite a newer revision.

Credential replacement increments the credential generation independently
of ordinary configuration changes.

The highest credential generation remains persistent after credential
removal.

## Collection Observations

The connector detail endpoint includes configuration and observation
fields.

| Field | Description |
| --- | --- |
| `availability` | Effective current connector availability |
| `freshness` | Retained resource snapshot freshness |
| `latest_collection` | Latest retained collection metadata, or null |
| `snapshot` | Retained successful resource snapshot, or null |

Availability and snapshot freshness are separate concepts.

A failed collection can make a connector unavailable without destroying
its last successful resource snapshot.

### Availability

| State | Meaning |
| --- | --- |
| `unknown` | No applicable result for the current configuration |
| `available` | Latest applicable collection succeeded |
| `unavailable` | Latest applicable collection failed |
| `disabled` | Collection is administratively disabled |

### Snapshot Freshness

| State | Meaning |
| --- | --- |
| `none` | No retained resource snapshot |
| `inactive` | Snapshot retained while collection is disabled |
| `stale` | Retained snapshot is no longer current or sufficiently recent |
| `fresh` | Snapshot corresponds to the latest successful current collection and remains within the freshness interval |

Snapshot freshness is calculated from authoritative collection metadata
and the configured scheduling interval and timeout.

A retained snapshot is not evidence of current infrastructure
availability.

Credential replacement and removal invalidate retained resource snapshots.

Ordinary configuration changes can leave earlier snapshots available but
stale.

## Collection History

```text
GET /api/v1/connectors/{id}/history
```

Returns bounded retained collection metadata ordered by publication
sequence descending.

Each collection summary includes:

- Connector identity.
- Configuration revision.
- Publication sequence.
- Start timestamp.
- Completion timestamp.
- Duration in milliseconds.
- Collection classification.
- Resource count.

Successful collections include a resource count.

Failed collections use null for resource count.

Collection history retains up to 128 results per connector.

Retention preserves the successful collection associated with an active
retained snapshot.

There is no history pagination in the initial connector API.

## Collection Classifications

| Classification | Meaning |
| --- | --- |
| `success` | Successful resource collection |
| `timeout` | Collection deadline exceeded |
| `network_failure` | Network communication failed |
| `tls_verification_failure` | TLS identity or trust verification failed |
| `policy_denied` | Destination policy denied collection |
| `authentication_failed` | Remote credentials rejected |
| `authorization_denied` | Remote permissions insufficient |
| `http_status_failure` | Unexpected remote HTTP status |
| `invalid_response` | Remote response violated the expected contract |
| `resource_limit` | Collection exceeded supported resource limits |
| `credential_unavailable` | Protected credentials unavailable |
| `trust_unavailable` | Required certificate trust unavailable |
| `internal_failure` | Internal collection failure |

Classification values are sanitized.

Raw remote response bodies and credential-bearing diagnostic information
are not exposed through collection history.

## Normalized Resources

A successful collection can contain up to 4096 normalized resources.

The initial Proxmox implementation supports nodes, virtual machines,
containers, and storage resources.

Resources are associated with their connector rather than registered
RackOS device identities.

Resource identity is scoped by connector, resource kind, and external
resource identity.

Each resource contains:

- Resource kind.
- External identity.
- Display name.
- Normalized resource state.
- Associated node identity.
- Optional shared storage indicator.
- Optional resource measurements.

Resource measurement fields include:

| Field | Representation |
| --- | --- |
| `cpu_utilization` | Number between 0 and 1, or null |
| `cpu_count` | Decimal string or null |
| `memory_used_bytes` | Decimal string or null |
| `memory_total_bytes` | Decimal string or null |
| `disk_used_bytes` | Decimal string or null |
| `disk_total_bytes` | Decimal string or null |
| `uptime_seconds` | Decimal string or null |

Not every resource kind exposes every measurement.

Clients must preserve unavailable values instead of fabricating
measurements.

Resource snapshots are replaced atomically following successful
collection publication.

Failed collections preserve the previously retained successful snapshot.

## Credential Protection and Auditing

Protected credentials are encrypted using the appliance credential key.

Credential protection binds the encrypted record to authoritative
connector identity, endpoint configuration, certificate trust, and
credential generation.

Encryption reservations commit durably before encryption.

Reservations are not refunded following failed administrative mutations
or concurrent revision conflicts.

Administrative mutations and their audit records commit within the same
authorized database transaction.

Persistent session authorization is checked again before the mutation
transaction commits.

Failed administrative transactions preserve the previous connector
configuration, protected credentials, and resource snapshot.

Successful no-op operations do not create redundant administrative audit
records.

Recorded connector audit event types include:

- `connector.created`
- `connector.updated`
- `connector.enabled`
- `connector.disabled`
- `connector.credentials.provisioned`
- `connector.credentials.replaced`
- `connector.credentials.removed`
- `connector.deleted`

Audit records identify the authoritative administrator and connector
resource.

Audit records must not contain plaintext credentials, encrypted credential
envelopes, private keys, or submitted CA bundle contents.

## Request Limits

Ordinary connector configuration and revision request bodies are limited
to 16 KiB.

Credential replacement request bodies use a separate maximum of
1,589,248 bytes, accommodating JSON escaping of the maximum decoded CA
bundle.

Decoded CA bundles remain limited to 256 KiB.

JSON request validation rejects missing fields, unexpected fields,
duplicate fields, unsupported encodings, malformed values, and additional
JSON documents.

Deletion requests require a canonical expected_revision query parameter
and no request body.

Connector reads do not accept arbitrary query parameters.

Connector responses use no-store cache protection.

## Error Responses

Errors use the existing management API JSON representation.

```json
{
  "error": "connector revision conflict"
}
```

| HTTP status | Meaning |
| --- | --- |
| 400 | Invalid request, connector identity, or noncanonical path |
| 401 | Missing, invalid, expired, or revoked administrator session |
| 403 | Management security or CSRF rejection |
| 404 | Connector or endpoint not found |
| 405 | Unsupported method |
| 409 | Revision, lifecycle, credential, or capacity conflict |
| 413 | Request body exceeds the applicable limit |
| 415 | Unsupported request media type or encoding |
| 500 | Internal connector query or mutation failure |
| 503 | Authentication infrastructure unavailable |

Error responses must not include raw database errors, remote response
bodies, credentials, or private diagnostic details.

## Mutation Recovery

A client transport failure does not prove that an administrative
transaction failed to commit.

After an uncertain mutation result, clients must retrieve authoritative
connector state before deciding whether another operation is necessary.

Credential replacement must not be retried blindly.

A successful replacement consumes a configuration revision, credential
generation, and encryption reservation.

An unsuccessful replacement may also consume an encryption reservation
without modifying the connector.

## Testing

Connector tests cover:

- Native configuration and resource validation.
- Destination policy enforcement.
- Verified outbound HTTPS.
- Credential protection and key initialization.
- Durable encryption reservation accounting.
- Strict Proxmox response normalization.
- Revision-bound collection scheduling.
- Bounded history and resource snapshot persistence.
- Persistent administrative authorization.
- Transactional audit recording.
- Strict HTTP request and response contracts.
- Canonical management route enforcement.
- Verified TLS management integration.
- Complete persistent connector lifecycle.
- Administrative transaction rollback.
- Session revocation during credential preparation.
- Concurrent credential replacement.

Run connector package tests:

```bash
go test -race -count=1 ./internal/appliance/connectors/...
```

Run connector HTTP tests:

```bash
go test -race -count=1 -v \
  -run '^TestConnector' \
  ./internal/appliance/httpserver/
```

Run persistent HTTP integration tests:

```bash
go test -race -count=1 -v \
  -run '^TestConnectorHTTPPersistent' \
  ./internal/appliance/httpserver/
```

Run local Linux backend CI:

```bash
./scripts/test-ci-local.sh backend
```

Integration tests use isolated appliance databases, synthetic credentials,
controlled certificate trust, and deterministic resource publication.

Production destination restrictions must not be weakened to accommodate
test execution.

## Current Limitations

- Proxmox VE is the only implemented native connector.
- Connector operations are read-only against remote infrastructure.
- No automatic infrastructure discovery.
- No arbitrary connector URLs.
- No connector plugin execution.
- No remote management access.
- No connector destination allowlist management API.
- No credential retrieval endpoint.
- No insecure TLS verification option.
- No automatic credential key replacement.
- No bulk connector mutations.
- No immediate collection endpoint.
- No resource-level historical time-series API.
- No connector collection history pagination.
- No automatic mapping to enrolled RackOS devices.
- No connector alerting or automatic remediation.
- No connector web console integration yet.