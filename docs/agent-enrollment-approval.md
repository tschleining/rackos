# Agent Enrollment Approval

Status: Implemented in the current development baseline.

## Overview

RackOS requires explicit administrator approval before a new agent can register as a monitored device.

Possession of a valid enrollment invitation authorizes submission of an enrollment request but does not authorize monitoring access.

Enrollment approval is separate from agent authentication.

## Security Objectives

- Require verified appliance identity before submitting enrollment credentials.
- Preserve one-time invitation consumption.
- Require explicit administrator approval.
- Prevent pending agents from accessing monitoring operations.
- Prevent enrollment credential reuse across authentication domains.
- Support recovery from interrupted enrollment.
- Preserve existing registered devices and historical measurements.
- Prevent legacy enrollment operations from bypassing administrator approval.

## Enrollment Lifecycle

1. An administrator creates a short-lived enrollment invitation.
2. The agent obtains the appliance CA through a trusted setup channel.
3. The agent generates a random enrollment request identity, pending enrollment credential, and proposed monitoring credential.
4. The agent securely persists its pending enrollment state and original device metadata.
5. The agent establishes a verified TLS connection to the appliance.
6. The agent submits the invitation, pending enrollment identity, pending credential, and device information.
7. The appliance atomically consumes the invitation and creates a pending enrollment request.
8. An authenticated administrator reviews the request.
9. The administrator approves or rejects the request.
10. An approved agent requests enrollment completion using its previously persisted monitoring credential.
11. The appliance atomically creates the device registration, activates the monitoring credential, and marks enrollment completed.
12. The agent securely publishes its completed enrollment state.
13. The agent removes its pending enrollment state and becomes eligible to begin monitoring.

## Enrollment States

| State | Description |
| --- | --- |
| pending | Awaiting administrator approval |
| approved | Authorized to complete enrollment |
| rejected | Administrator denied enrollment |
| expired | Enrollment deadline exceeded |
| completed | Device registration and monitoring credential committed |

Supported transitions:

- pending to approved
- pending to rejected
- pending to expired
- approved to completed
- approved to expired

Rejected and expired requests cannot be approved or completed.

Completed requests cannot be reopened.

An identical authenticated completion retry may return the original successful completion result without creating another device.

Completion retries must not reactivate revoked credentials or recreate removed devices.

## Invitation Consumption

Enrollment invitations retain their existing credential format and lifetime restrictions.

A successful pending enrollment submission consumes the invitation.

Invitation consumption and pending request creation must occur within the same database transaction.

If pending request creation fails, invitation consumption must be rolled back.

Rejected or expired enrollment requests do not restore consumed invitations.

An invitation may authorize at most one pending enrollment request.

An identical authenticated submission retry must not create another pending request.

## Enrollment Identity

Pending enrollment request identities contain 128 bits of cryptographically random data encoded as lowercase hexadecimal characters.

Enrollment request identities are separate from registered device identities.

An enrollment request identity alone does not authenticate an agent.

Administrators may use the displayed request identity to correlate an enrollment request with the intended host through a trusted channel.

Hostnames, operating systems, architecture values, and agent versions are self-reported and do not establish trusted device identity.

## Credentials

RackOS maintains separate credential formats:

- rackos_enroll_: Enrollment invitation.
- rackos_pending_: Pending enrollment credential.
- rackos_agent_: Monitoring credential.

Credentials contain 256 bits of cryptographically random data encoded using canonical unpadded Base64URL.

The appliance stores SHA-256 credential hashes rather than recoverable plaintext credentials.

Credential validation enforces the expected prefix, encoding, and decoded secret length.

Credential comparisons use constant-time comparison where applicable.

Pending enrollment credentials authorize enrollment status retrieval and completion only.

Pending credentials cannot authenticate monitoring RPCs or management API requests.

## Pending Enrollment Persistence

Pending enrollment information survives appliance restarts.

Persisted information includes:

- Enrollment request identity.
- Associated invitation identity.
- Pending credential hash.
- Validated device information.
- Enrollment state.
- Creation and expiration timestamps.
- Administrator decision information.
- Completion timestamp and device identity, when applicable.

Pending enrollment records do not contain plaintext credentials.

Pending requests are stored separately from registered devices.

Pending requests do not appear in the registered device inventory.

## Expiration

Pending enrollment requests have a maximum lifetime of 24 hours from successful submission.

The pending enrollment deadline is independent of the original invitation expiration timestamp.

Administrator approval does not extend the enrollment deadline.

Expiration is evaluated using the appliance clock.

Requests whose deadline has been reached cannot be approved or completed.

Expiration enforcement must not depend on a background cleanup worker.

Expired requests require a new enrollment invitation.

Enrollment queries use bounded keyset pagination.

Terminal enrollment records are retained as administrative
history. Automatic terminal record retention and deletion
policies are not implemented.

Local terminal enrollment discard does not remove appliance
enrollment records or administrator audit events.

### Persistent Enrollment Clock

Database migration 12 introduces a persistent enrollment
clock watermark shared by enrollment repository instances.

The watermark records the highest committed enrollment
clock observation in Unix milliseconds.

