#!/usr/bin/env bash
# run.sh -- Run a watertown instance (called by systemd timer).
#
# Usage: run.sh <instance> [upkeep]
set -e

INSTANCE=$1
SCRIPTS=$(cd "$(dirname "$0")" && pwd)
BASE_DIR=$(cd "${SCRIPTS}/../.." && pwd)
ENV_FILE="${BASE_DIR}/env/${INSTANCE}.env"
# shellcheck source=pond-lock.sh
source "${SCRIPTS}/pond-lock.sh"
lock_pond "${INSTANCE}" exclusive 1800

# Source env file for variables needed by run.sh itself (e.g., CLOUD_HOST)
if [ -f "${ENV_FILE}" ]; then
    # shellcheck source=/dev/null
    source "${ENV_FILE}"
fi

if [ "${POND_RUNTIME:-container}" = "native" ]; then
    EXE="${SCRIPTS}/pond-native.sh"
else
    EXE="${SCRIPTS}/pond.sh"
fi

# Extract pond type from instance name (e.g., noyo-staging -> noyo).
# watershop-selfmon has no -staging/-prod suffix and matches *-selfmon.
TYPE="${INSTANCE%-staging}"
TYPE="${TYPE%-prod}"

# Only the staging trial splits hourly upkeep from the scheduled ingest.
WORK=all
if [[ "${INSTANCE}" == water-staging && "${WATER_STAGING_FIVE_MINUTE_INGEST:-false}" == true ]]; then
    WORK=ingest
fi
if [ "$#" -gt 1 ]; then
    if [[ "$#" != 2 || "$2" != upkeep || "${WORK}" != ingest ]]; then
        echo "ERROR: unexpected operation '$2' for ${INSTANCE}" >&2
        exit 2
    fi
    WORK=upkeep
fi

# Timer jobs are short-lived. A pulled tag alone is not evidence that a
# particular build ran, or that all the steps succeeded.
record_image() {
    local tmp
    # A maintenance-only job cannot certify the next ingestion build.
    [[ "$WORK" != upkeep ]] || return 0
    tmp=$(mktemp "${IMAGE_RECORD}.XXXXXX")
    printf '%s %s\n' "$1" "$RUN_IMAGE" > "$tmp"
    mv -f "$tmp" "$IMAGE_RECORD"
}

IMAGE_RECORD=""
if [[ "${POND_RUNTIME:-container}" != native && "$TYPE" != *selfmon ]]; then
    mkdir -p "${BASE_DIR}/state"
    IMAGE_RECORD="${BASE_DIR}/state/${INSTANCE}.image"
    RUN_IMAGE="- -"
    record_image starting
    trap 'record_image failed' EXIT
    unset POND_RUN_DIGEST
    if [[ "$WORK" != ingest ]]; then
        "$EXE" "$INSTANCE" --pull-image
    fi
    image=$("$EXE" "$INSTANCE" --run-image)
    if [[ ! "$image" =~ ^sha256:[0-9a-f]{64}\ [0-9]+\.[0-9]+\.[0-9]+$ ]]; then
        echo "Invalid Watertown image identity for $INSTANCE: $image" >&2
        exit 1
    fi
    RUN_IMAGE=$image
    export POND_RUN_DIGEST="${RUN_IMAGE%% *}"
    record_image running
fi

# Site build steps run through site_step. After the first failure it skips the
# remaining build steps, and the site case republishes the last successful
# pages with current pond statuses and a failing "Site build" check.
# Maintenance still runs, and the script then exits non-zero.
SITE_FAILURE=""
site_step() {
    local name=$1 rc
    shift
    if [ -n "${SITE_FAILURE}" ]; then
        return 0
    fi
    set +e
    "$@"
    rc=$?
    set -e
    if [ "${rc}" -ne 0 ]; then
        SITE_FAILURE="${name} exited ${rc}"
        echo "ERROR: site step '${name}' failed (rc=${rc})" >&2
    fi
}

