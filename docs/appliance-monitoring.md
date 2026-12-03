# Appliance-Native Monitoring

Status: Monitoring foundation, network executors,
scheduler, appliance lifecycle integration, authenticated
management API, administrative audit integration, and
web console integration implemented.

## Implementation Status

The appliance-native monitoring foundation, network
executors, bounded scheduler, and production monitoring
service are implemented.

The appliance daemon automatically starts the monitoring
service after successful initialization.

Outbound network access remains denied unless explicitly
permitted through local appliance configuration.

Implemented components include:

- Database migration 013 and monitoring persistence.
- Health-check configuration models and validation.
- Outbound destination policy validation.
- Monitoring configuration repository operations.
- Configuration revision enforcement.
- Transactional execution result publication.
- Bounded execution result history.
- Execution result retrieval.
- Effective health-state calculation.
- Repository, policy, validation, and health-state tests.
- TCP health-check execution.
- HTTP and HTTPS health-check execution.
- Runtime scheduling and concurrency management.
- Protected outbound network connections.
- Verified TLS certificate and server identity validation.
- Bounded HTTP response handling.
- Monotonic execution scheduling.
- Global and per-check execution concurrency enforcement.
- Automatic transactional result publication.
- Configuration reconciliation and obsolete execution cancellation.
- Coordinated scheduler shutdown and restart.
- Sanitized scheduler failure diagnostics.
- Scheduler and network executor integration tests.
- Production monitoring service construction.
- Environment-based destination network configuration.
- Strict appliance startup configuration validation.
- Automatic monitoring service startup.
- Appliance monitoring lifecycle supervision.
- Coordinated monitoring and appliance shutdown.
- Monitoring persistence across appliance restarts.
- Production service and daemon integration tests.
- Authenticated monitoring status and configuration retrieval.
- Paginated execution history retrieval.
- Strict administrative mutation request validation.
- Administrator-authorized monitoring configuration creation.
- Revision-matched configuration replacement.
- Explicit monitoring enable and disable operations.
- Administrative monitoring deletion.
- Persistent session authorization within mutation transactions.
- Transactional administrative audit recording.
- Database migration 014 for monitoring audit targets.
- Canonical management path enforcement.
- Concurrent administrative mutation verification.
- Atomic mutation and audit rollback verification.
- Production management API and scheduler integration tests.
- Shared frontend monitoring API models and client operations.
- Strict frontend monitoring request and response validation.
- Monitoring collection, detail, and history query hooks.
- Session-scoped monitoring mutation coordination.
- Authoritative monitoring mutation recovery.
- Monitoring overview and health visualization.
- Individual monitoring configuration and execution details.
- Paginated execution history visualization.
- Protocol-aware monitoring configuration creation and editing.
- Revision-bound administrative configuration updates.
- Explicit monitoring lifecycle confirmations.
- Uncertain creation review enforcement.
- Monitoring authentication and session isolation tests.
- Integrated HTTPS monitoring browser tests.

The remaining sections describe the implementation contract
for the completed appliance-native monitoring subsystem.

Requirements documented here do not imply that every
described capability is currently available at runtime.

## Overview

RackOS provides independent infrastructure monitoring
through appliance-executed health checks.

Health checks do not require an installed or registered
RackOS agent.

Appliance-native monitoring complements existing agent
telemetry rather than replacing it.

Monitoring operations originate from the appliance.

## Design Objectives

- Monitor infrastructure independently of installed agents.
- Detect service and network availability failures.
- Isolate individual health-check failures.
- Bound execution time and resource consumption.
- Persist recent health-check results.
- Provide authenticated administrative configuration.
- Prevent unrestricted outbound network access.
- Preserve existing agent and appliance compatibility.

## Monitoring Identity

Each health check has an independent UUID version 4
identity.

A health check does not require an associated registered
device identity.

Health checks may eventually be associated with a shared
infrastructure asset model.

Target addresses are not trusted infrastructure identities.

## Initial Check Types

| Type | Purpose |
| --- | --- |
| tcp | Verify successful TCP connection establishment |
| http | Verify a successful HTTP response |
| https | Verify a successful HTTP response over verified TLS |

Check execution must not modify remote configuration.

HTTP monitoring uses GET requests to explicitly approved
health endpoints.

Administrators must only configure endpoints intended
for safe, repeated monitoring requests.

## Health Check Configuration

Each check contains:

- Unique check identity.
- Configuration revision.
- Display name.
- Check type.
- Target IPv4 address.
- Target TCP port.
- Optional HTTP request path.
- Optional HTTPS server identity.
- Execution interval.
- Execution timeout.
- Enabled status.
- Creation timestamp.
- Modification timestamp.

Configuration revisions prevent stale execution results
from modifying the health state of changed checks.

Display names and request paths must be bounded and
validated.

Unknown check types and unsupported configuration
combinations must be rejected.

## Execution Limits

| Setting | Initial value |
| --- | --- |
| Default interval | 60 seconds |
| Minimum interval | 30 seconds |
| Maximum interval | 86400 seconds |
| Default timeout | 5 seconds |
| Minimum timeout | 1 second |
| Maximum timeout | 10 seconds |
| Maximum configured checks | 128 |
| Maximum concurrent executions | 8 |
| Concurrent executions per check | 1 |
| Maximum retained results per check | 1024 |