Clock observations are evaluated after acquiring the
SQLite writer lock.

Effective enrollment time is the greater of the observed
appliance wall clock and the persistent watermark.

Once expiration has been observed and committed, rolling
the wall clock backward cannot make the request eligible
for enrollment again.

Invitation issuance, invitation revocation, first-time
invitation consumption, administrator decisions, and
first-time enrollment completion fail closed when clock
rollback is detected.

Authenticated status retrieval and administrative queries
use the effective enrollment clock.

Identical authenticated completion retries remain available
for previously completed requests whose original device
registration and monitoring credential remain valid.

Enrollment decisions and first-time completion recheck
the clock within their respective transactions.

Enrollment operation failures roll back their associated
state changes. Clock observations are preserved when the
outer transaction can commit successfully.

Database upgrades initialize the watermark from existing
enrollment lifecycle timestamps rather than future
expiration deadlines.

The watermark survives normal appliance restarts.

This mechanism is not an independent trusted time source.
It cannot detect clock changes that were never observed
by the enrollment repository or protect against restoration
of an older database backup.

### Effective Expiration State

Expiration is computed from the persisted enrollment deadline.

The database stores pending, approved, rejected, and completed states. Pending and approved requests are presented as expired when the appliance clock reaches their expiration timestamp.

Status retrieval may advance the persistent enrollment
clock watermark. It does not modify stored request decisions,
extend enrollment deadlines, or activate credentials.

Administrative approval and enrollment completion must independently enforce the expiration deadline inside their respective transactions.

Rejected and completed enrollments retain their terminal states after the original enrollment deadline.

Completed enrollment records preserve the original device identity independently of the registered device record. Removing a registered device must not permit its enrollment request to recreate the registration.

An enrollment submission retry must present the original request identity, invitation credential, pending credential, and device metadata. An agent that has lost the submission response may also retrieve enrollment status using its persisted pending identity and credential.

## Administrator Approval

Only an authenticated and authorized administrator may approve or reject an enrollment request.

Administrative decisions must identify the administrator responsible for the operation.

Approval and rejection operations must enforce the expected current enrollment state.

Administrative decisions and their corresponding audit events must be persisted atomically.

Administrative endpoints must enforce existing management HTTPS, session authentication, browser origin validation, and CSRF protections.

Administrator approval must not disclose invitation credentials, pending credentials, or monitoring credentials.

### Transactional Administrator Decisions

Administrator decisions require an existing, enabled administrator account.

The enrollment repository verifies administrator identity, account status, current enrollment state, and expiration before applying a decision.

Approval and rejection are valid only for pending, unexpired enrollment requests.

Repeated or conflicting administrative decisions are rejected.

Approval does not create a registered device, activate a monitoring credential, or extend the enrollment deadline.

Administrator decisions and their corresponding audit events are committed within the same SQLite transaction.

Failure to record an audit event must roll back the enrollment decision.

The audit event types are:

- `enrollment.approved`
- `enrollment.rejected`

Enrollment decision events use the `enrollment_request` audit target kind and the original pending enrollment identity.

Historical audit events and their associated identities are preserved across database upgrades.

The enrollment repository requires a trusted caller to establish administrator authentication. Management API handlers must enforce session authentication and applicable request security controls before applying administrative decisions.

## Credential Activation

The agent generates a monitoring credential using a cryptographically secure random source.

The monitoring credential is securely persisted on the agent before completion is attempted.

The appliance validates the pending credential, approved enrollment state, enrollment deadline, and proposed monitoring credential.

Device registration, monitoring credential activation, and enrollment completion occur within one database transaction.

A successful completion response is returned only after transaction commit.

An identical completion retry must resolve to the original registration.

Completion retries with conflicting credentials must be rejected.

Retries must never reactivate revoked credentials.

The appliance must not return or store recoverable monitoring credential plaintext.

### Idempotent Enrollment Completion

First-time enrollment completion requires an approved, unexpired enrollment request and its corresponding pending credential.

The appliance generates a new UUID version 4 device identity.

The agent-generated monitoring credential must satisfy the existing monitoring credential format and encoding requirements.

Monitoring credential activation stores only the SHA-256 credential hash.

Credential activation must not replace an existing credential or clear its revocation state.

A monitoring credential already associated with another device is rejected.

Device registration, credential activation, and the completed enrollment state are committed in a single transaction.

Failure during any portion of completion rolls back the entire transaction.

An identical completion retry authenticates both the pending enrollment credential and the existing monitoring credential before returning the original device identity.

Completion retries do not create device registrations, replace credentials, modify heartbeat timestamps, or extend enrollment deadlines.

Previously completed enrollments may return their original completion result after the enrollment deadline while the enrollment record is retained and its monitoring credential remains active.

Completed requests with revoked credentials or removed devices cannot be completed again.

Concurrent identical completion requests resolve to the same registered device.

The appliance never echoes the monitoring credential in a completion response.

## Agent State

Existing completed agent state files remain supported without modification.

Pending enrollment state is stored separately from completed enrollment state.

Pending state preserves sufficient information to resume enrollment after an interruption.

Pending and completed state files must use the existing private-directory and private-file security requirements.

