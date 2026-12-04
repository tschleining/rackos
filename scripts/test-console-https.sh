#!/bin/sh

set -eu

umask 077

ROOT_DIR="$(CDPATH= cd "$(dirname "$0")/.." && pwd)"

cd "$ROOT_DIR"

BINARY="$ROOT_DIR/bin/rackosd-web"

# A complete browser validation runs two independent
# appliance installations sequentially.
#
# Explicit suite selection allows focused validation
# without running the unrelated browser tests.
if [ -z "${RACKOS_E2E_SUITE:-}" ] && [ "$#" -eq 0 ]; then
    RACKOS_E2E_SUITE=management \
        "$ROOT_DIR/scripts/test-console-https.sh"

    RACKOS_E2E_SUITE=enrollment \
        "$ROOT_DIR/scripts/test-console-https.sh"

    exit 0
fi

RACKOS_E2E_SUITE="${RACKOS_E2E_SUITE:-management}"

case "$RACKOS_E2E_SUITE" in
    management|enrollment)
        ;;
    *)
        echo "Invalid RackOS browser test suite." >&2
        exit 1
        ;;
esac

export RACKOS_E2E_SUITE

if [ "$(uname -s)" != "Linux" ]; then
    echo "Isolated HTTPS browser tests currently require Linux." >&2
    exit 1
fi

if ! command -v certutil >/dev/null 2>&1; then
    echo "NSS certutil is required." >&2
    echo "On Ubuntu, install libnss3-tools." >&2
    exit 1
fi

if ! command -v curl >/dev/null 2>&1; then
    echo "curl is required." >&2
    exit 1
fi

if [ ! -x "$BINARY" ]; then
    echo "Integrated appliance executable not found." >&2
    echo "Run ./scripts/build-appliance.sh first." >&2
    exit 1
fi

if [ "${NODE_TLS_REJECT_UNAUTHORIZED:-}" = "0" ]; then
    echo "Node TLS certificate verification must be enabled." >&2
    exit 1
fi

# Preserve the installed Playwright browser location
# before replacing HOME and XDG directories.
BROWSER_PATH="${PLAYWRIGHT_BROWSERS_PATH:-${XDG_CACHE_HOME:-$HOME/.cache}/ms-playwright}"

TEST_ROOT="$(mktemp -d "${TMPDIR:-/tmp}/rackos-console-https.XXXXXX")"

APPLIANCE_DIR="$TEST_ROOT/appliance"
BROWSER_HOME="$TEST_ROOT/browser-home"

CREDENTIALS_PATH="$TEST_ROOT/credentials.json"

CA_PATH="$APPLIANCE_DIR/management-pki/ca.crt"
AGENT_CA_PATH="$APPLIANCE_DIR/pki/ca.crt"

BASE_URL="https://127.0.0.1:18780"

PID=""

cleanup() {
    if [ -n "$PID" ]; then
        kill -TERM "$PID" 2>/dev/null || true
        wait "$PID" 2>/dev/null || true
    fi

    rm -rf "$TEST_ROOT"
}

trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

mkdir -p "$BROWSER_HOME"

echo "Initializing isolated browser-test appliance"
echo "Browser test suite: $RACKOS_E2E_SUITE"

RACKOS_E2E_FIXTURE_ROOT="$TEST_ROOT" \
go test \
    -count=1 \
    -run '^TestPrepareConsoleBrowserFixture$' \
    ./cmd/rackosctl

if [ ! -s "$CREDENTIALS_PATH" ]; then
    echo "Administrator fixture credentials were not created." >&2
    exit 1
fi

if [ "$RACKOS_E2E_SUITE" = "enrollment" ]; then
    echo "Building enrollment browser-test CLI executables"

    go build \
        -trimpath \
        -o "$TEST_ROOT/rackos-agent" \
        ./cmd/rackos-agent

    go build \
        -trimpath \
        -o "$TEST_ROOT/rackosctl" \
        ./cmd/rackosctl

    echo "Creating isolated enrollment invitations"

    # Invitation credentials are written directly
    # to private files. Never print their contents.
    "$TEST_ROOT/rackosctl" enrollment create \
        --data-dir "$APPLIANCE_DIR" \
        --ttl 15m \
        > "$TEST_ROOT/approve.invitation"

    "$TEST_ROOT/rackosctl" enrollment create \
        --data-dir "$APPLIANCE_DIR" \
        --ttl 15m \
        > "$TEST_ROOT/reject.invitation"

    if [ ! -s "$TEST_ROOT/approve.invitation" ] || \
       [ ! -s "$TEST_ROOT/reject.invitation" ]; then
        echo "Enrollment invitations were not created." >&2
        exit 1
    fi
