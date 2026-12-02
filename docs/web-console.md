
# RackOS Web Management Console

## Overview

The RackOS Web Management Console provides a local,
authenticated interface for monitoring registered
infrastructure, inspecting stored telemetry, administering
agent enrollment, and managing appliance-native health checks.

The console is implemented using React, TypeScript,
Vite, Tailwind CSS, TanStack Query, React Router,
Recharts, and Lucide icons.

Production frontend assets are embedded directly into
the RackOS appliance executable. A separate Node.js
runtime or frontend server is not required in production.

## Implemented Capabilities

- Appliance health, readiness, and version information.
- Administrator authentication
- Session restoration and logout.
- Enrollment queue filtering and pagination.
- Individual enrollment request details.
- Administrator approval and rejection.
- Enrollment decision and completion history.
- Confirmation identity validation.
- Authoritative decision recovery.
- Safe presentation of unverified agent metadata.
- Registered device overview and connectivity status.
- Device search, filtering, and sorting.
- Individual device identity and heartbeat information.
- Hardware inventory visualization.
- CPU and memory utilization.
- Mounted filesystem capacity and utilization.
- Disk activity counters and throughput.
- Network interface counters and throughput.
- Historical performance charts.
- Historical time-range and resource selection.
- Appliance-native monitoring overview and health summaries.
- Monitoring check search and health-state filtering.
- Individual monitoring configuration and execution details.
- Paginated monitoring execution history.
- Protocol-aware monitoring configuration forms.
- Disabled-by-default monitoring check creation.
- Revision-bound monitoring configuration editing.
- Explicit monitoring enable, disable, and delete confirmations.
- Session-scoped monitoring mutation coordination.
- Authoritative monitoring administrative recovery.
- Uncertain monitoring creation review enforcement.
- Automatic data refresh.
- Loading, empty, offline, and error states.
- Cached data warnings.
- Recoverable React rendering error boundaries.
- Responsive browser navigation.

## Architecture

The production console and management API share the
same HTTPS origin.

    Browser
       |
       v
    RackOS appliance HTTPS server
       |
       +-- Embedded React console
       +-- Authenticated management API
       +-- SQLite persistence

The frontend does not access SQLite directly.

All appliance information is retrieved through the
versioned management API.

The shared TypeScript API client handles request
validation, response validation, cancellation,
timeouts, historical pagination, and error classification.

## Repository Structure

    web/
      apps/
        console/
          src/
          test/
          e2e/
      packages/
        api-client/
      package.json
      package-lock.json

    internal/appliance/
      httpserver/
      webconsole/

    scripts/
      build-appliance.sh
      test-console-https.sh

The frontend uses npm workspaces. The API client is
independent of React and can be reused by future
RackOS interfaces.

## Development Requirements

- Go version specified in go.mod.
- Node.js 22.12 or later, compatible with the locked
  frontend dependencies.
- npm.
- Git.

Node.js 24 is used by continuous integration.

Node.js is required to build the frontend but is not
required to run an integrated appliance executable.

## Integrated Appliance Build

From the repository root:

```bash
./scripts/build-appliance.sh
```

The build script installs locked frontend dependencies,
validates TypeScript, builds the production frontend,
stages the generated assets, and compiles the Go
appliance with the webconsole build tag.

The resulting executable is:

    bin/rackosd-web

Start the integrated appliance:

```bash
./bin/rackosd-web
```

Open the default management address:

    https://127.0.0.1:8080

The console uses the appliance's configured management HTTPS address.
Clients must trust the appliance management CA located at
`./data/management-pki/ca.crt` for the default data directory.

Frontend assets are compiled into the executable.
Rebuild the integrated appliance after modifying
frontend source files.

Generated frontend assets and compiled executables
are excluded from version control.

## Backend-Only Builds

The existing backend-only build remains supported:

```bash
go build -o bin/rackosd ./cmd/rackosd
```

Backend-only builds do not require Node.js or generated
frontend assets.

