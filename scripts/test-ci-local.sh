#!/bin/sh

set -eu

umask 077

ROOT_DIR="$(CDPATH= cd "$(dirname "$0")/.." && pwd)"

usage() {
    cat <<'EOF'
Usage: test-ci-local.sh [backend|frontend|browser|all|clean-cache]

Validation modes:
  backend      Go formatting, analysis, tests and compilation
  frontend     Frontend tests and integrated appliance validation
  browser      Integrated HTTPS and isolated authentication tests
  all          Complete backend, frontend and browser validation
  clean-cache  Remove persistent CI caches for the selected architecture

Default: all

Environment variables:
  RACKOS_CI_PLATFORM
      Container platform.
      Supported: linux/amd64, linux/arm64
      Default: linux/amd64

  RACKOS_CI_NO_CACHE
      Use fresh, disposable dependency and compilation caches.
      Supported: 0, 1
      Default: 0

Validation uses the staged Git repository snapshot.

Stage all intended source changes before running this command.
Unstaged changes and untracked, non-ignored files are rejected.

Requirements:
  Git
  Docker
  Node.js (browser and all modes only)
EOF
}

fail() {
    printf 'Error: %s\n' "$1" >&2
    exit 1
}

heading() {
    printf '\n============================================================\n'
    printf '%s\n' "$1"
    printf '============================================================\n'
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

    backend|frontend|browser|all|clean-cache)
        ;;

    *)
        printf 'Unsupported validation mode: %s\n' "$MODE" >&2
        usage >&2
        exit 2
        ;;
esac

NO_CACHE="${RACKOS_CI_NO_CACHE:-0}"

case "$NO_CACHE" in
    0|1)
        ;;
    *)
        fail "RACKOS_CI_NO_CACHE must be 0 or 1."
        ;;
esac

PLATFORM="${RACKOS_CI_PLATFORM:-linux/amd64}"

case "$PLATFORM" in
    linux/amd64)
        ARCHITECTURE=amd64
        ;;

    linux/arm64)
        ARCHITECTURE=arm64
        ;;

    *)
        fail "Unsupported container platform: $PLATFORM"
        ;;
esac

case "$MODE" in
    backend|frontend|clean-cache)
        TARGET=base
        ;;

    browser|all)
        TARGET=browser
        ;;
esac

IMAGE="rackos-ci-$TARGET:local-$ARCHITECTURE"

GO_MOD_VOLUME="rackos-ci-go-mod-$ARCHITECTURE"
GO_BUILD_VOLUME="rackos-ci-go-build-$ARCHITECTURE"
NPM_VOLUME="rackos-ci-npm-$ARCHITECTURE"

command -v git >/dev/null 2>&1 ||
    fail "Git is required."

command -v docker >/dev/null 2>&1 ||
    fail "Docker is required."

if [ "$TARGET" = "browser" ]; then
    command -v node >/dev/null 2>&1 ||
        fail "Node.js is required to resolve the Playwright version."
fi

cd "$ROOT_DIR"

git rev-parse --is-inside-work-tree >/dev/null 2>&1 ||
    fail "The launcher must run inside the RackOS Git repository."

docker info >/dev/null 2>&1 ||
    fail "Docker is unavailable. Ensure the Docker daemon is running."

verify_cache_volume() {
    VOLUME_METADATA="$(docker volume inspect \
        --format '{{.Driver}}|{{index .Labels "rackos.purpose"}}|{{index .Labels "rackos.architecture"}}' \
        "$1")"

    if [ "$VOLUME_METADATA" != \
        "local|local-ci-cache|$ARCHITECTURE" ]
    then
        fail "Unexpected cache volume metadata: $1"
    fi
}

clean_caches() {
    heading "Removing RackOS persistent validation caches"

    printf 'Platform: %s\n' "$PLATFORM"

    EXISTING_VOLUMES="$(docker volume ls \
        --format '{{.Name}}')"

    # Verify ownership of every existing cache
    # before attempting any removal.
    for VOLUME in \
        "$GO_MOD_VOLUME" \
        "$GO_BUILD_VOLUME" \
        "$NPM_VOLUME"
    do
        if printf '%s\n' "$EXISTING_VOLUMES" |
            grep -Fxq "$VOLUME"
        then
            verify_cache_volume "$VOLUME"
        fi
    done

    for VOLUME in \
        "$GO_MOD_VOLUME" \
        "$GO_BUILD_VOLUME" \
        "$NPM_VOLUME"
    do
        if printf '%s\n' "$EXISTING_VOLUMES" |
            grep -Fxq "$VOLUME"
        then
            docker volume rm "$VOLUME"

            printf 'Removed cache: %s\n' "$VOLUME"
        else
            printf 'Cache does not exist: %s\n' "$VOLUME"
        fi
    done

    heading "RackOS cache cleanup completed"
}

if [ "$MODE" = "clean-cache" ]; then
    clean_caches
    exit 0
fi

heading "Preparing RackOS validation snapshot"

if ! git diff --quiet --; then
    git status --short
    fail "Unstaged changes exist. Review and stage intended changes first."
fi

UNTRACKED="$(git ls-files --others --exclude-standard)"

if [ -n "$UNTRACKED" ]; then
    printf '%s\n' "$UNTRACKED" >&2
    fail "Untracked files exist. Review and stage intended source files first."
fi

TREE="$(git write-tree)"

TEMP_DIR="$(mktemp -d "${TMPDIR:-/tmp}/rackos-ci-local.XXXXXX")"

RUN_IMAGE="${IMAGE}-${TEMP_DIR##*.}"

CONTAINER_ID_FILE="$TEMP_DIR/container.cid"