Execution timeout must be shorter than the check interval.

These limits are enforced by the appliance rather than
trusted to frontend validation.

Changes to these limits require explicit review.

## Outbound Network Policy

Monitoring is restricted to explicitly permitted private
IPv4 network ranges in the initial implementation.

The appliance operator configures permitted destination
CIDRs through local appliance configuration.

An absent or empty permitted network configuration
denies outbound monitoring connections.

Permitted CIDRs must be contained within RFC 1918
private IPv4 address ranges.

The following destinations are prohibited:

- Loopback addresses.
- Unspecified addresses.
- Link-local addresses.
- Multicast addresses.
- Broadcast addresses.
- Publicly routable addresses.
- Appliance-owned local interface addresses.

Destination policy is enforced before every execution
and at the outbound connection boundary.

A previously valid health-check configuration does not
override a subsequently restricted network policy.

Policy-denied checks do not initiate network connections.

The initial implementation accepts canonical IPv4
literals rather than arbitrary DNS destinations.

IPv6 targets, DNS resolution, and automatic network
discovery require separate implementation contracts.

Application-level destination restrictions supplement,
but do not replace, operating system network isolation,
firewall rules, and trusted routing configuration.

Native monitoring and platform connectors share
the internal outbound destination authorization
implementation.

Each subsystem maintains an independent destination
network policy.

Permitting a destination for native health checks
does not authorize credential-bearing connector
access to that destination.

The native monitoring destination configuration
and security contract remain unchanged.

Protected TCP connection establishment also uses
the shared outbound implementation.

Native monitoring preserves its existing connection
timeout, cancellation behavior, connection ownership,
and error classification contracts.

The shared implementation does not change monitoring
execution or destination authorization semantics.

### Appliance Network Configuration

Permitted monitoring destination networks are configured
through the following appliance environment variable:

| Variable | Default |
| --- | --- |
| RACKOS_MONITORING_ALLOWED_NETWORKS | Empty |

An absent or explicitly empty environment variable
constructs an empty destination policy.

An empty destination policy denies all outbound
monitoring connections.

Multiple permitted networks are provided as a
comma-separated list of canonical RFC 1918 IPv4
CIDRs.

For example:

```bash
RACKOS_MONITORING_ALLOWED_NETWORKS=192.168.1.0/24,10.10.20.0/24 \
  ./bin/rackosd
```

Configuration accepts a maximum of 64 permitted
network prefixes.

Whitespace, empty list entries, trailing separators,
noncanonical prefixes, duplicate prefixes, overlapping
networks, nonprivate networks, and IPv6 prefixes
are rejected.

Configuration values are not automatically corrected
or normalized.

Invalid network configuration prevents appliance
startup before database initialization.

Validation applies to both environment-loaded and
programmatically constructed appliance configurations.

Configuration errors identify the environment variable
without exposing its supplied value.

The destination policy is immutable for the lifetime
of the monitoring service.

Changing permitted networks requires restarting the
appliance with the updated configuration.

The monitoring scheduler remains operational with
an empty destination policy.

Enabled checks rejected by the policy produce
policy-denied execution results and unknown health
without initiating outbound network connections.

Configuring permitted networks does not create
monitoring checks or initiate automatic discovery.

Operators must explicitly authorize only the
destination networks intended for monitoring.


### Configuration Validation

New health-check configurations default to disabled.

Display names are limited to 128 UTF-8 bytes.
Control characters and Unicode formatting characters
are rejected.

HTTP paths are limited to 1024 bytes and use a
restricted origin-relative path syntax.

Percent encoding, traversal segments, duplicate path
separators, query strings, and fragments are rejected.

HTTPS server names use canonical lowercase ASCII
DNS names with a maximum length of 253 bytes.

Execution intervals and timeouts use whole-second
precision.

### Destination Policy Implementation

The maximum permitted network count is 64.

Network prefixes must use canonical IPv4 CIDR notation.
Noncanonical, duplicate, overlapping, and nonprivate
network prefixes are rejected.

The destination policy is immutable after construction.
An empty policy denies all destinations.

Appliance interface addresses and network masks are
retrieved independently for every authorization.

Unavailable or invalid interface information prevents
outbound monitoring connections.

Network and broadcast addresses are rejected when
identified through permitted CIDRs or local interface
subnet masks.

IPv4 point-to-point /31 networks and /32 host routes
are supported.

The policy cannot infer every remote network boundary.
Operators must configure permitted networks accurately
and must not explicitly authorize remote broadcast
destinations.

Operating system routing and firewall controls remain
necessary security boundaries.

### Shared Network Connection Boundary

Monitoring executors share an internal protected
network dialer.

The dialer accepts typed IPv4 address and port values
rather than arbitrary hostnames or URL strings.

Destination authorization is repeated immediately
before each outbound connection attempt.

The underlying network dialer uses explicit IPv4
TCP connections to canonical IP literals.

DNS resolution and IPv6 fallback are not used.