Publishing completed enrollment state must not overwrite an existing registered agent identity.

The agent must not start monitoring until completed enrollment state has been securely persisted.

The agent must handle rejection and expiration without automatically submitting a new enrollment invitation.

Enrollment status polling uses bounded intervals, request deadlines, cancellation, and retry backoff.

Enrollment credentials must not appear in logs or command-line arguments.

### Agent CLI Enrollment Lifecycle

The enroll command creates a new pending enrollment and waits for an administrator decision.

The enrollment invitation is read from standard input.

The trusted CA file is limited to 128 KiB.

The agent acquires the exclusive enrollment lock before creating or resuming enrollment.

Pending enrollment state is securely persisted before any enrollment RPC is attempted.

The agent displays the nonsecret enrollment request identity for administrator correlation.

Interrupted enrollment can be resumed using:

    rackos-agent enroll --resume

The resume command uses the original persisted appliance address, trusted CA, request identity, credentials, and device metadata.

The resume option cannot be combined with appliance address or CA overrides.

Resuming first attempts authenticated enrollment status retrieval.

If status retrieval returns Unauthenticated, the agent
may retry the original persisted submission only when no
completed local identity and no persistent enrollment
binding exist.

A bound request must never automatically resubmit its
invitation following an authentication failure.

The agent does not generate replacement credentials or obtain another invitation automatically.

Pending enrollment status is polled at five-second intervals.

Transient RPC failures are retried with exponential backoff beginning at one second and capped at thirty seconds.

Each RPC operation permits at most six attempts.

Authentication failures, protocol incompatibilities, malformed responses, and invalid state transitions are not automatically retried.

The appliance installation identity and enrollment
expiration timestamp must remain consistent across RPC
responses and subsequent agent invocations.

The first accepted response establishes a persistent
identity binding before further polling or completion.

The appliance remains authoritative for expiration and approval.

Rejected and expired enrollment requests terminate the enrollment operation without deleting local recovery state.

An interrupted or failed enrollment preserves pending state unless successful local finalization has already removed it.

Successful completion publishes and verifies the completed agent identity before removing pending enrollment state.

The run command rejects state directories containing incomplete pending enrollment, including directories where pending and completed state coexist.

The agent does not automatically begin monitoring after enrollment. Monitoring starts through the existing run command.

Existing completed agent identities remain supported.

### Enrollment Process Coordination

Enrollment operations use an exclusive operating-system file lock within the private agent state directory.

The lock file is named `.enrollment.lock`.

The enrollment lock requires a regular file with mode 0600 and does not contain credentials.

Concurrent enrollment operations using the same state directory are rejected.

Separate state directories maintain independent enrollment locks.

The lock is automatically released when its owning file descriptor closes or the process terminates.

The lock file remains on disk after release and must not be removed during normal operation.

The agent CLI must hold the enrollment lock while creating, resuming, or finalizing an enrollment.

Enrollment locking is supported on Linux and macOS.

The agent monitoring command also holds the exclusive
state directory lock throughout its certificate
and monitoring lifecycle.

Concurrent monitoring processes using the same state
directory are rejected.

### Completed State Publication

The agent validates the appliance's completion response before publishing completed local state.

The completed identity must retain the original appliance address, trusted CA, and monitoring credential.

Completed state is atomically published using the existing agent state storage format.

An existing completed agent identity must never be overwritten.

If pending and completed state coexist after an interruption, the agent verifies the completed state against the authenticated completion result.

Matching completed state permits pending enrollment cleanup.

Conflicting or corrupt completed state requires administrator intervention.

Before removing pending recovery information, the agent synchronizes the completed state directory entry.

After removing pending state, the agent synchronizes the directory again.

Publication and verification failures preserve pending enrollment state.

A synchronization failure after pending state removal does not authorize replacement of the completed identity.

Filesystem synchronization reduces the risk of losing enrollment state during interruption but does not guarantee recovery from every storage or power failure.

The local enrollment lock coordinates cooperating RackOS processes. It is not a security boundary against other processes with equivalent filesystem permissions.

### Agent Enrollment Client

The agent uses a dedicated enrollment client bound to its persisted pending enrollment state.

The client establishes its connection using the original appliance address and trusted CA stored in the pending state file.

Enrollment transport uses verified TLS 1.3.

Enrollment requests use the original persisted request identity, credentials, and device metadata.

Each enrollment operation has a bounded request deadline of ten seconds.

Submission authenticates using the invitation credential.

Status retrieval and completion authenticate using the pending enrollment credential.

Enrollment requests contain exactly one authorization credential and do not forward unrelated outgoing metadata.

The client validates enrollment response identities, state enumeration values, expiration timestamps, registered device identities, and heartbeat intervals.

Unspecified or unknown enrollment states are rejected.

Malformed enrollment responses return DataLoss.

The appliance remains authoritative for enrollment expiration.

Completion responses must match the appliance installation identity obtained through authenticated enrollment status retrieval.

Remote RPC error codes are preserved, but remote diagnostic messages and error details are not exposed.

The client does not automatically retry enrollment operations. Retry scheduling and recovery are controlled by the agent enrollment lifecycle.

