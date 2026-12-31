#!/usr/bin/env bash
# pond.sh -- Podman wrapper for watertown instances.
#
# Usage: pond.sh <instance> [pond-args...]
#
# Selects the right image, volume, env, and mounts based on instance name.
# Architecture is detected from the host (uname -m).
set -e

INSTANCE=$1
shift

SCRIPTS=$(cd "$(dirname "$0")" && pwd)
# Base dir is the watertown deployment root (parent of config/)
BASE_DIR=$(cd "${SCRIPTS}/../.." && pwd)
ENV_FILE="${BASE_DIR}/env/${INSTANCE}.env"

if [ ! -f "${ENV_FILE}" ]; then
    echo "ERROR: No env file for instance '${INSTANCE}' at ${ENV_FILE}"
    exit 1
fi

# shellcheck source=/dev/null
source "${ENV_FILE}"

# Detect architecture
case "$(uname -m)" in
    aarch64|arm64) ARCH="arm64" ;;
    x86_64|amd64)  ARCH="amd64" ;;
    *)             ARCH="$(uname -m)" ;;
esac

# A scheduled run keeps one digest even if a different timer pulls latest
# or the operator promotes staging between two pond commands.
REPO=ghcr.io/jmacd/watertown/watertown
PIN="${BASE_DIR}/state/watertown-production.digest"
if [[ "${1:-}" == --pin-production ]]; then
    if [[ "$INSTANCE" != site-prod || $# != 2 || ! "$2" =~ ^sha256:[0-9a-f]{64}$ ]]; then
        echo "Expected site-prod --pin-production sha256:<digest>" >&2
        exit 2
    fi
    exec 9>"${PIN}.lock"
    flock -n 9 || { echo "Another production promotion is in progress" >&2; exit 1; }
    podman pull "${REPO}@$2"
    actual=$(podman image inspect --format '{{.Digest}}' "${REPO}@$2")
    [[ "$actual" == "$2" ]] || { echo "Pulled digest differs from staging: $actual" >&2; exit 1; }
    tmp=$(mktemp "${PIN}.XXXXXX")
    trap 'rm -f "$tmp"' EXIT
    printf '%s\n' "$2" > "$tmp"
    mv -fT "$tmp" "$PIN"
    exit 0
fi
DIGEST=${POND_RUN_DIGEST:-}
if [[ -z "$DIGEST" && "$INSTANCE" == *-prod && ( -e "$PIN" || -L "$PIN" ) ]]; then
    DIGEST=$(cat "$PIN")
    [[ -n "$DIGEST" ]] || { echo "Empty production pin: $PIN" >&2; exit 1; }
fi
if [[ -n "$DIGEST" ]]; then
    [[ "$DIGEST" =~ ^sha256:[0-9a-f]{64}$ ]] || { echo "Invalid Watertown image digest" >&2; exit 1; }
    IMAGE="${REPO}@${DIGEST}"
elif [[ "${INSTANCE}" == *-staging ]]; then
    IMAGE="${REPO}:latest-${ARCH}"
else
    # Preserve the existing production channel until the first local promotion.
    IMAGE="${REPO}:prod-${ARCH}"
fi

if [ "${1:-}" = "--pull-image" ]; then
    exec podman pull "${IMAGE}"
fi
if [ "${1:-}" = "--run-image" ]; then
    exec podman image inspect --format '{{.Digest}} {{index .Labels "org.opencontainers.image.version"}}' "${IMAGE}"
fi

# Volume name from env file (POND_VOLUME)
VOLUME="${POND_VOLUME:-pond-${INSTANCE}}"

# Base podman args
PODMAN_ARGS=(
    run --pull=missing --rm
    --network=host
    --env-file "${ENV_FILE}"
    -e POND=/pond
    -v "${VOLUME}:/pond"
    -v "${BASE_DIR}/config:/config:ro"
)

# Host-published monitoring output. The env file stores the host path for the
# wrapper; inside the container the factory always writes to /monitor.
if [ -n "${MONITOR_OUTPUT_DIR:-}" ]; then
    PODMAN_ARGS+=(
        -v "${MONITOR_OUTPUT_DIR}:/monitor"
        -e MONITOR_OUTPUT_DIR=/monitor
    )
fi

# Deliberate one-shot seed override. Keep it out of the persistent env file:
# callers must opt in on the specific command, and the wrapper forwards only
# this recognized control variable into the container.
if [ -n "${POND_IGNORE_LIMITS:-}" ]; then
    PODMAN_ARGS+=(-e "POND_IGNORE_LIMITS=${POND_IGNORE_LIMITS}")
fi

# Mount data directory if set (water, septic)
if [ -n "${DATA_DIR}" ]; then
    PODMAN_ARGS+=(-v "${DATA_DIR}:/data:ro")
fi

# Mount site build output directory if set
if [ -n "${SITE_BUILD_DIR}" ]; then
    PODMAN_ARGS+=(-v "${SITE_BUILD_DIR}:/www")
fi

if [ -n "${ANALYTICS_LOG_ROOT:-}" ]; then
    PODMAN_ARGS+=(-v "${ANALYTICS_LOG_ROOT}:/beacons:ro")
fi
if [ -n "${ANALYTICS_SITE_ROOT:-}" ]; then
    # Mount the resolved build so an atomic site switch cannot mix inventories.
    PUBLISHED=$(readlink -f "${ANALYTICS_PUBLISHED_DIR:-${ANALYTICS_SITE_ROOT}}")
    PODMAN_ARGS+=(-v "${PUBLISHED}:/published:ro")
fi

exec podman "${PODMAN_ARGS[@]}" "${IMAGE}" "$@"
