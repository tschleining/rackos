
# Native Platform Connectors

Status: Design and initial implementation.

## Overview

RackOS native platform connectors retrieve infrastructure
information directly from supported external platforms.

Connectors complement registered monitoring agents and
appliance-native health checks.

Connector execution occurs on the RackOS appliance
independently of registered agents and browser sessions.

The initial supported platform will be Proxmox VE.

## Design Objectives

- Independent infrastructure monitoring.
- Explicit administrator-controlled connector configuration.
- Read-only external platform access.
- Verified outbound network connections.
- Least-privilege platform authentication.
- Secure credential handling.
- Bounded resource collection.
- Persistent normalized infrastructure information.
- Predictable collection scheduling.
- Isolation of connector failures.
- Extensibility without premature public plugin contracts.

## Connector Architecture

Native connectors are compiled into the appliance.

The connector subsystem provides shared configuration,
identity, collection lifecycle, persistence, and
administrative contracts.

Platform-specific implementations own external API
communication, response validation, and normalization.

Platform-specific API responses must not become the
shared persistence or management API contract.

The initial implementation does not support dynamically
loaded third-party executable plugins.

## Connector Identity

Each configured connector receives an independent
RackOS-generated canonical UUID version 4 identity.

Connector identities are independent of:

- Registered device identities.
- Agent identities.
- Native monitoring check identities.
- External platform resource identities.
- Network addresses.
- Connector display names.

Multiple configured connectors may reference different
instances of the same external platform.

Connector resources are scoped to their originating
connector identity.

## Configuration

Connector configuration contains nonsecret information
required to establish and schedule collection.

Initial configuration includes:

- Connector identity.
- Connector type.
- Display name.
- Target IPv4 address.
- Target port.
- TLS verification identity.
- Collection interval.
- Collection timeout.
- Administrative enabled state.
- Configuration revision.
- Creation and modification timestamps.

New connectors are disabled by default.

Configuration changes require optimistic revision
validation where applicable.

Credentials and private trust configuration are handled
separately from ordinary public connector configuration.

### Configuration Validation

The initial connector configuration model enforces:

| Setting | Requirement |
| --- | --- |
| Display name | 1 through 128 UTF-8 bytes |
| Destination address | Canonical RFC 1918 IPv4 literal |
| Destination port | 1 through 65535 |
| TLS server name | Optional canonical lowercase ASCII DNS name |
| Maximum TLS server name length | 253 bytes |
| Default collection interval | 60 seconds |
| Minimum collection interval | 30 seconds |
| Maximum collection interval | 24 hours |
| Default collection timeout | 15 seconds |
| Minimum collection timeout | 1 second |
| Maximum collection timeout | 30 seconds |

Collection intervals and timeouts use whole-second
precision.

The collection timeout must be strictly shorter
than the collection interval.

An empty TLS server name selects certificate identity
verification against the configured destination IP.

Display names must contain valid UTF-8 without
leading or trailing whitespace, control characters,
Unicode format characters, or line and paragraph
separators.

Invalid configuration values are rejected rather
than automatically normalized.

Configuration validation applies equally to enabled
and disabled connectors.

Persisted connector records require a canonical UUID
version 4 identity, positive signed 64-bit configuration
revision, and positive millisecond-precision timestamps.

The modification timestamp must not precede the
creation timestamp.

Successful validation does not establish destination
authorization, credential availability, or certificate
trust.

## External Platform Access

Initial connectors are strictly read-only.

External platform access must use explicitly implemented
and approved API operations.

Arbitrary HTTP request forwarding is not supported.

Connectors must not expose generic proxy endpoints.

The initial implementation does not support:

- External infrastructure configuration changes.
- Virtual machine power operations.
- Remote shell access.
- Remote command execution.
- Automatic remediation.

Read-only operation is enforced by the connector
implementation and supported by restricted external
platform credentials.

## Destination Authorization

Connector outbound network access is denied by default.

Connector destination authorization is independent of
native health-check destination authorization.

The operator explicitly configures permitted private
IPv4 destination networks.

Authorizing a destination for native monitoring does
not automatically authorize connector access.

Connector configuration does not modify destination
authorization policy.

Initial connector destinations must use canonical
RFC 1918 IPv4 literals.

Public, loopback, link-local, multicast, broadcast,
unspecified, and appliance-owned addresses are prohibited.

Destination authorization must be enforced before
collection and at the outbound connection boundary.

Existing protected network transport behavior should
be reused where appropriate through a narrowly scoped
shared implementation.

Connector destination restrictions must not weaken
existing native monitoring security guarantees.

### Appliance Network Configuration

Native platform connectors use an independent
destination network configuration.

| Environment Variable | Default |
| --- | --- |
| RACKOS_CONNECTOR_ALLOWED_NETWORKS | Empty |

An unset or explicitly empty configuration denies
all outbound connector destinations.

The configuration accepts comma-separated canonical
RFC 1918 IPv4 CIDRs.

A maximum of 64 network prefixes is permitted.

Whitespace, empty list entries, duplicate prefixes,
overlapping prefixes, noncanonical networks, public
networks, and IPv6 prefixes are rejected.

Invalid connector network configuration prevents
successful appliance environment configuration
loading.

The configuration does not inherit native monitoring
destination networks.

For example:

```bash
RACKOS_MONITORING_ALLOWED_NETWORKS=192.168.1.0/24 \
RACKOS_CONNECTOR_ALLOWED_NETWORKS=192.168.1.20/32 \
./bin/rackosd-web
```

