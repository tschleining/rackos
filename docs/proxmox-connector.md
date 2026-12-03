
# Proxmox VE Connector

Status: Design and initial implementation.

## Overview

The Proxmox VE connector provides agent-independent
visibility into a Proxmox virtualization environment.

The connector communicates with the Proxmox VE HTTPS
management API using a dedicated API token.

The initial implementation is strictly read-only.

## Supported Environments

Initial implementation targets:

- Standalone Proxmox VE installations.
- Multi-node Proxmox VE clusters.
- QEMU virtual machines.
- LXC containers.
- Proxmox-managed storage resources.

Compatibility with specific Proxmox VE releases must
be established through API fixtures and integration
validation.

## Connection

The Proxmox VE API normally uses HTTPS port 8006.

The connector constructs API requests from structured
configuration and predefined endpoint paths.

Arbitrary base URLs, embedded credentials, redirects,
and dynamic destination selection are not supported.

The connection destination remains explicitly bound
to the configured connector endpoint.

The initial implementation uses one configured API
endpoint per connector.

Automatic failover between cluster nodes is deferred.

## Authentication

The connector authenticates using Proxmox API tokens.

The authorization header follows the Proxmox API
token authentication format:

    Authorization: PVEAPIToken=<token-id>=<token-secret>

A token identity contains its underlying user,
authentication realm, and token identifier.

Example token identity:

    rackos@pve!monitoring

A dedicated read-only service account and privilege-
separated API token are recommended.

The PVEAuditor role is the initial recommended
permission profile for broad infrastructure visibility.

The backing user and privilege-separated token must
both have the permissions required for collection.

More narrowly scoped permissions may limit the
resources visible to RackOS.

Root credentials, administrator passwords, interactive
authentication tickets, and SSH credentials are not
required by the connector.

Token secrets are handled by the shared protected
connector credential subsystem.

### API Token Credential Representation

RackOS uses dedicated Proxmox VE API tokens.

The complete token identifier uses the format:

    USER@REALM!TOKENID

The token secret uses a canonical lowercase
UUID representation.

RackOS constructs the Proxmox authorization
header internally.

The initial identifier validation policy accepts
ASCII letters, digits, periods, underscores,
and hyphens.

| Component | Maximum Size |
| --- | --- |
| Username | 128 bytes |
| Realm | 64 bytes |
| Token name | 64 bytes |
| Complete token identifier | 258 bytes |
| Token secret | 36 bytes |

The initial validation policy intentionally
supports a restricted subset of possible
Proxmox identity representations.

Whitespace, unexpected delimiters, control
characters, malformed token secrets, and
oversized identifiers are rejected.

Credential inputs are not silently trimmed
or normalized.

Credential syntax validation does not establish
remote authentication, token validity, expiration
status, privilege separation, or effective
permissions.

A dedicated monitoring user and privilege-separated
API token with the minimum necessary read-only
permissions remain required operational configuration.

### Credential Serialization

The Proxmox credential representation is independent
of the shared RackOS encrypted credential envelope.

The initial binary credential representation is:

    version || token identifier || '=' || token secret

The initial credential serialization version is 1.

The maximum serialized credential size is 296 bytes.

Unsupported versions, malformed representations,
oversized encodings, and truncated credentials
are rejected.

Serialized credential material contains plaintext
authentication data.

It must be passed through the shared RackOS
credential protector before persistence.

Credential objects must not be serialized into
management API responses or written to logs.

Ordinary diagnostic formatting redacts credential
objects.

JSON serialization of credential objects is
prohibited.

These protections do not establish guaranteed
memory erasure or comprehensive protection against
arbitrary reflection and logging mechanisms.

Reference:

https://pve.proxmox.com/pve-docs/pveum.1.html

## API Operations

The initial API client will implement explicitly
approved read-only operations.

### Implemented Read-Only API Operations

The initial Proxmox API client implements
the following read-only operations.

| Method | Endpoint | Purpose |
| --- | --- | --- |
| GET | /api2/json/version | Version information |
| GET | /api2/json/cluster/resources | Visible platform resources |

Other API endpoints remain unsupported until
explicitly implemented and tested.

The client does not accept arbitrary endpoint
paths from management callers or external
platform responses.

The client does not expose generic request
forwarding or external platform mutation
operations.

API requests use the shared RackOS protected
HTTPS client.

Credentials are supplied per request rather
than retained by the Proxmox client.

