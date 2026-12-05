### RackOS

A local-first infrastructure monitoring platform for home labs.

**Status:** Pre-alpha / active development.

RackOS also includes an appliance-native connector
foundation, beginning with read-only Proxmox VE integration.

Native connectors operate independently of enrolled
monitoring agents and collect normalized infrastructure
observations using verified HTTPS and explicitly authorized
network destinations.

The Proxmox connector supports node, virtual machine,
container, and storage observations, bounded collection
history, and retained successful resource snapshots.

Connector configuration and credential administration
are implemented through the authenticated management API,
including protected credential persistence, configuration
revision enforcement, persistent administrator authorization,
and transactional audit recording.

Native connector web console integration is pending.

RackOS currently provides a working Go-based appliance,
administrator-approved agent enrollment, heartbeat monitoring,
hardware inventory persistence, native performance
collection, historical performance reporting, configurable
automatic retention, read-only storage administration,
appliance-native TCP, HTTP, and verified HTTPS monitoring,
and an embedded browser-based management console.

The appliance-native monitoring scheduler operates
independently of registered agents and integrates with
the appliance startup and shutdown lifecycle.

Native health checks can be created, configured, enabled,
disabled, and deleted through the authenticated management
API.

Monitoring status and execution history are available
through authenticated management endpoints.

Administrative monitoring mutations enforce configuration
revisions, persistent session authorization, same-origin
CSRF protection, and transactional audit recording.

Native health-check configuration and visualization are
implemented in the authenticated web console.

Administrators can create, configure, enable, disable,
and delete monitoring checks, inspect current health,
and retrieve paginated execution history independently
of registered agents.

The authenticated management console supports agent
enrollment approval and rejection, registered device
monitoring, hardware inventory visualization, latest
performance measurements, and historical performance
charts without requiring a separate frontend server
at runtime.

The project remains under active development and is
not yet a supported production release. Planned
hardware, management interfaces, integrations, and
other roadmap features are subject to change.


RackOS is being designed for home lab enthusiasts who want an independent, purpose built monitoring appliance rather than another dashboard hosted on the systems they're trying to monitor. The intended flagship hardware, RackOS One, is a 1U touchscreen appliance for 10-inch mini racks. RackOS software is planned to remain freely available, with hardware sales supporting development.

### Getting Started

The easiest way to run RackOS is with Docker.

- [Docker Installation](docs/docker.md) — Recommended
- [Build from Source](docs/installation.md) — For developers

RackOS is currently pre-alpha software and is not yet
recommended for production deployments.

RackOS is currently available as a source-based installation
for early adopters and developers.

The installation guide covers:

- System requirements and dependencies.
- Building the RackOS appliance and integrated web console.
- Initializing an administrator account.
- Configuring trusted HTTPS access.
- Enrolling local and remote monitoring agents.
- Starting infrastructure monitoring.

**[Installation Guide](docs/installation.md)**

RackOS is pre-alpha software and is not yet recommended
for production deployments.


### Project goals
- Independent monitoring: Core health checks run on the appliance, even when monitored hypervisors or services fail. The appliance itself still requires power and network connectivity to perform remote checks.
- Local first operation: No mandatory cloud account or cloud telemetry service.
- Secure agents: Lightweight Linux and Windows agents initiate outbound connections to RackOS and enroll using verified appliance identity, explicit approval, and per agent credentials.
- Agentless discovery: Discover candidate devices using network checks and supported platform APIs; discovery alone never establishes trust or grants access.
- Extensibility: Connectors, widgets, and (eventually) explicitly authorized actions with versioned plugin contracts.
- Great rack experience: A readable, touch-friendly 1U interface and a full browser based management console.
- Open development: Public source, documented protocols, and community contributions.

### Planned capabilities

Area	Initial direction
Appliance	Embedded Linux, local health checks, telemetry ingestion, alerts, inventory, SQLite storage
Agents	Go binaries for Linux and Windows; CPU, memory, disk, network and uptime telemetry
Enrollment	One-time invitation, verified server trust anchor, admin approval, mutual TLS, certificate renewal and revocation
Discovery	mDNS/DNS-SD for locating RackOS; candidate hosts from network checks, SNMP and selected native integrations
Integrations	Proxmox first; other candidates include TrueNAS, UniFi, and Uptime Kuma
Interfaces	1U touch panel, browser-based management console, documented management API
Plugins	Connectors and widgets initially; advanced collectors and automations as the contracts mature
Firmware	Reproducible embedded Linux builds, signed updates, and a rollback-capable update process


Additional agentless checks and native integrations from RackOS
Agents are intended to send telemetry, not accept unsolicited inbound connections. Remote command execution is out of scope for the initial agent.


### Repository Layout