Connection attempts have a maximum timeout of
10 seconds and preserve earlier caller deadlines.

Connections returned alongside failures or observed
cancellation are closed before returning.

Successful connection ownership transfers to the
calling executor.

Network errors are normalized into bounded diagnostic
categories without exposing raw operating system errors.

Local resource exhaustion and unexpected connection
failures are classified as internal monitoring failures.

Executor cancellation must not establish an unhealthy
target state.

The connection timeout does not independently bound
subsequent application protocol operations.

Executors remain responsible for complete execution
deadlines and connection cleanup.

## TCP Monitoring

TCP checks attempt to establish a connection to the
configured destination and port.

Successful connection establishment produces a
successful check result.

The connection is closed immediately after verification.

TCP checks do not send application payloads or retrieve
service banners.

Connection refusal, timeout, and network failure are
represented through bounded result classifications.

### TCP Executor Implementation

The network executor validates check configuration,
identity, revision, enabled status, and timestamps
before initiating network operations.

All TCP connections use the shared protected dialer.

Successful connection establishment is sufficient
to establish TCP connectivity.

Connections are closed immediately without sending
application payloads or retrieving service banners.

Execution results use appliance-generated UUID version
4 identities.

Wall-clock execution timestamps are normalized to UTC
with millisecond precision.

Elapsed execution duration is measured using the Go
monotonic clock.

Reversed execution timestamps and configurations dated
after the current appliance time are rejected.

The configured execution timeout may produce a
classified timeout result.

Parent context cancellation or expiration prevents
an execution result from being returned.

Local resource failures and unavailable interface
information produce internal failure classifications.

Destination authorization failures produce policy
denial classifications.

The executor does not modify configuration or persist
execution results.

TCP connectivity does not establish application
protocol health or overall host availability.

## HTTP and HTTPS Monitoring

HTTP checks construct requests from validated structured
configuration rather than accepting arbitrary URLs.

HTTP request paths must be origin-relative and bounded.

User information, fragments, query strings, arbitrary
request headers, and request bodies are not supported.

HTTP monitoring does not follow redirects.

Environment-configured HTTP proxies are not used.

HTTP responses with status codes from 200 through 299
produce successful results.

Other HTTP response statuses produce unsuccessful results.

Response headers are bounded.

Response bodies are not retained, logged, or exposed
through the management API.

HTTPS checks require certificate chain and server identity
verification.

The initial minimum outbound TLS version is TLS 1.2.

Management and agent transport TLS requirements remain
unchanged.

An explicitly configured HTTPS server name may establish
the TLS verification identity without changing the
approved connection destination.

The HTTP authority must correspond to the configured
target identity and port.

The executor connects directly to the approved IP address.

Hostname configuration must not trigger DNS resolution
or allow destination policy bypass.

Certificate verification cannot be disabled.

Custom certificate trust configuration is deferred.

### HTTP Executor Implementation

HTTP monitoring uses a dedicated Go HTTP transport
for each execution.

Requests use structured configuration and an explicit
IPv4 destination and TCP port.

The executor performs a single HTTP exchange using
the transport RoundTrip operation.

Redirect destinations are neither followed nor used
to establish additional connections.

The transport verifies its requested destination
against the configured monitoring target.

All outbound connections use the shared protected dialer.

Repeated connection attempts within an execution
are rejected.

Environment-configured proxies, persistent connection
reuse, automatic compression, and cookie storage
are not used.

Response headers are limited to 16384 bytes.

Successful response headers are sufficient to establish
HTTP health.

Response bodies are closed without deliberate
application-level consumption or retention.

The configured execution deadline applies to connection
establishment and the HTTP request and response exchange.

Known network failures retain their bounded diagnostic
classifications.

Unrecognized protocol errors are conservatively
classified as internal monitoring failures.

Parent context cancellation prevents publication of
an execution result.

### HTTPS Executor Implementation

HTTPS monitoring shares the existing HTTP execution
and response status evaluation implementation.

TLS connection establishment uses the same protected
network dialer as TCP and HTTP monitoring.

The TLS verification identity is independent of the
authorized network connection destination.

When no TLS server name is configured, certificate
verification uses the configured IPv4 address.

When a TLS server name is configured, certificate
verification, SNI, and HTTP authority use that name.

The configured server name does not trigger DNS
resolution or change the connection destination.

Production certificate verification uses the operating
system trust store.

Certificate verification bypasses are not supported.

Outbound monitoring requires TLS 1.2 or newer.

Existing management and agent transport security
requirements remain unchanged.

HTTP/2 and HTTP/3 are not supported by the initial
HTTPS monitoring implementation.

The TLS handshake and subsequent HTTP exchange remain
subject to the configured execution deadline.

HTTP requests are transmitted only after successful
TLS verification.

Certificate chain, expiration, and identity verification
failures produce TLS verification failure classifications.

An unavailable local system trust store produces an
internal monitoring failure classification.

Raw TLS errors and certificate diagnostics are not
exposed through execution results.

Temporary certificate authorities may be used through
private test-only configuration paths.

Custom production certificate trust configuration
remains outside the initial implementation scope.

### HTTP and HTTPS Connection Ownership

