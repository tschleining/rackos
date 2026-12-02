# Local Continuous Integration

## Overview

RackOS provides a Docker-based local continuous integration environment for validating repository changes before opening or updating a pull request.

Local validation reproduces the principal backend, frontend, and authenticated browser checks performed by GitHub Actions.

The environment supports macOS and Linux development hosts with Docker.

## Requirements

- Git.
- Docker with a running Docker daemon.
- Node.js for browser and complete validation modes.
- Network access for downloading container images and dependencies.
- Sufficient Docker storage for images and persistent dependency caches.

Go, Chromium, NSS certificate tooling, and Linux compilation dependencies are provided by the validation container.

A host Go installation is not required.

## Quick Start

Review and stage all intended repository changes:

```bash
git status --short
git add <intended-files>
git diff --cached --check
```

Run complete local validation:

```bash
./scripts/test-ci-local.sh all
```

The launcher validates the staged Git repository snapshot.

Unstaged changes and untracked, non-ignored files are rejected to prevent accidentally validating an incomplete implementation.

A Git commit is not required before running local validation.

## Validation Modes

| Mode | Description |
| --- | --- |
| `backend` | Go dependency verification, formatting, static analysis, race-detected tests, and compilation |
| `frontend` | Integrated appliance build, TypeScript validation, shared API client tests, console component tests, and embedded appliance regression tests |
| `browser` | Integrated appliance build, HTTPS management tests, real-agent enrollment tests, and isolated authentication browser tests |
| `all` | Complete backend, frontend, and browser validation |
| `clean-cache` | Remove persistent validation caches for the selected architecture |

Examples:

```bash
./scripts/test-ci-local.sh backend

./scripts/test-ci-local.sh frontend

./scripts/test-ci-local.sh browser

./scripts/test-ci-local.sh all
```

The default validation mode is `all`.

Display available options:

```bash
./scripts/test-ci-local.sh --help
```

## Browser Validation

Browser validation executes three complementary suites:

The management HTTPS suite includes native monitoring
browser integration tests covering authenticated check
creation, configuration replacement, revision conflicts,
enablement, execution history, disablement, and deletion.

The isolated browser-test appliance explicitly uses an
empty monitoring destination allowlist.

Native monitoring execution therefore produces
destination-policy rejection results without contacting
external infrastructure.

This verifies the real appliance scheduler, transactional
result persistence, effective health calculation,
management API, and browser presentation.

The monitoring browser suite does not require an
enrolled agent or an external monitoring target.

| Suite | Environment |
| --- | --- |
| Management HTTPS | Real isolated appliance |
| Enrollment HTTPS | Separate appliance and real agent executables |
| Isolated authentication | Production frontend and controlled API responses |

The management and enrollment suites use separate temporary
databases, administrator credentials, certificates, and browser trust.

The enrollment environment builds rackos-agent and rackosctl
and creates temporary enrollment invitations.

Enrollment coverage includes approval, rejection, interruption,
resumption, terminal discard, and browser connectivity recovery.

Recovery must not replay the original administrator decision.

### Running Browser Validation

Stage all intended changes before running local CI.

    ./scripts/test-ci-local.sh browser

Run both integrated HTTPS suites directly on Linux:

    ./scripts/test-console-https.sh

Run only the management HTTPS suite:

    RACKOS_E2E_SUITE=management ./scripts/test-console-https.sh

Run only the enrollment HTTPS suite:

    RACKOS_E2E_SUITE=enrollment ./scripts/test-console-https.sh

Direct integrated browser testing requires Chromium and
NSS certificate tooling.

Management and agent TLS verification remain enabled.
Integrated browser screenshots, traces, and videos are disabled.

## Container Images

The local CI Dockerfile is located at:

    docker/ci/Dockerfile

It provides two build targets:

- `base`: Go, Node.js, Linux compilation dependencies, Git, curl, and NSS certificate tooling.
- `browser`: The base environment plus Chromium and its operating system dependencies.

Backend and frontend validation use the base image.

Browser and complete validation use the browser image.

The launcher derives the required Go version from `go.mod` and the Playwright version from `web/package-lock.json`.

Node.js 24 matches the frontend version used by GitHub Actions.

Docker image layers are reused between validation runs.

The container images do not contain RackOS source code, appliance databases, administrator credentials, or development certificates.

## Architecture Selection

The default validation platform is `linux/amd64`, matching the hosted GitHub Actions environment.

Apple Silicon developers can use native ARM64 execution:

```bash
RACKOS_CI_PLATFORM=linux/arm64 \
  ./scripts/test-ci-local.sh backend
```

Supported platforms:

- `linux/amd64`
- `linux/arm64`

ARM64 validation can improve local development performance by avoiding AMD64 emulation.

AMD64 complete validation remains recommended before opening or updating a pull request.

Container images and persistent caches are separated by architecture.

## Persistent Caching

The launcher maintains three named Docker volumes per architecture:

| Cache | Container location |
| --- | --- |
| Go module dependencies | `/cache/go-mod` |
| Go compilation artifacts | `/cache/go-build` |
| npm package downloads | `/cache/npm` |

For AMD64, the volume names are:

- `rackos-ci-go-mod-amd64`
- `rackos-ci-go-build-amd64`
- `rackos-ci-npm-amd64`

ARM64 uses the corresponding `arm64` suffix.

Persistent caches are shared between validation modes for the same architecture.

Frontend dependencies are installed from the committed npm lockfile using `npm ci`.

Go test result caching is disabled. Compilation artifacts may be reused, but regression tests execute again during each validation run.

Race-enabled Go validation limits package-level
concurrency to two packages.

This reduces resource contention between expensive
administrator password verification, persistent
database integration, and appliance lifecycle tests.

The same package concurrency limit is used by hosted
GitHub Actions and local Docker validation.

Race detection and integration test coverage remain
enabled.

Installed frontend dependencies, generated assets, compiled executables, and test databases are not persisted between containers.

## Uncached Validation

Use fresh, disposable dependency and compilation caches:

```bash
RACKOS_CI_NO_CACHE=1 \
  ./scripts/test-ci-local.sh all
```

Existing persistent caches are not modified by this operation.

Disposable cache volumes are removed with the validation container.

Uncached validation continues to reuse Docker image layers and the Chromium installation.

This mode is useful for investigating dependency cache issues or verifying that a build succeeds without previously cached compilation artifacts.

## Cache Maintenance

List RackOS validation cache volumes:

```bash
docker volume ls \
  --filter label=rackos.purpose=local-ci-cache
```

Remove AMD64 validation caches:

```bash
./scripts/test-ci-local.sh clean-cache
```

Remove ARM64 validation caches:

```bash
RACKOS_CI_PLATFORM=linux/arm64 \
  ./scripts/test-ci-local.sh clean-cache
```

Cache cleanup verifies the expected volume names, driver, and ownership labels before removal.

Cleanup is idempotent. Missing cache volumes do not cause a failure.

Do not run cache cleanup concurrently with validation using the same architecture.

Cache cleanup does not remove validation images, development appliance data, or unrelated Docker volumes.

The next validation run recreates missing persistent caches.

## Source and Runtime Isolation

The launcher exports the staged Git tree into an isolated repository archive.

The archive is transferred into a disposable Linux container without bind-mounting the host working directory.

The Dockerfile, Go version, Playwright version, and validation source are derived from the same staged snapshot.

The container does not receive:

- Ignored development appliance databases.
- Ignored local credentials or certificates.
- Host-installed frontend dependencies.
- Host-generated executables or frontend assets.
- Arbitrary host environment variables.
- The host Docker socket.

Files tracked by Git are included in the repository snapshot. Secrets must never be staged or committed.

The integrated HTTPS browser suite creates an isolated appliance installation, temporary administrator credentials, dedicated management certificates, and disposable browser certificate trust.

TLS certificate verification remains enabled.

Validation containers do not publish appliance management ports to the host.

Persistent caches contain dependency downloads and compilation artifacts. They are not a security boundary against untrusted source code or dependency installation scripts.

## Validation Failure Handling

Validation stops when a required command fails.

The container's exit status is propagated to the host launcher.

Successful validation is reported only after the selected validation suite completes.

Temporary repository archives, validation containers, anonymous cache volumes, and run-specific image tags are cleaned up during normal execution.

Cleanup after interruption is best-effort. Forced termination, Docker daemon failures, or host shutdown may leave temporary resources.

Inspect remaining validation containers:

```bash
docker ps -a \
  --filter label=rackos.purpose=local-ci-validation
```

Inspect RackOS validation images:

```bash
docker image ls \
  --filter reference='rackos-ci-*'
```

Validation logs are printed directly to the invoking terminal.

Test reports and generated artifacts inside the disposable container are not retained automatically.

## Recommended Development Workflow

1. Implement and review source changes.
2. Run focused native tests during development.
3. Stage the intended changes.
4. Run the appropriate local CI validation mode.
5. Run complete AMD64 local validation before pushing.
6. Review staged changes and commit.
7. Push the branch and open or update the pull request.
8. Verify all GitHub Actions checks before merging.

Local CI complements GitHub Actions rather than replacing it.

The hosted CI workflow remains authoritative for pull request validation.

## Limitations

- Debian Bookworm approximates the hosted Ubuntu CI environment but is not identical.
- AMD64 emulation on ARM64 hosts can be slower than native execution.
- Container base image references are version-based rather than digest-pinned.
- Browser integration testing currently targets Chromium.
- Persistent caches consume Docker storage and require periodic maintenance.
- Test artifacts are not automatically exported from validation containers.
- Local validation infrastructure is intended for trusted RackOS development source, not arbitrary untrusted repositories.

## Related Documentation

- [Web Management Console](web-console.md)
- [Management Authentication](management-authentication.md)
- [Management API](management-api.md)