```text
cmd/
  rackosd/              # Appliance daemon
  rackos-agent/         # Host monitoring agent
  rackosctl/            # Administrative CLI

docker/
  ci/
    Dockerfile          # Reusable Linux validation environment

internal/
  appliance/
    admin/              # Administrator accounts and credential persistence
    audit/              # Structured administrative audit events
    auth/               # Password policy, blocklist and Argon2id verification
    agentservice/       # Authenticated agent RPC services
    config/             # Appliance configuration
    credentials/        # Credential management
    database/           # SQLite persistence, migrations and storage inspection
    devices/            # Device management and repositories
    enrollment/         # Invitations, approval and credential activation
    grpcserver/         # gRPC agent server
    httpserver/         # Authenticated management API and frontend serving
    identity/           # Appliance identity
    inventory/          # Hardware inventory validation and persistence
    monitoring/         # Native health checks, executors, scheduling, persistence and administration
    performance/        # Historical performance storage and queries
    pki/                # PKI and certificate rotation
    retention/          # Retention policy and background cleanup
    session/            # Administrator session persistence and lifecycle
    webconsole/         # Embedded frontend assets and HTTP serving

  agent/
    client/             # Appliance communication and monitoring lifecycle
    inventory/          # Hardware and platform-specific collectors
    metrics/            # Native CPU, memory, storage and network collectors
    state/              # Persistent local agent state

api/
  proto/
    rackos/
      v1/               # Versioned protobuf definitions and gRPC bindings

web/
  apps/
    console/
      src/
        app/            # Application services and query configuration
        components/     # Shared React components
        features/       # Authentication, dashboard, devices and monitoring
        hooks/          # Management API query hooks
        layouts/        # Application and device layouts
        lib/            # Formatting and API error utilities
        pages/          # Application routes and page components
        styles/         # Application styling
      test/             # Frontend unit and component tests
      e2e/              # Integrated HTTPS browser tests
      e2e-auth/         # Isolated authentication browser tests
      index.html
      package.json
      playwright.auth.config.ts
      playwright.config.ts
      tsconfig.json
      vite.config.ts
      vitest.config.ts

  packages/
    api-client/         # Shared TypeScript management API client

  package.json          # Frontend workspace configuration
  package-lock.json     # Locked frontend dependencies

scripts/
  build-appliance.sh    # Integrated appliance build
  test-ci-container.sh  # Container-side validation runner
  test-ci-local.sh      # Host-side Docker CI launcher
  test-console-https.sh # Isolated authenticated HTTPS browser tests

docs/
  administrator-sessions.md
  agent-enrollment-approval.md
  agent-protocol.md
  appliance-monitoring.md
  device-administration.md
  hardware-inventory.md
  installation.md
  inventory-storage.md
  local-ci.md
  management-api.md
  management-authentication.md
  monitoring-api.md
  performance-metrics.md
  performance-retention.md
  performance-storage.md
  web-console.md

.github/
  workflows/
    ci.yml              # Backend and frontend continuous integration

.gitignore
go.mod                  # Go module definition
go.sum                  # Go dependency checksums
LICENSE
README.md
```

Go tests are maintained alongside their respective
implementation files. Frontend unit, component, and
browser integration tests are maintained within the
frontend workspaces.

Generated assets, compiled executables, runtime
databases, and test reports are excluded from
version control.

Additional directories will be introduced incrementally
as their corresponding components are developed.


### Current agent enrollment

RackOS agents currently support secure administrator-approved
enrollment on Linux and macOS.

1. Create a short-lived, single-use enrollment invitation.
2. Obtain the appliance agent CA through a trusted channel.
3. Submit the invitation through agent standard input.
4. The agent securely persists its request identity and credentials.
5. Review the pending request in the authenticated management console.
6. Verify the complete request ID with the intended enrolling agent.
7. Approve or reject the request.
8. An approved agent completes enrollment and publishes its local identity.
9. Start the agent's monitoring command.

An invitation authorizes submission of a pending request,
not device registration or monitoring access.

Pending requests expire 24 hours after successful submission.
Approval does not extend that deadline.

Interrupted enrollment can be resumed without generating
replacement identities or credentials.

Rejected or expired requests support explicit local recovery
after authenticated verification of their terminal state.

The appliance requires mutually authenticated TLS 1.3 and
individual agent bearer credentials for heartbeat, hardware
inventory, and performance reporting.

Agents automatically provision their client certificates
after enrollment, securely persist their private keys,
and renew certificates before expiration.

Existing enrolled agents can establish certificate
credentials without repeating enrollment when upgraded
alongside the appliance.

See [Agent Protocol](docs/agent-protocol.md) for certificate
authentication, renewal, and recovery behavior.

See [Agent Enrollment Approval](docs/agent-enrollment-approval.md)
for the complete lifecycle, security guarantees, and recovery behavior.

