# RackOS Agent Protocol

The version 1 agent protocol is defined in
`api/proto/rackos/v1/agent.proto`.

Agents initiate outbound gRPC connections to the appliance
using verified TLS 1.3 transport.

The default appliance agent service address is
`127.0.0.1:50051`, configurable through `RACKOS_GRPC_ADDR`.

The agent service uses a certificate authority separate
from the management HTTPS certificate authority.

## Agent Enrollment

New agents require explicit administrator approval before
registering as monitored devices.

Possession of an enrollment invitation does not authorize
monitoring operations.

### Enrollment RPCs

| RPC | Authentication | Purpose |
| --- | --- | --- |
| SubmitEnrollment | Enrollment invitation | Submit or recover a pending request |
| GetEnrollmentStatus | Pending credential | Retrieve effective enrollment state |
| CompleteEnrollment | Pending credential | Complete approved enrollment |
| Enroll | Disabled | Legacy immediate enrollment |

Authentication credentials are transmitted using gRPC
authorization metadata in the form `Bearer CREDENTIAL`.

The legacy Enroll RPC returns FailedPrecondition and cannot
create a registered device.

### Credential Domains

| Prefix | Purpose |
| --- | --- |
| rackos_enroll_ | Single-use enrollment invitation |
| rackos_pending_ | Pending enrollment authentication |
| rackos_agent_ | Registered agent monitoring authentication |

Credentials contain 256 bits of cryptographically random
data encoded as canonical, unpadded Base64URL.

The appliance persists credential hashes rather than
recoverable plaintext credentials.

Pending credentials cannot authenticate heartbeat,
inventory, performance, or management API requests.

### Enrollment Submission

SubmitEnrollmentRequest contains:

| Field | Type | Description |
| --- | --- | --- |
| request_id | string | Agent-generated 128-bit lowercase hexadecimal identity |
| pending_token | string | Agent-generated pending enrollment credential |
| device | DeviceInfo | Self-reported agent metadata |

DeviceInfo contains hostname, os, architecture, and
agent_version.

Metadata must be nonempty, valid UTF-8, free of control
characters, and without leading or trailing Unicode
whitespace.

The hostname is limited to 255 UTF-8 bytes. Operating
system, architecture, and agent version are each limited
to 64 UTF-8 bytes.

The agent persists its original request information and
credentials before attempting submission.

Invitation consumption and pending request creation occur
within one database transaction.

An identical authenticated submission retry recovers the
original request without consuming another invitation.

### Enrollment Status

GetEnrollmentStatusRequest contains the original request_id.

Both submission and status retrieval return
EnrollmentStatusResponse:

| Field | Type | Description |
| --- | --- | --- |
| request_id | string | Original enrollment request identity |
| installation_id | string | Appliance installation identity |
| state | EnrollmentState | Effective enrollment state |
| expires_at | google.protobuf.Timestamp | Original enrollment deadline |

EnrollmentState values:

| Value | Name |
| --- | --- |
| 0 | ENROLLMENT_STATE_UNSPECIFIED |
| 1 | ENROLLMENT_STATE_PENDING |
| 2 | ENROLLMENT_STATE_APPROVED |
| 3 | ENROLLMENT_STATE_REJECTED |
| 4 | ENROLLMENT_STATE_EXPIRED |
| 5 | ENROLLMENT_STATE_COMPLETED |

Unspecified and unknown states must not be interpreted as
enrollment authorization.

The original enrollment deadline is 24 hours after
successful submission. Administrator approval does not
extend the deadline.

Expiration uses the appliance's persistent enrollment clock
rather than the agent's local wall clock.

The agent persists the first accepted appliance installation
identity and enrollment deadline before proceeding.

Subsequent responses must match this binding, including
after interruption and resumption.

### Enrollment Completion

CompleteEnrollmentRequest contains:

| Field | Type | Description |
| --- | --- | --- |
| request_id | string | Original enrollment request identity |
| agent_token | string | Previously persisted monitoring credential |

First-time completion requires an approved, unexpired
request and its original pending credential.

The appliance atomically creates the registered device,
activates the monitoring credential, and records completion.

CompleteEnrollmentResponse contains:

| Field | Type | Description |
| --- | --- | --- |
| request_id | string | Original enrollment request identity |
| device_id | string | Appliance-generated UUID version 4 |
| installation_id | string | Appliance installation identity |
| heartbeat_interval_seconds | uint32 | Configured heartbeat interval |

The monitoring credential is never echoed in the response.

