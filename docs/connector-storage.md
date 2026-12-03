
# Native Platform Connector Storage

## Overview

RackOS persists native platform connector configuration,
credential lifecycle metadata, protected credential
records, and normalized resource observations in the
appliance SQLite database.

Credential encryption key material is stored separately
in appliance-owned filesystem storage.

## Schema Migration 015

Migration 015 establishes:

- connector_key_metadata
- connectors
- connector_credentials

The migration does not initialize encryption key
material, provision connectors, or perform external
network operations.

## Appliance Key Metadata

The connector_key_metadata table contains one appliance
credential encryption key association.

The singleton identifier is one.

Persistent metadata contains:

- A nonzero 32-byte SHA-256 key fingerprint.
- A nonnegative encryption reservation count.

The initial maximum encryption reservation count
is 1048576.

Database triggers prohibit ordinary metadata replacement,
fingerprint changes, counter decreases, and metadata
deletion.

The raw encryption key is never stored in SQLite.

Database constraints do not independently enforce
durable reservation ownership or prevent restoration
of older database state.

## Connector Configuration

The connectors table contains authoritative connector
configuration and credential lifecycle state.

Connector identities use canonical UUID version 4
representations.

Configuration revisions and credential generations
are independent signed 64-bit integer counters.

The credential_generation column retains the highest
committed credential generation.

The nullable active_credential_generation column
identifies the currently provisioned credential record.

A null active credential generation represents an
unprovisioned connector.

A nonnull active credential generation must be positive
and equal to the highest committed credential generation.

An enabled connector must possess an active credential
generation.

Connector identities, connector types, and creation
timestamps are immutable under ordinary updates.

Revision and generation counters must not decrease.

Timestamps use Unix milliseconds.

Collection interval and timeout values use whole seconds.

## Protected Credential Records

The connector_credentials table stores at most one
active protected credential record per connector.

Protected records contain:

- Connector identity.
- Credential generation.
- Appliance key association.
- Certificate trust mode.
- Optional public CA certificate bundle.
- Authenticated encrypted credential envelope.

System trust uses a null CA bundle.

Custom trust requires a nonempty bounded binary CA bundle.

The maximum CA bundle size is 262144 bytes.

Version-one encrypted envelopes have a minimum size
of 30 bytes and a maximum size of 4125 bytes.

The first envelope byte identifies the supported
credential envelope version.

## Transactional Credential Association

Connector configuration and protected credential records
use bidirectional deferred foreign key constraints.

At transaction commit:

- A provisioned connector must have its corresponding
  protected credential record.
- An unprovisioned connector must not have an active
  protected credential record.
- The protected record generation must match the
  connector's active credential generation.
- Protected credential records must reference existing
  appliance key metadata.

Credential replacement must update connector security
state and protected credential material atomically.

Credential removal must disable the connector, clear
the active credential generation, remove the protected
record, and retain the highest committed generation.

Connector deletion cascades to its protected credential
record.

Credential deletion and connector deletion do not reset
appliance encryption usage accounting.

## Validation Boundaries

Database constraints provide defense in depth.

Application repositories remain responsible for:

- Canonical connector configuration validation.
- Administrative authorization.
- Exact optimistic revision enforcement.
- Credential mutation policy enforcement.
- Durable encryption reservations before encryption.
- Key fingerprint verification.
- Certificate trust validation.
- Authenticated encrypted envelope validation.
- Consistent credential retrieval.

Database migration does not establish authorization
to initialize encryption key material.

Deleting a protected record does not guarantee secure
physical erasure from database pages, WAL files, or
historical backups.


## Schema Migration 016

Migration 016 establishes:

- connector_collection_results
- connector_resource_snapshots
- connector_resources

Collection history and retained resource observations
are stored independently.

A failed collection must not replace the retained
successful resource snapshot.

## Schema Migration 017

Migration 017 establishes the permanent
connector_key_initialization marker.

The marker records whether credential encryption
key initialization has previously begun.