# Adds this run's "Site build" check to a published site report, dates the
# report to this run, and derives its state with the rule of Watertown's
# monitor. The check describes the build even when serving an older site.
add_site_build_check() {
    python3 - "$@" <<'PY'
import json
import sys
from datetime import datetime, timezone

path, failure = sys.argv[1:]
with open(path, encoding="utf-8") as report:
    status = json.load(report)
now = datetime.now(timezone.utc)
when = now.strftime("%Y-%m-%d %H:%M UTC")
if failure:
    state = "alarm"
    description = (f"The site build failed at {when}: {failure}. This site shows "
                   "the last successful build with current pond statuses.")
else:
    state = "healthy"
    description = f"The site build completed at {when}."
status["checks"].append(
    {"label": "Site build", "description": description, "href": "/", "state": state})
states = {check["state"] for check in status["checks"]}
status["state"] = ("alarm" if "alarm" in states
                   else "unknown" if "unknown" in states else "healthy")
status["generated_at"] = now.strftime("%Y-%m-%dT%H:%M:%SZ")
with open(path, "w", encoding="utf-8") as report:
    json.dump(status, report, indent=2)
    report.write("\n")
PY
}

case "${TYPE}" in
    noyo)
        ${EXE} "${INSTANCE}" run /laketech/data pull
        ${EXE} "${INSTANCE}" run /system/site pull
        ${EXE} "${INSTANCE}" run /system/etc/20-hydrovu collect
        ;;
    water)
        if [[ "${WORK}" != upkeep ]]; then
            "${EXE}" "${INSTANCE}" run /etc/ingest
        fi
        ;;
    septic)
        ${EXE} "${INSTANCE}" run /etc/ingest
        ;;
    analytics)
        "${SCRIPTS}/run-analytics.sh" "${INSTANCE}"
        ;;
    *-selfmon)
        # Self-monitoring runs natively (no podman): see
        # config/scripts/run-selfmon.sh and pond-selfmon@.service.
        echo "ERROR: selfmon instances run natively, not via pond@.service" >&2
        exit 2
        ;;
    site)
        site_step "content pull" "${EXE}" "${INSTANCE}" run /content pull
        site_step "templates pull" "${EXE}" "${INSTANCE}" run /templates pull
        site_step "img pull" "${EXE}" "${INSTANCE}" run /img pull
        site_step "assets pull" "${EXE}" "${INSTANCE}" run /assets pull
        site_step "history-src pull" "${EXE}" "${INSTANCE}" run /history-src pull
        # A migrated pond may be published from its copied snapshot before its
        # remote URL watermarks are safely transferred.  This is a temporary,
        # explicit cutover mode; normal scheduled instances always pull.
        if [ "${SKIP_REMOTE_PULLS:-0}" != "1" ]; then
            site_step "water pull" "${EXE}" "${INSTANCE}" pull water
            site_step "noyo pull" "${EXE}" "${INSTANCE}" pull noyo
            site_step "septic pull" "${EXE}" "${INSTANCE}" pull septic
        fi
        # Build site with atomic deploy
        DEPLOY_BASE="${SITE_DEPLOY_BASE:-${BASE_DIR}/www/${INSTANCE}}"
        TIMESTAMP=$(date +%Y%m%d-%H%M%S)
        DEPLOY_DIR="${DEPLOY_BASE}/build-${TIMESTAMP}"
        CURRENT_DIR=$(readlink -f "${DEPLOY_BASE}/current" 2>/dev/null || true)
        if [ -z "${SITE_FAILURE}" ]; then
            mkdir -p "${DEPLOY_DIR}"
            # Seed every site's data/ from the previous build so the parent and
            # subsites can reconcile per-partition. Unchanged partitions are
            # reused as hardlinks and changed partitions are published via
            # temp-then-rename, never modified through a shared inode.
            if [ -n "${CURRENT_DIR}" ] && [ -d "${CURRENT_DIR}" ]; then
                while IFS= read -r -d '' DATA_DIR; do
                    RELATIVE_DATA_DIR=${DATA_DIR#"${CURRENT_DIR}/"}
                    DEST_DATA_DIR="${DEPLOY_DIR}/${RELATIVE_DATA_DIR}"
                    mkdir -p "$(dirname "${DEST_DATA_DIR}")"
                    cp -al "${DATA_DIR}" "${DEST_DATA_DIR}"
                done < <(
                    find -H "${CURRENT_DIR}" -type d -name data -prune -print0
                )
            fi
            SITE_OUTPUT=/www
            if [ "${POND_RUNTIME:-container}" = "native" ]; then
                SITE_OUTPUT="${DEPLOY_DIR}"
            fi
            site_step sitegen env SITE_BUILD_DIR="${DEPLOY_DIR}" \
                "${EXE}" "${INSTANCE}" run /system/etc/90-sitegen build "${SITE_OUTPUT}"
        fi
        if [ -n "${SITE_FAILURE}" ]; then
            # Republish the last successful pages so the current pond statuses
            # and the failing "Site build" check reach the browser. The copy
            # hardlinks every page, and pond-status is recreated below with new
            # files, so the previous build keeps its own bytes.
            rm -rf "${DEPLOY_DIR}"
            if [ -z "${CURRENT_DIR}" ] || [ ! -d "${CURRENT_DIR}" ]; then
                echo "ERROR: ${SITE_FAILURE}, and no previous site build exists to republish" >&2
                exit 1
            fi
            cp -al "${CURRENT_DIR}" "${DEPLOY_DIR}"
            rm -rf "${DEPLOY_DIR}/pond-status"
            # cp -a copies the previous build's mtime, and the cleanup below
            # keeps the newest builds by mtime.
            touch "${DEPLOY_DIR}"
        fi

        # Publish the exact authoritative pond reports from this environment
        # with the atomic site build; the site report also gains this run's
        # "Site build" check. The browser never reaches Watershop directly.
        ENVIRONMENT="${INSTANCE##*-}"
        MONITOR_ROOT=$(dirname "${MONITOR_OUTPUT_DIR}")
        for POND_TYPE in noyo septic water site; do
            STATUS_SOURCE="${MONITOR_ROOT}/${POND_TYPE}-${ENVIRONMENT}/status.json"
            STATUS_DESTINATION="${DEPLOY_DIR}/pond-status/${POND_TYPE}/status.json"
            if [ ! -f "${STATUS_SOURCE}" ]; then
                echo "ERROR: Missing monitor status for ${POND_TYPE}-${ENVIRONMENT}: ${STATUS_SOURCE}" >&2
                exit 1
            fi
            mkdir -p "$(dirname "${STATUS_DESTINATION}")"
            cp "${STATUS_SOURCE}" "${STATUS_DESTINATION}"
        done
        add_site_build_check "${DEPLOY_DIR}/pond-status/site/status.json" "${SITE_FAILURE}"

        ln -sfn "${DEPLOY_DIR}" "${DEPLOY_BASE}/current"
        # Clean old builds (keep last 3)
        ls -dt "${DEPLOY_BASE}"/build-* 2>/dev/null | tail -n +4 | xargs rm -rf
        # For production: deploy to cloud host via rsync + atomic symlink
        if [[ "${INSTANCE}" == *-prod ]] && [ -n "${CLOUD_HOST}" ]; then
            CLOUD_WWW="/home/jmacd/watertown/www"
            CLOUD_BUILD="${CLOUD_WWW}/build-${TIMESTAMP}"
            # Seed the remote build from the current one so rsync transfers only
            # changed partition files rather than the whole tree every tick.
            ssh "${CLOUD_HOST}" "mkdir -p '${CLOUD_BUILD}'; if [ -d '${CLOUD_WWW}/current' ]; then cp -al \"\$(readlink -f '${CLOUD_WWW}/current')/.\" '${CLOUD_BUILD}/'; fi"
            rsync -az --delete "${DEPLOY_DIR}/" "${CLOUD_HOST}:${CLOUD_BUILD}/"
            ssh "${CLOUD_HOST}" "ln -sfn '${CLOUD_BUILD}' '${CLOUD_WWW}/current' && ls -dt '${CLOUD_WWW}'/build-* | tail -n +4 | xargs rm -rf"
        fi
        ;;
    *)
        echo "ERROR: Unknown pond type '${TYPE}' for instance '${INSTANCE}'"
        exit 1
        ;;
esac

# Automatic maintenance after each run: checkpoint + vacuum
# (both internally gated to run periodically).  Also collapse data:series
# files with more than 100 live versions into one merged version; the
# threshold self-gates so only noisy files are touched.  --compact merges
# the data table's add-files (self-gated to noisy partitions) and is recorded
# as a pushable Compact bundle, so the data volume stays maintained on remotes.
# A site run whose build failed maintains too: skipping maintenance on every
# failed tick lets versions accumulate (see run-selfmon.sh).
if [[ "${WORK}" != ingest ]]; then
    "${EXE}" "${INSTANCE}" maintain --compact --collapse-versions 100
fi

if [ -n "${SITE_FAILURE}" ]; then
    echo "ERROR: site build failed (${SITE_FAILURE}); republished the last successful pages with current pond statuses" >&2
    exit 1
fi

if [[ -n "${IMAGE_RECORD:-}" ]]; then
    record_image success
    trap - EXIT
fi