fi

echo "Starting authenticated RackOS HTTPS browser-test appliance"

RACKOS_DATA_DIR="$APPLIANCE_DIR" \
RACKOS_HTTP_ADDR=127.0.0.1:18780 \
RACKOS_GRPC_ADDR=127.0.0.1:18751 \
RACKOS_MANAGEMENT_TLS=true \
RACKOS_GRPC_TLS_NAMES=127.0.0.1 \
RACKOS_PERFORMANCE_RETENTION=0s \
RACKOS_MONITORING_ALLOWED_NETWORKS="" \
RACKOS_CONNECTOR_ALLOWED_NETWORKS="" \
RACKOS_DISCOVERY_ALLOWED_NETWORKS="" \
RACKOS_LOG_LEVEL=info \
"$BINARY" &

PID=$!

echo "Waiting for verified HTTPS readiness"

READY=false
ATTEMPT=0

while [ "$ATTEMPT" -lt 60 ]; do
    if ! kill -0 "$PID" 2>/dev/null; then
        echo "HTTPS appliance exited unexpectedly." >&2
        exit 1
    fi

    if [ -s "$CA_PATH" ] && \
        curl \
            --noproxy '*' \
            --silent \
            --fail \
            --max-time 2 \
            --cacert "$CA_PATH" \
            "$BASE_URL/readyz" >/dev/null 2>&1
    then
        READY=true
        break
    fi

    ATTEMPT=$((ATTEMPT + 1))
    sleep 1
done

if [ "$READY" != "true" ]; then
    echo "Verified HTTPS readiness check failed." >&2
    exit 1
fi

if [ "$RACKOS_E2E_SUITE" = "enrollment" ] && \
   [ ! -s "$AGENT_CA_PATH" ]; then
    echo "Agent certificate authority is unavailable." >&2
    exit 1
fi

echo "Verifying anonymous management rejection"

ANONYMOUS_STATUS="$(curl \
    --noproxy '*' \
    --silent \
    --show-error \
    --max-time 5 \
    --cacert "$CA_PATH" \
    --output /dev/null \
    --write-out '%{http_code}' \
    "$BASE_URL/api/v1/devices")"

if [ "$ANONYMOUS_STATUS" != "401" ]; then
    echo "Anonymous management access was not rejected." >&2
    exit 1
fi

echo "Initializing disposable browser certificate trust"

export HOME="$BROWSER_HOME"

export XDG_CONFIG_HOME="$BROWSER_HOME/.config"
export XDG_CACHE_HOME="$BROWSER_HOME/.cache"
export XDG_DATA_HOME="$BROWSER_HOME/.local/share"

NSS_DB="$XDG_DATA_HOME/pki/nssdb"

mkdir -p "$NSS_DB"
mkdir -p "$HOME/.pki"

# Accommodate Chromium versions using the
# legacy NSS shared database location.
ln -s "$NSS_DB" "$HOME/.pki/nssdb"

certutil \
    -N \
    -d "sql:$NSS_DB" \
    --empty-password

certutil \
    -A \
    -d "sql:$NSS_DB" \
    -n "RackOS HTTPS Test CA" \
    -t "C,," \
    -i "$CA_PATH"

export PLAYWRIGHT_BROWSERS_PATH="$BROWSER_PATH"

# Node must load this certificate at startup.
export NODE_EXTRA_CA_CERTS="$CA_PATH"

export RACKOS_E2E_FIXTURE_FILE="$CREDENTIALS_PATH"

export NO_PROXY="127.0.0.1,localhost,::1"
export no_proxy="$NO_PROXY"

echo "Running authenticated browser tests with certificate verification enabled"

npm --prefix web exec \
    --workspace=@rackos/console \
    -- playwright test \
    --config=playwright.config.ts \
    "$@"