HTTP 200 is required for the initial
implemented GET operations.

Successful responses must contain a nonempty
bounded response body.

Typed response decoding and resource validation
are performed separately.

## Resource Normalization

The Proxmox connector translates validated typed
API responses into the shared RackOS resource
representation.

The normalization layer is independent of credential
storage, HTTP transport, collection scheduling, and
resource persistence.

## Collection Execution

The Proxmox collector implements the shared
RackOS native platform collector interface.

Each initial collection performs one approved
API operation:

    GET /api2/json/cluster/resources

The version endpoint remains available through
the typed API client but is not requested during
every collection interval.

Collection execution performs:

1. Connector configuration and credential state
   validation.
2. Collection deadline establishment.
3. Precollection destination authorization.
4. Protected credential record authentication.
5. Proxmox credential decoding.
6. Protected HTTPS client construction.
7. Cluster resource retrieval.
8. Typed response validation.
9. Resource normalization.
10. Collection result construction and validation.

The authenticated certificate trust configuration
associated with the credential record is used
for the external HTTPS connection.

Credential material is not retained by the
collector or API client between collections.

Mutable decrypted credential buffers are cleared
after platform-specific credential decoding.

This does not guarantee complete erasure of all
credential representations from process memory.

Successful collection returns a complete
normalized resource snapshot.

A successful empty observation contains a
nonnull empty resource collection.

Authentication, authorization, network, TLS,
credential, trust, response, and resource limit
failures return classified collection results
without resources.

The collector does not automatically retry
failed API requests.

An expired configured collection deadline
prevents publication of successful resources.

Parent cancellation or expiration returns no
collection result.

The collector does not write persistent state
or independently authorize publication.

Persistent repository and scheduler integration
must reject obsolete collection revisions and
prevent failed observations from replacing the
last successful resource snapshot.

### Normalized Resource Identity

| Proxmox identifier | RackOS kind | External ID |
| --- | --- | --- |
| node/NODE | node | NODE |
| qemu/VMID | virtual_machine | VMID |
| lxc/VMID | container | VMID |
| storage/NODE/STORAGE | storage | NODE/STORAGE |

Normalized resource identity is scoped to the
connector identity, resource kind, and external
resource identifier.

Guest placement is represented separately from
guest identity.

Moving a guest between nodes does not change its
normalized resource identity.

Node references may identify nodes that are not
visible within the current permission-scoped
resource observation.

The normalization layer does not fabricate missing
associated node resources.

Shared storage remains represented by node-associated
storage observations.

Shared storage capacity must not be blindly summed
across participating nodes.

### Resource Names

Node names use the normalized node identifier.

Storage names use the Proxmox storage identifier.

Guest names use the reported guest name when present.

Unnamed guests use their Proxmox resource identifier
as a deterministic fallback display name.

Names remain subject to shared RackOS resource
validation.

### Operational States

| Resource kind | Proxmox status | RackOS state |
| --- | --- | --- |
| Node | online | online |
| Node | offline | offline |
| Virtual machine | running | running |
| Virtual machine | stopped | stopped |
| Container | running | running |
| Container | stopped | stopped |
| Storage | available | available |
| Storage | unavailable | unavailable |

Missing or unfamiliar operational states are
represented as unknown.

Unknown operational states must not be interpreted
as confirmed external resource failure.

Resource operational state remains independent
of connector collection availability.

### CPU Measurements

CPU utilization is represented as a fraction
between zero and one.

Finite nonnegative utilization values outside the
supported range are omitted rather than clamped
or interpreted as percentages.

CPU capacity is represented by a positive integer
CPU count when the reported value can be represented
without loss.

Fractional CPU capacity, zero CPU capacity, and
capacity outside the signed 64-bit integer range
remain unavailable in the normalized representation.

RackOS does not round fractional CPU allocation
to an inaccurate CPU count.

### Memory and Disk Measurements

Memory and disk byte measurements retain exact
signed 64-bit integer precision.

Missing measurements remain unavailable.

Explicit zero measurements remain distinct from
missing measurements.

QEMU cluster resource disk usage is omitted because
it does not reliably represent guest filesystem
utilization.

Reported QEMU root-image capacity is retained when
available.

Guest root-image capacity must not be interpreted
as total guest filesystem capacity.

Node and container disk measurements retain their
reported platform semantics.

Storage capacity and used bytes remain associated
with the observed storage resource.