### Planned agent onboarding
1. Install a signed RackOS Agent package on a Linux or Windows system.
2. Find an appliance over the local network or supply its hostname/IP address.
3. Verify the appliance's identity using a trust fingerprint obtained through a trusted setup channel; mDNS advertisements are not trusted identities.
4. Submit a short-lived, one-time enrollment invitation and a locally generated certificate-signing request.
5. Approve the pending agent in the management console or on the device.
6. Receive an agent certificate and communicate over mutually authenticated TLS.
7. Continue reporting telemetry, reconnecting and renewing credentials automatically when authorized.
Installers must not put enrollment codes in command-line arguments, shell history or logs. Discovery only creates candidates; it never grants monitoring credentials.
Development roadmap
- [x] Bootstrap Go appliance daemon and SQLite persistence
- [x] Implement the versioned agent protocol and native Linux/macOS collectors
- [x] Implement secure invitation-based enrollment, administrator approval and credential revocation
- [x] Harden enrollment expiration, interruption recovery and console decision handling
- [x] Implement mutual TLS and automatic agent credential renewal
- [x] Display connected agents and basic host metrics in the web console
- [ ] Create the touch-optimized 1U panel interface
- [x] Establish the appliance-native monitoring foundation
- [x] Implement TCP and HTTP/HTTPS health-check execution
- [x] Implement the appliance-native monitoring scheduler
- [x] Integrate native monitoring with the appliance lifecycle
- [x] Integrate native monitoring with the management API
- [x] Integrate native monitoring with the web console
- [x] Implement the first Proxmox connector
- [x] Implement agentless infrastructure discovery
- [ ] Package Linux and Windows agents
- [ ] Produce reproducible firmware and test the production update flow
- [ ] Publish documented plugin contracts and example integrations

### Building and Running

RackOS is currently distributed as development source
code rather than a supported installation package.

#### Development Requirements

- Go version specified in go.mod.
- Git.
- macOS or Linux for native agent development.
- Node.js 22.12 or later, compatible with locked
  frontend dependencies, for web console development.
- npm for frontend dependency management.
- Protocol Buffers compiler and Go generators when
  modifying protocol definitions.

Continuous integration uses Node.js 24.

Node.js is not required for backend-only builds or
for running an integrated appliance executable.

#### Build

```bash
mkdir -p bin

go build -o bin/rackosd ./cmd/rackosd/
go build -o bin/rackos-agent ./cmd/rackos-agent/
go build -o bin/rackosctl ./cmd/rackosctl/
```

#### Run the Appliance

RackOS requires an initialized administrator account before starting network services.

On a new installation, run the appliance once:

```bash
./bin/rackosd
```

The appliance initializes its database and exits with administrator setup instructions.

With the appliance stopped, initialize the administrator:

```bash
./bin/rackosctl admin init \
  --username admin \
  --confirm-offline \
  --data-dir ./data
```

Enter and confirm the administrator password when prompted. Passwords are entered interactively without echo.

Verify administrator initialization:

```bash
./bin/rackosctl admin status --data-dir ./data
```

Start the appliance:

```bash
./bin/rackosd
```

Management services require HTTPS using TLS 1.3 and bind to an explicit loopback IP address.

The default management address is:

    https://127.0.0.1:8080

The appliance generates a local management certificate authority at:

    ./data/management-pki/ca.crt

Verify and trust the appliance management CA through the appropriate browser or operating system certificate configuration. Do not bypass certificate verification.

Existing installations without an administrator must complete the same offline initialization process. Existing device registrations, hardware inventory, and historical measurements are preserved.

Remote management, reverse proxy deployment, and port forwarding remain unsupported.


#### Build and Run the Integrated Web Console

From the repository root:

```bash
./scripts/build-appliance.sh

go build -o bin/rackosctl ./cmd/rackosctl
```

Open the management console in a browser:

    https://127.0.0.1:8080

The integrated executable serves both the React
management console and the authenticated management API.

No separate frontend server or Node.js runtime is
required when running the integrated executable.

The management console provides:

- Appliance health and readiness information.
- Pending agent enrollment review, approval and rejection.
- Enrollment history and registered device correlation.
- Registered device monitoring.
- Device search, filtering, and sorting.
- Hardware inventory visualization.
- Latest CPU, memory, storage, and network measurements.
- Historical performance charts.
- Appliance-native monitoring overview and health summaries.
- Monitoring check search and health-state filtering.
- Individual monitoring configuration and execution details.
- Paginated monitoring execution history.
- Native TCP, HTTP, and verified HTTPS check creation.
- Revision-bound monitoring configuration editing.
- Explicit monitoring enablement, disablement, and deletion.
- Authoritative administrative operation recovery.
- Automatic refresh and cached data warnings.

The management interface remains local-only.

Registered device, inventory, and performance information
remain read-only.

Supported browser mutation workflows include administrator
authentication, explicit enrollment decisions, and
appliance-native monitoring configuration administration.