Replace the example networks with explicitly
authorized destinations.

A host-specific /32 network may be used to restrict
connector authorization to an individual private
IPv4 destination.

Appliance-owned interface addresses remain prohibited
even when explicitly included in a permitted prefix.

The destination policy implementation is shared
through the internal appliance outbound package.

Native monitoring and platform connectors construct
independent immutable policy instances.

Shared implementation does not establish shared
network authorization.

Changing destination network configuration requires
an appliance restart once the connector service is
integrated into the appliance lifecycle.

Configuring connector destination networks does not
create connectors, discover external platforms, or
initiate network connections.

### Protected TCP Connection Establishment

Native platform connectors and appliance-native
monitoring share the internal outbound TCP connection
implementation.

The shared protected dialer enforces:

- Explicit destination network authorization.
- Fresh appliance interface enumeration.
- Appliance-owned destination rejection.
- Network and broadcast address rejection.
- Canonical IPv4 connection targets.
- Explicit tcp4 connection establishment.
- Bounded connection deadlines.
- Cancellation-safe connection cleanup.
- Sanitized network error classification.

Individual TCP connection attempts are bounded
to a maximum of ten seconds.

An earlier caller deadline must not be extended.

The connection deadline is independent of the
overall connector collection timeout.

The protected dialer does not resolve destination
hostnames or perform IPv6 fallback.

Destination authorization is repeated immediately
before connection establishment.

A connection returned after cancellation is closed
rather than exposed to the caller.

Failed connection attempts do not transfer socket
ownership to the caller.

The caller owns successfully established connections
and is responsible for subsequent protocol deadlines,
cancellation handling, and socket closure.

The protected TCP dialer does not establish TLS
trust or authorize application protocol operations.

Connector HTTPS negotiation must complete verified
certificate chain and server identity validation
before external platform credentials are transmitted.

Native monitoring retains its existing connection
timeouts and diagnostic classifications through a
compatibility layer.

Shared connection implementation does not imply
shared destination authorization.

## HTTPS and Certificate Trust

External connector communication requires HTTPS.

TLS certificate chain and server identity verification
are mandatory.

TLS certificate verification cannot be disabled.

An explicitly configured TLS server name may establish
the expected certificate identity without changing
the authorized connection destination.

Custom certificate authority trust may be provided
through explicit local appliance configuration.

Trust material must be associated with its intended
connector and must not automatically modify global
system certificate trust.

Redirect following and environment-derived HTTP proxy
configuration are prohibited.

Credentials must never be forwarded to an alternate
destination.

### Certificate Trust Representation

Connector certificate trust must be selected
explicitly.

The initial trust modes are:

- Operating system certificate trust.
- Connector-specific custom certificate trust.

Custom trust uses an exclusive certificate authority
pool constructed from explicitly configured PEM
CA certificates.

Custom trust does not inherit or modify operating
system certificate trust.

An uninitialized certificate trust configuration
is unavailable and must fail closed.

Malformed custom certificate bundles must not cause
fallback to operating system certificate trust.

Custom certificate trust enforces:

| Limit | Value |
| --- | --- |
| Maximum certificate bundle size | 256 KiB |
| Maximum certificates per bundle | 32 |
| Supported PEM block type | CERTIFICATE |

Every supplied certificate must be a valid X.509
CA certificate with valid basic constraints.

When certificate key usage is specified, certificate
signing permission is required.

Duplicate certificates, unsupported PEM block types,
PEM headers, malformed certificates, unexpected
non-whitespace data, and oversized bundles are rejected.

Certificate bundles must not contain private keys.

Trust construction is atomic. Invalid bundles do
not return partially usable certificate pools.

Custom certificate trust is isolated between connectors.

Certificate pools supplied to TLS configurations
are independent copies of the configured trust pool.

Certificate parsing does not establish successful
server authentication.

Certificate validity, chain verification, and server
identity verification are enforced during TLS negotiation.

Certificate parsing diagnostics must not expose
supplied certificate material.

Persistent certificate trust storage and replacement
require a separate protected storage contract.

### Protected HTTPS Transport

Native platform connectors use a dedicated protected
HTTPS client bound to one configured destination.

The client requires a valid, enabled connector
configuration and explicitly initialized certificate
trust.

Client construction does not initiate a network
connection or establish destination authorization.

The initial HTTPS transport enforces:

| Setting | Requirement |
| --- | --- |
| HTTP method | GET |
| Transport security | Verified HTTPS |
| Minimum TLS version | TLS 1.2 |
| Application protocol | HTTP/1.1 |
| Maximum request path length | 1024 bytes |
| Maximum authorization header value | 4096 bytes |
| Maximum response headers | 16 KiB |
| Maximum response body | 8 MiB |
| Response compression | Unsupported |
| Automatic redirects | Prohibited |
| Environment proxies | Prohibited |
| Connection reuse | Prohibited |
| Additional connection attempts | Prohibited |

API paths must use a restricted origin-relative
representation.

Arbitrary URLs, query strings, fragments, encoded
path components, and path traversal are prohibited.

Platform-specific clients must additionally restrict
requests to explicitly implemented and approved
API endpoint paths.

The protected HTTPS client is not a generic external
request proxy.

TCP destination authorization and connection
establishment complete before TLS negotiation.

TLS certificate chain and server identity verification
must succeed before authorization credentials are
attached to the HTTP request.

The configured TLS server name affects certificate
identity verification and HTTP authority without
changing the authorized IPv4 connection destination.