Storage resources do not contain normalized CPU,
memory, or uptime measurements.

Measurements reported by the cluster resource
endpoint may be cached platform observations.

Their presence does not independently establish
measurement freshness.

### Snapshot Validation and Ownership

Every normalized resource must pass shared RackOS
resource validation.

Duplicate normalized resource identities invalidate
the entire observation.

Resource normalization enforces supported resource
and total response row limits.

Invalid supported resources must not be silently
discarded.

Normalized measurement pointers are independently
owned by the normalized resource representation.

Normalization does not retain mutable measurement
references into decoded API response objects.

A valid empty observation returns an empty nonnil
normalized resource slice.

Cancellation or normalization failure returns no
partial resource snapshot.

The normalization layer does not publish or
persist collection results.

A successful HTTP response does not establish
a successful resource collection.

### API Request Failure Classification

Proxmox API request failures use the shared
RackOS connector collection classifications.

| Condition | Classification |
| --- | --- |
| Request timeout | timeout |
| Network connection failure | network_failure |
| Certificate verification failure | tls_verification_failure |
| Destination policy denial | policy_denied |
| HTTP 401 | authentication_failed |
| HTTP 403 | authorization_denied |
| Other unsuccessful HTTP status | http_status_failure |
| Invalid response | invalid_response |
| Response body limit exceeded | resource_limit |
| Invalid or unavailable credentials | credential_unavailable |
| Unavailable certificate trust | trust_unavailable |
| Unexpected local failure | internal_failure |

Request cancellation does not establish a
collection failure observation.

The collector must independently enforce
parent collection cancellation and publication
ownership.

Raw transport diagnostics, unsuccessful response
bodies, request authorization values, and external
error messages are not returned as API request
errors.

HTTP-level failures retain only their bounded
classification and original HTTP status.

The client does not automatically retry
unsuccessful requests.

### Typed API Response Decoding

The Proxmox API client exposes typed version
and cluster resource operations.

Both operations independently validate the
required Proxmox JSON data envelope.

Missing or null data members, malformed
JSON, invalid UTF-8, unexpected response
structures, and trailing JSON values are
rejected.

Duplicate field names in decoded envelope,
version, and resource objects are rejected.

Unknown additional fields are ignored.

Non-null upstream errors members prevent
successful response decoding.

Version information requires a nonempty
bounded version string.

Release and repository revision information
are optional platform metadata.

### Supported Resource Types

The initial cluster resource decoder supports:

| Proxmox type | Resource category |
| --- | --- |
| node | Physical or virtual Proxmox node |
| qemu | QEMU virtual machine |
| lxc | Linux container |
| storage | Node-associated storage |

Other resource types are counted but not
returned as supported resource observations.

Unsupported resource types still require
bounded, valid basic identity and type fields.

Malformed supported resources invalidate the
entire resource response.

The decoder does not silently discard malformed
supported resources.

### Resource Identity Validation

Supported resource identifiers must agree
with their declared resource type.

The initial expected identifier forms are:

    node/NODE
    qemu/VMID
    lxc/VMID
    storage/NODE/STORAGE

Guest VMID fields must agree with their
corresponding resource identifier.

Guest placement does not form part of the
guest identity.

Storage identifiers must agree with the
associated node and storage fields.

Duplicate supported resource identifiers
invalidate the complete observation.

### Measurement Decoding

Optional measurements preserve absence
independently from explicit zero values.

Null optional measurements are treated as
unavailable.

Memory and disk byte counts accept exact
nonnegative JSON integers and canonical
nonnegative decimal strings.

Integer measurements are decoded without
intermediate floating-point conversion.

CPU utilization and CPU capacity retain
their finite nonnegative numeric values.

Fractional CPU capacity is not truncated
during decoding.

Platform-specific measurement interpretation
and shared resource validation are performed
during normalization.

Storage sharing flags accept integer zero
or one, and equivalent JSON boolean values.

### Response Resource Limits

| Limit | Value |
| --- | --- |
| Maximum response body | 8 MiB |
| Maximum decoded object fields | 256 |
| Maximum total cluster resource rows | 8192 |
| Maximum supported resource rows | 4096 |

Unsupported resource kinds count toward
the total response row limit.

Resource limit violations invalidate the
complete response.

The decoder never returns a partial resource
observation after cancellation, malformed
supported resource data, or limit failure.

A valid empty resource array represents
an empty authorized observation.

It does not establish that the external
Proxmox environment contains no resources.