Destination authorization and TCP connection
establishment complete synchronously before the
HTTP transport is invoked.

HTTPS certificate verification also completes
before the transport is invoked.

The executor retains ownership of the underlying
network connection throughout execution.

The dedicated HTTP transport can claim an existing
connection exactly once.

The transport cannot independently initiate network
connections, resolve destination hostnames, or
select alternate destinations.

Plain HTTP and HTTPS use separate connection claim
callbacks. Protocol fallback is prohibited.

Cancellation releases the underlying connection.

The connection deadline covers the remaining TLS
and HTTP protocol operations.

Underlying connections are closed before response
body cleanup.

HTTP protocol upgrades are not followed or retained.

Local interface enumeration remains synchronous.
It cannot independently be interrupted through a
Go context.

An interface lookup exceeding the execution deadline
must not initiate a subsequent connection or establish
a target timeout result.

The scheduler must account for an execution until
its synchronous executor call has returned.

## Execution Results

Each completed execution records:

- Unique result identity.
- Health check identity.
- Configuration revision.
- Execution start timestamp.
- Execution completion timestamp.
- Monotonic elapsed duration.
- Result classification.
- Optional HTTP response status.
- Bounded nonsecret diagnostic classification.

Result classifications distinguish:

- Successful execution.
- Connection refusal.
- Execution timeout.
- Network failure.
- HTTP status failure.
- TLS verification failure.
- Destination policy rejection.
- Internal execution failure.

Diagnostic information must not contain response bodies,
authorization headers, credentials, or raw operating
system error strings.

## Effective Health State

| State | Meaning |
| --- | --- |
| unknown | No current trustworthy execution result |
| healthy | Current execution result succeeded |
| unhealthy | Current execution result detected target failure |
| disabled | Check execution is administratively disabled |

A newly created check begins in the unknown state.

Internal monitoring failures and destination policy
rejections must not be reported as target failures.

A check becomes unknown when its latest applicable
result is no longer sufficiently recent.

The initial freshness threshold is twice the configured
interval plus the execution timeout.

Future-dated results must not establish current health
following appliance clock rollback.

Configuration changes invalidate earlier effective
health state.

Historical results remain associated with the original
configuration revision.

Disabling a check prevents future scheduled execution
and exposes the disabled state.

Re-enabling a check requires a fresh execution before
current health is established.

## Scheduler

The appliance operates a single bounded monitoring
scheduler.

The scheduler executes only enabled and valid checks.

Concurrent execution is bounded globally and per check.

A check cannot overlap its previous execution.

Scheduling must not accumulate an unbounded queue.

Missed execution intervals are skipped rather than
replayed after delay or appliance restart.

Checks receive bounded execution contexts.

Timeout and cancellation propagate to outbound network
operations.

Database operations must not hold transactions open
while network checks are executing.

Scheduler shutdown prevents new execution and cancels
outstanding operations.

The scheduler must integrate with the existing appliance
shutdown lifecycle.

### Scheduler State and Configuration Reconciliation

The scheduler maintains separate configuration and
active execution records.

Configuration state contains the current check identity,
revision, settings, and next execution eligibility time.

Active execution records retain the configuration
snapshot used to initiate the execution.

All scheduler state transitions are owned by a single
scheduler event loop.

The scheduler reconciles persisted configuration at
one-second intervals.

New and revised enabled checks become immediately
eligible for execution.

Unchanged configurations preserve their existing
execution eligibility times.

Disabled configurations have no execution eligibility.

Configuration snapshots are validated in their entirety
before replacing existing scheduler configuration.

Duplicate identities, invalid configurations, revision
regressions, and configuration changes without revision
advancement invalidate the snapshot.

Invalid snapshots and repository read failures suspend
new execution dispatch and request cancellation of
outstanding executions.

Deleted, disabled, and revised checks require
cancellation of obsolete executions.

Requesting cancellation does not release execution
capacity.

Active execution records remain outstanding until
their corresponding workers have completed.

Repeated reconciliation does not issue duplicate
cancellation requests.

Successful configuration reconciliation restores
dispatch eligibility without reversing outstanding
cancellation decisions.

The scheduler state model does not independently
perform network operations or database mutations.

### Scheduling and Execution Slot Reservation

The scheduler retains a single execution eligibility
time for each enabled configuration.

Scheduling deadlines preserve the monotonic component
of the Go system clock.

Eligible checks are selected in ascending due-time
order.

Equal due times are ordered by check identity.

Execution capacity is reserved before worker dispatch.

A maximum of eight execution reservations may be
outstanding simultaneously.

Each check identity may have only one outstanding
execution, regardless of configuration revision.

The next execution interval begins at the actual
dispatch reservation time.

Checks waiting for available capacity retain their
existing eligibility time.

Missed execution intervals do not accumulate queued
execution requests.

If an execution outlives its next scheduling interval,
the next interval begins at execution completion.

Each execution reservation receives a unique
scheduler-local execution token.

Completion notifications must identify both the check
identity and its execution token.

Duplicate, stale, and mismatched completion
notifications do not release execution capacity.

Execution token exhaustion prevents additional
reservations.