Identical authenticated completion retries recover the
original registration while its device and monitoring
credential remain valid.

Completion retries cannot replace credentials, reverse
revocation, or recreate removed devices.

### Enrollment Status Codes

| Status | Meaning |
| --- | --- |
| OK | Successful operation or accepted identical retry |
| Unauthenticated | Missing or invalid enrollment authentication |
| InvalidArgument | Invalid request information or credential format |
| FailedPrecondition | Enrollment is not eligible for completion, or legacy enrollment is disabled |
| Internal | Sanitized appliance or persistence failure |
| Canceled | Operation canceled |
| DeadlineExceeded | Operation deadline exceeded |

Rejected and expired requests are represented through
authenticated enrollment status responses.

RPC diagnostics must not expose credential contents,
credential hashes, raw enrollment payloads, or internal
database errors.

### Enrollment Compatibility

Existing enrolled agents retain their original device
identity and monitoring credential.

Compatible upgraded agents automatically provision
client certificates before beginning telemetry.

Heartbeat, inventory, and performance reporting require
mutual TLS but do not require repeat enrollment when
the original credentials remain valid.

Fresh enrollment requires compatible agent and appliance
versions. New agents must not fall back to legacy immediate
enrollment.

See [Agent Enrollment Approval](agent-enrollment-approval.md)
for the complete enrollment lifecycle, transactional
authorization, clock rollback protection, local recovery,
and security guarantees.

## Agent Certificate Authentication

RackOS requires mutual TLS for registered agent
monitoring operations.

Enrollment and initial certificate provisioning use
server-authenticated TLS 1.3. The appliance requests
and verifies client certificates when presented.

Individual RPCs enforce their authentication
requirements.

| RPC | Bearer credential | Client certificate |
| --- | --- | --- |
| SubmitEnrollment | Enrollment invitation | Not required |
| GetEnrollmentStatus | Pending credential | Not required |
| CompleteEnrollment | Pending credential | Not required |
| ProvisionCertificate | Agent credential | Not required |
| RenewCertificate | Agent credential | Required |
| Heartbeat | Agent credential | Required |
| ReportInventory | Agent credential | Required |
| ReportPerformance | Agent credential | Required |

### Certificate Identity

Agent certificates are issued by the existing appliance
agent certificate authority.

The management HTTPS certificate authority remains
separate.

Each agent certificate contains a URI subject alternative
name identifying its appliance installation and device:

    rackos://INSTALLATION_ID/agents/DEVICE_ID

Both identities use canonical UUID version 4 encoding.

Agent certificates use locally generated ECDSA P-256
keys and are restricted to TLS client authentication.

Agent private keys are never transmitted to the appliance.

### Certificate Provisioning

ProvisionCertificateRequest contains:

| Field | Type | Description |
| --- | --- | --- |
| device_id | string | Registered device identity |
| csr_der | bytes | DER-encoded certificate signing request |

The agent generates its private key and certificate
signing request locally.

The private key and exact CSR must be durably persisted
before the request is transmitted.

Initial provisioning authenticates the registered agent's
existing bearer credential over verified TLS.

The appliance verifies the CSR and determines the
certificate identity independently of the agent.

An identical provisioning retry recovers the original
certificate while that registration remains eligible.

A different CSR cannot replace an established
certificate registration using bearer authentication alone.

Initial provisioning relies on the confidentiality of
the existing agent bearer credential until the first
certificate registration has been established.

### Certificate Response

ProvisionCertificate and RenewCertificate return
AgentCertificateResponse:

| Field | Type | Description |
| --- | --- | --- |
| device_id | string | Registered device identity |
| installation_id | string | Appliance installation identity |
| generation | int64 | Persistent certificate generation |
| certificate_der | bytes | DER-encoded client certificate |

The initial certificate generation is one.

Each successful renewal increments the generation.

The response is returned only after the registration
has been committed.

The agent validates the certificate chain, identity,
public key, permitted usage, validity period, and
expected generation before activating the certificate.

### Certificate Lifetime and Renewal

Agent certificates have a nominal lifetime of 30 days,
subject to the issuing CA's remaining validity.

Automatic renewal begins when seven days or less
remain before certificate expiration.

RenewCertificateRequest contains the registered device
identity and a new DER-encoded CSR.

Renewal requires both the existing agent bearer
credential and a registered TLS client certificate.

Each new certificate generation uses a fresh private key.

The appliance retains the current and immediately
previous registered certificates.

The previous certificate remains eligible until its
expiration or replacement by a subsequent rotation,
subject to credential revocation and registration checks.