The HTTP transport receives a single previously
established TLS connection.

It cannot create additional connections or transfer
credentials to alternate destinations.

Authorization values are supplied per request and
are not retained by the HTTPS client.

### Response Handling

Successful HTTP responses must identify their content
as application/json.

Compressed responses are rejected.

The declared response size and actual received body
size are independently bounded.

The response limit applies to both fixed-length
and chunked HTTP response bodies.

A successful HTTP exchange does not establish that
the returned JSON is valid or represents a complete
platform resource observation.

Platform-specific clients independently validate
response syntax, structure, semantics, and resource
collection limits.

Non-successful HTTP responses expose only their
status code.

External diagnostic response bodies, redirect
targets, and response headers are not exposed.

Interrupted or invalid response bodies are never
returned as partial successful observations.

### Request Lifecycle

Each request uses a deadline no greater than the
configured connector collection timeout.

An earlier caller deadline remains authoritative.

When multiple requests participate in a collection,
the caller must establish a shared overall collection
deadline.

The connection is closed following completion,
failure, cancellation, or timeout.

Response body cleanup must not prolong the request
through unbounded response draining.

Network and TLS failures are converted to sanitized
diagnostic categories.

Raw network errors, TLS diagnostics, upstream
response bodies, and authorization values must not
appear in returned error messages.

The protected HTTPS client does not persist
credentials, trust configuration, response data,
or resource observations.

## Credential Security

Connectors use dedicated external platform credentials
with the minimum permissions required for collection.

Connector credentials must not be included in:

- Management API responses.
- Application URLs.
- Ordinary connector configuration exports.
- Diagnostic logs.
- Administrative audit details.
- Browser storage.
- Monitoring execution results.
- Persisted external API response bodies.

Credential persistence requires a dedicated protected
storage implementation.

The storage contract must define encryption, key
ownership, file permissions, backup handling, credential
replacement, and failure behavior before persistent
connector credentials are introduced.

Persistent credentials must not be stored as plaintext
database configuration fields.

Loss of required encryption key material must not
silently replace existing credential data.

Credential replacement requires explicit administrative
authorization.

### Credential Authenticated Encryption

Persistent connector credential material uses
AES-256-GCM authenticated encryption.

Encryption keys contain 32 cryptographically
random bytes.

Passwords and other low-entropy values must not
be used directly as encryption keys.

Each credential encryption operation generates
an independent 12-byte cryptographically random
nonce.

The authentication tag contains 16 bytes.

The initial plaintext credential material limit
is 4096 bytes.

The credential encryption subsystem accepts
opaque credential material.

Platform-specific credential serialization and
validation are handled independently.

### Credential Envelope

The initial persistent credential envelope uses
the following binary representation:

| Component | Size |
| --- | --- |
| Envelope version | 1 byte |
| Nonce | 12 bytes |
| Ciphertext | 1 through 4096 bytes |
| Authentication tag | 16 bytes |

The initial envelope version is 1.

The maximum encrypted envelope size is 4125 bytes.

Unsupported versions, truncated envelopes, modified
envelopes, oversized envelopes, and authentication
failures are rejected.

Failed decryption must not return plaintext.

### Credential Binding

Credential encryption uses associated authenticated
data to bind encrypted credential material to its
intended security context.

The authenticated binding includes:

- RackOS credential encryption domain.
- Credential envelope version.
- Connector identity.
- Connector type.
- Configured destination IPv4 address.
- Configured destination port.
- Configured TLS server name.
- Certificate trust configuration digest.
- Credential material generation.

The associated authenticated data encoding uses
length-prefixed variable fields and fixed-width
big-endian integer fields.

The encoding is part of the persistent credential
format and must remain stable for the envelope
version.

Credential binding information must be constructed
from authoritative appliance-owned configuration.

It must not be accepted directly from untrusted
management requests or external platform responses.

Changing connector identity, destination, TLS
identity, certificate trust, or credential generation
invalidates authentication of an envelope created
under the previous binding.

### Credential Generation

Credential generation is a positive signed
64-bit integer independent of the ordinary
connector configuration revision.

Credential replacement requires a new generation.

Changes to nonsecurity configuration, such as
display name or collection interval, do not
require credential replacement.

Changes to security-sensitive destination or trust
configuration require explicit credential handling
under a new security binding.

Credential material and its authoritative binding
must be replaced atomically.

The persistent credential subsystem must define
generation increment, revision enforcement, and
generation exhaustion behavior.

Credential generation does not provide independent
protection against rollback of the entire persistent
database and its associated configuration.

### Encryption Key Lifecycle

Encryption keys must remain separate from encrypted
credential database records.

The appliance must not silently generate replacement
key material when an existing required key is
unavailable.

Random-nonce AES-GCM usage must remain within
applicable per-key encryption limits.

The persistent key lifecycle must establish explicit
key ownership, initialization, backup, replacement,
and recovery behavior.

#### Key Storage

The appliance credential encryption key is stored
separately from the SQLite database and appliance
TLS signing keys.

The key location relative to the configured
appliance data directory is:

    connector-secrets/credential.key

The initial key file representation consists
of exactly 32 raw cryptographically random bytes.

The key is not encoded as JSON, hexadecimal,
base64, or PEM.

The appliance data directory and connector secret
directory must be owned by the effective appliance
user and have permissions of 0700.

The key file must be a regular file owned by the
effective appliance user with permissions of 0600.