Cancellation does not release an execution slot.

Completion of an obsolete execution does not modify
the scheduling state of a newer configuration revision.

Completion does not restore deleted or disabled
configurations.

When no execution capacity is available, the scheduler
does not request an additional dispatch timer.

Suspended scheduling prevents new reservations but
continues accepting valid execution completions.

### Scheduler Event Loop and Concurrent Workers

A single event loop owns configuration reconciliation,
execution reservation, cancellation decisions, and
completion processing.

Only one event loop may operate per scheduler instance.

Configuration reconciliation occurs before dispatch
whenever a configuration refresh is due.

The scheduler reserves execution capacity before
starting a worker goroutine.

Workers receive immutable configuration snapshots.

Workers do not directly modify scheduler state.

Each worker receives an independently cancelable
context derived from the scheduler parent context.

The executor remains responsible for applying the
configured execution timeout.

Scheduler cancellation is distinct from an executor
timeout and must not establish unhealthy target status.

Worker completion notifications include the check
identity, execution token, and execution outcome.

The completion channel is bounded to the maximum
number of concurrent executions.

Configuration read failures suspend dispatch and
request cancellation of outstanding workers.

Successful reconciliation restores dispatch without
releasing outstanding execution reservations.

The event loop waits for configuration reconciliation,
execution eligibility, worker completion, or parent
context cancellation.

No busy polling or unbounded execution queue is used.

Scheduler shutdown cancels outstanding worker contexts
and waits for all workers to finish.

Database transactions are not retained across individual
network execution operations.

The scheduler remains internal to the monitoring
subsystem.

The production monitoring service provides the
lifecycle entry point used by the appliance daemon.

### Scheduler Result Publication and Failure Handling

Execution workers validate returned monitoring results
before attempting transactional publication.

Result validation includes check identity, configuration
revision, protocol compatibility, and execution timestamps.

Canceled execution contexts prevent new result
publication attempts.

Workers retain their execution reservations until
network execution and result publication have finished.

Configuration reads and result publication use separate
five-second repository operation deadlines.

Repository deadlines are independent of configured
target execution timeouts.

Result publication uses the existing transactional
monitoring repository.

Configuration revision conflicts, deleted checks,
and disabled checks cause obsolete results to be
discarded.

An obsolete result cannot establish current health.

Publication failures do not trigger immediate retries
or accumulate pending result queues.

Unsuccessful publication does not independently
establish target failure.

Previously persisted health remains subject to the
existing freshness and revision rules.

Scheduler diagnostics use structured logging with
bounded failure categories.

Raw executor errors, SQL diagnostics, remote addresses,
request paths, and certificate details are excluded
from scheduler diagnostics.

Repeated configuration snapshot failures are logged
on failure-state transitions rather than every poll.

Successful configuration reconciliation restores
dispatch and records scheduler recovery.

Successfully committed results are not retroactively
discarded when cancellation occurs after publication.

### Scheduler Lifecycle and Graceful Shutdown

Each scheduler run owns an independent cancellation
context derived from the appliance parent context.

Configuration reads, network execution workers, and
result publication operations descend from this context.

Parent cancellation and terminal scheduler errors
initiate the same coordinated shutdown sequence.

Shutdown prevents additional dispatch and requests
cancellation of outstanding operations.

Configuration snapshots returned after observable
scheduler cancellation are not applied.

Execution reservations remain outstanding until their
workers have finished network execution and publication.

Shutdown waits for all execution workers to finish.

The completion channel accommodates one notification
for every outstanding execution reservation.

The completion channel is closed only after all
worker goroutines have completed.

Outstanding completion notifications are processed
before scheduler shutdown returns.

Scheduler lifecycle ownership remains active throughout
shutdown and completion processing.

Concurrent scheduler runs are rejected, including
attempts made during shutdown.

A scheduler may be restarted after its previous
run has completely finished.

Each restarted scheduler receives independent execution
state, cancellation contexts, and scheduling deadlines.

Cancellation does not forcibly interrupt synchronous
operating system or database operations that cannot
immediately respond to a context.

The appliance must not release resources used by
monitoring workers until the scheduler has returned.

Successfully committed monitoring results remain
persisted after scheduler shutdown.


### Production Monitoring Service

The production monitoring service owns a single
internal scheduler instance.

Service construction requires a valid monitoring
repository and structured logger.

The service constructs its production network executor
using the immutable appliance destination policy.

Production certificate verification uses the operating
system trust store.

The production service does not expose test-only
network connection or certificate verification
overrides.

Service construction does not start background
operations.

The service Run operation blocks until scheduler
termination and completion of all outstanding workers.

Concurrent service runs are rejected.

The service may be restarted after its previous run
has completely finished.

The service does not own or close its database
connection.

### Appliance Lifecycle Integration

The appliance validates monitoring destination
configuration before database initialization.

Administrator account verification and administrator
session startup invalidation must complete before
monitoring service initialization.

The monitoring repository uses the existing appliance
SQLite database.

The monitoring service starts only after appliance
initialization and successful management HTTPS and
agent gRPC listener creation.

The appliance operates one monitoring service instance.