Existing key metadata or credential generation
history prevents treatment of the subsystem as
a fresh installation.

## Persistent Key Initialization

Key initialization requires an explicit trusted
appliance initialization operation.

Initialization proceeds in the following order:

1. Validate persistent key lifecycle state.
2. Verify that filesystem key storage is absent.
3. Durably commit the initialization marker.
4. Generate and securely publish filesystem key material.
5. Verify the published key fingerprint.
6. Durably commit the persistent key association.

Interrupted initialization must fail closed.

The initialization marker must not be reset
following an unsuccessful initialization attempt.

Existing unassociated key material must not be
automatically adopted.

Missing or mismatched key material must not
trigger automatic key regeneration.

## SQLite Durability

Credential initialization and encryption accounting
require WAL journaling, FULL or stronger synchronous
operation, and enabled foreign key enforcement.

Durability settings are verified on the actual
database transaction connection.

## Durable Encryption Reservations

Each credential encryption operation requires a
durably committed encryption reservation before
authenticated encryption begins.

Encryption reservations are never refunded.

An unsuccessful encryption operation may consume
a reservation.

An ambiguous reservation commit must not authorize
encryption.

The reservation counter must not decrease or exceed
the configured encryption usage budget.

Loading a credential protector for decryption does
not consume an encryption reservation.

Encryption budget exhaustion prevents new encryption
operations but permits authenticated decryption of
existing protected records.

## Recovery Boundaries

Persistent key initialization and encryption accounting
do not independently prevent database rollback through
restoration of historical backups.

Restoring an older database alongside an existing key
must not authorize new encryption unless the encryption
usage high-water mark can be established safely.

Automatic key replacement, key rotation, and destructive
key reset are not implemented by this repository.

## Collection Result History

Collection history records contain:

- Appliance-assigned publication sequence.
- Connector identity.
- Connector configuration revision.
- Collection start timestamp.
- Collection completion timestamp.
- Monotonic execution duration.
- Collection classification.
- Optional successful resource count.

Publication sequences are automatically increasing
signed 64-bit integer identifiers.

History ordering uses publication sequence rather than
depending exclusively on wall-clock timestamps.

Timestamps and execution duration use milliseconds.

Successful results contain a resource count between
zero and 4096.

Failed results contain a null resource count.

A failed result with a zero resource count is invalid.

Canceled collections do not produce persistent results.

Raw external API responses, credentials, authorization
headers, and external diagnostic messages are not stored.

## Retained Resource Snapshots

Each connector may have at most one retained successful
resource snapshot.

A snapshot references its originating successful
collection history record.

The snapshot connector identity must agree with the
collection result connector identity.

Failed collection results cannot become the source of
successful resource snapshots.

An absent snapshot is distinct from a successful
snapshot containing zero resources.

The originating collection result provides the
snapshot revision and observation timestamps.

## Normalized Resource Storage

Resource identity is scoped to connector identity,
resource kind, and external resource identifier.

Every resource row references its originating
snapshot publication sequence.

Resource rows from different snapshots must not be
mixed into the same retained resource collection.

Optional measurements use null database values to
represent unavailable observations.

Explicit zero measurements remain distinct from
unavailable measurements.

Integer byte measurements retain signed 64-bit
integer precision.

Resource operational states must be compatible with
their corresponding resource kinds.

Storage observations cannot contain CPU, memory,
or uptime measurements.

Node associations do not require a corresponding
visible node resource.

## Atomic Snapshot Replacement

Successful publication must atomically:

1. Revalidate connector publication ownership.
2. Insert the successful collection history record.
3. Remove the previously retained snapshot.
4. Establish the replacement snapshot reference.
5. Persist all normalized resource observations.
6. Enforce resource count consistency.
7. Apply collection history retention.
8. Commit the complete transaction.

Deleting a snapshot cascades to its resource rows.

Any insertion failure or transaction rollback must
preserve the previously committed snapshot.