Monitoring administration does not grant outbound network
permissions or modify the appliance destination policy.

Administrator authentication endpoints, persistent sessions, and the browser authentication interface are implemented.

Administrator authentication is mandatory in every console build.

The console requires a valid administrator session before displaying protected management information. Authentication supports login, logout, session restoration, inactivity handling, cross-tab synchronization, and protected management navigation.

Management HTTPS and administrator authentication cannot be disabled through runtime configuration or frontend build settings.

See [Management Authentication](docs/management-authentication.md) for administrator setup, authentication policies, and security requirements.

#### Frontend Development

Install frontend dependencies and validate the application:

```bash
npm --prefix web ci
npm --prefix web run typecheck
npm --prefix web run test

npm --prefix web exec \
  --workspace=@rackos/console \
  -- vitest run
```

Build the integrated appliance after modifying frontend source files:

```bash
./scripts/build-appliance.sh
```

Run the initialized integrated appliance and access the console over verified HTTPS.

The standalone Vite development server remains available for isolated frontend development. Its read-only development proxy does not forward administrator credentials or authentication cookies and cannot provide authenticated management access.

See [Web Management Console](docs/web-console.md) for architecture, build instructions, security requirements, and testing documentation.


#### Enroll and Run an Agent

These commands assume an initialized, running integrated
appliance and a local development agent using the default
agent gRPC address.

Build the agent and administrative CLI if necessary:

```bash
go build -o bin/rackos-agent ./cmd/rackos-agent
go build -o bin/rackosctl ./cmd/rackosctl
```

The agent uses the appliance CA at:

    ./data/pki/ca.crt

This is distinct from the management HTTPS CA.

Verify the agent CA through a trusted channel before
using it for enrollment.

Create an invitation and securely pass it to the agent
through standard input:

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

Run the preceding pipeline in Bash or another shell
supporting pipefail.

Open the local management console, sign in, and navigate
to Enrollments. Compare the full request ID displayed
by the agent with the request shown in the console.

Approve the request and allow the agent to finish
enrollment before starting monitoring:

```bash
./bin/rackos-agent run --state-dir ./data/agent-local
```

If enrollment is interrupted, resume the original request:

```bash
./bin/rackos-agent enroll --resume \
  --state-dir ./data/agent-local
```

For an authenticated rejected or expired request, explicitly
discard its local recovery information:

```bash
./bin/rackos-agent enroll-discard \
  --confirm REQUEST_ID \
  --state-dir ./data/agent-local
```

Replace REQUEST_ID with the complete request identity.
Terminal discard cannot remove a completed agent identity
or discard an active enrollment.

Create a new invitation before attempting a fresh enrollment
following terminal discard.

Never supply invitation or monitoring credentials through
command-line arguments or publish them in diagnostic logs.

#### Collect Local Performance Metrics

```bash
./bin/rackos-agent metrics
```

Local metrics collection does not require enrollment
or a running appliance.


#### Management API

The appliance provides an authenticated HTTPS management
API for monitoring registered infrastructure, administering
agent enrollment, and managing appliance-native health
checks.

Device, hardware inventory, and performance endpoints
remain read-only.

Native monitoring administration supports configuration
creation, replacement, explicit activation and deactivation,
and permanent deletion.

The default base URL is:

    https://127.0.0.1:8080

Public appliance health, readiness, and version information can be retrieved without an administrator session.

For example:

```bash
curl -fsS \
  --cacert ./data/management-pki/ca.crt \
  https://127.0.0.1:8080/healthz
```

Device registrations, hardware inventory, device summaries, and performance measurements require a valid administrator session.

Anonymous requests to protected management endpoints return HTTP 401.

Historical retrieval supports time-range filtering and cursor-based pagination. Performance responses preserve 64-bit counter precision and optional measurement availability.

See [Management API](docs/management-api.md) for authenticated API usage examples and the complete endpoint and response contract.

Do not expose management services through a reverse proxy, port forwarding, or other remote access mechanism.


#### Appliance-Native Monitoring

RackOS automatically starts its native monitoring
scheduler as part of the appliance lifecycle.

The scheduler executes enabled, persisted health checks
independently of registered monitoring agents.

Supported check types include:

- TCP connection establishment.
- HTTP response status verification.
- HTTPS response status and certificate identity verification.

Outbound monitoring connections are denied by default.

Explicitly permit selected private IPv4 destination
networks through local appliance configuration:

```bash
RACKOS_MONITORING_ALLOWED_NETWORKS=192.168.1.0/24,10.10.20.0/24 \
  ./bin/rackosd
```

Replace the example networks with the specific networks
that the appliance is authorized to monitor.

| Environment Variable | Default |
| --- | --- |
| RACKOS_MONITORING_ALLOWED_NETWORKS | Empty (deny all destinations) |