Monitoring operates independently of registered
agents and performance retention configuration.

An appliance without configured monitoring checks
does not initiate monitoring connections.

Disabled monitoring checks are not executed.

An empty destination network policy does not prevent
the scheduler from operating, but denies every
outbound monitoring connection.

The appliance supervises monitoring service termination
alongside its existing network server lifecycle.

Unexpected monitoring service termination initiates
coordinated appliance shutdown.

Unexpected monitoring termination is reported through
a sanitized lifecycle error.

Recoverable scheduler configuration read failures and
individual execution or publication failures remain
subject to the existing scheduler recovery behavior.

Normal parent context cancellation and deadline
expiration are not reported as unexpected monitoring
service failures.

Appliance shutdown cancels monitoring regardless of
whether shutdown originates from parent cancellation,
network server failure, or monitoring service failure.

The appliance waits for the monitoring service to
return before closing SQLite.

Monitoring completion is not bounded by the network
server shutdown deadline.

Cancellation does not release ownership of outstanding
network or database operations.

The appliance must not close SQLite while monitoring
workers retain outstanding operations.

Terminal monitoring service failures are preserved
alongside network server shutdown failures.

Successfully committed monitoring results remain
available after appliance shutdown and restart.

Persisted enabled checks become eligible for execution
when the scheduler starts again.

Monitoring configuration and execution history are
not discarded during normal appliance startup.


### Scheduler Integration Validation

Scheduler integration tests exercise the real scheduler,
network executors, and SQLite monitoring repository.

Controlled TCP, HTTP, and HTTPS endpoints listen
exclusively on loopback using temporary listening ports.

Private test-only dial functions map authorized synthetic
destinations to controlled local endpoints without
weakening production destination restrictions.

Integration coverage verifies automatic configuration
discovery, execution dispatch, result publication,
effective health calculation, and historical persistence.

Configuration revision changes trigger execution of
the revised configuration without discarding earlier
execution history.

Disabled configurations do not produce execution results.

Policy-denied executions establish unknown health without
initiating outbound connections.

Published monitoring results survive database closure
and reopening.

Scheduler shutdown completes before database resources
are released.

### Appliance Lifecycle Integration Validation

Appliance lifecycle integration tests exercise the
production monitoring service through the actual
appliance daemon startup and shutdown function.

Tests use isolated appliance databases and
operating-system-assigned loopback listener ports.

Integration coverage verifies:

- Invalid monitoring configuration prevents database initialization.
- Administrator initialization is required before monitoring startup.
- Management and agent listener failures prevent monitoring startup.
- Enabled persisted checks are automatically scheduled.
- Empty destination policies deny outbound monitoring connections.
- Restricted destination policies deny unauthorized destinations.
- Policy-denied results establish unknown health.
- Disabled checks do not generate execution history.
- Monitoring terminates before appliance database closure.
- Normal shutdown does not report a monitoring failure.
- Appliance restart produces independent execution results.
- Monitoring configuration and history survive appliance restart.
- SQLite database integrity is preserved.

Daemon-level tests use policy-denied executions to
avoid initiating connections to external infrastructure.

Successful TCP, HTTP, and HTTPS execution remains
covered by controlled subsystem integration tests.

## Persistence

Health-check configuration and execution history are
stored in the existing appliance SQLite database.

Database migration 013 introduces monitoring persistence.

Existing schema migrations remain unchanged.

Execution results are associated with check identity
and configuration revision.

Result publication verifies that the configuration
revision remains current and the check remains enabled.

A delayed execution must not overwrite a newer health
result or recreate a removed check.

Result insertion and latest-result publication are
transactional.

Result history is bounded to the most recent 1024
results per check.

Deleting a health check removes its associated result
history.

Monitoring result retention is independent of existing
agent performance retention.

### Monitoring Storage Model

Migration 013 introduces two independent monitoring tables:

- monitoring_checks
- monitoring_results

Both tables use SQLite STRICT storage.

Monitoring check identities and result identities use
canonical UUID version 4 representations.

Execution intervals and timeouts are stored as integer
seconds. Wall-clock timestamps and elapsed durations
are stored as integer milliseconds.

Execution results use a database-assigned sequence for
deterministic publication ordering.

The current effective health state is derived from the
latest applicable result for the current configuration
revision.

Result history and revision-specific queries use separate
database indexes.

Result classifications provide bounded diagnostic
information without storing raw execution error messages.

Execution results with invalid or reversed wall-clock
timestamps must not be published as valid measurements.

The monitoring repository must enforce configuration
revision checks, configured check limits, result ordering,
and result retention within appropriate transactions.

Database constraints supplement application validation
but do not replace destination authorization.

### Configuration Revision Enforcement

New health-check configurations begin at revision 1.

Configuration updates, enabled status changes, and
deletion require the expected current revision.

Concurrent mutations using an obsolete revision
are rejected.

Successful configuration changes increment the revision
without changing the original check identity or creation
timestamp.

Identical configuration updates preserve the current
revision and timestamps.

Disabling and subsequently re-enabling a check creates
distinct configuration revisions.

Historical results from earlier revisions remain stored
but cannot establish current health.