The management API remains available, but the embedded
browser console is not included.

The appliance reports embedded console availability
during startup.

## Frontend Development

Install the locked frontend dependencies:

```bash
npm --prefix web ci
```

Validate and test the frontend:

```bash
npm --prefix web run typecheck
npm --prefix web run test

npm --prefix web exec \
  --workspace=@rackos/console \
  -- vitest run
```

Build the integrated appliance:

```bash
./scripts/build-appliance.sh
```

The integrated appliance serves the production frontend and authenticated management API from the same verified HTTPS origin.

Administrator initialization must be completed before starting the appliance.

The standalone Vite server remains available for isolated frontend development, but does not provide authenticated access to the appliance.

Its development proxy is read-only and does not forward administrator credentials, authentication cookies, or authentication mutations.

Full browser-to-appliance authentication development requires the integrated HTTPS console.

Rebuild the integrated appliance after modifying frontend source files.

## Application Routes

| Route | Purpose |
| --- | --- |
| / | Infrastructure overview |
| /devices | Registered devices |
| /devices/:deviceId | Device identity and status |
| /devices/:deviceId/inventory | Hardware inventory |
| /devices/:deviceId/performance | Latest and historical performance |
| /enrollments | Enrollment queue |
| /enrollments/:enrollmentId | Enrollment details |
| /system | Appliance information |
| /monitoring | Native monitoring overview |
| /monitoring/new | Create a monitoring check |
| /monitoring/:checkId | Monitoring configuration, health, and execution history |
| /monitoring/:checkId/edit | Edit monitoring configuration |

Production HTTP routing supports direct navigation
and browser refresh on application routes.

Unknown management API endpoints and missing static
assets return HTTP errors rather than frontend HTML.

The Performance page is loaded separately from the
initial application bundle.

## Administrator Authentication

The web console implements an administrator authentication interface using the RackOS authentication API.

Authentication state is managed independently of React Router and TanStack Query.

Administrator authentication is mandatory. Protected application components are not mounted until the current administrator session has been verified.

The authentication boundary supports the following states:

| State | Console behavior |
| --- | --- |
| Checking | Verify the current session |
| Anonymous | Display administrator login |
| Authenticating | Prevent overlapping login submissions |
| Authenticated | Mount the protected management application |
| Signing out | Hide protected content while revoking the session |
| Unavailable | Lock management access and allow session verification to be retried |

The original application URL is preserved during authentication. Protected deep links become available after successful login without requiring an external redirect.

### Session Lifecycle

Administrator sessions have a 30-minute inactivity timeout and a 12-hour absolute lifetime.

The appliance remains authoritative over session expiration.

The browser verifies authentication when session deadlines are reached, when the browser regains focus, and when a hidden tab becomes visible.

Unauthorized protected management responses trigger session verification.

Authentication generations prevent delayed responses from modifying newer authentication states.

### Administrator Activity

Trusted pointer, click, and non-repeating keyboard events in a visible authenticated console qualify as administrator activity.

Activity renewal attempts are limited to one per 60 seconds per authentication provider instance.

Dashboard polling, automatic refresh, background timers, synthetic input events, and ordinary session inspection do not renew administrator activity.

Activity renewal does not extend the absolute session lifetime.

Logout and session verification supersede outstanding activity renewal operations.

### Cross-Tab Synchronization

Browser tabs exchange session invalidation hints using BroadcastChannel.

The channel transmits only a constant session-change notification. Credentials, authentication tokens, cookies, and session metadata are never transmitted.

Receiving tabs verify their current session with the appliance rather than trusting messages as authentication decisions.

Browsers without BroadcastChannel support retain session deadline verification and management request invalidation behavior.

### Management Query Isolation

Each authenticated generation owns an independent TanStack Query client.

When a generation ends, outstanding protected queries are cancelled and the retired query and mutation caches are cleared.

Successful activity renewal preserves the current authentication generation and management query cache.

Authentication credentials and authentication mutations remain outside TanStack Query.

