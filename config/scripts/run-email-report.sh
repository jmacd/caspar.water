#!/usr/bin/env bash
# Send the configured weekly report for one site pond.
set -euo pipefail

INSTANCE=$1
SCRIPTS=$(cd "$(dirname "$0")" && pwd)
BASE_DIR=$(cd "${SCRIPTS}/../.." && pwd)
ENV_FILE="${BASE_DIR}/env/${INSTANCE}.env"
# shellcheck source=pond-lock.sh
source "${SCRIPTS}/pond-lock.sh"
lock_pond "${INSTANCE}" exclusive 1800

set -a
# shellcheck source=/dev/null
source "${ENV_FILE}"
set +a

if [ "${POND_RUNTIME:-container}" = "native" ]; then
    EXE="${SCRIPTS}/pond-native.sh"
else
    EXE="${SCRIPTS}/pond.sh"
    "${EXE}" "${INSTANCE}" --pull-image
fi

"${EXE}" "${INSTANCE}" run /system/etc/95-email-report send