Symbolic links at the data directory, connector
secret directory, and key file boundaries are
prohibited.

Multiply linked key files and nonregular files
are prohibited.

The ancestors of the configured appliance data
directory must remain trusted.

Key storage uses descriptor-relative filesystem
operations on supported Unix platforms.

The initial implementation supports Linux and
macOS key storage.

Unsupported platforms fail closed.

#### Explicit Initialization

Credential key initialization and loading are
separate operations.

Initialization requires explicit authorization
and confirmation that existing persistent credentials
do not depend on previous encryption key material.

The initialization operation does not create the
appliance data directory.

An existing connector secret directory prevents
initialization, including when its key file is
missing or incomplete.

Initialization writes complete key material to
an exclusively created temporary file.

The temporary file is synchronized before its
final filename is published without overwriting
an existing destination.

Temporary filename removal and directory metadata
synchronization complete key publication.

Interrupted initialization must not automatically
delete, replace, or recreate existing key storage.

#### Key Loading

Key loading never creates, repairs, replaces,
or changes permissions on persistent files.

Key reads are strictly bounded.

Incorrect key lengths and all-zero key material
are rejected.

Successful loading returns an initialized credential
cipher and a SHA-256 fingerprint of the key.

Raw encryption key material is not returned to
key lifecycle callers.

The fingerprint must eventually be checked against
authoritative persistent appliance key metadata.

A correctly sized but modified key cannot be
identified as incorrect without an expected
fingerprint or authenticated credential envelope.

Persistent database key association and startup
authorization are required before production
credential initialization is enabled.

#### Backup and Recovery

Encrypted credential database backups require
the corresponding appliance encryption key for
credential recovery.

Encryption key backups must be protected as
sensitive credential material.

Database and key backups must be associated with
the same appliance credential key generation.

Storing the key together with the encrypted
database removes the confidentiality protection
against disclosure of that combined backup.

If the required key is lost, RackOS cannot
recover existing encrypted credentials.

Recovery requires restoring the correct key or
explicitly reconfiguring affected credentials
through an authorized recovery procedure.

Automatic encryption key rotation and destructive
credential recovery are not implemented.

A future recovery procedure must not silently
replace key material or discard credentials.

Initialization and loading errors must not expose
raw key material or filesystem diagnostics.

### Protected Credential Records

Persistent credential material is represented by
a protected credential record containing:

- Connector identity.
- Credential material generation.
- Explicit certificate trust mode.
- Optional public CA certificate bundle.
- Authenticated encrypted credential envelope.

Protected credential records are internal persistence
representations and must not be serialized directly
as management API responses.

Decrypted credential representations must never
be exposed through management APIs or logs.

Certificate authority bundles contain public
certificate material rather than private keys.

Their integrity remains security-sensitive.

### Authoritative Certificate Trust Digests

The certificate trust configuration digest is
derived by the appliance from validated trust
configuration.

The initial digest algorithm is SHA-256.

The digest input uses a versioned RackOS
certificate trust domain and the explicitly
selected certificate trust mode.

Custom trust additionally includes the exact
configured PEM certificate bundle bytes.

System trust configurations must not contain
custom certificate authority material.

Custom trust configurations require a valid,
nonempty certificate authority bundle.

Invalid trust configuration does not produce
a usable trust digest or certificate trust pool.

Custom certificate bundle formatting and ordering
are part of the authenticated configuration.

Changing the configured bundle bytes changes the
trust digest, including formatting-only changes.

System trust binds the explicit selection of
operating system certificate trust rather than
a snapshot of the operating system trust store.

Management callers and external platform responses
must not supply authoritative trust digests.

### Appliance Key Association

Protected credential operations require a loaded
appliance encryption key and an expected persistent
key fingerprint.

Both fingerprints must be nonzero and equal.

A missing or mismatched expected fingerprint
prevents protected credential operations.

A mismatched encryption key must not cause
automatic key replacement or credential reset.

The expected fingerprint must originate from
authoritative persistent appliance key metadata.

### Protected Credential Authentication

Credential protection derives the authenticated
security binding from:

- Authoritative connector configuration.
- Authorized credential material generation.
- Validated certificate trust configuration.

Credential retrieval additionally requires an
expected credential generation originating from
authoritative persistent security metadata.

The expected generation must not be obtained
solely from the encrypted credential record.

A mismatched connector identity or credential
generation prevents credential retrieval.

Changes to an authenticated destination or trust
configuration invalidate the previous encrypted
credential binding.

Successful credential authentication returns
credential plaintext and its authenticated
certificate trust configuration together.

Failed credential authentication returns neither
plaintext nor usable certificate trust.

Credential protection is independent of the
connector enabled state.

Disabled connectors may be provisioned with
credentials, but collection execution must
remain disabled.

### Persistent Storage Integration

Persistent credential operations require transactional
authorization, configuration revision enforcement,
credential generation enforcement, and durable
per-key encryption usage accounting.

The credential protection implementation does
not allocate or persist credential generations.

It does not initialize persistent key metadata
or reserve encryption usage.

These responsibilities belong to the persistent
credential lifecycle and repository implementation.

An encryption operation must not be initiated
until the required persistent authorization and
encryption usage reservation have been established.

### Persistent Appliance Key Metadata

The persistent credential subsystem maintains
authoritative appliance key metadata containing:

- SHA-256 encryption key fingerprint.
- Reserved encryption operation count.

A missing metadata record is distinct from an
initialized metadata record with zero usage.