The agent must never fall back to legacy immediate enrollment when the approval protocol is unsupported.

Successful enrollment completion does not itself publish completed local agent state or start monitoring.

### Persistent Pending Enrollment State

Pending enrollment state is stored in `pending-enrollment.json` within the existing private agent state directory.

The versioned state file contains:

- State format version.
- Appliance address.
- Trusted appliance CA.
- Enrollment request identity.
- Original invitation credential.
- Pending enrollment credential.
- Proposed monitoring credential.
- Original device metadata.

The initial state format version is 1.

The enrollment request identity contains 128 bits of cryptographically random data.

Pending and monitoring credentials are generated independently using 256 bits of cryptographically random data.

All enrollment credentials and original device metadata are persisted before the initial enrollment submission.

Generating a monitoring credential does not activate it or grant monitoring permissions.

The pending state is immutable after publication.

Enrollment retries reuse the original credentials and device metadata rather than generating replacement credentials or collecting new metadata.

Pending state files require mode 0600 and a private state directory.

State publication uses a synchronized temporary file and atomic hard-link publication without replacing existing state.

Pending state loading rejects unsupported versions, invalid credentials, invalid metadata, insecure permissions, symbolic links, oversized files, and malformed JSON.

The maximum serialized pending state file size is 256 KiB.

The invitation credential remains in the private pending state file to support recovery from interrupted submission.

Existing completed state files retain their original format.

A completed state file and pending state file may temporarily coexist if enrollment is interrupted during local completion.

Pending state must not be removed until the completed identity has been securely published and verified.

Pending state must never be included in logs or diagnostic output.

Initial state publication, completed state finalization,
authenticated terminal enrollment discard, and interrupted
publication cleanup are separate storage operations.

Potentially recoverable credential artifacts are preserved
when automatic cleanup cannot establish that removal is safe.

## Protocol Compatibility

The version 1 agent protocol includes enrollment
submission, status retrieval, and completion RPCs.

Existing heartbeat, inventory reporting, and performance reporting contracts remain unchanged.

Existing registered agents continue operating using their existing credentials.

The legacy immediate-enrollment RPC no longer creates
device registrations. It returns FailedPrecondition and
cannot bypass administrator approval.

New agents must not fall back to immediate enrollment when communicating with an older appliance.

Fresh enrollment requires compatible agent and appliance versions.

### Enrollment RPC Contract

| RPC | Authentication | Purpose |
| --- | --- | --- |
| SubmitEnrollment | Invitation credential | Create or recover a pending enrollment request |
| GetEnrollmentStatus | Pending enrollment credential | Retrieve the effective enrollment state |
| CompleteEnrollment | Pending enrollment credential | Complete an approved enrollment |

Authentication credentials are supplied through gRPC authorization metadata.

The submission request contains the enrollment request identity, proposed pending credential, and device information.

Submission and status responses contain the request identity, appliance installation identity, effective enrollment state, and enrollment expiration timestamp.

The completion request contains the enrollment request identity and proposed monitoring credential.

A successful completion response contains the request identity, registered device identity, appliance installation identity, and heartbeat interval.

Response messages do not expose credentials, credential hashes, invitation identities, or administrator identities.

The enrollment state enumeration reserves zero for an unspecified state. Agents must not interpret an unspecified or unknown enrollment state as authorization.

Rejected and expired enrollment requests are represented through authenticated status responses.

Missing or incorrect credentials return Unauthenticated. Invalid submission information returns InvalidArgument. Internal failures return sanitized error messages.

Enrollment RPCs must not log authorization metadata or raw request payloads because these may contain credentials.

### Completion RPC Behavior

CompleteEnrollment authenticates the pending enrollment credential and delegates credential activation to the transactional enrollment repository.

A successful response is returned only after the enrollment transaction has committed.

The response contains the original enrollment request identity, registered device identity, appliance installation identity, and heartbeat interval.

The monitoring credential is never returned.

Completion status codes:

| Status | Meaning |
| --- | --- |
| OK | Enrollment completed or identical authenticated retry accepted |
| Unauthenticated | Missing or invalid pending enrollment credentials |
| InvalidArgument | Invalid or conflicting proposed monitoring credential |
| FailedPrecondition | Enrollment is not eligible for completion |
| Internal | Appliance or persistence failure |
| Canceled | Request canceled |
| DeadlineExceeded | Request deadline exceeded |

Pending, rejected, and expired requests cannot activate monitoring credentials.

Completed requests cannot activate replacement credentials or restore revoked or removed registrations.

Concurrent completion requests proposing different monitoring credentials permit only one successful registration.

Completion failures do not expose database diagnostics, credential material, or information identifying unrelated registered devices.

The pending enrollment credential remains restricted to enrollment operations after successful registration.

Monitoring operations authenticate using the activated monitoring credential and the registered device identity.

## Audit Events

Administrative enrollment decisions produce structured audit events.

Audit information identifies the administrator, enrollment request, operation, outcome, and appliance-generated timestamp.

Audit events must not contain plaintext credentials, credential hashes, or raw request payloads.

Failed administrative transactions must not leave partially applied enrollment state changes.

## Security Regression Requirements