Failed collection publication records the classified
failure without replacing the retained snapshot.

## Collection History Retention

The initial repository retention target is 128
collection history records per connector.

The retained successful snapshot pins its originating
collection history record.

History pruning must preserve that referenced record,
even when subsequent failures extend beyond the normal
history retention window.

The pinned record counts toward the retention limit.

When a snapshot is replaced or removed, its previous
history record becomes eligible for pruning.

The schema prevents deletion of history referenced by
the retained successful snapshot.

The repository enforces the history count limit.

## Observation Freshness

Connector collection availability and individual
resource operational state are independent.

Previously observed resource states must not be
interpreted as current observations following a
collection failure.

The retained snapshot carries its originating
collection revision and observation timestamps.

Freshness is derived from authoritative configuration,
collection history, snapshot metadata, and time.

Freshness is not stored as a static resource flag.

Ordinary connector configuration changes may retain
the previous successful resource snapshot.

Credential replacement, credential removal, destination
changes, and certificate trust changes invalidate the
active resource snapshot.

Security-sensitive mutations and snapshot invalidation
must occur within the same transaction.

Previously authorized resource observations must not
be presented as the resource visibility of replacement
credentials.

## Connector Deletion

Deleting a connector cascades to:

- Protected credential records.
- Collection result history.
- Retained resource snapshot metadata.
- Normalized resource observations.

Connector deletion does not reset appliance key
encryption usage accounting.

## Collection Persistence Boundaries

Database constraints provide structural integrity.

The repository remains responsible for:

- Shared collection result validation.
- Current connector revision ownership.
- Enabled connector enforcement.
- Exact resource count consistency.
- Complete atomic publication.
- History retention.
- Security-sensitive snapshot invalidation.
- Consistent resource and collection metadata reads.

The schema alone does not establish scheduler
publication authorization.

## Connector Configuration Repository

The connector repository provides trusted internal
access to persistent connector configuration.

The initial appliance capacity is 32 configured
connectors.

Capacity enforcement occurs within the transactional
connector insertion statement.

New connectors receive:

- An appliance-generated UUID version 4 identity.
- Configuration revision one.
- Credential generation zero.
- Disabled execution state.
- Unprovisioned credential state.
- Identical creation and update timestamps.

Connector creation does not initialize encryption
key material or provision credentials.

Connector creation does not initiate external
network operations.

Configuration retrieval and listing expose validated
configuration and credential provisioning metadata.

Protected credential envelopes are not retrieved
by ordinary configuration queries.

Connector listing uses deterministic creation
timestamp and connector identity ordering.

Persisted configuration is validated against the
shared connector and credential lifecycle models.

Invalid persisted configuration must not produce
a partially successful connector listing.

Transaction-level repository operations support
future authenticated administration workflows.

The repository does not independently authenticate
management callers or authorize outbound destinations.

## Consistent Collection Input

The connector repository retrieves authoritative
connector state and its associated protected
credential record within one database transaction.

Credential provisioning state, connector identity,
and credential generation must agree with the
retrieved protected record.

An unprovisioned connector returns no protected
credential record.

Protected credential records are validated for
structural storage consistency before retrieval.

Cryptographic authentication and certificate
validation remain the responsibility of the
credential protector.

Collection input transactions complete before
external network operations begin.

Protected credential material is not exposed
through ordinary connector configuration queries.

## Ordinary Configuration Mutations

The repository applies configuration mutations
through the shared connector lifecycle planner.

Supported ordinary mutations include configuration
updates, enabling, and disabling.

Every mutation requires an expected configuration
revision.

Changed configurations advance their revision
exactly once.

No-op mutations preserve the existing revision
and update timestamp.

Revision ownership is checked within the
transactional configuration update statement.

Ordinary configuration mutations preserve existing
credential records and credential generation history.

Unprovisioned connectors may change their
destination configuration without replacing
credential material.

Provisioned connectors require credential replacement
when security-sensitive configuration changes.