The configuration accepts comma-separated, canonical
RFC 1918 IPv4 CIDRs.

Invalid, duplicate, overlapping, or nonprivate network
prefixes prevent appliance startup.

Loopback, link-local, broadcast, multicast, public,
and appliance-owned addresses remain prohibited.

Destination authorization is enforced during execution
and at the outbound connection boundary.

The network configuration does not create health checks
or automatically discover infrastructure.

Health checks are administered through the authenticated
management console and monitoring management API.

Open the Monitoring workspace in the integrated console:

    https://127.0.0.1:8080/monitoring

New checks are disabled by default and require explicit
activation before execution.

Administrative changes require the current configuration
revision where applicable and are recorded in the appliance
audit history.

The destination network policy remains controlled through
local appliance configuration. Creating or enabling a
health check does not grant additional outbound network
permissions.

The management console supports native monitoring
configuration, current health visualization, execution
history, and explicit administrative lifecycle operations.

Configuration editing and administrative confirmations
remain bound to the reviewed configuration revision.

The console does not automatically replay failed or
uncertain administrative mutations. Authoritative
appliance information must be retrieved before further
administrative changes are permitted.

See [Web Management Console](docs/web-console.md)
for browser workflows and recovery behavior.

See [Monitoring Management API](docs/monitoring-api.md)
for endpoint definitions, request and response contracts,
revision handling, and administrative security requirements.

See [Appliance-Native Monitoring](docs/appliance-monitoring.md)
for the complete implementation and security contract.


#### Historical Performance Retention

Automatic historical performance retention is available
but disabled by default.

Enable a 30-day retention policy:

```bash
RACKOS_PERFORMANCE_RETENTION=720h \
RACKOS_PERFORMANCE_CLEANUP_INTERVAL=15m \
RACKOS_PERFORMANCE_CLEANUP_BATCH_SIZE=500 \
./bin/rackosd
```

Configuration:

| Environment Variable | Default |
| --- | --- |
| RACKOS_PERFORMANCE_RETENTION | 0s (disabled) |
| RACKOS_PERFORMANCE_CLEANUP_INTERVAL | 15m |
| RACKOS_PERFORMANCE_CLEANUP_BATCH_SIZE | 500 |

Retention durations support 24 hours through 365 days.

Expiration is based on appliance receipt timestamps.

Enabling retention may immediately remove existing
historical measurements that exceed the configured
retention duration.

Back up important historical data before enabling or
reducing retention.

Automatic cleanup does not remove device registrations,
agent credentials, or hardware inventory.

See [Historical Performance Retention](docs/performance-retention.md)
for the complete configuration and expiration contract.

#### Storage Administration

Inspect historical performance storage and SQLite
database utilization:

```bash
./bin/rackosctl storage stats --data-dir ./data
```

The storage report includes historical sample counts,
payload sizes, timestamp ranges, SQLite file sizes,
and reusable page capacity.

The command opens an existing appliance database
in read-only mode without applying migrations.

Automatic retention reduces logical historical storage
but does not necessarily shrink SQLite database files.

See [Historical Performance Retention](docs/performance-retention.md)
for storage report interpretation.


#### Validation

Native backend validation:

```bash
go mod verify
go vet ./...
go test -race -count=1 -p 2 ./...
go build ./...
```

#### Local Linux CI

RackOS provides an isolated Docker-based Linux validation environment for backend, frontend, and authenticated browser testing.

Review and stage intended repository changes before running local CI.

Run complete validation:

```bash
./scripts/test-ci-local.sh all
```

Individual validation modes:

```bash
./scripts/test-ci-local.sh backend
./scripts/test-ci-local.sh frontend
./scripts/test-ci-local.sh browser
```

Native ARM64 validation on Apple Silicon:

```bash
RACKOS_CI_PLATFORM=linux/arm64 \
  ./scripts/test-ci-local.sh backend
```

Run validation with fresh dependency and compilation caches:

```bash
RACKOS_CI_NO_CACHE=1 \
  ./scripts/test-ci-local.sh all
```

Remove persistent validation caches:

```bash
./scripts/test-ci-local.sh clean-cache
```

Local CI validates the staged Git repository snapshot without mounting the host working directory or accessing live appliance data.

AMD64 complete validation is recommended before opening or updating a pull request.

See [Local Continuous Integration](docs/local-ci.md) for requirements, validation modes, caching, isolation, and troubleshooting.

GitHub Actions remains responsible for final pull request validation.

See the documentation directory for agent enrollment, device administration, protocol details, and historical performance storage.


### Security

RackOS is intended to monitor sensitive home-lab
infrastructure.

The currently implemented security controls include:

- Read-only agent metrics collection.
- No general-purpose remote shell.
- Short-lived, one-time enrollment invitations.
- Explicit administrator approval and rejection.
- Separate invitation, pending enrollment and monitoring credentials.
- Transactional invitation consumption and credential activation.
- Persistent enrollment expiration and clock rollback protection.
- Interrupted enrollment recovery with persistent appliance identity binding.
- Authenticated terminal enrollment discard.
- Transactional administrator enrollment decision audit events.
- CSRF-protected enrollment decisions and authoritative refresh recovery.
- Verified appliance identity and TLS 1.3 transport.
- Individual agent bearer credentials.
- Protected local credential storage.
- Appliance certificate renewal.
- Agent credential revocation.
- Authenticated and validated telemetry ingestion.
- Transactional performance persistence.
- Loopback-only authenticated HTTPS management access.
- Mandatory management TLS 1.3.
- Offline administrator initialization and password recovery.
- Argon2id administrator password hashing.
- Embedded common-password blocklist.
- Persistent administrator sessions.
- Secure, HttpOnly, SameSite=Strict session cookies.
- Administrator login rate limiting.
- Authentication mutation CSRF protection.
- Session inactivity and absolute expiration enforcement.
- Session invalidation during appliance startup.
- Transactional session revocation.
- Structured administrator authentication audit events.
- Session-scoped frontend query caches.
- Fail-closed management authentication.
- No trust based solely on IP addresses, hostnames, or discovery announcements.
- Browser Host and Origin validation.
- Fetch Metadata request validation.
- Same-origin management API communication.
- Restricted production Content Security Policy.
- Browser frame embedding restrictions.
- Restricted static asset serving.
- Sanitized frontend request error presentation.
- Deny-by-default outbound monitoring network policy.
- Explicit operator-configured private IPv4 destination allowlists.
- Strict monitoring network configuration validation.
- Runtime rejection of appliance-owned destination addresses.
- Protected outbound monitoring connections.
- Verified outbound HTTPS certificate chains and server identities.
- Monitoring redirect and environment proxy isolation.
- Bounded monitoring execution time and concurrency.
- Sanitized monitoring execution and lifecycle diagnostics.
- Coordinated monitoring shutdown before database closure.
- Authenticated native monitoring management endpoints.
- Strict monitoring mutation request validation.
- Canonical monitoring API path enforcement.
- Same-origin CSRF protection for monitoring mutations.
- Transaction-bound administrator session authorization.
- Final session authorization before mutation commit.
- Optimistic monitoring configuration revision enforcement.
- Transactional monitoring administrative audit recording.
- Atomic rollback of failed monitoring mutations.
- Preservation of administrative audit records after check deletion.
- Session-isolated monitoring query and mutation state.
- Strict frontend monitoring request and response validation.
- Revision-bound monitoring configuration editing.
- Explicit revision-bound monitoring lifecycle confirmations.
- Prevention of automatic monitoring mutation replay.
- Authoritative monitoring state recovery following uncertain operations.
- Explicit collection review following uncertain check creation.
- Suppression of deleted monitoring check information.
- Cancellation of outstanding monitoring requests on session retirement.
- Isolation of obsolete monitoring operation completions.
- Mandatory mutual TLS for agent telemetry.
- Appliance-bound and device-bound client certificate identities.
- Locally generated ECDSA P-256 agent private keys.
- Persistent certificate registration and generation tracking.
- Automatic agent certificate renewal with fresh private keys.
- Idempotent certificate provisioning and renewal recovery.
- Atomic certificate credential state publication.
- Transactional certificate and bearer credential authorization.
- Revocation enforcement on established agent TLS connections.
- Exclusive agent lifecycle ownership of local credentials.

Remote management access must remain disabled.

Planned security capabilities include:

- Operation-specific administrator authorization.
- Permission-scoped integrations.
- Isolation for untrusted extensions.
- Broader administrative action auditing.

Please do not publish vulnerability details or
secrets in public issues.

A private vulnerability-reporting process will be
documented before an initial public release.

Contributing
Contributions, design discussions, integration proposals and documentation improvements are welcome as the project takes shape. Until contributor guidance is published, please open a discussion or issue before starting substantial changes. Compatibility and security contracts should be reviewed before external plugin interfaces are stabilized.
Open source and commercial hardware
The intended model is open-source software funded by finished RackOS hardware. The software may be run on compatible third-party hardware; the goal of RackOS One is a polished, tested, easily maintained appliance. Hardware designs, product branding, and trademarks may have separate terms and are not automatically licensed by the software's Apache-2.0 license.
License
RackOS-authored software in this repository is intended to be licensed under the Apache License, Version 2.0, unless a component explicitly indicates otherwise. Third-party dependencies and embedded firmware components retain their own licenses and attribution obligations.
The embedded common-password dataset is distributed through SecLists.
Its upstream license and provenance are retained in
`internal/appliance/auth/blocklist/`.

The RackOS name is a working name and requires a trademark/name clearance review before commercialization.