Tests must verify:

- Invalid, expired, revoked, and previously consumed invitations are rejected.
- Invitation consumption and pending request creation are transactional.
- Concurrent submissions cannot consume the same invitation twice.
- Identical submission retries do not create duplicate requests.
- Pending credentials cannot authenticate monitoring operations.
- Anonymous management requests cannot approve enrollment.
- Approval and rejection enforce management security protections.
- Expired enrollment requests cannot be approved or completed.
- Rejected requests cannot be reopened.
- Concurrent completion requests cannot create duplicate devices.
- Identical completion retries recover from lost responses.
- Conflicting completion credentials are rejected.
- Revoked credentials cannot be reactivated through enrollment retries.
- Removed devices cannot be recreated through enrollment retries.
- Pending state survives agent and appliance restarts.
- Existing registered agents remain compatible.
- Legacy enrollment cannot bypass administrator approval.
- Failed enrollment transactions preserve database integrity.

## Out of Scope

- Automatic monitoring credential rotation.
- Network discovery.
- Bulk enrollment approval.
- Remote management access.
- Multi-administrator role management.
- Windows agent state storage.

These capabilities may be introduced in subsequent feature branches.

## Administrative Enrollment Queries

The administrative enrollment repository exposes bounded listing and individual request retrieval.

Administrative queries require a trusted caller to establish administrator authentication and authorization.

The administrative enrollment model contains request identity, device metadata, effective enrollment state, creation timestamp, expiration timestamp, administrator decision information, and completed device identity.

Invitation identities, credentials, and credential hashes are excluded from administrative query results.

Administrative queries select only nonsecret database columns.

Device metadata is supplied by the enrolling agent and must not be treated as independently verified hardware or system information.

Enrollment requests are ordered by creation timestamp descending, followed by request identity descending.

The default page size is 50 requests.

The maximum page size is 100 requests.

Pagination uses a keyset cursor containing the creation timestamp and identity of the final returned request.

The repository retrieves one additional record to determine whether another page exists.

Administrative queries support filtering by pending, approved, rejected, expired, and completed enrollment states.

An empty state filter includes all enrollment states.

Expiration is evaluated using the appliance clock.

Pending and approved requests are represented as expired when their enrollment deadline is reached.

Rejected and completed requests remain terminal regardless of their original expiration deadline.

Effective-state filtering occurs before pagination.

Administrative queries may advance the persistent enrollment clock watermark. They must not change stored enrollment decisions, extend deadlines, activate credentials, register devices, or generate decision audit events.

Completed enrollment identities remain available as historical information even if the associated registered device has subsequently been removed.

Pagination does not establish a persistent database snapshot across separate requests. Enrollment state changes may affect subsequent pages.

## Enrollment Management API

Administrative enrollment information is exposed through the authenticated HTTPS management API.

### Read-only Endpoints

| Method | Endpoint | Purpose |
| --- | --- | --- |
| GET | /api/v1/enrollments | List enrollment requests |
| GET | /api/v1/enrollments/{id} | Retrieve an enrollment request |

Both endpoints also support HEAD requests.

Enrollment routes are registered exclusively through the authenticated management router.

Legacy unauthenticated management constructors do not expose enrollment routes.

Requests require a valid administrator session and must satisfy existing local management security requirements.

Read-only enrollment requests do not renew administrator session activity.

### List Query Parameters

| Parameter | Description |
| --- | --- |
| state | Optional effective enrollment state filter |
| limit | Optional page size between 1 and 100 |
| cursor | Optional continuation cursor from a preceding response |

The default page size is 50.

Supported states are pending, approved, rejected, expired, and completed.

Unknown, duplicate, empty, and malformed query parameter values are rejected.

The list response contains an enrollments array and a next_cursor value.

An empty result is represented by an empty array.

The next_cursor value is null when no additional page exists.

Clients must treat pagination cursors as opaque and retain their state filter when retrieving subsequent pages.

Individual enrollment retrieval does not accept query parameters.

### Response Security

Enrollment management responses exclude invitation identities, invitation credentials, pending credentials, monitoring credentials, and credential hashes.

All responses use the existing management cache protection policy.

Repository and database diagnostics must not be exposed to clients.

Invalid query parameters return HTTP 400.

Missing or invalid administrator authentication returns HTTP 401.

Requests that violate management transport or origin restrictions return HTTP 403.

Unknown enrollment identities return HTTP 404.

Unsupported methods return HTTP 405 after authentication.

Repository failures return HTTP 500.

Enrollment management queries are bounded by a five-second repository operation deadline.

Read-only enrollment requests do not change enrollment decisions, activate credentials, or register devices.

Approval and rejection operations are implemented separately through authenticated, CSRF-protected management mutations.

### Transactional Administrator Authorization

Enrollment decisions require a valid persistent administrator session.

HTTP authentication alone does not authorize an enrollment mutation.

The administrative enrollment repository performs session authorization, enrollment state transition, and audit recording within one SQLite write transaction.

The SQLite writer lock is acquired before evaluating session expiration.

Transactional authorization reuses the existing administrator session validity predicate and clock rollback protection.

