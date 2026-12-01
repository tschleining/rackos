#!/bin/sh

set -eu

ROOT_DIR="$(CDPATH= cd "$(dirname "$0")/.." && pwd)"

usage() {
    cat <<'EOF'
Usage: test-ci-container.sh [backend|frontend|browser|all]

Validation modes:
  backend    Go formatting, analysis, tests and compilation
  frontend   Frontend tests and integrated appliance validation
  browser    Integrated HTTPS and isolated authentication tests
  all        Complete backend, frontend and browser validation

Default: all

This script runs inside the RackOS Linux CI environment.
EOF
}

MODE="${1:-all}"

if [ "$#" -gt 1 ]; then
    usage >&2
    exit 2
fi

case "$MODE" in
    -h|--help)
        usage
        exit 0
        ;;
    backend|frontend|browser|all)
        ;;
    *)
        echo "Unsupported validation mode: $MODE" >&2
        usage >&2
        exit 2
        ;;
esac

if [ "$(uname -s)" != "Linux" ]; then
    echo "Container validation requires Linux." >&2
    exit 1
fi

if [ "${NODE_TLS_REJECT_UNAUTHORIZED:-}" = "0" ]; then
    echo "TLS certificate verification must remain enabled." >&2
    exit 1
fi

cd "$ROOT_DIR"

export CI=true
export GOTOOLCHAIN=local

heading() {
    printf '\n============================================================\n'
    printf '%s\n' "$1"
    printf '============================================================\n'
}

verify_browser_environment() {
    if ! command -v certutil >/dev/null 2>&1; then
        echo "NSS certificate tooling is required." >&2
        exit 1
    fi

    if ! command -v curl >/dev/null 2>&1; then
        echo "curl is required." >&2
        exit 1
    fi

    if [ -z "${PLAYWRIGHT_BROWSERS_PATH:-}" ]; then
        echo "Playwright browser path is not configured." >&2
        echo "Use the RackOS CI browser image." >&2
        exit 1
    fi

    if [ ! -d "$PLAYWRIGHT_BROWSERS_PATH" ]; then
        echo "Playwright browser directory does not exist." >&2
        exit 1
    fi
}

validate_backend() {
    heading "Downloading Go dependencies"
    go mod download

    heading "Verifying Go dependencies"
    go mod verify

    heading "Checking Go formatting"

    UNFORMATTED="$(gofmt -l .)"

    if [ -n "$UNFORMATTED" ]; then
        echo "The following files require formatting:" >&2
        printf '%s\n' "$UNFORMATTED" >&2
        exit 1
    fi

    heading "Running Go static analysis"
    go vet ./...

    heading "Running Go tests with race detection"
    go test -race -count=1 -p 2 -coverprofile=coverage.out ./...

    heading "Building backend packages"
    go build ./...
}

build_integrated_appliance() {
    heading "Building integrated RackOS appliance"
    ./scripts/build-appliance.sh
}

validate_frontend() {
    heading "Running shared API client tests"
    npm --prefix web run test

    heading "Running console component tests"
    npm --prefix web exec \
        --workspace=@rackos/console \
        -- vitest run

    heading "Running embedded appliance static analysis"
    go vet -tags webconsole ./...

    heading "Running embedded appliance tests"
    go test -tags webconsole -race -count=1 -p 2 ./...
}

validate_browser() {
    heading "Running authenticated HTTPS appliance browser tests"
    ./scripts/test-console-https.sh

    heading "Running isolated authentication browser tests"
    npm --prefix web exec \
        --workspace=@rackos/console \
        -- playwright test \
        --config=playwright.auth.config.ts
}

heading "RackOS local CI validation"

printf 'Validation mode: %s\n' "$MODE"
printf 'Architecture: %s\n' "$(uname -m)"

go version
node --version
npm --version

printf '\nCache configuration:\n'

printf 'Go module cache: %s\n' \
    "$(go env GOMODCACHE)"

printf 'Go build cache: %s\n' \
    "$(go env GOCACHE)"

printf 'npm cache: %s\n' \
    "$(npm config get cache)"

case "$MODE" in
    browser|all)
        verify_browser_environment
        ;;
esac

case "$MODE" in
    backend)
        validate_backend
        ;;

    frontend)
        build_integrated_appliance
        validate_frontend
        ;;

    browser)
        build_integrated_appliance
        validate_browser
        ;;

    all)
        validate_backend
        build_integrated_appliance
        validate_frontend
        validate_browser
        ;;
esac

heading "RackOS validation completed successfully"

printf 'Validation mode: %s\n' "$MODE"