This overlap permits recovery when a renewal commits
but its response is lost.

An identical renewal retry returns the existing
replacement certificate rather than issuing another.

A previous certificate cannot initiate a different
renewal operation.

After activating the replacement credentials, the agent
establishes a new monitoring connection using the
new certificate.

### Persistent Credential State

The existing agent.json enrollment identity remains
unchanged.

Agent certificate credentials are stored separately in:

    agent-tls.json

The file contains the current certificate, its private
key, generation, and any pending private key and CSR.

Certificate state requires a private directory and
a regular file with mode 0600.

Credential activation and pending request removal are
published as a single atomic state update.

File and directory synchronization provide durable
publication before remote requests or local activation.

The agent retains exclusive ownership of its state
directory while the monitoring lifecycle is running.

Recognized abandoned temporary certificate files are
reconciled during startup under the same lock.

Corrupt or insecure credential state is not silently
replaced.

### Telemetry Authorization

The appliance authenticates every telemetry RPC using:

- A verified TLS client certificate.
- An exact registered certificate identity.
- The requested registered device identity.
- The corresponding active agent bearer credential.
- Current certificate validity and revocation state.

Certificate identity is obtained from the authenticated
TLS transport, never from arbitrary request metadata.

Authentication and telemetry persistence occur within
the same database transaction.

Revocation and device removal prevent subsequent
authenticated operations, including requests sent over
previously established TLS connections.

Bearer-only telemetry authentication is not supported.

### Certificate RPC Status Codes

| Status | Meaning |
| --- | --- |
| OK | Certificate registered or identical retry recovered |
| Unauthenticated | Invalid or missing agent bearer credential or registered client certificate |
| InvalidArgument | Invalid certificate request or identity |
| FailedPrecondition | Registration conflict or renewal not due |
| Unavailable | Certificate service or transport unavailable |
| Internal | Sanitized appliance operation failure |
| Canceled | Operation canceled |
| DeadlineExceeded | Operation deadline exceeded |

### Upgrade Compatibility

Existing enrolled agents retain their device identity
and original bearer credential.

On first execution after upgrading, an agent provisions
its client certificate automatically.

The appliance and agents must run compatible versions
supporting certificate provisioning and mutual TLS.

Older agents cannot submit bearer-only telemetry to
an upgraded appliance.

Upgraded agents do not fall back to bearer-only
monitoring when certificate provisioning fails.

### Recovery and Current Limitations

Interrupted provisioning and renewal reuse the
persisted private key and exact CSR.

Monitoring pauses while certificate renewal is being
completed.

Temporary certificate request failures use bounded
retry backoff.

Expired certificates or lost private keys require
administrator intervention and fresh enrollment.

Deleting local certificate state does not authorize
replacement of an existing appliance registration.

Automatic agent bearer credential rotation and automated
appliance CA replacement are not implemented.

Secure agent certificate state storage is currently
supported on Linux and macOS.

## Hardware Inventory Reporting

The ReportInventory RPC allows authenticated agents to
submit hardware inventory snapshots to the appliance.

### Request

ReportInventoryRequest contains:

- device_id: Registered device identity.
- inventory: HardwareInventory snapshot.

The existing agent bearer credential must be supplied
through gRPC authorization metadata.

Reports are transmitted over mutually authenticated
TLS 1.3 connections using registered agent certificates.

### Inventory Fields

| Field | Type | Required |
| --- | --- | --- |
| hostname | string | Yes |
| os | string | Yes |
| architecture | string | Yes |
| logical_cpus | uint32 | Yes |
| host_logical_cpus | uint32 | No |
| physical_cores | uint32 | No |
| cpu_model | string | No |
| cpu_manufacturer | string | No |
| memory_bytes | uint64 | No |
| hardware_model | string | No |
| os_version | string | No |
| kernel_version | string | No |
| boot_time_unix_millis | int64 | No |
| collected_at_unix_millis | int64 | Yes |

Unavailable optional fields use their Protocol Buffers
default values.

Timestamps are represented as Unix milliseconds.

### Validation

The appliance authenticates the reporting device before
validating the inventory payload.

Validation enforces:

- Required inventory fields.
- Valid UTF-8 text.
- Maximum string lengths.
- No control characters.
- No leading or trailing whitespace.
- Positive and bounded logical CPU counts.
- Valid CPU topology.
- Signed 64-bit memory capacity compatibility.
- Positive collection timestamps.
- Maximum future clock skew of five minutes.
- Boot timestamps that do not follow collection timestamps.