The session credential must correspond to the authenticated session identity, administrator identity, password revision, and immutable session timestamps.

Revoked, expired, invalidated, and otherwise unauthorized sessions cannot perform enrollment decisions.

Administrator identity is derived from the authenticated persistent session, never from client-supplied mutation data.

Session validity is checked again after the administrative operation and before transaction commit.

Session authorization failures roll back enrollment decisions and associated audit events.

Enrollment decisions do not renew administrator session activity or extend session expiration.

Unknown enrollment requests are distinguished from existing requests that are no longer eligible for a decision.

Concurrent approval and rejection operations permit exactly one successful state transition and corresponding audit event.

A successful administrator decision does not register a device or activate a monitoring credential.

Administrative enrollment operations must use the shared appliance session repository and the same SQLite database.

Successful decision responses are returned only after transaction commit.

The management-facing administrative repository exposes only nonsecret enrollment information.

### Enrollment Decision Endpoints

| Method | Endpoint | Purpose |
| --- | --- | --- |
| POST | /api/v1/enrollments/{id}/approve | Approve an eligible pending enrollment |
| POST | /api/v1/enrollments/{id}/reject | Reject an eligible pending enrollment |

Enrollment decision endpoints require HTTPS, a valid administrator session, an explicit same-origin Origin header, and the X-RackOS-CSRF header with the value 1.

Mutation requests must use canonical endpoint paths.

Request bodies, query parameters, and content encodings are not accepted.

The administrator identity is established by the authenticated persistent session.

The requested decision is determined by the endpoint.

Session authorization, enrollment decision, and audit recording execute within one SQLite write transaction.

Successful decisions return HTTP 200 with the nonsecret administrative enrollment representation.

Repeated decisions, conflicting decisions, and expired enrollment requests return HTTP 409.

Unknown enrollment requests return HTTP 404.

Invalid request identities and malformed mutation requests return HTTP 400.

Invalid or revoked administrator sessions return HTTP 401.

Transport, origin, and CSRF violations return HTTP 403.

Unsupported methods return HTTP 405 after authentication.

Repository and audit failures return sanitized HTTP 500 responses.

Failed audit recording rolls back the enrollment decision.

Enrollment decisions do not renew administrator session activity.

Approval does not register a device or activate monitoring credentials.

The agent must independently complete approved enrollment through the authenticated agent protocol.

Rejection prevents subsequent enrollment completion.

Read-only enrollment repository implementations do not expose decision endpoints.

The production appliance uses the administrative enrollment repository and the shared persistent session repository.

Enrollment decision responses describe the committed decision. Subsequent agent completion may advance an approved request to completed before the management client performs another query.

## Frontend Enrollment API Client

The shared TypeScript API client exposes enrollment listing, individual request retrieval, approval, and rejection operations.

Enrollment responses are validated before being returned to console components or stored in application query caches.

Enrollment response validation uses an explicit allowlist of supported fields.

Unexpected internal fields, malformed identities, inconsistent decision information, and invalid completion records are rejected.

The appliance remains authoritative for effective enrollment state and expiration.

The client does not derive enrollment expiration from the browser clock.

Enrollment pagination preserves the requested state filter and validates response limits, ordering, request uniqueness, and continuation cursor consistency.

All enrollment requests require authenticated same-origin HTTPS transport.

Enrollment decisions include the existing management CSRF header and do not contain a request body.

Enrollment requests participate in session-scoped unauthorized notifications.

HTTP status codes remain available to the console while arbitrary enrollment error diagnostics are discarded.

Enrollment requests support caller cancellation and the shared API request timeout.

Enrollment decisions are never automatically retried.

A canceled or timed-out decision request does not establish whether the appliance committed the decision.

The console must refresh authoritative enrollment information before offering another decision following an uncertain mutation result.

### Enrollment Management Console

The management console exposes authenticated enrollment queue and individual request detail routes.

The enrollment navigation item remains active when viewing enrollment details.

The enrollment queue defaults to pending requests.

Administrators can filter enrollment information by effective state or retrieve all enrollment states.

Enrollment requests are retrieved using server-side filtering and bounded keyset pagination.

The console requests 25 enrollment records per page.

Continuation cursors are retained for previous-page navigation and discarded when the state filter changes.

The console does not calculate or display an unsupported total enrollment count.

Enrollment queue queries refresh every 15 seconds while the console is active.

Individual enrollment queries refresh every five seconds while the console is active.

Enrollment queries use the existing session-scoped protected management query cache.

Outstanding enrollment queries are canceled and cached enrollment information is discarded when the authenticated session generation ends.

Effective enrollment state is established by the appliance rather than calculated using the browser clock.

Individual enrollment details display the full request identity for independent correlation with the enrolling agent.

Agent-supplied metadata is explicitly identified as unverified.

Administrator decision information and completed device registration information are displayed separately.

Completed enrollment records may link to a registered device identity that has subsequently been removed.

Invalid enrollment route identities do not generate API requests.

Loading, empty, unavailable, paused, and not-found states are presented distinctly.

Last known information is identified when an enrollment refresh fails.

Enrollment timestamps are displayed in the browser's local timezone.

