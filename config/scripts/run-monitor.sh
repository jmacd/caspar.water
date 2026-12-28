#!/usr/bin/env bash
# run-monitor.sh -- Reevaluate a producer pond's monitor against its last
# commit (called by pond-monitor@.timer).
#
# Usage: run-monitor.sh <instance>
#
# Leave time for reevaluation within the five-minute service timeout. On
# contention failure, keep the last published report and fail the unit.
set -euo pipefail

INSTANCE=$1
SCRIPTS=$(cd "$(dirname "$0")" && pwd)
BASE_DIR=$(cd "${SCRIPTS}/../.." && pwd)
# shellcheck source=pond-lock.sh
source "${SCRIPTS}/pond-lock.sh"
lock_pond "${INSTANCE}" shared 120
# shellcheck source=/dev/null
source "${BASE_DIR}/env/${INSTANCE}.env"

if [ "${POND_RUNTIME:-container}" = "native" ]; then
    EXE="${SCRIPTS}/pond-native.sh"
else
    EXE="${SCRIPTS}/pond.sh"
fi

"${EXE}" "${INSTANCE}" run --read-only /system/run/00-monitor push