cleanup() {
    EXIT_STATUS=$?

    trap - EXIT INT TERM

    if [ -s "$CONTAINER_ID_FILE" ]; then
        CONTAINER_ID="$(cat "$CONTAINER_ID_FILE")"

        if [ -n "$CONTAINER_ID" ]; then
            docker container rm \
                -f \
                -v \
                "$CONTAINER_ID" \
                >/dev/null 2>&1 || true
        fi
    fi

    docker image rm "$RUN_IMAGE" \
        >/dev/null 2>&1 || true

    rm -rf "$TEMP_DIR"

    exit "$EXIT_STATUS"
}

trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

# Resolve all build inputs from the exact
# repository tree being validated.

git show "$TREE:go.mod" > "$TEMP_DIR/go.mod"

git show "$TREE:docker/ci/Dockerfile" > "$TEMP_DIR/Dockerfile"

GO_VERSION="$(awk '$1 == "go" {print $2}' "$TEMP_DIR/go.mod")"

if ! printf '%s\n' "$GO_VERSION" |
    grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+$'
then
    fail "Unable to resolve a supported Go version from go.mod."
fi

PLAYWRIGHT_VERSION=""

if [ "$TARGET" = "browser" ]; then
    git show "$TREE:web/package-lock.json" \
        > "$TEMP_DIR/package-lock.json"

    PLAYWRIGHT_VERSION="$(
        node -e '
            const fs = require("node:fs");

            const lock = JSON.parse(
                fs.readFileSync(process.argv[1], "utf8"),
            );

            const version =
                lock.packages?.["node_modules/@playwright/test"]?.version;

            if (
                typeof version !== "string" ||
                !/^\d+\.\d+\.\d+$/.test(version)
            ) {
                process.exit(1);
            }

            process.stdout.write(version);
        ' "$TEMP_DIR/package-lock.json"
    )" || fail "Unable to resolve the Playwright version."

    if [ -z "$PLAYWRIGHT_VERSION" ]; then
        fail "The Playwright version is empty."
    fi
fi

printf 'Validation mode: %s\n' "$MODE"
printf 'Platform: %s\n' "$PLATFORM"
printf 'Docker target: %s\n' "$TARGET"
printf 'Docker image: %s\n' "$IMAGE"
printf 'Git tree: %s\n' "$TREE"
printf 'Go version: %s\n' "$GO_VERSION"

if [ "$TARGET" = "browser" ]; then
    printf 'Playwright version: %s\n' "$PLAYWRIGHT_VERSION"
fi

heading "Creating isolated repository archive"

git archive \
    --format=tar \
    --output="$TEMP_DIR/source.tar" \
    "$TREE"

heading "Building RackOS CI image"

if [ "$TARGET" = "browser" ]; then
    docker build \
        --platform "$PLATFORM" \
        --target "$TARGET" \
        --build-arg "GO_VERSION=$GO_VERSION" \
        --build-arg "PLAYWRIGHT_VERSION=$PLAYWRIGHT_VERSION" \
        -t "$IMAGE" \
        -t "$RUN_IMAGE" \
        - < "$TEMP_DIR/Dockerfile"
else
    docker build \
        --platform "$PLATFORM" \
        --target "$TARGET" \
        --build-arg "GO_VERSION=$GO_VERSION" \
        -t "$IMAGE" \
        -t "$RUN_IMAGE" \
        - < "$TEMP_DIR/Dockerfile"
fi

if [ "$NO_CACHE" = "1" ]; then
    heading "Preparing disposable validation caches"

    GO_MOD_MOUNT="type=volume,target=/cache/go-mod,volume-nocopy"

    GO_BUILD_MOUNT="type=volume,target=/cache/go-build,volume-nocopy"

    NPM_MOUNT="type=volume,target=/cache/npm,volume-nocopy"

    echo "Persistent dependency caches are disabled."
else
    heading "Preparing persistent validation caches"

    for VOLUME in \
        "$GO_MOD_VOLUME" \
        "$GO_BUILD_VOLUME" \
        "$NPM_VOLUME"
    do
        docker volume create \
            --label "rackos.purpose=local-ci-cache" \
            --label "rackos.architecture=$ARCHITECTURE" \
            "$VOLUME" >/dev/null

        verify_cache_volume "$VOLUME"

        printf 'Cache volume: %s\n' "$VOLUME"
    done

    GO_MOD_MOUNT="type=volume,source=$GO_MOD_VOLUME,target=/cache/go-mod,volume-nocopy"

    GO_BUILD_MOUNT="type=volume,source=$GO_BUILD_VOLUME,target=/cache/go-build,volume-nocopy"

    NPM_MOUNT="type=volume,source=$NPM_VOLUME,target=/cache/npm,volume-nocopy"
fi

heading "Running RackOS Linux validation"

docker run \
    --rm \
    --init \
    -i \
    --platform "$PLATFORM" \
    --pull=never \
    --shm-size=1g \
    --cidfile "$CONTAINER_ID_FILE" \
    --label "rackos.purpose=local-ci-validation" \
    --mount "$GO_MOD_MOUNT" \
    --mount "$GO_BUILD_MOUNT" \
    --mount "$NPM_MOUNT" \
    --workdir /workspace \
    "$RUN_IMAGE" \
    sh -c '
        set -eu

        tar -xf -

        exec ./scripts/test-ci-container.sh "$1"
    ' sh "$MODE" < "$TEMP_DIR/source.tar"

heading "Local CI validation passed"

printf 'Validation mode: %s\n' "$MODE"
printf 'Platform: %s\n' "$PLATFORM"
printf 'Git tree: %s\n' "$TREE"