Enabling requires provisioned credentials but does
not independently establish external connectivity,
credential validity, or external authorization.

Disabling preserves protected credentials.

Ordinary configuration mutations preserve retained
resource snapshots.

Credential replacement and removal require dedicated
transactional mutation workflows.

Transaction-level configuration operations support
future session-authorized administrative operations
and atomic audit event recording.

## Transactional Credential Replacement

Credential replacement consists of two independent
transactional stages.

The preparation stage validates the expected connector
revision and plans the credential lifecycle transition.

The persistent encryption reservation is committed
before credential encryption.

The resulting protected record is bound to the
replacement connector security configuration and
its new credential generation.

The configuration transaction revalidates authoritative
connector state before accepting the prepared replacement.

Obsolete prepared replacements must not overwrite
newer connector configuration.

Successful replacement atomically:

- Advances the connector configuration revision.
- Advances the credential generation.
- Disables the connector.
- Persists replacement security configuration.
- Replaces the active protected credential record.
- Invalidates the retained resource snapshot.

Historical collection metadata remains available.

A failed configuration transaction preserves the
previous configuration, credential record, and
resource snapshot.

The encryption reservation remains consumed even
when the prepared replacement is discarded.

Prepared replacements do not retain plaintext
credential material.

Platform-specific credential encoding validation
remains the responsibility of the trusted caller.

## Transactional Credential Removal

Credential removal atomically disables the connector,
clears its active credential generation, removes the
protected credential record, and invalidates its
retained resource snapshot.

The highest committed credential generation is retained.

Removing already absent credentials is a no-op.

Credential removal does not require decrypting the
existing protected credential record.

Credential removal remains available when encryption
key material is unavailable.

## Connector Repository Deletion

Connector deletion requires the expected current
configuration revision.

Deleting a connector cascades to its protected
credentials, collection history, retained snapshot,
and normalized resource observations.

Deletion does not modify the appliance key fingerprint,
initialization marker, or encryption reservation count.

Repository deletion does not guarantee physical
erasure of historical encrypted database contents.

## Administrative Transaction Boundaries

Credential encryption preparation occurs outside
the final configuration transaction.

Transaction-level replacement, removal, and deletion
operations support future session-authorized
administrative workflows.

Administrative authorization and audit event recording
must be enforced by the management service.

Repository operations do not independently authorize
management callers.

## Collection Publication Repository

The connector repository accepts validated collection
results from trusted native platform collectors.

Publication occurs within one database transaction.

Before accepting a result, the repository verifies:

- The connector still exists.
- The connector remains enabled.
- The collection revision matches current configuration.
- Collection began no earlier than the current
  configuration update timestamp.
- The collection satisfies shared result validation.
- The observation is newer than the latest published
  observation for the same connector revision.

Obsolete observations do not create collection history
or replace retained resource snapshots.

Duplicate collection start timestamps within the
same revision are rejected.

Publication sequence remains the authoritative ordering
of committed collection history.

## Successful Collection Publication

A successful publication atomically inserts collection
history, replaces the retained snapshot, persists all
normalized resources, verifies resource count consistency,
and applies history retention.

Successful empty collections replace previous snapshots
with a valid empty snapshot.

Optional resource measurements preserve the distinction
between missing values and explicit zero values.

Integer byte measurements retain exact signed 64-bit
integer precision.

## Failed Collection Publication

A classified collection failure creates a history
record without replacing the retained resource snapshot.

Failed observations do not contain resource counts.

A connector that has never successfully collected
does not acquire a resource snapshot through failure.

## Transactional Publication Failure

Any database operation failure before commit requires
rollback of the complete publication transaction.

Previously committed collection history and retained
resource snapshots remain unchanged after rollback.

An ambiguous commit outcome must not be interpreted
as proof that publication failed.

## Bounded Collection History

The repository retains at most 128 collection history
records per connector.

The successful result referenced by the retained
snapshot is protected from pruning.