Authentication and validation do not establish the
accuracy of hardware information supplied by an agent.


### Response

ReportInventoryResponse contains an accepted boolean.

On appliances supporting persistent inventory storage,
an accepted response indicates that the inventory
transaction has successfully committed or that an
identical previously stored snapshot was recognized.

Older validation-only appliance implementations may
acknowledge reports without persisting them.

Older snapshots are rejected to prevent overwriting
newer hardware information.



### Status Codes

| Status | Description |
| --- | --- |
| OK | Inventory committed or identical retry accepted |
| Unauthenticated | Invalid or missing agent bearer credential or registered client certificate |
| InvalidArgument | Invalid inventory snapshot |
| FailedPrecondition | Snapshot older than stored inventory |
| AlreadyExists | Conflicting snapshot collection timestamp |
| Internal | Internal appliance or database failure |
| Canceled | Request canceled |
| DeadlineExceeded | Request deadline exceeded |
| Unimplemented | Inventory reporting not supported |


### Security

- Existing agent credentials are reused.
- Enrollment, heartbeat, and inventory RPCs share
  bearer credential extraction logic.
- Cross-device credential usage is rejected.
- Revoked and removed devices cannot authenticate.
- Invalid field contents are not echoed in validation errors.
- Inventory reporting does not update heartbeat timestamps.
- The reporting handler does not log credentials or inventory.

### Compatibility

Inventory reporting is an additive extension to the
version 1 agent protocol.

Inventory reporting requires a registered client
certificate and an active agent bearer credential.

Agents must support the appliance's certificate
authentication requirements.


### Current Limitations

- Only the latest inventory snapshot is retained.
- No inventory retrieval REST API.
- No historical inventory storage.
- Reporting intervals are not configurable.
- Retry jitter is not implemented.

Agents automatically collect inventory at startup and
refresh it every six hours after successful reporting.

See inventory-storage.md for persistence and scheduling
details.


## Performance Reporting

The ReportPerformance RPC allows authenticated agents
to submit historical performance snapshots to the
appliance.

Performance reporting is an additive extension to
version 1 of the agent protocol.

### Request

ReportPerformanceRequest contains:

| Field | Type | Required |
| --- | --- | --- |
| device_id | string | Yes |
| sample_id | string | Yes |
| snapshot | PerformanceSnapshot | Yes |

The device_id identifies the registered agent.

The sample_id contains a cryptographically random
128-bit identity encoded as 32 lowercase hexadecimal
characters.

The same sample identity must be retained throughout
all retries of an existing performance report.

### Performance Snapshot

PerformanceSnapshot contains:

| Field | Type | Required |
| --- | --- | --- |
| collected_at | google.protobuf.Timestamp | Yes |
| cpu | CPUPerformance | Yes |
| memory | MemoryPerformance | Yes |
| storage | StoragePerformance | Yes |
| network | NetworkPerformance | Yes |

CPU measurements include aggregate utilization and
the actual sampling interval.

Memory measurements include total, available, and
used bytes, together with utilization.

Storage measurements include filesystem capacity,
cumulative disk activity, and calculated disk rates.

Network measurements include interface metadata,
cumulative activity counters, and calculated
interface rates.

Optional numeric fields preserve the distinction
between an unavailable value and an explicit zero.

See api/proto/rackos/v1/agent.proto for the complete
message definitions.

### Authentication

Reports use the existing agent bearer credential
through gRPC authorization metadata.

    authorization: Bearer AGENT_TOKEN

Reports are transmitted over mutually authenticated
TLS 1.3 connections using registered agent certificates.

The appliance authenticates the reporting device
before validating the performance payload.

Cross-device credential usage is rejected.

### Validation

Performance validation enforces:

- Required report and snapshot fields.
- Valid device and sample identities.
- Valid collection timestamps.
- Maximum future clock skew of five minutes.
- Finite CPU and memory utilization percentages.
- Consistent memory capacity accounting.
- Consistent filesystem capacity accounting.
- Valid measurement sampling intervals.
- Bounded collection sizes.
- Valid UTF-8 measurement identifiers.
- Unique disk counter identities.
- Unique network interface names and indexes.
- Valid disk and network rate associations.
- Finite, nonnegative activity rates.
- Valid optional link speed measurements.

Sampling intervals must be between 1 and 60000
milliseconds.

Each filesystem, disk, disk rate, network interface,
and interface rate collection supports at most 256
entries.

Measurement identifiers support a maximum encoded
length of 1024 bytes.