### Mandatory Authentication

Administrator authentication is included in every frontend build:

```bash
npm --prefix web run build
```

There is no authentication build flag or unauthenticated application fallback.

The console requires an HTTPS browser origin and a verified administrator session before mounting protected application components.

On plaintext HTTP origins, authentication remains unavailable and credentials are not transmitted.

Authentication infrastructure failures lock management access until the current session can be verified.

See [Management Authentication](management-authentication.md) for the complete authentication API contract.

## Agent Enrollment Management

The enrollment queue defaults to pending requests and supports
filtering by all five enrollment states.

The queue retrieves pages of 25 requests using API-provided cursors.

Administrators must independently verify the full request identity.
Agent metadata is self-reported and remains unverified.

Confirmation is bound to the reviewed identity, metadata,
submission timestamp, and deadline.

Changed information or departure from the pending state
invalidates an existing confirmation.

Invisible Unicode formatting characters are displayed explicitly.
Metadata is directionally isolated from surrounding interface content.

Enrollment detail routes require an authoritative read on mount.
Individual detail reads do not automatically retry failures.

Approval and rejection mutations are never automatically replayed.
Connectivity interruption during verification releases the busy state
while keeping further decisions blocked until successful refresh.

Approval does not activate monitoring credentials or register a device.

The appliance remains authoritative for enrollment expiration.

See [Agent Enrollment Approval](agent-enrollment-approval.md).

## Appliance-Native Monitoring Management

The Monitoring workspace provides infrastructure
health-check administration independently of registered
RackOS agents.

The appliance performs all monitoring execution.

The browser does not directly connect to monitored
infrastructure.

### Monitoring Overview

The monitoring collection displays:

- Total configured checks.
- Healthy checks.
- Unhealthy checks.
- Unknown checks.
- Disabled checks.
- Configured monitoring destinations.
- Monitoring protocols.
- Execution intervals and timeouts.
- Latest applicable execution information.

Administrators can search checks and filter the
collection by effective health state.

Displayed destinations are informational text rather
than browser-accessible network links.

Check names navigate to individual monitoring
detail pages.

### Monitoring Details

Individual check pages display persisted configuration,
administrative enabled state, configuration revision,
effective health, and the latest applicable execution.

Effective health is determined by the appliance.

The frontend does not independently calculate effective
health from execution classification or browser time.

Destination policy rejection and internal monitoring
failures establish unknown health rather than unhealthy
target status.

### Execution History

Historical execution results are retrieved using
cursor-based pagination.

The console initially retrieves up to 50 results
per history request.

Additional results can be retrieved explicitly.

The appliance retains up to 1024 execution results
per monitoring check.

The frontend validates history continuation ordering,
check identity, execution identity uniqueness, cursor
progression, and retention bounds.

Historical results retain their original configuration
revision.

Revision and publication sequence representations
remain precise decimal strings.

Execution history is refreshed independently of
current monitoring check status.

### Monitoring Configuration Forms

The console supports TCP, HTTP, and verified HTTPS
monitoring configuration.

Configuration forms use structured fields rather
than arbitrary destination URLs.

Numeric draft values remain strings until validation
succeeds.

Protocol changes remove nonapplicable HTTP and TLS
settings without silently replacing the target port.

The shared API client validates configuration before
submission.

The appliance independently enforces all configuration
validation requirements.

New monitoring checks are always created disabled.

Creating a monitoring check does not initiate network
execution or authorize its destination.

### Revision-Bound Editing

The configuration editor initializes only after
successful retrieval of authoritative check information.

An editing draft retains the configuration revision
originally reviewed by the administrator.

Automatic refresh does not overwrite unsaved form
values.

If a newer revision is discovered, the console blocks
submission against the obsolete configuration.

The administrator must explicitly discard the draft
and load the current configuration before establishing
a new editing baseline.

Configuration replacement preserves the administrative
enabled state.

Unsaved drafts are not persisted across page navigation
or authentication retirement.