Configuration modifications reject timestamps earlier
than the check's existing modification timestamp.

This is per-check timestamp protection rather than a
persistent global monitoring clock watermark.

Configuration mutations acquire the SQLite writer lock
before retrieving and validating current configuration.

Deleting a check cascades to its associated execution
history.

Configuration mutations expose transaction-scoped
operations used by the administrative monitoring
repository.

Management-facing mutations execute through persistent
session-authorized write transactions.

Configuration changes and their administrative audit
events commit atomically.

Session authorization is revalidated before transaction
commit. Authorization, mutation, or audit failures prevent
partial administrative changes from persisting.

### Execution Result Publication

Execution results use canonical UUID version 4 identities
generated by the appliance.

The database assigns a separate publication sequence.

Result publication requires an existing, enabled health
check with the original configuration revision.

Result timestamps must not predate the modification
timestamp of their applicable configuration revision.

Future-dated results are rejected at publication.

Within a configuration revision, execution start times
must advance strictly and must not overlap the previous
published execution.

Replayed results are rejected rather than inserted again.

Wall-clock timestamps and monotonic elapsed durations
are represented using millisecond precision.

Result classifications and optional HTTP status codes
must be compatible with the configured monitoring protocol.

Successful TCP results do not contain HTTP status codes.
Successful HTTP and HTTPS results require a 2xx status.

Result insertion and history pruning occur within the
same SQLite write transaction.

Retention preserves the most recent 1024 results per
check across all configuration revisions.

Retention failures roll back the associated publication.

Publishing or pruning results for one check does not
modify another check's history.

### Result Retrieval and Effective Health

Monitoring status queries retrieve the current check
configuration and its latest applicable result using
a single database transaction snapshot.

Effective health is derived rather than persisted
as a separate health-state field.

Disabled checks report disabled regardless of
historical execution results.

Enabled checks without a current trustworthy result
report unknown.

Result freshness is measured from execution completion.

The freshness threshold is twice the configured
execution interval plus the execution timeout.

Results reaching or exceeding this threshold no longer
establish current health.

Destination policy rejection and internal execution
failure establish unknown health rather than unhealthy
target status.

Future-dated results do not establish current health.

Historical result queries include all retained
configuration revisions.

History uses descending publication sequence ordering
and exclusive keyset pagination.

The default page size is 50 results. The maximum page
size is 100 results.

Separate history page requests do not share a persistent
database snapshot. Retention may remove older results
between requests.

Stored results are validated before being returned
to callers.

Integer ranges are checked before conversion to
Go timestamps, durations, and HTTP status values.

Historical results from earlier configuration revisions
are validated against common result invariants rather
than the current protocol configuration.

History queries are isolated by check identity.

All query parameter values are bound separately from
SQL statements.


## Administration

Health-check configuration is exposed through the
authenticated monitoring management API and embedded
web management console.

Supported operations include:

- Listing monitoring checks and current health.
- Retrieving an individual monitoring check.
- Retrieving paginated execution history.
- Creating disabled monitoring configurations.
- Replacing monitoring configuration.
- Explicitly enabling and disabling checks.
- Permanently deleting checks and execution history.

Administrative mutations require:

- Verified local management HTTPS.
- A valid administrator session.
- Same-origin CSRF protection.
- Canonical request paths.
- Strict request validation.
- Transaction-boundary authorization.
- Transactional administrative audit recording.

Configuration replacement preserves the persisted
enabled state.

Configuration replacement, enabled-state changes, and
deletion require the current configuration revision.

Identical configuration replacements and enabled-state
requests do not consume another revision or produce
additional administrative audit events.

An obsolete revision is rejected even when the
requested configuration is otherwise identical.

Monitoring configuration mutations do not grant broader
outbound network permissions.

The permitted network policy remains controlled through
local appliance configuration.

Monitoring queries and administrative mutations do not
renew administrator session activity.

Administrative responses exclude sensitive internal
execution diagnostics.

### Administrative Audit Events

Database migration 014 extends the existing administrative
audit schema with the monitoring_check target kind.

The supported monitoring administrative events are:

| Event | Meaning |
| --- | --- |
| monitoring.check.created | Monitoring configuration created |
| monitoring.check.updated | Monitoring configuration replaced |
| monitoring.check.enabled | Monitoring configuration enabled |
| monitoring.check.disabled | Monitoring configuration disabled |
| monitoring.check.deleted | Monitoring configuration deleted |

Audit records identify the authenticated administrator
and the affected monitoring check.

The administrator identity is derived from persistent
session authorization, never from request payloads.

Audit events do not contain submitted configuration
values, authentication tokens, credential hashes,
network response bodies, or raw execution diagnostics.

Configuration mutations and their audit events execute
within the same SQLite transaction.

Failed authorization, revision conflicts, rejected
requests, and unchanged configurations do not produce
successful monitoring administrative audit events.

Scheduler execution results are stored independently
from administrative audit events.

Deleting a monitoring check removes its execution
history but preserves its administrative audit records.

See [Monitoring Management API](monitoring-api.md)
for the complete HTTP request and response contract.


## Web Console

Appliance-native monitoring configuration and visualization
are implemented in the authenticated RackOS management console.