### Implemented Features
- Administrator-approved agent enrollment.
- Transactional invitation consumption and pending request creation.
- Authenticated enrollment status polling and idempotent completion.
- Persistent enrollment deadline and clock rollback enforcement.
- Private, bounded agent credential state storage.
- Persistent appliance identity binding across agent restarts.
- Interrupted enrollment recovery and terminal state discard.
- Enrollment queue filtering and keyset pagination.
- Authenticated console approval and rejection with transactional audit events.
- Confirmation identity validation and interrupted decision recovery.
- Safe presentation of unverified Unicode enrollment metadata.
- Real-agent HTTPS enrollment and recovery integration tests.
- Native mounted filesystem discovery on Linux and macOS.
- Filesystem capacity, utilization, and reserved space monitoring.
- Cumulative disk read and write activity monitoring.
- Disk throughput and operations-per-second measurements.
- Unified CPU, memory, and storage performance snapshots.
- CGO-free native macOS storage collection through IOKit.
- Disk counter regression and device change handling.
- Native network interface monitoring on Linux and macOS.
- Physical, virtual, bridge, VPN, and loopback interface support.
- Network interface metadata and optional link speeds.
- Cumulative network byte, packet, error, and drop counters.
- Network throughput and packets-per-second measurements.
- Network interface identity and counter regression handling.
- Unified CPU, memory, storage, and network performance snapshots.
- Versioned Protocol Buffers performance reporting.
- Authenticated performance reporting over mutual TLS.
- Automatic periodic performance collection.
- Transactional SQLite historical performance storage.
- Cryptographically random performance sample identities.
- Idempotent performance reporting and retry handling.
- Original receipt timestamp preservation.
- Out-of-order historical performance ingestion.
- Bounded exponential reporting retry policies.
- Pending performance report expiration.
- Concurrent heartbeat, inventory, and performance workers.
- Coordinated monitoring worker shutdown.
- Historical persistence across appliance restarts.
- Automatic agent reconnection without reenrollment.
- Credential revocation enforcement for performance reporting.
- Cascading historical record deletion during device removal.
- Native performance reporting end-to-end tests.
- Latest collected performance snapshot retrieval.
- Device-specific historical performance queries.
- Inclusive and exclusive historical time bounds.
- Deterministic historical sample ordering.
- Indexed SQLite historical queries.
- Bounded historical page sizes.
- Keyset-based historical pagination.
- Versioned Base64URL continuation cursors.
- Device-bound and time-range-bound cursors.
- Historical cursor persistence across appliance restarts.
- Strict HTTP performance query validation.
- Precision-preserving protobuf JSON serialization.
- Optional measurement availability preservation.
- Empty historical response array guarantees.
- Stored historical payload integrity validation.
- Read-only performance management HTTP endpoints.
- Sanitized management API error responses.
- SQLite-backed performance API integration tests.
- Configurable receipt-based historical performance retention.
- Opt-in retention with non-destructive upgrade defaults.
- Strict retention policy and configuration validation.
- Indexed and bounded historical sample deletion.
- Independent transactional cleanup batches.
- Background retention scheduling and startup cleanup.
- Context-aware cleanup cancellation and batch deadlines.
- Automatic recovery from temporary cleanup failures.
- Structured retention execution logging.
- Coordinated retention worker and appliance shutdown.
- Historical cursor compatibility after sample expiration.
- Preservation of unrelated appliance database records.
- Logical historical performance storage statistics.
- SQLite database, WAL, and SHM file inspection.
- SQLite reusable page capacity reporting.
- Read-only database access without automatic migrations.
- Administrative storage statistics CLI.
- Retention repository and worker regression tests.
- SQLite-backed retention integration tests.
- Appliance retention lifecycle integration tests.
- Read-only hardware inventory management HTTP endpoint.
- Shared TypeScript management API models.
- Validated TypeScript management API client.
- Request cancellation and timeout handling.
- React browser-based management console.
- Responsive application navigation and layouts.
- Appliance health and readiness visualization.
- Registered device dashboard and connectivity counts.
- Device search, filtering, and sorting.
- Individual device detail views.
- Hardware inventory visualization.
- Latest CPU and memory utilization visualization.
- Filesystem capacity and utilization visualization.
- Disk and network counter and throughput visualization.
- Historical CPU and memory performance charts.
- Resource-specific historical performance charts.
- Historical time-range selection.
- Bounded historical sample retrieval.
- Missing measurement and historical gap preservation.
- Precision-preserving BigInt measurement formatting.
- Automatic management data refresh.
- Loading, empty, error, and offline interface states.
- Cached data warning presentation.
- Recoverable React error boundaries.
- Embedded production frontend assets.
- Single-executable appliance and management console.
- Backend-only build compatibility.
- Browser application deep-link support.
- Production security headers.
- Content-hashed static asset caching.
- Lazy-loaded performance visualization components.
- Reproducible integrated appliance build script.
- Frontend unit and component tests.
- Isolated appliance browser integration tests.
- Production historical chart rendering tests.
- Backend-only and integrated appliance CI configuration.
- Mandatory administrator account initialization.
- Offline administrator password recovery.
- Embedded common-password validation.
- Mandatory authenticated management API routing.
- Independent management TLS certificate authority.
- Mandatory management HTTPS using TLS 1.3.
- Persistent administrator session authentication.
- Secure browser session cookies.
- Administrator login and logout.
- Session restoration and explicit activity renewal.
- Session inactivity and absolute expiration enforcement.
- Cross-tab authentication synchronization.
- Authentication-scoped management query isolation.
- Authentication infrastructure failure handling.
- Verified HTTPS browser integration test infrastructure.
- Administrator session lifecycle regression tests.
- Live daemon authentication security regression tests.
- Appliance-native monitoring persistence.
- Monitoring database migration 013.
- Independent health-check identities.
- Health-check configuration and validation.
- Outbound destination network policy validation.
- Transactional monitoring configuration revisions.
- Transactional execution result publication.
- Bounded per-check execution history.
- Effective health-state calculation.
- Monitoring repository and validation regression tests.
- Protected outbound monitoring connections.
- TCP connectivity health-check execution.
- HTTP response status health-check execution.
- Verified HTTPS health-check execution.
- Redirect and environment proxy isolation.
- Bounded HTTP response handling.
- Monotonic monitoring scheduling.
- Bounded concurrent monitoring execution.
- Per-check execution isolation.
- Configuration revision reconciliation.
- Automatic execution result publication.
- Coordinated monitoring scheduler shutdown.
- Scheduler restart isolation.
- End-to-end monitoring integration tests.
- Production appliance-native monitoring service.
- Environment-based monitoring network configuration.
- Deny-all default monitoring network policy.
- Strict monitoring configuration startup validation.
- Automatic appliance-native monitoring scheduler startup.
- Monitoring initialization after administrator verification.
- Monitoring startup after successful network listener initialization.
- Appliance supervision of terminal monitoring service failures.
- Coordinated monitoring and network service shutdown.
- Monitoring worker completion before database closure.
- Monitoring execution history persistence across daemon restarts.
- Production monitoring service regression tests.
- Appliance monitoring configuration regression tests.
- Appliance monitoring lifecycle integration tests.
- Authenticated monitoring configuration and status endpoints.
- Current-revision monitoring health retrieval.
- Paginated monitoring execution history.
- Precision-safe monitoring revision and sequence representations.
- Strict monitoring configuration request parsing.
- Disabled-by-default administrative check creation.
- Revision-matched monitoring configuration replacement.
- Explicit monitoring enable and disable operations.
- Administrative monitoring configuration deletion.
- Cascading monitoring execution history deletion.
- Monitoring administrative audit migration 014.
- Persistent session-authorized monitoring transactions.
- Transactional monitoring mutation and audit integration.
- Monitoring mutation rollback and recovery tests.
- Concurrent administrative monitoring mutation tests.
- Monitoring configuration capacity enforcement under concurrency.
- Canonical monitoring API routing security tests.
- Monitoring request parser fuzz testing.
- Production daemon monitoring management integration tests.
- Shared TypeScript monitoring configuration and response models.
- Strict monitoring API client validation.
- Precision-preserving monitoring revision and sequence handling.
- Authenticated monitoring API client read operations.
- Authenticated monitoring API client administrative mutations.
- Monitoring collection, detail, and execution history query hooks.
- Bounded monitoring history pagination validation.
- Session-scoped monitoring mutation coordination.
- Authoritative monitoring query cache recovery.
- Appliance-native monitoring overview and navigation.
- Monitoring health summaries and check filtering.
- Individual monitoring configuration and execution details.
- Paginated monitoring execution history visualization.
- Protocol-aware monitoring configuration forms.
- Browser-based disabled monitoring check creation.
- Revision-bound monitoring configuration editing.
- Concurrent configuration change detection.
- Preservation of unsaved configuration drafts during refresh.
- Explicit monitoring enable and disable confirmations.
- Explicit permanent monitoring deletion confirmation.
- Deleted monitoring execution history cache cleanup.
- Uncertain monitoring creation review enforcement.
- Monitoring administrative operation navigation isolation.
- Monitoring authentication and session isolation regression tests.
- Verified HTTPS native monitoring browser lifecycle tests.
- Integrated monitoring destination policy rejection tests.
- Mutually authenticated agent heartbeat, inventory, and performance reporting.
- Automatic agent certificate provisioning and renewal.
- Persistent client certificate registration and generation tracking.
- Crash-safe certificate credential storage and recovery.
- Recovery from interrupted certificate provisioning and renewal.
- Automatic monitoring connection replacement following certificate renewal.