### Administrative Lifecycle

Enablement, disablement, and deletion require
explicit administrator confirmation.

Confirmations are bound to the selected check identity,
reviewed revision, and administrative enabled state.

A changed configuration invalidates an obsolete
confirmation.

The browser does not optimistically change the
administrative enabled state.

Disabling a check preserves its configuration and
retained execution history.

Deleting a check permanently removes its configuration
and execution history.

Administrative audit records remain persisted on the
appliance.

### Mutation Coordination and Recovery

Monitoring mutations are coordinated by a session-scoped
provider inside the protected management query boundary.

Only one monitoring administrative operation can be
outstanding within that authenticated application
generation.

Mutation coordination uses explicit request submission
and does not automatically retry or replay mutations.

Following an operation, the coordinator retrieves
authoritative monitoring collection and relevant
individual check information.

If authoritative recovery cannot complete, further
monitoring administrative operations remain blocked.

Recovery requests refresh appliance information
without replaying the original operation.

Committed outcomes and refresh-required information
remain available throughout the Monitoring workspace.

### Uncertain Creation Review

An unsuccessful or missing creation response does not
necessarily establish that the appliance failed to
commit the configuration.

After an uncertain creation, the mutation coordinator
blocks additional monitoring administrative requests.

The administrator must review the complete, unfiltered,
successfully retrieved monitoring collection and
explicitly acknowledge the review.

Ordinary notification dismissal cannot remove this
restriction.

The restriction is scoped to the authenticated
application generation.

It reduces accidental duplicate submissions but is not
a server-side idempotency guarantee.

### Session Isolation

The monitoring query cache and mutation coordinator
belong to the current authenticated application generation.

Ordinary navigation preserves session-owned monitoring
operations.

Operations completing after navigation must not
redirect the administrator from an unrelated page.

Authentication retirement aborts outstanding monitoring
requests, retires administrative recovery state, and
disposes protected query data.

Late responses from retired generations cannot update
the replacement generation's monitoring information
or administrative state.

### Destination Security

The console cannot modify the appliance destination
network allowlist.

All outbound monitoring connections remain subject
to appliance authorization.

HTTPS verification cannot be disabled through
monitoring configuration.

See [Appliance-Native Monitoring](appliance-monitoring.md)
for execution behavior and security restrictions.

See [Monitoring Management API](monitoring-api.md)
for monitoring management contracts.

## Data Refresh

| Information | Automatic refresh |
| --- | --- |
| Appliance health | 15 seconds |
| Appliance readiness | 15 seconds |
| Device list | 15 seconds |
| Device details | 15 seconds |
| Enrollment queue | 15 seconds |
| Enrollment details | 5 seconds |
| Hardware inventory | 5 minutes |
| Latest performance | 30 seconds |
| Historical performance | 60 seconds |
| Monitoring collection | 15 seconds |
| Monitoring check status | 5 seconds |
| Monitoring execution history | No periodic refresh |

Periodic refresh applies while the relevant query is
active and the browser tab is in the foreground.

Monitoring execution history supports explicit refresh
and continuation retrieval independently of the
monitoring collection and detail refresh cycles.

Appliance version information is cached and can be
refreshed manually.

The console does not change agent collection intervals.

Device connectivity status is determined by the
appliance using heartbeat information.

An offline device may still have previously collected
inventory and performance measurements available.

## Historical Performance

Supported historical time ranges are:

- Last 15 minutes.
- Last hour.
- Last 6 hours.
- Last 24 hours.

The default range is one hour.

Historical queries use bounded cursor-based pagination,
with up to four pages of 25 samples per refresh.

If additional samples exist beyond the retrieval limit,
the console identifies the displayed history as incomplete.

Charts use actual collection timestamps.

Missing measurements are represented as unavailable
rather than zero. Large gaps between samples are not
connected into continuous measurement lines.

Resource-specific charts support selection of available
filesystems, disks, and network interfaces.