Approval and rejection controls are implemented separately through explicit administrator confirmation and authenticated mutation requests.

### Administrator Decision Interface

Enrollment approval and rejection controls are available only for pending enrollment requests.

Cached enrollment details may be displayed while refreshing but cannot authorize an enrollment decision.

Enrollment detail routes retrieve current appliance information when mounted.

Decision controls require successfully retrieved, non-stale enrollment information.

Approval and rejection require explicit administrator confirmation through a modal dialog.

Confirmation dialogs display the complete enrollment request identity and unverified agent metadata.

The administrator must independently correlate the request identity with the intended enrolling agent.

A synchronous submission lock prevents duplicate decision requests.

Enrollment decisions are executed directly through the authenticated API client and are not queued for later transmission or automatically retried.

The console does not submit enrollment decisions when connectivity is known to be unavailable.

Outstanding decision requests are canceled when their owning component unmounts.

Client-side cancellation does not roll back an appliance decision that has already committed.

Decision submission invalidates cached enrollment information.

After a decision attempt, previously outstanding detail queries are canceled and authoritative enrollment information is retrieved again.

Mutation responses do not directly replace the authoritative enrollment detail cache.

Conflicting decisions and uncertain mutation outcomes require a fresh enrollment query.

Further decisions remain unavailable if authoritative enrollment information cannot be refreshed.

Retrying an enrollment refresh must never repeat the preceding mutation.

Decision errors are presented without exposing internal appliance diagnostics.

Completed, rejected, approved, and expired enrollment requests do not expose decision controls.

### Integrated Enrollment Browser Validation

The enrollment browser integration suite uses the production appliance daemon, embedded management console, administrator CLI, and monitoring agent CLI.

Enrollment browser tests operate on a separate disposable appliance installation from ordinary management browser regression tests.

Each browser suite uses an independent database, administrator account, certificate authorities, browser trust store, and private fixture directory.

TLS certificate verification remains enabled for both management HTTPS and agent gRPC communication.

Enrollment invitations are generated using the administrator CLI and transferred through private files and agent standard input.

Invitation credentials must not be passed through command-line arguments, environment variables, or persistent browser diagnostic artifacts.

The browser integration suite independently verifies anonymous access rejection, administrator authentication, CSRF enforcement, native confirmation dialog behavior, approval, rejection, agent completion, persistent local identity publication, and administrator logout.

The complete enrollment request identity is correlated between the agent's private pending state and the administrative console.

Pending enrollment does not register a device.

Approved agents must complete enrollment through the actual agent protocol before publishing their registered local identity.

Rejected agents must terminate without publishing a registered local identity.

Completed and rejected requests remain available through administrative enrollment history.

The browser suite verifies that exactly one registered device results from one approved enrollment and one rejected enrollment.

Test agent processes are terminated during test cleanup.

Disposable appliance data, invitations, agent state, and browser certificate trust are removed by the HTTPS browser test runner.

No production authentication bypasses or test-specific management endpoints are introduced.


## Agent Enrollment Recovery and Local State Security

### Private State Storage

Agent enrollment state is supported on Linux and macOS.

The agent maintains the following files within its
private state directory:

| File | Purpose |
| --- | --- |
| agent-tls.json | Registered client certificate, private key, generation, and pending certificate credentials |
| pending-enrollment.json | Original enrollment request and recovery credentials |
| enrollment-binding.json | Persistent appliance identity and enrollment deadline |
| agent.json | Completed device identity and monitoring credential |
| .enrollment.lock | Exclusive enrollment and agent certificate lifecycle lock |

Pending enrollment and identity binding files require
0600 permissions.

The completed identity file must be private and regular.
Read-only private completed state files remain supported.

Credential-bearing state files are limited to 256 KiB.
The enrollment identity binding is limited to 4 KiB.

Certificate credential state requires mode 0600 and
is limited to 64 KiB.

State readers reject symbolic links, nonregular files,
insecure permissions, and oversized documents.

Enrollment operations use an exclusive operating-system
file lock. The lock file remains present after release.

### Persistent Appliance Identity Binding

The first validated enrollment response establishes an
immutable local binding containing the enrollment request
identity, appliance installation identity, and expiration
timestamp.

The binding contains no invitation, pending enrollment,
or monitoring credentials.

The binding must be durably published before the agent
continues polling or attempts enrollment completion.

Subsequent enrollment responses must match the saved
installation identity and expiration deadline.

An unauthenticated status response must not trigger
invitation resubmission when a binding already exists.

Pending enrollments created before identity binding was
introduced may establish a binding during authenticated
recovery.

Identity binding supplements TLS certificate verification.
It does not replace appliance authentication.

### Interrupted Enrollment

An interrupted enrollment can be resumed using:

    rackos-agent enroll --resume --state-dir DIR

Resumption uses the original appliance address, trusted CA,
request identity, credentials, and saved identity binding.

The agent must not create replacement enrollment identities
or credentials during resumption.

Cancellation while waiting for invitation input releases
the enrollment operation without publishing incomplete
pending state.

If cancellation occurs during atomic state publication,
valid pending state may remain available for resumption.

### Terminal Enrollment Recovery