Metadata must contain a nonzero key fingerprint
and a valid encryption reservation count.

The loaded encryption key must match the
persistent fingerprint before protected credential
operations are permitted.

The expected fingerprint must not be silently
replaced with a newly observed key fingerprint.

### Key Initialization Eligibility

New appliance encryption key initialization is
eligible only when:

- Persistent encryption key metadata is absent.
- No persistent connector credential generation
  history exists.
- The designated connector secret directory is
  confirmed absent.

Filesystem errors must not be interpreted as
confirmed absence.

Initialization eligibility does not establish
authorization to initialize encryption key material.

An existing key directory without corresponding
persistent metadata is an inconsistent state.

Existing persistent key metadata without the
required key directory is an unavailable key state.

Neither condition permits automatic reinitialization.

An existing key directory must be independently
validated during key loading.

Credential generation history includes connector
identities whose credentials have been removed
but whose generation remains positive.

### Encryption Usage Accounting

The initial maximum encryption reservation count
is 1048576 operations per appliance encryption key.

The budget is shared across all native platform
connectors using that encryption key.

Credential collection and authenticated decryption
do not consume encryption reservations.

Each encryption operation requires a separate
durably committed reservation.

Reservation accounting must be atomic and
concurrency-safe.

Reservation commits must be durable before
encryption begins.

An ambiguous or failed reservation commit must
not authorize encryption.

Reservations are never refunded following
encryption failure, cancellation, interrupted
credential replacement, or transaction rollback.

Deleting credentials or connectors does not
restore encryption capacity.

The reservation counter must never decrease while
the same encryption key remains active.

Exhaustion prevents additional encryption operations
but does not prevent authenticated decryption of
existing credential records.

Automatic encryption key rotation is not supported
by the initial implementation.

### Credential Generation Advancement

Credential generation zero identifies a connector
that has never been provisioned with credentials.

The first credential material generation is one.

Credential replacement advances the highest
committed generation by one.

The highest committed generation is retained when
credential material is removed.

Reprovisioning must advance that generation rather
than reset it.

Generation exhaustion prevents replacement without
overflow or generation reuse.

Credential generation advancement and protected
credential replacement must be enforced within
the same persistence transaction.

Ordinary connector revision changes do not
advance credential generation.

### Backup and Accounting Rollback

Restoring an older database backup may restore
an earlier encryption reservation count.

Database-only accounting cannot independently
detect arbitrary database rollback.

Restored credential records may be decrypted using
the corresponding encryption key.

Encryption using restored key material must not
resume with a potentially rolled-back usage counter
unless its authoritative usage high-water mark can
be established.

Otherwise, recovery requires migration to a new
encryption key before additional encryption.

The initial implementation does not provide
automatic key migration or rollback-resistant
external accounting.

### Lifecycle Policy Separation

The credential lifecycle policy calculates valid
initialization decisions, encryption reservation
transitions, and credential generation transitions.

It does not independently perform persistent
authorization or durable accounting.

Production repository operations must enforce
these transitions transactionally.

In-memory lifecycle policy validation is not a
substitute for persistent enforcement.

### Connector Credential Mutations

Connector credential lifecycle state contains:

- Authoritative connector configuration.
- Highest committed credential generation.
- Credential provisioning state.

A provisioned connector must have a positive
credential generation.

An enabled connector must be provisioned with
credential material.

Ordinary configuration updates preserve credential
generation, provisioning state, and enabled state.

Connector identity and connector type are immutable.

Changes to a provisioned connector's destination
address, port, or TLS server identity require explicit
credential replacement.

Unprovisioned connectors may change their destination
configuration without encrypting credential material.

Certificate trust changes require explicit credential
replacement.

The initial implementation does not automatically
decrypt and transfer existing credentials to a
different destination or certificate trust binding.

Credential replacement advances the credential
generation and leaves the connector disabled.

Credential removal leaves the connector disabled
and retains its highest committed credential
generation.

Enabling a connector requires a separate authorized
operation.

Persistent enable operations must also establish
that the required credential record and certificate
trust are usable.

### Mutation Ownership

Every connector mutation requires a matching expected
configuration revision.

Changed mutations advance the configuration revision
without integer overflow.

No-op mutations preserve the configuration revision
and update timestamp.

Credential replacement requires a durably committed
encryption reservation before encryption.

The resulting connector state, credential generation,
certificate trust configuration, and encrypted
credential record must be committed atomically.

Persistent mutations must revalidate authorization,
revision ownership, and credential state before
publication.

An in-memory mutation plan does not establish
persistent authorization.

### Credential Presence Enforcement

Credential provisioning state is authoritative.

An unprovisioned connector must not possess an active
protected credential record.

A provisioned connector must possess a corresponding
protected credential record.

Unexpected record presence or absence is an
inconsistent credential state.

Credential retrieval must validate provisioning
state in addition to connector identity, credential
generation, destination, certificate trust, and
encrypted envelope authentication.

Credential removal does not establish secure physical
erasure of historical database pages or backups.

### Recovery Boundaries

Key storage inspection distinguishes confirmed
absence from unavailable or unsafe filesystem state.

An existing but incomplete key directory is not
considered absent.

Filesystem inspection must not create, repair,
delete, or replace key material.

Missing or mismatched encryption key material
prevents protected credential operations.

Recovery requires restoring the correct key or
using a future explicitly authorized recovery
procedure.

Invalid individual credential records may be
replaced through an authorized replacement workflow
when the required appliance key remains available.

