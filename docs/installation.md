# RackOS Installation Guide

RackOS is a local-first infrastructure monitoring platform designed
for home labs and self-hosted environments.

This guide covers building, configuring, and running RackOS from
source, including the integrated web management console and local
and remote monitoring agents.

> **Development status:** RackOS is currently pre-alpha software.
> Installation packages, automated installers, and production
> deployment support are not yet available. Features, configuration,
> and storage formats may change during development.

## Table of Contents

- [Supported Platforms](#supported-platforms)
- [Prerequisites](#prerequisites)
- [Download RackOS](#download-rackos)
- [Build RackOS](#build-rackos)
- [Initialize the Appliance](#initialize-the-appliance)
- [Configure the Administrator](#configure-the-administrator)
- [Start the Appliance](#start-the-appliance)
- [Access the Management Console](#access-the-management-console)
- [Enroll a Local Agent](#enroll-a-local-agent)
- [Monitor Remote Machines](#monitor-remote-machines)
- [Configuration](#configuration)
- [Starting and Stopping RackOS](#starting-and-stopping-rackos)
- [Runtime Data](#runtime-data)
- [Updating RackOS](#updating-rackos)
- [Troubleshooting](#troubleshooting)
- [Security Considerations](#security-considerations)
- [Current Limitations](#current-limitations)
- [Additional Documentation](#additional-documentation)

## Supported Platforms

RackOS currently supports source-based appliance builds and
native agent monitoring on Linux and macOS.

| Platform | Appliance | Monitoring Agent |
| --- | --- | --- |
| Linux | Supported | Supported |
| macOS | Supported | Supported |
| Windows | Not currently supported | Planned |

Platform support remains experimental during pre-alpha
development.

Dedicated RackOS hardware is not required. An existing physical
machine or virtual machine can be used to evaluate the software.

## Prerequisites

The following dependencies are required to build the RackOS
appliance and integrated web management console.

| Dependency | Requirement |
| --- | --- |
| Git | Required |
| Go | Version specified in `go.mod` |
| Node.js | 22.12 or later; Node.js 24 recommended |
| npm | Required for frontend dependency management |
| Bash | Required for the enrollment examples in this guide |

Download and installation instructions for these dependencies
are available at:

- [Git](https://git-scm.com/downloads)
- [Go](https://go.dev/dl/)
- [Node.js](https://nodejs.org/)

Verify the installed dependencies:

```bash
git --version
go version
node --version
npm --version
```

Node.js and npm are only required when building the integrated
web console. They are not required to run the resulting
appliance executable or build a standalone monitoring agent.

RackOS uses SQLite for local data persistence. A separate
database server is not required.

The Protocol Buffers compiler and Go protocol generators are
not required for a normal installation. They are only needed
when modifying protocol definitions.

## Download RackOS

Clone the RackOS repository:

```bash
git clone https://github.com/tschleining/rackos.git
cd rackos
```

Unless otherwise specified, all commands in this guide should
be executed from the root of the repository.

Use the default `main` branch for the current development
baseline.

## Build RackOS

### Build the Integrated Appliance

Build the RackOS appliance with its embedded web management
console:

```bash
./scripts/build-appliance.sh
```

The build script:

1. Installs locked frontend dependencies.
2. Validates frontend TypeScript definitions.
3. Builds the production web console.
4. Prepares the embedded frontend assets.
5. Compiles the integrated RackOS appliance.

The resulting executable is located at:

```text
bin/rackosd-web
```

The integrated executable serves both the browser-based
management console and the authenticated management API.

A separate frontend server is not required.

### Build the Administrative CLI

```bash
go build -o bin/rackosctl ./cmd/rackosctl
```

The administrative CLI provides commands for administrator
management, enrollment invitations, registered devices,
and storage administration.

### Build the Monitoring Agent

```bash
go build -o bin/rackos-agent ./cmd/rackos-agent
```

After completing the build, the following executables should
be available:

```text
bin/
  rackosd-web
  rackosctl
  rackos-agent
```

| Executable | Purpose |
| --- | --- |
| `rackosd-web` | RackOS appliance with embedded web console |
| `rackosctl` | Administrative command-line utility |
| `rackos-agent` | Host monitoring agent |

## Initialize the Appliance

Run the integrated appliance for the first time:

```bash
./bin/rackosd-web
```

On a new installation, RackOS initializes its local database
and exits with administrator initialization instructions.

This behavior is expected.

RackOS requires an initialized administrator account before
starting network services.

The default runtime data directory is:

```text
./data
```

RackOS creates and manages the required runtime directories
during initialization and startup.

## Configure the Administrator

With the appliance stopped, initialize an administrator
account:

```bash
./bin/rackosctl admin init \
  --username admin \
  --confirm-offline \
  --data-dir ./data
```

Enter and confirm the administrator password when prompted.

Passwords are entered interactively without being displayed
in the terminal.

Administrator passwords must contain between 15 and 128
Unicode characters after normalization and satisfy the
RackOS password policy.

RackOS rejects commonly used passwords and predictable
RackOS-specific passwords.

Verify administrator initialization:

```bash
./bin/rackosctl admin status \
  --data-dir ./data
```

> The appliance must be stopped during administrator
> initialization and password recovery. The
> `--confirm-offline` option confirms that the operator
> has stopped the appliance; it does not automatically
> stop or lock the running process.

## Start the Appliance

Start the initialized appliance:

```bash
./bin/rackosd-web
```

The appliance starts its management HTTPS server and agent
gRPC server.

The default network addresses are:

| Service | Address |
| --- | --- |
| Management HTTPS | `127.0.0.1:8080` |
| Agent gRPC | `127.0.0.1:50051` |

Keep the appliance running while completing the remaining
installation steps.

Both services bind to loopback addresses by default.

Remote agent connections can be explicitly enabled as
described later in this guide.

The management console remains local-only.

## Access the Management Console

RackOS requires HTTPS for all management communication.

During startup, RackOS generates a local management
certificate authority.

The public management CA certificate is located at:

```text
./data/management-pki/ca.crt
```

Verify the certificate through a trusted local setup process
and configure your browser or operating system to trust it.

Certificate trust configuration varies by operating system
and browser.

Where available, prefer a dedicated browser profile or
certificate trust configuration for evaluating RackOS.

Do not bypass certificate verification or ignore certificate
warnings.

Open the management console:

[https://127.0.0.1:8080](https://127.0.0.1:8080)

Sign in using the administrator account created during
initialization.

The management console provides access to:

- Appliance health and readiness information.
- Pending agent enrollment requests.
- Enrollment approval and rejection.
- Registered devices.
- Hardware inventory.
- CPU utilization.
- Memory utilization.
- Filesystem capacity.
- Disk activity.
- Network activity.
- Historical performance measurements.
- Appliance-native monitoring health checks.
- Monitoring configuration and current health information.
- Retained monitoring execution history.
- Monitoring check creation, editing, enablement, disablement,
  and deletion.

Some measurements may not be available on every operating
system or hardware configuration.

HTTPS and administrator authentication cannot be disabled.

## Enroll a Local Agent

A local monitoring agent can be used to monitor the same
machine running the RackOS appliance.

This is recommended for evaluating a new RackOS installation
before configuring remote agents.

Open a second terminal and navigate to the RackOS repository.

Ensure the appliance is running.

### Create an Enrollment Invitation

RackOS uses short-lived, single-use enrollment invitations.

The agent uses a separate appliance CA certificate located at:

```text
./data/pki/ca.crt
```

This certificate is distinct from the management HTTPS CA.

Verify the authenticity of the agent CA before using it
for enrollment.

Run the following command in Bash to generate an invitation
and securely pass it to the agent through standard input:

```bash
(
  set -o pipefail

  ./bin/rackosctl enrollment create \
    --ttl 15m \
    --data-dir ./data | \
    ./bin/rackos-agent enroll \
      --address 127.0.0.1:50051 \
      --ca ./data/pki/ca.crt \
      --state-dir ./data/agent-local
)
```

The invitation expires after 15 minutes and can only be used
to submit one enrollment request.

A valid invitation does not automatically authorize a device
to begin monitoring.

### Approve the Enrollment Request

The agent submits an enrollment request and waits for
administrator approval.

In the management console:

1. Sign in as an administrator.
2. Navigate to Enrollments.
3. Locate the pending enrollment request.
4. Compare the complete request ID displayed by the agent
   with the request ID displayed in the console.
5. Verify that the request belongs to the intended machine.
6. Approve the request.

The agent automatically completes enrollment after approval
and securely persists its monitoring identity.

Pending enrollment requests expire 24 hours after successful
submission. Administrator approval does not extend this
deadline.

### Start the Local Agent

After enrollment completes successfully, run:

```bash
./bin/rackos-agent run \
  --state-dir ./data/agent-local
```

The agent establishes a verified TLS connection to the
appliance and automatically provisions its client
certificate when necessary.

The agent then establishes a mutually authenticated
TLS connection and begins reporting monitoring
information.

Client certificates are renewed automatically before
expiration.

The enrolled machine should appear in the registered
device list in the management console.

Keep the agent running to continue collecting measurements.

### Verify Monitoring

Open the registered device in the management console.

Verify that available information includes:

- Device identity and hostname.
- Operating system and architecture.
- Agent version.
- Heartbeat and connectivity status.
- Hardware inventory.
- CPU and memory utilization.
- Filesystem capacity.
- Disk and network activity.

Historical charts populate as measurements are collected.

## Monitor Remote Machines

RackOS agents can monitor additional machines over the
local network.

Agents initiate outbound connections to the appliance.
The monitoring agent does not require an inbound network
listener.

The following examples assume that the RackOS appliance
has a LAN IP address of `192.168.1.100`.

Replace this address with the actual IP address of your
appliance.

### Configure the Appliance Network Address

Stop the running appliance using `Ctrl+C`.

Restart the appliance with its agent service bound to the
appropriate LAN IP address:

```bash
RACKOS_GRPC_ADDR=192.168.1.100:50051 \
  ./bin/rackosd-web
```

RackOS includes the configured bind IP address in its
agent TLS certificate identities.

The management HTTPS service remains bound to its default
loopback address.

Configure the appliance firewall to allow incoming TCP
connections on port `50051` from trusted monitoring hosts.

Do not expose the agent service directly to the public
internet.

A stable IP address or DHCP reservation is recommended
for the appliance.

> Changing the agent service from its loopback address to
> a LAN address may require existing local agents to use
> the new address when connecting.

### Optional DNS Configuration

If agents connect using a DNS hostname instead of the
appliance IP address, configure that hostname as an
additional TLS certificate identity.

For example:

```bash
RACKOS_GRPC_ADDR=192.168.1.100:50051 \
RACKOS_GRPC_TLS_NAMES=rackos.home.arpa \
  ./bin/rackosd-web
```

The hostname must resolve to the appliance IP address
from the monitored machines.

Multiple additional certificate identities can be supplied
as a comma-separated list.

The agent must connect using an IP address or hostname
included in the appliance TLS certificate.

### Build the Remote Agent

On the machine you want to monitor, install Git and the
required Go version.

Clone the repository:

```bash
git clone https://github.com/tschleining/rackos.git
cd rackos
```

Build the agent:

```bash
mkdir -p bin

go build -o bin/rackos-agent ./cmd/rackos-agent
```

Node.js and npm are not required when building only the
monitoring agent.

Verify the executable:

```bash
./bin/rackos-agent version
```

### Obtain the Appliance Agent CA

Securely transfer the following public certificate from
the RackOS appliance:

```text
./data/pki/ca.crt
```

Save the certificate on the remote machine as:

```text
./rackos-ca.crt
```

Verify the authenticity of the certificate through a
trusted channel before proceeding.

Only transfer the public CA certificate.

Never distribute appliance CA private keys or other
private key material.

### Create a Remote Enrollment Invitation

On the RackOS appliance, generate a new enrollment
invitation:

```bash
./bin/rackosctl enrollment create \
  --ttl 15m \
  --data-dir ./data
```

Securely provide the invitation to the operator of the
remote machine.

Each machine requires its own enrollment invitation.

Do not publish enrollment invitations in logs, issue
reports, screenshots, or other diagnostic output.

### Enroll the Remote Agent

On the remote machine, run the following commands in Bash.

The invitation is entered without being displayed and is
passed to the agent through standard input.

```bash
(
  set +x
  set -o pipefail

  read -r -s -p "Enrollment invitation: " invitation
  printf '\n' >&2

  printf '%s\n' "$invitation" | \
    ./bin/rackos-agent enroll \
      --address 192.168.1.100:50051 \
      --ca ./rackos-ca.crt \
      --state-dir ./data/agent
)
```

Paste or enter the invitation when prompted.

The agent establishes a verified TLS connection to the
appliance and submits its enrollment request.

In the appliance management console:

1. Locate the pending enrollment request.
2. Verify the complete request ID with the remote agent
   operator.
3. Approve the enrollment.
4. Allow the remote agent to finish enrollment.

Never supply enrollment invitations through command-line
arguments.

### Start the Remote Agent

After successful enrollment, start monitoring:

```bash
./bin/rackos-agent run \
  --state-dir ./data/agent
```

The remote machine should appear in the appliance
management console and begin reporting measurements.

Repeat this process for each machine you want to monitor.

## Configuration

RackOS appliance configuration is currently provided
through environment variables.

| Variable | Default |
| --- | --- |
| `RACKOS_HTTP_ADDR` | `127.0.0.1:8080` |
| `RACKOS_GRPC_ADDR` | `127.0.0.1:50051` |
| `RACKOS_DATA_DIR` | `./data` |
| `RACKOS_LOG_LEVEL` | `info` |
| `RACKOS_MANAGEMENT_TLS` | `true` |
| `RACKOS_GRPC_TLS_NAMES` | Additional identities not configured |
| `RACKOS_MONITORING_ALLOWED_NETWORKS` | Empty (deny all destinations) |

### Network Configuration

`RACKOS_HTTP_ADDR` controls the management HTTPS
listen address.

Management services require an explicit loopback IP
address. Remote management is not currently supported.

`RACKOS_GRPC_ADDR` controls the agent gRPC listen address.

An explicit LAN IP address can be configured to permit
remote agent connections.

`RACKOS_GRPC_TLS_NAMES` provides additional IP addresses
or DNS names for agent TLS certificate verification.

### Data Directory

`RACKOS_DATA_DIR` controls the appliance runtime data
directory.

For example:

```bash
RACKOS_DATA_DIR=/path/to/rackos/data \
  ./bin/rackosd-web
```

Administrative commands must use the same data directory
as the running appliance.

When using a custom data directory, update the certificate
paths and administrative commands accordingly.

### Logging

Supported log levels are:

- `debug`
- `info`
- `warn`
- `error`

For example:

```bash
RACKOS_LOG_LEVEL=debug \
  ./bin/rackosd-web
```

Agent debug logging can be enabled separately:

```bash
./bin/rackos-agent run \
  --debug \
  --state-dir ./data/agent-local
```


### Appliance-Native Monitoring

The appliance automatically starts its native
monitoring scheduler after successful initialization.

The scheduler supports TCP, HTTP, and verified HTTPS
health checks independently of registered agents.

Outbound monitoring connections are denied by default.

To permit selected private IPv4 destination networks,
configure the appliance environment:

```bash
RACKOS_MONITORING_ALLOWED_NETWORKS=192.168.1.0/24,10.10.20.0/24 \
  ./bin/rackosd-web
```

Replace the example CIDRs with networks that the
appliance is explicitly authorized to monitor.

The configuration accepts comma-separated, canonical
RFC 1918 IPv4 CIDRs without whitespace.

Invalid, duplicate, overlapping, or nonprivate
network prefixes prevent appliance startup.

Loopback, link-local, broadcast, multicast, public,
and appliance-owned destination addresses remain
prohibited.

Changing the permitted networks requires an appliance
restart.

Configuring destination networks does not automatically
discover infrastructure or create health checks.


Native health checks can be created and administered
through the authenticated management console or
monitoring management API.

New checks are always disabled.

Leave the destination network environment variable unset
unless the appliance is explicitly authorized to monitor
selected private IPv4 networks.

#### Create a Native Monitoring Check

Open the integrated management console:

    https://127.0.0.1:8080/monitoring

Sign in as the appliance administrator and select
Create check.

Configure the monitoring target using the structured
configuration form.

For example:

| Setting | Example |
| --- | --- |
| Check name | NAS connectivity |
| Protocol | TCP |
| Target address | 192.168.1.10 |
| Target port | 443 |
| Execution interval | 60 seconds |
| Execution timeout | 5 seconds |

Replace the example address and port with an actual
service that the appliance is authorized to monitor.

TCP checks verify connection establishment.

HTTP checks additionally require an origin-relative
request path, such as `/health`.

HTTPS checks verify the remote certificate chain and
server identity. An optional lowercase ASCII TLS
server name can be supplied for certificate identity
verification.

The TLS server name does not change the outbound
connection destination or authorize DNS resolution.

Select Create check to persist the configuration.

The new check begins at configuration revision 1
and remains administratively disabled.

Creating a check does not initiate monitoring
connections.

#### Enable Monitoring Execution

Open the individual monitoring check and select
Enable check.

Review the confirmation and select Confirm enablement.

The appliance scheduler discovers the enabled
configuration and begins scheduled execution.

The check initially reports unknown health until an
applicable result establishes its current health.

Effective health states include:

| State | Meaning |
| --- | --- |
| Healthy | A current applicable execution succeeded |
| Unhealthy | A current applicable execution detected target failure |
| Unknown | No current trustworthy health result |
| Disabled | Scheduled execution is administratively disabled |

A destination policy rejection establishes unknown
health rather than unhealthy target status.

If the destination is denied, review the appliance's
configured destination network policy.

Do not disable certificate verification or broaden
network permissions unnecessarily.

#### Inspect Execution History

The individual check page displays its current
configuration, administrative state, configuration
revision, and latest applicable execution.

Execution history is refreshed independently of
current check status.

Select Refresh history to retrieve retained execution
results.

Select Load more executions when additional historical
results are available.

The appliance retains up to 1024 execution results
per check.

History may contain results from previous configuration
revisions.

Earlier revision results do not establish the effective
health of the current configuration.

#### Edit a Monitoring Check

Select Edit configuration from the individual check
page.

Modify the configuration and select Save configuration.

Configuration replacement preserves the existing
administrative enabled state.

A changed configuration increments the configuration
revision.

If another administrator changes the configuration
while editing, the console preserves the unsaved
draft and blocks submission against the obsolete
revision.

Review the current configuration before explicitly
discarding the outdated draft and attempting another
update.

#### Disable or Delete a Monitoring Check

Select Disable check and confirm the operation to
stop scheduled execution.

Disabling preserves the configuration and previously
retained execution history.

Select Delete check and confirm deletion to permanently
remove the configuration and its execution history.

Deletion cannot be undone.

Administrative audit records survive check deletion.

#### Recover From an Administrative Operation Failure

Monitoring mutations are never automatically replayed.

If the console cannot confirm an administrative
operation, it retrieves authoritative appliance
information before allowing further changes.

If recovery cannot complete, use Refresh monitoring
state after connectivity has been restored.

An uncertain creation request may already have
committed on the appliance.

Review the complete, successfully retrieved monitoring
collection before acknowledging the uncertain creation
outcome.

A successful collection read does not conclusively
establish that an earlier timed-out transaction can
never subsequently commit.

See [Appliance-Native Monitoring Management API](monitoring-api.md)
for authenticated configuration contracts.

See [Web Management Console](web-console.md)
for browser behavior and administrative recovery.

### Performance Retention

Automatic performance data retention is configurable.

By default, automatic deletion of historical performance
measurements is disabled.

For example, to retain 30 days of historical performance
data:

```bash
RACKOS_PERFORMANCE_RETENTION=720h \
  ./bin/rackosd-web
```

Automatic retention permanently removes eligible historical
performance measurements.

Review the retention policy before enabling automatic
deletion.

Additional retention configuration options are documented
in [Performance Retention](performance-retention.md).

### Management HTTPS

Management HTTPS is mandatory.

Setting `RACKOS_MANAGEMENT_TLS=false` is not supported
and causes configuration validation to fail.

RackOS requires TLS 1.3 for management communication.

## Starting and Stopping RackOS

RackOS currently runs as a foreground process when
started using the commands in this guide.

### Start the Appliance

```bash
./bin/rackosd-web
```

### Stop the Appliance

Press `Ctrl+C` in the terminal running the appliance.

RackOS handles the shutdown signal and performs an
orderly shutdown of its network services.

### Start an Existing Agent

An enrolled agent does not require a new enrollment
invitation each time it starts.

Use the existing agent state directory:

```bash
./bin/rackos-agent run \
  --state-dir ./data/agent-local
```

For a remote agent:

```bash
./bin/rackos-agent run \
  --state-dir ./data/agent
```

### Stop an Agent

Press `Ctrl+C` in the terminal running the agent.

Stopping an agent does not remove its registered device
or delete previously collected measurements.

### Override an Agent Address

An enrolled agent can temporarily connect using a
different appliance address:

```bash
./bin/rackos-agent run \
  --address 192.168.1.100:50051 \
  --state-dir ./data/agent-local
```

The new address must match a valid TLS certificate
identity for the trusted appliance.

This option does not permanently modify the stored
appliance address.

### Automatic Startup

Official systemd services, launchd configurations,
and automated service installers are not currently
provided.

The appliance and agents must be started manually or
managed using an operator-provided service configuration.

## Runtime Data

RackOS stores appliance data locally.

The default runtime data directory contains the appliance
database, installation identity, certificate authorities,
and related runtime information.

The local installation examples also place agent state
inside the runtime data directory.

Runtime data may include:

- Administrator authentication information.
- Registered device identities.
- Enrollment records.
- Credential hashes.
- Hardware inventory.
- Historical performance measurements.
- Administrator audit records.
- Appliance certificates and private keys.
- Local agent monitoring credentials.

Runtime data is not intended to be committed to
version control.

Preserve the runtime data directory when rebuilding
or updating RackOS.

Deleting runtime data may permanently remove the
appliance identity, registered devices, administrative
configuration, and collected monitoring history.

Protect runtime directories and backups from
unauthorized access.

Agent state includes the completed enrollment identity
in agent.json and the certificate credentials in
agent-tls.json.

Both files must be preserved when updating or
backing up an enrolled agent.

Certificate state contains private keys and must
never be committed to version control or included
in diagnostic reports.

## Updating RackOS

RackOS does not currently provide an automated update
mechanism.

Source-based installations can be updated using Git.

### Before Updating

1. Review recent repository changes for compatibility
   considerations.
2. Stop the appliance and monitoring agents.
3. Create a secure backup of the appliance runtime
   data directory.
4. Back up agent state directories separately when
   they are located on other machines.
5. Ensure the repository does not contain uncommitted
   changes that could interfere with the update.

Record the current commit before updating:

```bash
git rev-parse HEAD
```

### Download Changes

```bash
git switch main
git pull --ff-only
```

### Rebuild the Appliance and Utilities

```bash
./scripts/build-appliance.sh

go build -o bin/rackosctl ./cmd/rackosctl
go build -o bin/rackos-agent ./cmd/rackos-agent
```

Update all remote agent installations to a compatible
revision supporting mutual TLS.

When upgrading from an earlier bearer-only installation,
preserve the appliance database, certificate authority,
and each agent's original state directory.

Existing agents automatically provision their client
certificates when restarted with the upgraded binary.

Repeat enrollment is not required when the original
registered identity and bearer credential remain valid.

Older agent binaries cannot report telemetry to an
appliance requiring mutual TLS.

Existing agents automatically provision their client
certificates when restarted with the upgraded binary.

Repeat enrollment is not required when the original
registered identity and bearer credential remain valid.

Older agent binaries cannot report telemetry to an
appliance requiring mutual TLS.

### Restart RackOS

Restart the appliance:

```bash
./bin/rackosd-web
```

Restart the existing monitoring agents using their
original state directories.

Reapply any custom appliance environment variables
used before the update.

Verify administrator access, registered devices,
and monitoring functionality after updating.

Database migrations may run during appliance startup.

> Downgrades and automatic rollback are not currently
> supported. Retain a compatible pre-update data backup
> before applying changes.

## Troubleshooting

### Appliance Exits on First Startup

This is expected when an administrator account has
not been initialized.

With the appliance stopped, run:

```bash
./bin/rackosctl admin init \
  --username admin \
  --confirm-offline \
  --data-dir ./data
```

Verify initialization and restart the appliance.

### Management Console Is Not Available

Ensure the integrated appliance was built using:

```bash
./scripts/build-appliance.sh
```

Start the integrated executable:

```bash
./bin/rackosd-web
```

A standard backend-only build of `rackosd` does not
include the embedded management console.

Verify appliance health using curl:

```bash
curl -fsS \
  --cacert ./data/management-pki/ca.crt \
  https://127.0.0.1:8080/healthz
```

The health endpoint does not require an administrator
session.

### Browser Reports a Certificate Error

Ensure the correct management CA certificate has been
trusted by the browser or operating system.

The management CA is located at:

```text
./data/management-pki/ca.crt
```

The agent CA located at `./data/pki/ca.crt` is not
the management CA.

Do not bypass certificate verification.

### Administrator Password Is Forgotten

Stop the appliance.

Reset the administrator password:

```bash
./bin/rackosctl admin reset-password \
  --username admin \
  --confirm-offline \
  --data-dir ./data
```

Enter and confirm the new password when prompted.

Restart the appliance.

Existing administrator sessions are invalidated when
the password is replaced.

### Agent Cannot Connect

Verify that:

- The appliance is running.
- The configured agent address is correct.
- The appliance gRPC service is listening on the
  intended network address.
- TCP port `50051` is accessible from the agent.
- The agent has the correct appliance CA certificate.
- The connection address matches a valid appliance
  TLS certificate identity.
- The appliance and agent are running compatible
  versions.

For remote agents, verify that the appliance is not
still listening exclusively on `127.0.0.1:50051`.

### Enrollment Is Waiting for Approval

Open the authenticated management console and navigate
to Enrollments.

Verify the complete request ID and approve the request
if it belongs to the intended machine.

An invitation alone does not authorize monitoring.

### Enrollment Was Interrupted

Interrupted enrollment can be resumed without
generating replacement identities or credentials.

For a local agent:

```bash
./bin/rackos-agent enroll --resume \
  --state-dir ./data/agent-local
```

For a remote agent:

```bash
./bin/rackos-agent enroll --resume \
  --state-dir ./data/agent
```

Resume uses the original persisted appliance address,
trusted CA, request identity, and enrollment credentials.

### Enrollment Was Rejected or Expired

After the appliance has reported an authenticated
terminal enrollment state, the local pending enrollment
information can be explicitly discarded:

```bash
./bin/rackos-agent enroll-discard \
  --confirm REQUEST_ID \
  --state-dir ./data/agent-local
```

Replace `REQUEST_ID` with the complete enrollment
request identity.

Use the appropriate state directory for the affected
agent.

Create a new enrollment invitation before attempting
another enrollment.

Terminal enrollment discard cannot remove a completed
agent identity or discard an active enrollment.

### Agent Is Not Reporting Measurements

Verify that enrollment completed successfully and that
the agent monitoring process is running.

Verify that:

- The appliance and agent support mutual TLS.
- The original agent state directory is being used.
- Certificate provisioning has completed successfully.
- The agent certificate has not expired.
- The appliance and agent clocks are accurate.
- The agent credential has not been revoked.
- No other agent process owns the same state directory.

Do not delete agent-tls.json to resolve authentication
failures.

A registered certificate cannot be replaced using
the bearer credential alone.

Lost or expired certificate credentials may require
fresh administrator-approved enrollment.

Verify that:

- The appliance and agent support mutual TLS.
- The original agent state directory is being used.
- Certificate provisioning has completed successfully.
- The agent certificate has not expired.
- The appliance and agent clocks are accurate.
- The agent credential has not been revoked.
- No other agent process owns the same state directory.

Do not delete agent-tls.json to resolve authentication
failures.

A registered certificate cannot be replaced using
the bearer credential alone.

Lost or expired certificate credentials may require
fresh administrator-approved enrollment.

Enable debug logging:

```bash
./bin/rackos-agent run \
  --debug \
  --state-dir ./data/agent-local
```

Local performance collection can also be tested without
enrollment or a running appliance:

```bash
./bin/rackos-agent metrics
```

Local hardware inventory collection can be tested using:

```bash
./bin/rackos-agent inventory
```

Measurement availability depends on the operating
system, hardware, and platform-specific collector
support.

### Inspect Appliance Storage

The administrative CLI provides read-only storage
inspection:

```bash
./bin/rackosctl storage stats \
  --data-dir ./data
```

Additional registered device information can be
retrieved using:

```bash
./bin/rackosctl devices list \
  --data-dir ./data
```

For available administrative commands:

```bash
./bin/rackosctl help
```

For available agent commands:

```bash
./bin/rackos-agent help
```

## Security Considerations

RackOS is designed around local-first operation and
explicit trust establishment.

The following practices should be observed when
installing or evaluating RackOS:

- Use strong, unique administrator passwords.
- Verify appliance CA certificates before trusting them.
- Never bypass TLS certificate verification.
- Keep management services bound to loopback addresses.
- Restrict agent service access to trusted networks.
- Never expose RackOS services directly to the
  public internet.
- Verify complete enrollment request identities before
  approving agents.
- Use short-lived, single-use enrollment invitations.
- Never pass enrollment or monitoring credentials
  through command-line arguments.
- Never publish credentials or private keys in logs,
  screenshots, or issue reports.
- Protect appliance runtime data and agent state
  directories.
- Secure backups containing runtime information.
- Run RackOS with the minimum necessary operating
  system privileges.
- Do not run the appliance or agent as root unless
  a specific, understood requirement makes it necessary.

RackOS requires mutually authenticated TLS 1.3 and
individual agent bearer credentials for telemetry.

Agent private keys are generated locally and retained
within private credential state files.

Certificate provisioning and renewal are automatic.

Enrollment continues to require verified appliance
identity, a valid invitation, and explicit administrator
approval.

Remote management through reverse proxies, port
forwarding, or other remote access mechanisms is
not currently supported.

Implemented security controls do not imply production
readiness.

## Current Limitations

RackOS remains under active development.

The following capabilities are not yet available
as supported installation or deployment workflows:

- Official appliance installation packages.
- Signed agent installation packages.
- Automated installation and service registration.
- Windows monitoring agents.
- Automated software updates.
- Supported downgrade and rollback procedures.
- Remote browser-based management.
- Production deployment support.
- Dedicated RackOS hardware and firmware distribution.


The appliance-native monitoring foundation, TCP,
HTTP, and verified HTTPS executors, bounded monitoring
scheduler, and appliance lifecycle integration are
implemented.

These components include configuration validation,
destination authorization, network execution,
configuration reconciliation, concurrent scheduling,
transactional result publication, and effective
health-state calculation.

The appliance automatically starts its monitoring
scheduler after successful initialization and
coordinates monitoring shutdown before releasing
database resources.

Outbound monitoring connections are denied by default
unless private IPv4 destination networks are
explicitly permitted through appliance configuration.

Native health-check administration is available through
the authenticated management console and management API.

The appliance remains authoritative for configuration,
execution scheduling, destination authorization,
execution history, and health state.

Browser-based native monitoring configuration and
visualization are implemented.

Native monitoring does not yet provide automatic
infrastructure discovery, DNS-based destination
selection, arbitrary URL monitoring, immediate execution
requests, alert delivery, or automatic remediation.


## Additional Documentation

The following documents provide additional information
about RackOS architecture, operation, and security:

- [Project README](../README.md)
- [Agent Protocol](agent-protocol.md)
- [Agent Enrollment Approval](agent-enrollment-approval.md)
- [Device Administration](device-administration.md)
- [Management Authentication](management-authentication.md)
- [Administrator Sessions](administrator-sessions.md)
- [Management API](management-api.md)
- [Appliance-Native Monitoring Management API](monitoring-api.md)
- [Web Management Console](web-console.md)
- [Hardware Inventory](hardware-inventory.md)
- [Inventory Storage](inventory-storage.md)
- [Performance Metrics](performance-metrics.md)
- [Performance Storage](performance-storage.md)
- [Performance Retention](performance-retention.md)
- [Local CI Validation](local-ci.md)
- [Appliance-Native Monitoring](appliance-monitoring.md)

## Reporting Issues

RackOS is developed openly and feedback from early
adopters is welcome.

Report reproducible issues through the project's
[GitHub Issues](https://github.com/tschleining/rackos/issues)
page.

When reporting an issue, include relevant information
such as:

- Operating system and version.
- System architecture.
- RackOS commit or version.
- Appliance or agent configuration relevant to the issue.
- Steps required to reproduce the problem.
- Expected behavior.
- Actual behavior.
- Relevant sanitized diagnostic output.

Retrieve the current repository commit using:

```bash
git rev-parse HEAD
```

Never include administrator passwords, enrollment
invitations, agent credentials, private keys, or
unsanitized runtime data in public issue reports.

Do not publicly disclose suspected security
vulnerabilities or associated sensitive information.

---

RackOS is licensed under the terms described in the
project's [LICENSE](../LICENSE) file.
