#!/usr/bin/env bash
# run-monitor.sh -- Reevaluate a producer pond's monitor against its last
# commit (called by pond-monitor@.timer).
#
# Usage: run-monitor.sh <instance>
#
# Monitor checks have wall-clock windows, so their state changes while a pond
# is idle. The read-only run opens no write transaction and takes neither the
# pond's write lock nor run.sh's per-instance lock, so it keeps the report
# current while a producer tick is slow or hung. Watertown keeps a report from
# a newer transaction when an older evaluation finishes last.
set -euo pipefail

INSTANCE=$1
SCRIPTS=$(cd "$(dirname "$0")" && pwd)
BASE_DIR=$(cd "${SCRIPTS}/../.." && pwd)
source "${BASE_DIR}/env/${INSTANCE}.env"

if [ "${POND_RUNTIME:-container}" = "native" ]; then
    EXE="${SCRIPTS}/pond-native.sh"
else
    EXE="${SCRIPTS}/pond.sh"
fi

exec "${EXE}" "${INSTANCE}" run --read-only /system/run/00-monitor push