Historical chart queries do not modify stored telemetry
or override appliance retention settings.

## Measurement Accuracy

Unsigned and signed 64-bit values are represented as
decimal strings in the management API.

The frontend preserves exact integer values using
BigInt where necessary.

Human-readable capacity and throughput displays use
binary units, including KiB, MiB, GiB, and TiB.

Chart values are numerical representations intended
for visualization rather than exact counter storage.

Unavailable optional measurements remain distinct
from measured zero values.

## Reliability

The console distinguishes:

- Initial loading.
- Background refresh.
- Successful empty responses.
- Paused connections.
- Failed requests.
- Retained cached information.
- Offline agents.
- Removed devices.
- Unexpected rendering failures.

Failed requests can retain previously retrieved
information with appropriate warnings.

Unexpected rendering failures are contained by React
error boundaries, allowing interface recovery or
navigation to another page.

## Security

The management console is local-only.

Registered device, inventory, and performance
information remain read-only.

The management console requires authenticated administrator access
over HTTPS using TLS 1.3.

Protected management responses are not accessible to anonymous clients.

Authentication tokens are managed exclusively through Secure,
HttpOnly, SameSite=Strict browser session cookies.

The browser console remains local-only.

Supported mutations include administrator authentication,
transactionally authorized enrollment approval and rejection,
and appliance-native monitoring configuration administration.

Monitoring configuration mutations require explicit
administrator actions, applicable configuration revision
validation, and persistent appliance authorization.

Monitoring administration does not grant outbound
network access or modify appliance security policy.

Administrator authentication endpoints, persistent sessions, and the browser authentication interface are implemented.

Do not expose the console through a reverse proxy,
port forwarding, or other remote access mechanism.

Implemented browser-facing protections include:

- Explicit loopback management addresses.
- Host and Origin validation.
- Fetch Metadata validation.
- Same-origin API requests.
- No cross-origin management access.
- Restricted HTTP methods.
- Content Security Policy.
- Frame embedding restrictions.
- MIME type sniffing restrictions.
- Referrer restrictions.
- Sanitized management error responses.
- Disabled static directory listing.
- Restricted embedded asset types.

Production JavaScript and stylesheet resources are
served from the appliance's origin.

Inline style attributes are permitted to support
dynamic chart positioning. Inline JavaScript is
not permitted by the production CSP.

The HTML entry point is served with no-store caching.

Content-hashed frontend assets use private immutable
caching.

These controls are not a substitute for administrator
authentication or encrypted remote management.

## Testing

Validate frontend types, unit tests, component tests,
and production compilation:

```bash
npm --prefix web run typecheck
npm --prefix web run test

npm --prefix web exec \
  --workspace=@rackos/console \
  -- vitest run

npm --prefix web run build
```

Build the integrated appliance:

```bash
./scripts/build-appliance.sh
```

Install the Playwright Chromium browser:

```bash
cd web
npm exec --workspace=@rackos/console -- \
  playwright install chromium
cd ..
```

Run browser integration tests:

```bash
npm --prefix web run test:e2e
```

Browser tests start an isolated appliance installation
using temporary storage and dedicated loopback ports.

The real appliance tests exercise management API
responses, application navigation, routing, and
management security.

The historical performance browser test supplies
controlled telemetry responses to verify production
chart rendering independently of a running agent.

The management browser suite does not require an enrolled agent.

### Monitoring Browser Tests

The management HTTPS browser suite includes native
monitoring administration against the actual integrated
RackOS appliance.

The monitoring browser tests exercise:

- Anonymous monitoring endpoint rejection.
- Same-origin mutation CSRF enforcement.
- Browser-based disabled check creation.
- Revision-bound configuration replacement.
- Rejection of obsolete configuration revisions.
- Explicit monitoring enablement.
- Actual scheduler execution and result publication.
- Destination policy rejection.
- Authoritative unknown health presentation.
- Historical execution retrieval.
- Explicit monitoring disablement.
- Preservation of earlier execution history.
- Permanent monitoring configuration and history deletion.
- Deleted resource presentation.