Automatic key replacement, key rotation, destructive
credential reset, and database rollback recovery
are outside the initial implementation.

Connector credential subsystem failures must not
unnecessarily interrupt independent appliance
services.

### Security Boundaries

Credential encryption protects confidentiality and
integrity when encrypted database records are
disclosed without the corresponding encryption key.

Credential encryption does not protect against an
attacker who obtains both the encrypted database
and its encryption key.

Credential encryption does not protect against
arbitrary code execution within the running
appliance process.

Decrypted credential material exists temporarily
in process memory.

Callers should minimize its lifetime and clear
mutable plaintext buffers when no longer required.

Go runtime behavior does not provide a guarantee
of complete credential memory erasure.

Credential encryption and decryption errors must
not expose key material, plaintext credentials,
raw ciphertext, or cryptographic implementation
diagnostics.

The encryption subsystem does not independently
establish persistent credential ownership,
transactional authorization, or outbound network
permissions.

## Resource Identity

External platform resources are scoped to their
originating connector.

Normalized resources include:

- Connector identity.
- Resource kind.
- External resource identity.
- Display name.
- Reported operational state.
- Observation timestamp.

Resource relationships represent the structure of
the external platform.

Resource identity must not depend on mutable display
names or current network addresses.

Platform-specific identity normalization must account
for resources moving between hosts.

Resource identifiers may be reused by external platforms
after deletion. The initial implementation must not
claim permanent workload identity across identifier
reuse.

Connector resources do not automatically become
registered RackOS devices.

### Normalized Resource Representation

The initial normalized resource kinds are:

| Kind | Description |
| --- | --- |
| node | External physical infrastructure host |
| virtual_machine | Virtualized workload |
| container | Containerized workload |
| storage | External storage resource |

Resource identity consists of the originating connector
identity, resource kind, and external resource identity.

External identities are case-sensitive.

External resource identities contain between 1 and 256
ASCII bytes using letters, digits, hyphens, underscores,
periods, and optional slash-separated identity segments.

Empty identity segments and dot traversal segments
are prohibited.

Resource identities are opaque identifiers rather than
URLs or filesystem paths.

Display names follow the shared connector display name
validation requirements.

Resource operational states are restricted by kind:

| Resource Kind | Supported States |
| --- | --- |
| Node | unknown, online, offline |
| Virtual machine | unknown, running, stopped |
| Container | unknown, running, stopped |
| Storage | unknown, available, unavailable |

External platform states that cannot be reliably
normalized must not be represented as known states.

### Resource Relationships

Resources may reference an associated node within
the originating connector.

A node resource cannot reference a hosting node.

An associated node may be absent from the current
authorized resource observation.

Moving a workload between nodes does not change its
resource identity.

### Resource Measurements

Measurements are optional.

Missing measurements remain distinguishable from
reported zero-valued measurements.

The initial normalized measurements include:

- CPU utilization as a fraction from zero through one.
- Positive reported logical or allocated CPU count.
- Memory usage and capacity in bytes.
- Disk usage and capacity in bytes.
- Uptime in seconds.

Integer measurements use signed 64-bit representations.

Nonfinite CPU utilization values are prohibited.

Storage resources do not contain CPU, memory, or
uptime measurements.

Storage resources may report whether storage is shared.

Missing shared storage information must not be
interpreted as an explicit nonshared indication.

Usage and capacity measurements are independently
validated. The initial normalized model does not
require reported usage to be less than or equal to
reported capacity.

Platform-specific normalization must not silently
clamp measurements or invent unavailable values.

## Collection

Collection retrieves a bounded set of resources from
explicitly approved external platform API endpoints.

Collection operations must enforce:

- Request cancellation.
- Connection deadlines.
- Overall collection deadlines.
- Response size limits.
- Resource count limits.
- Response schema validation.
- Sanitized failure classification.

A failed collection must not replace a previously
successful resource snapshot with an empty snapshot.

Partial collection failure must not be interpreted as
confirmed external resource deletion.

External platforms may filter visible resources based
on credential permissions.

Resource absence establishes absence from the current
authorized observation, not proof that a resource
was deleted from the external platform.

### Collection Result Representation

A collection result contains:

- Connector identity.
- Configuration revision.
- Collection start timestamp.
- Collection completion timestamp.
- Elapsed collection duration.
- Collection classification.
- Optional normalized resource snapshot.

Collection timestamps and durations use millisecond
precision.

Elapsed duration is independent of wall-clock
timestamp differences.

A successful collection contains a nonnull resource
snapshot, including when the snapshot is empty.

A failed collection contains no replacement resource
snapshot.

The distinction between an empty successful snapshot
and an absent failed snapshot must be preserved
throughout collection and persistence.

The initial maximum resource snapshot size is 4096
resources per connector.

Duplicate resource identities within a snapshot are
rejected.

Identity uniqueness is scoped by resource kind.

The collection completion timestamp establishes the
observation timestamp of the containing snapshot.

### Platform Collector Interface

Native platform collectors implement a common
bounded collection interface.

Collector inputs consist of authoritative
connector configuration, credential provisioning
state, credential generation, and the corresponding
protected credential record.

These inputs must originate from a consistent
persistent database observation.

Collectors validate configuration and credential
state before execution.

Disabled connectors must not initiate collection.

Collectors enforce destination authorization
before credential access.

Protected TCP connection establishment independently
repeats destination authorization before connecting.

Credential material and certificate trust must be
authenticated against the supplied connector
security configuration.