That pinned result counts toward the history limit.

Remaining history capacity is allocated to the newest
unreferenced collection results.

History pruning is scoped to the publishing connector
and occurs within the publication transaction.

## Publication Ownership Boundaries

Revision validation prevents obsolete configurations
from publishing collection results.

Publication does not independently establish exclusive
scheduler execution ownership.

The scheduler remains responsible for preventing
overlapping collections and coordinating cancellation
with configuration lifecycle changes.

## Connector Observation Read Model

The connector observation repository combines:

- Authoritative connector configuration.
- Credential provisioning metadata.
- Latest collection result metadata.
- Retained successful snapshot metadata.
- Normalized resource observations.
- Derived connector availability.
- Derived snapshot freshness.

Configuration, collection history, snapshot metadata,
and normalized resources are retrieved from one
consistent database transaction.

Observation queries do not retrieve protected
credential material.

The latest collection result and retained successful
snapshot may originate from different collections.

The latest collection result may belong to an older
configuration revision.

## Collection History Queries

Collection history is returned in descending
publication sequence order.

Collection history queries are bounded by the
repository retention limit.

Historical collection metadata does not include
historical resource payloads.

Successful collection summaries retain their original
resource counts.

Failed collection summaries contain no resource count.

An existing connector without history returns an
empty nonnull history collection.

## Retained Resource Queries

Resource queries preserve the distinction between
an absent snapshot and a successful empty snapshot.

Retained resource rows are returned in deterministic
resource kind and external identity order.

Every resource must belong to the retained snapshot
publication sequence.

The number of retrieved resources must equal the
originating collection resource count.

Persisted measurements and resource identities must
pass shared resource validation.

Invalid stored observations must not produce
partially successful resource query results.

## Connector Availability

Connector availability describes the latest known
collection outcome for current configuration.

Disabled connectors have disabled availability.

Enabled connectors without a collection result for
their current revision have unknown availability.

A successful current-revision collection establishes
available status.

A failed current-revision collection establishes
unavailable status.

Historical collection results do not independently
establish current configuration availability.

Availability does not independently guarantee
observation freshness.

## Snapshot Freshness

Snapshot freshness is derived rather than persisted.

Supported freshness states are:

- none: No retained successful snapshot.
- inactive: Retained snapshot for a disabled connector.
- stale: Retained observation is no longer current.
- fresh: Recent successful current-revision observation.

A retained snapshot is stale when:

- Its originating configuration revision differs
  from current configuration.
- A subsequent collection has failed.
- Its completion timestamp is in the future.
- Its age exceeds the configured collection interval
  plus the configured collection timeout.

Observation freshness does not modify the previously
reported operational state of individual resources.

Security-sensitive configuration mutations invalidate
the retained snapshot rather than merely marking it stale.

The observation read model does not claim that reported
external platform measurements were sampled at the
same instant as collection completion.

## Persistence Integration Testing

Connector persistence integration tests exercise
the complete native Proxmox collection lifecycle
using temporary appliance databases.

Integration coverage includes:

- Persistent encryption key initialization.
- Connector configuration creation.
- Platform-specific credential encoding.
- Durable credential encryption reservations.
- Protected credential persistence.
- Connector enablement.
- Consistent collection input retrieval.
- Credential authentication and decoding.
- Typed platform response decoding.
- Resource normalization.
- Atomic collection publication.
- Persistent observation retrieval.
- Database close and reopen.
- Collection execution after restart.
- Retention of successful observations during failure.
- Replacement with successful empty observations.
- Credential replacement and snapshot invalidation.
- Rejection of obsolete collection publications.

Integration tests use actual SQLite transactions
and authenticated credential encryption.

External HTTPS responses are simulated through
controlled test transport dependencies.

These tests do not require a running Proxmox
installation or production API credentials.

Ordinary collection execution and credential
decryption must not consume encryption reservations.

The persistence integration tests do not establish
live external platform interoperability.