A rejected or expired enrollment may be discarded using:

    rackos-agent enroll-discard \
      --confirm REQUEST_ID \
      --state-dir DIR

The confirmation value must match the full pending
enrollment request identity.

The command authenticates to the original appliance and
verifies that the request is rejected or expired.

The command must not discard pending, approved, completed,
unknown, or unauthenticated enrollment requests.

An unavailable appliance or conflicting enrollment identity
prevents terminal cleanup.

The command does not support forced or offline discard.

Completed agent state must never be removed by terminal
enrollment recovery.

Discard removes local recovery information only. Appliance
enrollment history and administrator audit events remain
unchanged.

A new invitation is required to begin a fresh enrollment
after terminal cleanup.

### Crash Recovery and Temporary Files

Pending credentials and identity binding remain available
until completed agent state has been durably published.

Pending state is removed before its associated identity
binding.

The agent reconciles recognized temporary enrollment files
under the exclusive enrollment lock.

Potentially recoverable credential artifacts are preserved
when automatic cleanup cannot establish that removal is safe.

Automatic artifact cleanup does not remove or modify
authoritative pending or completed agent state.

Temporary filenames using the reserved prefixes
.pending-enrollment-, .enrollment-binding-, .agent-,
and .agent-tls- followed by a decimal suffix are
reserved for RackOS.

Administrators must not store unrelated files using
these reserved names.

Cleanup validates file type, permissions, and applicable
authoritative state before removing recognized artifacts.
It does not independently authenticate every temporary
file's contents.

A valid identity binding without pending state may be
removed as an orphaned recovery artifact. When completed
state exists, its appliance installation identity must
match the binding before removal.

Local recovery assumes a private, trusted state directory
and cooperating processes that respect the enrollment lock.

File removal does not guarantee secure erasure from storage
media, filesystem snapshots, or backups.

### Integrated Recovery Validation

The real-agent enrollment browser suite verifies operating
system signal handling while invitation input is blocked
and while an agent awaits administrator approval.

An interrupted request is approved through the production
management console and resumed using its original local
recovery state.

The suite verifies that the real terminal discard command
refuses pending enrollment and removes local recovery state
after rejection.

Successful finalization removes both pending state and its
identity binding.

Administrative enrollment history remains available after
local terminal cleanup.

The suite continues to require exactly one registered
device across one approved and one rejected enrollment.

### Enrollment Confirmation and Connectivity Hardening

Administrator confirmation is bound to the exact enrollment
request identity, agent metadata, submission timestamp,
and enrollment deadline originally reviewed.

A confirmation is invalidated when the reviewed information
changes or the request leaves the pending state.

A previously invalidated confirmation must not automatically
reappear following a subsequent enrollment response.

Identical authoritative refreshes preserve an open
confirmation dialog.

Confirmation dialogs display the full request identity,
hostname, platform, agent version, and enrollment deadline.

Individual enrollment detail queries perform an authoritative
read whenever the detail route is mounted.

Cached enrollment information may be displayed during
refresh but cannot authorize an enrollment decision.

Individual enrollment detail queries do not automatically
retry failed reads. Polling, reconnection, and explicit
refresh provide subsequent read opportunities.

Connectivity loss during post-decision verification must
release the decision operation rather than leave the
interface indefinitely busy.

Interrupted verification keeps further decisions unavailable
until a successful authoritative refresh.

Recovery reads must never repeat an earlier approval or
rejection request.

### Unverified Metadata Presentation

Enrollment API response validation enforces UTF-8 byte
limits, rejects malformed Unicode strings and control
characters, and rejects leading or trailing Unicode
whitespace.

The console preserves the original enrollment metadata
in its application state and confirmation identity.

Displayed agent metadata is directionally isolated from
surrounding interface content.

Invisible Unicode formatting characters are represented
using explicit Unicode code point markers.

Literal backslashes are escaped to distinguish supplied
metadata from generated character markers.

These presentation safeguards apply to enrollment queues,
individual request details, and confirmation dialogs.

Ordinary international text remains supported.

Metadata presentation safeguards do not establish agent
identity or prevent every visually similar Unicode character
from being used for impersonation.

Administrators must independently verify the complete
enrollment request identity.

### Integrated Connectivity Regression Validation

The production HTTPS enrollment browser suite verifies
connectivity interruption following a committed
administrator approval.

The original decision request is processed by the actual
appliance.

The test interrupts the subsequent authoritative read
using browser network controls.

The console must release its busy state, prevent further
decisions, and allow authoritative verification after
connectivity is restored.

Recovering enrollment information must not replay the
original decision mutation.

The original agent must subsequently complete enrollment
using its existing persisted recovery state.

## Post-Enrollment Certificate Authentication

Successful enrollment establishes the registered device
identity and activates its bearer credential.

The agent monitoring command automatically establishes
the registered client certificate before initiating
heartbeat, inventory, or performance reporting.

Enrollment completion does not itself return a client
certificate or transmit an agent private key.

Existing completed enrollment state remains compatible
with the certificate provisioning workflow.

Client certificate provisioning, automatic renewal,
credential recovery, and telemetry authorization are
documented in [Agent Protocol](agent-protocol.md).