The browser-test appliance explicitly denies all
outbound monitoring destinations.

A real policy-denied execution validates scheduler,
repository, management API, and frontend integration
without contacting external infrastructure.

Successful network execution remains covered by
controlled backend executor and integration tests.

The monitoring browser tests do not weaken production
destination policy or TLS verification.

Run only the monitoring browser tests inside a
supported Linux browser-test environment:

```bash
./scripts/build-appliance.sh

RACKOS_E2E_SUITE=management \
  ./scripts/test-console-https.sh monitoring.spec.ts
```

For complete Docker-based browser validation from the
host, stage the intended source changes and run:

```bash
./scripts/test-ci-local.sh browser
```

### Enrollment Browser Tests

A separate HTTPS integration environment uses a real appliance
and compiled rackos-agent and rackosctl executables.

Coverage includes:

- Administrator approval and rejection.
- Enrollment CSRF protection.
- Confirmation cancellation.
- Agent interruption and resumption.
- Persistent appliance identity binding.
- Authenticated terminal discard.
- Connectivity interruption following a committed decision.
- Authoritative refresh without mutation replay.
- Successful agent registration.

Both integrated suites use isolated databases and verified TLS.
Neither accesses development appliance data.

Run both HTTPS integration suites on Linux:

    ./scripts/test-console-https.sh

For Docker-based local validation, stage all intended changes:

    ./scripts/test-ci-local.sh browser

### Authentication Browser Tests

Build the production frontend:

```bash
npm --prefix web run build
```

Run the isolated authentication browser suite:

```bash
npm --prefix web exec \
  --workspace=@rackos/console \
  -- playwright test \
  --config=playwright.auth.config.ts
```

The authentication browser suite intercepts requests to a reserved test origin and serves the actual production frontend assets with controlled API responses.

It validates:

- Protected deep links and administrator login.
- Authentication infrastructure failures.
- Trusted browser activity and renewal throttling.
- Unauthorized management request handling.
- Cross-tab authentication synchronization.

The tests do not contact a running appliance or require real administrator credentials.

They do not validate actual TLS transport, authentication cookie handling, password verification, or persistent session transactions.

The isolated authentication suite uses the same production frontend build. No alternate authentication build configuration is required.

## Continuous Integration

GitHub Actions validates both build configurations.

The backend-only job verifies:

- Go dependency integrity.
- Go formatting.
- Static analysis.
- Tests with race detection.
- Backend-only compilation.

The integrated console job verifies:

- Locked frontend dependency installation.
- TypeScript validation.
- Frontend unit and component tests.
- Production frontend compilation.
- Integrated appliance compilation.
- Integrated Go tests with race detection.
- Playwright Chromium browser tests.
- Administrator authentication component regression tests.
- Isolated authentication Chromium browser tests.
- Verified HTTPS appliance browser tests.

## Current Limitations

The management console is a pre-alpha development
interface.

The following capabilities are not yet implemented:

- Remote browser management.
- Browser-based device revocation and removal.
- Browser-based invitation creation and revocation.
- Bulk enrollment approval.
- Alert management.
- Configurable dashboards and widgets.
- Native integration management.
- Touchscreen panel interface.

Long historical time ranges may be incomplete due
to bounded retrieval.

Automated browser validation currently targets Chromium.

## Related Documentation

- [Management API](management-api.md)
- [Management Authentication](management-authentication.md)
- [Agent Enrollment Approval](agent-enrollment-approval.md)
- [Local Continuous Integration](local-ci.md)
- [Device Administration](device-administration.md)
- [Hardware Inventory](hardware-inventory.md)
- [Performance Metrics](performance-metrics.md)
- [Performance Storage](performance-storage.md)
- [Historical Performance Retention](performance-retention.md)
- [Appliance-Native Monitoring](appliance-monitoring.md)
- [Monitoring Management API](monitoring-api.md)