### Compatibility

The typed decoder implements a restricted
initial Proxmox API compatibility contract.

Controlled regression fixtures cover numeric
measurements, optional values, guest migration,
storage sharing, unsupported resource kinds,
and malformed responses.

Live compatibility must still be verified
against the supported Proxmox VE versions.

References:

https://pve.proxmox.com/pve-docs/api-viewer/

https://github.com/proxmox/pve-manager/blob/master/PVE/API2/Cluster.pm

https://github.com/proxmox/pve-manager/blob/master/PVE/API2.pm

### Permission-Scoped Resource Visibility

Successful API authentication does not establish
complete visibility into the Proxmox environment.

Returned resource observations may be limited
by the effective permissions of the configured
user and API token.

An empty resource response does not establish
that the Proxmox environment contains no resources.

RackOS must not interpret resources absent from
an authorized observation as confirmed external
resource deletion.

The required API permissions must be reviewed
against the API documentation corresponding to
the deployed Proxmox VE version.

Initial endpoint and version compatibility
must be established through controlled fixtures
and authorized live integration tests.

Additional endpoints require explicit review before
being introduced.

Endpoint compatibility and required permissions must
be verified during API client implementation.

No external API mutation methods are supported.

## Resource Types

The initial connector normalizes the following
resource kinds:

- Node.
- Virtual machine.
- Container.
- Storage.

Resources retain their originating connector identity.

External resource relationships identify associated
nodes and workloads where applicable.

### Nodes

Node observations may include:

- Node name.
- Reported availability.
- CPU utilization.
- CPU capacity.
- Memory usage and capacity.
- Uptime.

### Virtual Machines and Containers

Guest observations may include:

- Virtual machine or container identifier.
- Display name.
- Resource kind.
- Hosting node.
- Reported running state.
- CPU utilization.
- Allocated CPU capacity.
- Memory usage and capacity.
- Disk usage and capacity when available.
- Uptime when available.

A workload moving between nodes must not create a
second resource solely because its hosting node changed.

### Storage

Storage observations may include:

- Storage identifier.
- Associated node.
- Reported availability.
- Used capacity.
- Total capacity.
- Shared storage indication when available.

Shared storage capacity must not be blindly aggregated
across nodes.

Missing or unavailable measurements must not be
represented as measured zero.

## Normalization

Proxmox-specific response representations remain
internal to the Proxmox connector implementation.

The connector validates required resource identities,
measurement bounds, resource kinds, and operational
state representations.

Unknown additional API response fields do not
automatically become persisted RackOS resource fields.

Unexpected platform resource types must not cause
arbitrary resource construction.

Raw Proxmox responses are not returned directly through
the RackOS management API.

## Health and Freshness

Proxmox connector collection availability is separate
from reported resource operational state.

A stopped virtual machine is not necessarily unhealthy.

A failed connector request does not prove that a node,
virtual machine, container, or storage resource failed.

Previously observed information remains available
with explicit collection freshness information.

Resource disappearance from an authorized API response
does not conclusively establish resource deletion.

## Security

The connector follows the shared RackOS connector
destination, transport, credential, and collection
security contracts.

Certificate verification cannot be disabled.

The connector must not follow redirects or forward
credentials to alternate network destinations.

Only explicitly approved read-only API operations
are available.

## Testing

Automated connector tests use controlled HTTPS
fixtures and representative Proxmox API responses.

Coverage includes:

- API token authorization formatting.
- Credential disclosure prevention.
- Verified TLS connections.
- Destination authorization.
- Authentication and authorization failures.
- Unexpected HTTP responses.
- Malformed and oversized response bodies.
- Resource normalization.
- Missing measurements.
- Duplicate resource identities.
- Workload migration between nodes.
- Partial collection failure.
- Stale observation handling.

Live Proxmox compatibility testing is performed
separately against explicitly authorized installations.

## Out of Scope

- Virtual machine creation and deletion.
- Virtual machine power operations.
- Container configuration changes.
- Snapshot and backup management.
- Storage configuration changes.
- Proxmox shell access.
- Guest command execution.
- Automatic cluster node failover.
- Automatic remediation.

## References

- Proxmox VE API Viewer:
  https://pve.proxmox.com/pve-docs/api-viewer/

- Proxmox VE User Management:
  https://pve.proxmox.com/pve-docs/pveum.1.html

- [Native Platform Connectors](connectors.md)