The Monitoring workspace provides:

- Health-check collection overview.
- Effective health summaries.
- Check search and health-state filtering.
- Individual check configuration details.
- Current applicable execution results.
- Paginated retained execution history.
- Protocol-aware monitoring configuration creation.
- Revision-bound monitoring configuration editing.
- Explicit enable and disable operations.
- Explicit permanent deletion confirmation.
- Authoritative administrative operation recovery.

The frontend uses the shared TypeScript management API
client for request validation, response validation,
cancellation, and sanitized error classification.

Configuration revisions and execution publication
sequences remain canonical decimal strings.

The frontend does not convert these values to JavaScript
numbers.

### Read Behavior

The monitoring collection refreshes automatically
every 15 seconds while its query is active and the
browser is in the foreground.

Individual monitoring check status refreshes
automatically every five seconds under the same
conditions.

Execution history refreshes independently and does
not use periodic polling.

Historical results are retrieved through bounded,
cursor-based pagination.

The frontend validates check identity, execution
identity uniqueness, publication sequence ordering,
continuation cursor progression, and retained result
limits across retrieved history pages.

The appliance remains authoritative for effective
health calculation.

The console does not infer target health from the
latest execution classification alone.

### Configuration Administration

New checks are created disabled.

Configuration editing preserves the administrative
enabled state and remains bound to the originally
reviewed configuration revision.

Polling does not silently replace unsaved form values
or update the revision associated with an existing
editing draft.

Concurrent configuration changes block submission
until the administrator explicitly reviews and loads
the current configuration.

Enablement, disablement, and deletion require
explicit confirmation.

Confirmations remain bound to the check identity,
configuration revision, and administrative enabled
state reviewed by the administrator.

### Mutation Coordination

Monitoring administrative operations are coordinated
within the current authenticated application generation.

The coordinator serializes administrative requests
within that generation.

Failed or uncertain mutations are never automatically
replayed.

After a mutation attempt, the coordinator retrieves
authoritative monitoring collection information and,
where applicable, individual check status.

Further administrative mutations remain blocked when
authoritative recovery cannot complete.

An uncertain creation additionally requires explicit
collection review before subsequent monitoring
mutations are permitted.

This review requirement is session-local and does not
provide a server-side idempotency guarantee.

### Session and Navigation Isolation

Ordinary application navigation does not cancel a
session-owned administrative operation.

An operation may complete after the administrator
leaves its originating page.

Obsolete page instances must not redirect the current
application following completion.

Logout, authentication replacement, and session
retirement abort outstanding monitoring operations
and discard their associated frontend state.

Late responses from retired authentication generations
must not modify the replacement session's monitoring
cache or administrative state.

### Security Boundaries

The frontend does not execute infrastructure checks
directly.

The frontend does not grant outbound network permissions
or modify the appliance destination policy.

Monitoring configuration remains subject to strict
appliance validation and transaction-bound administrator
authorization.

The appliance remains authoritative for monitoring
configuration, execution results, configuration revisions,
and effective health.

See [Web Management Console](web-console.md) for
additional frontend architecture and browser behavior.

See [Monitoring Management API](monitoring-api.md) for
the complete management protocol contract.

## Testing Requirements

Regression testing must verify:

- Strict check configuration validation.
- Database migration compatibility.
- Transactional result persistence.
- Bounded result retention.
- Destination allowlist enforcement.
- Rejection of prohibited destinations.
- No network access following policy rejection.
- TCP connection success and failure.
- HTTP response status classification.
- Verified HTTPS identity and certificate handling.
- Redirect and proxy bypass prevention.
- Bounded response handling.
- Execution timeout and cancellation.
- Global concurrency limits.
- Per-check execution isolation.
- No unbounded scheduling backlog.
- Configuration revision conflict handling.
- Disabled and removed check behavior.
- Stale health result handling.
- Appliance shutdown coordination.
- Administrator authentication and CSRF enforcement.
- Transactional administrative audit recording.
- Frontend response validation.
- Integrated appliance monitoring behavior.
- Frontend configuration draft validation.
- Monitoring history continuation validation.
- Revision-bound editing and confirmation enforcement.
- Uncertain administrative mutation recovery.
- Prevention of automatic mutation replay.
- Deleted monitoring query cache cleanup.
- Authentication generation isolation.
- Late monitoring response isolation.
- Administrative operation navigation isolation.
- Integrated monitoring browser administration.
- Real scheduler destination policy rejection through the browser.

Tests must use controlled endpoints or isolated network
environments.

Regression tests must not probe arbitrary external
infrastructure.

Production network restrictions must not be weakened
to accommodate test environments.

## Out of Scope

- ICMP reachability monitoring.
- Automatic network discovery.
- IPv6 monitoring.
- DNS-based connection targets.
- SNMP monitoring.
- Authenticated HTTP endpoint monitoring.
- Custom outbound certificate trust configuration.
- Proxmox-specific API integration.
- Remote command execution.
- Network configuration changes.
- Automatic remediation.
- Alert delivery.
- Plugin-defined check executors.
- Remote management access.

These capabilities require subsequent implementation
and security review.