Collectors do not retain decrypted credentials
between collection operations.

The configured collection timeout applies to
credential authentication, client construction,
network operations, response decoding, and
resource normalization.

An earlier parent deadline remains authoritative.

Platform failures produce classified collection
results without resource observations.

Parent cancellation and parent deadline expiration
prevent construction of a publishable result.

Collection duration uses monotonic elapsed time.

Wall-clock collection timestamps and elapsed
duration use millisecond precision.

Reversed wall-clock observations must not
produce successful collection results.

Collection results are bound to the connector
identity and configuration revision supplied
at execution time.

Collectors do not independently establish current
persistent publication ownership.

The repository must revalidate configuration
revision, enabled state, and collection ownership
before atomically publishing a result.

### Collection Classifications

| Classification | Meaning |
| --- | --- |
| success | Complete authorized observation retrieved |
| timeout | Collection deadline exceeded |
| network_failure | External network communication failed |
| tls_verification_failure | TLS certificate or identity verification failed |
| policy_denied | Destination authorization rejected |
| authentication_failed | External credentials were rejected |
| authorization_denied | External permissions were insufficient |
| http_status_failure | Unexpected external HTTP status |
| invalid_response | External response validation failed |
| resource_limit | Collection resource bounds exceeded |
| credential_unavailable | Required connector credentials unavailable |
| trust_unavailable | Required certificate trust material unavailable |
| internal_failure | Internal collection operation failed |

Collection results do not contain raw external
response bodies, authorization headers, credentials,
or arbitrary upstream diagnostics.

Cancelled and obsolete collections must not publish
completed collection results.

### Publication Ownership

Collection publication requires a valid, enabled
connector with a matching identity and configuration
revision.

A replaced or disabled connector cannot accept an
obsolete collection result.

Persistent publication must enforce these conditions
transactionally.

Model validation alone does not establish persistent
publication ownership.

## Collection State

Connector collection state is independent of individual
external resource operational state.

Initial collection states include:

- Disabled.
- Unknown.
- Available.
- Unavailable.

Collection failures must not cause every previously
observed external resource to be reported as stopped,
offline, or deleted.

Previously collected resource information remains
available with explicit freshness information.

The appliance remains authoritative for collection
state and resource observation timestamps.

## Scheduling

Connector collection is managed by an appliance-owned
scheduler.

Scheduling uses bounded concurrency and monotonic
execution timing.

A connector must not execute overlapping collections.

Configuration changes invalidate obsolete collection
ownership.

Disabled connectors must not initiate new collections.

Obsolete collections must not publish results against
replaced configurations.

Connector failures must remain isolated from agent
monitoring and native health-check execution.

## Persistence

Connector configuration and normalized resource
observations are persisted independently of registered
agent inventory and native health-check history.

Successful resource snapshot publication is atomic.

Snapshot publication requires validation of the
current connector configuration revision.

Failed collection attempts preserve previously
successful resource observations.

The initial implementation retains current resource
observations and collection status.

Historical connector performance retention requires
a separate persistence contract.

The persistent connector schema and transactional
credential storage contract are documented in
[Native Platform Connector Storage](connector-storage.md).

## Administration

Connector administration will use the authenticated
RackOS management API and embedded management console.

Administrative mutations require:

- Valid persistent administrator authorization.
- Same-origin CSRF protection.
- Strict request validation.
- Applicable configuration revision enforcement.
- Transactional administrative audit recording.

Connector administration does not grant external
network permissions.

Read-only access to an external platform does not
imply unauthenticated RackOS management access.

## Appliance Lifecycle

The appliance owns connector service initialization,
execution, supervision, and shutdown.

Connector workers must complete before appliance
database resources are released.

The appliance must remain functional when no connectors
are configured.

External platform unavailability must not prevent
normal agent or native monitoring operation.

## Testing Requirements

Connector regression coverage must include:

- Strict configuration validation.
- Destination authorization.
- Protected outbound connection enforcement.
- HTTPS certificate and identity verification.
- Credential disclosure prevention.
- Redirect and proxy isolation.
- Bounded response decoding.
- Resource identity normalization.
- Partial and failed collection behavior.
- Configuration revision enforcement.
- Atomic resource snapshot publication.
- Collection scheduling and cancellation.
- Connector failure isolation.
- Authentication and administrative audit integration.
- Appliance lifecycle integration.

Automated tests must use controlled platform fixtures.

Tests must not require access to a production
Proxmox installation.

Production security restrictions must not be weakened
to accommodate automated testing.

## Out of Scope

- Dynamic third-party executable plugins.
- Public connector SDK compatibility guarantees.
- External platform mutations.
- Remote command execution.
- Automatic remediation.
- Automatic connector discovery.
- Cross-connector resource deduplication.
- Arbitrary external API request forwarding.

## Scheduled Collection Execution

The native connector collection runner executes
individual scheduled collection jobs.

A scheduled job identifies a connector and its
expected configuration revision.

Before collection begins, the runner retrieves
authoritative connector state and the corresponding
protected credential record.

Deleted connectors, disabled connectors, and
obsolete configuration revisions must not initiate
scheduled collection execution.

Collection input database transactions complete
before native collector execution begins.

The runner delegates platform-specific execution
to the native collector interface.

Returned collection results must satisfy the
authoritative connector identity and revision.

Parent cancellation prevents subsequent publication
when observed before the publication transaction.

Collection publication independently revalidates
configuration ownership within its database transaction.

Classified external collection failures are valid
collection results and may be persisted successfully.