Older collection timestamps are permitted.

A report may contain no eligible filesystem, disk,
or network interface records.

The maximum serialized performance reporting request
size is 512 KiB.

The gRPC transport also enforces its existing
1 MiB message size limit.

### Response

ReportPerformanceResponse contains:

| Field | Type | Description |
| --- | --- | --- |
| accepted | bool | Successful report acceptance |
| sample_id | string | Acknowledged sample identity |
| received_at | google.protobuf.Timestamp | Original appliance receipt timestamp |

An accepted response indicates that the performance
transaction has committed or that an identical
previously committed sample was recognized.

The response sample identity must match the request.

Receipt timestamps originate from the appliance
clock and use millisecond precision.

Identical retries return the original receipt
timestamp without modifying the stored record.

The agent validates acceptance, sample identity,
and receipt timestamp before clearing a pending report.

An invalid acknowledgement does not establish whether
the appliance persisted the report.

### Status Codes

| Status | Description |
| --- | --- |
| OK | Sample committed or identical retry accepted |
| Unauthenticated | Invalid or missing agent bearer credential or registered client certificate |
| InvalidArgument | Invalid performance report |
| ResourceExhausted | Reporting or transport resource limit exceeded |
| AlreadyExists | Sample identity conflicts with stored content |
| Internal | Appliance or persistence failure |
| Canceled | Request canceled |
| DeadlineExceeded | Request deadline exceeded |
| Unimplemented | Performance reporting not supported |

### Persistence Semantics

Performance samples are stored independently using
the device identity and sample identity.

Collection timestamps are not unique record
identifiers.

Multiple samples may share a collection timestamp.

Out-of-order historical samples are accepted when
otherwise valid.

Existing historical samples are not overwritten by
new reports.


### Historical Retention

The appliance may automatically delete historical
performance samples according to its configured
retention policy.

Expiration is based on appliance receipt timestamps
rather than agent collection timestamps.

Automatic retention does not modify the reporting
RPC contract or require agent reenrollment.

Identical retries preserve the original receipt
timestamp while the original sample remains stored.

If the original sample has been deleted, a subsequent
report with the same sample identity may be accepted
as a new historical record when authentication and
validation succeed.

The newly accepted record receives a new appliance
receipt timestamp.

Successful acknowledgement establishes persistence
at the time of acknowledgement, not indefinite
historical availability.

The appliance does not maintain permanent
deduplication records for expired samples.

See [Historical Performance Retention](performance-retention.md)
for expiration policy and storage management.


### Automatic Reporting

Agents collect performance measurements at startup.

After successful acknowledgement, the performance
worker waits 60 seconds before collecting again.

Temporary reporting failures preserve the pending
report and retry using exponential backoff.

Retry intervals begin at five seconds and are capped
at 60 seconds.

Pending reports expire after 15 minutes.

Only one pending performance report is retained.

Authentication failures terminate authenticated
agent operation.

Unsupported performance reporting does not prevent
heartbeat or hardware inventory monitoring.

### Compatibility

Performance reporting requires mutually authenticated
TLS and an active agent bearer credential.

Existing enrolled agents can continue reporting after
upgrading and provisioning their client certificates.

Performance reporting does not require repeat enrollment
when the existing agent identity remains valid.

Performance reporting may be disabled when a compatible
appliance returns Unimplemented for the reporting RPC.

Certificate authentication itself is mandatory.

### Security

- Existing agent credentials are reused.
- Authentication and persistence are transactional.
- Successful acknowledgement follows transaction commit.
- Cross-device reporting is rejected.
- Revoked credentials cannot report historical samples.
- Performance reporting does not update heartbeat timestamps.
- Raw performance payloads and credentials are not logged.
- Client-facing errors do not expose database details.

Authentication and validation do not establish the
accuracy of performance information supplied by
an agent.

See performance-storage.md for historical persistence,
retry behavior, and current limitations.


### Historical Performance Access

Successfully acknowledged performance samples
are available through the appliance's read-only
Management API while the samples remain stored.

The Management API supports:

- Latest collected performance snapshot retrieval.
- Historical time-range filtering.
- Cursor-based historical pagination.
- Precision-preserving JSON serialization.

Management API access is separate from the
authenticated agent gRPC reporting protocol.

Agents do not require Management API access
to submit performance measurements.

Management API retrieval does not modify agent
credentials, device heartbeat timestamps, or
stored performance snapshots.

See [management-api.md](management-api.md) for
endpoint definitions and response formats.