Unexpected execution errors must not fabricate
external platform observations.

Unexpected collector errors are sanitized before
being returned to scheduler callers.

The collection runner does not independently enforce
collection frequency, global concurrency limits,
or exclusive per-connector execution ownership.

Those guarantees are the responsibility of the
collection scheduler.

## Collection Scheduler Execution

The collection scheduler operates through a
single-owner control loop.

The initial appliance-wide collection concurrency
limit is four active execution attempts.

Workers are created on demand when eligible
connectors obtain execution ownership.

The scheduler does not maintain an unbounded
pending collection queue.

Worker capacity is checked before claiming
an eligible connector.

Workers do not independently modify scheduler
state or establish subsequent collection deadlines.

Worker completion notifications identify their
original execution ownership handle.

## Configuration Reconciliation

The scheduler retrieves authoritative connector
configuration at one-second reconciliation intervals.

Configuration reconciliation continues while
collection worker capacity is exhausted.

Configuration changes cancel obsolete active
collection attempts.

The scheduler retains execution ownership until
the corresponding worker finishes.

Invalid or unavailable configuration inventory
suspends new collection dispatch and cancels
active execution attempts.

Scheduling resumes after successful authoritative
configuration reconciliation.

Unchanged configuration revisions preserve
their scheduling deadlines during reconciliation.

## Scheduler Lifecycle

Only one control loop may execute concurrently
within a scheduler instance.

Scheduler cancellation stops new dispatch,
cancels active workers, and waits for their
execution to finish.

Collection completion notifications are bounded
by the configured worker capacity.

The appliance must stop and join the scheduler
before closing its database.

Workers must honor context cancellation.

Scheduler lifecycle cancellation is not itself
an external platform collection failure.

## Scheduler Diagnostics

Unexpected execution failures produce sanitized
scheduler diagnostics.

Arbitrary collector errors, protected credential
records, and external response bodies are not
included in scheduler diagnostics.

Configuration reconciliation failures are reported
on entry into the failed state.

Successful reconciliation following failure
produces a recovery diagnostic.

Classified external collection failures remain
ordinary persistent collection outcomes.

## Scheduler Integration Testing

Scheduler integration tests exercise the production
scheduler, collection runner, connector repository,
and credential repository using temporary appliance
databases.

Controlled native collector implementations allow
collection execution and cancellation to be observed
without external platform dependencies.

Integration coverage includes:

- Scheduler startup without configured connectors.
- Connector creation during scheduler execution.
- Disabled connector execution prevention.
- Dynamic connector enablement.
- Configuration revision reconciliation.
- Cancellation of obsolete collection attempts.
- Disable and reenable execution ownership.
- Connector deletion during active collection.
- Credential replacement during active collection.
- Security-sensitive snapshot invalidation.
- Rejection of canceled successful results.
- Collection publication using replacement generations.
- Persistent encryption reservation accounting.
- Scheduler cancellation and worker completion.
- Database closure following scheduler shutdown.

Controlled collectors may deliberately delay
returning after cancellation.

The scheduler must retain exclusive execution
ownership until those collectors finish.

Canceled execution attempts must not restore
invalidated observations.

Scheduler integration tests do not require
external infrastructure or production credentials.

Appliance daemon lifecycle integration is
validated separately.

## Connector Credential Key Administration

Connector credential encryption requires an explicit
trusted local appliance administration operation.

The credential encryption key is initialized using:

```bash
rackosctl connectors init-key --confirm-offline
```

An alternative appliance data directory may be
specified using the --data-dir option or the
RACKOS_DATA_DIR environment variable.

The appliance must be stopped before executing
credential key initialization.

The command requires an existing database with
the current appliance schema version.

The command does not create or migrate databases.

On an existing appliance, database migration must
complete through normal appliance initialization
before connector key initialization is performed.

Credential encryption initialization is independent
of administrator account initialization.

The offline confirmation flag records operator
confirmation rather than acquiring an exclusive
operating system process lock.

Credential initialization must run as the appliance
service account with appropriate filesystem ownership
and data directory permissions.

The command does not output key material, credential
encryption fingerprints, or protected credential records.

Credential key initialization must only be performed
on an authoritative appliance database with a known
fresh connector credential subsystem.

The command must not be used to authorize encryption
following restoration of an uncertain historical
database backup.

Repeated initialization, missing initialized keys,
unassociated key material, and interrupted initialization
remain subject to fail-closed credential lifecycle rules.

Credential key reset, replacement, rotation, and
disaster recovery are not provided by this command.

## Persistent Native Collector Construction

Production native collectors load credential
protectors from authoritative persistent storage
during individual collection attempts.

Collector construction does not load or initialize
credential encryption key material.

Ordinary appliance operation does not require
connector credential key initialization.

Persistent key loading occurs after destination
authorization and within the collection execution
timeout.

Each eligible collection independently verifies
filesystem key security and persistent key
association.

Missing, mismatched, unsafe, or unavailable key
material prevents authenticated external collection.

Persistent key loading does not regenerate keys,
modify initialization state, or consume encryption
reservations.

Key loading failures produce sanitized credential
unavailable collection classifications.

Parent cancellation and collection deadlines take
precedence over key loading failure classifications.

Loaded credential protectors are not cached by
production collector instances.

This does not guarantee immediate erasure of all
cryptographic key material from process memory.

Existing fixed-protector construction remains
available for controlled collection testing.

Persistent key loading transactions complete before
external network execution begins.