#!/usr/bin/env bash
# Run outside the tick service so neither the wait nor fsck enters its metrics.
set -euo pipefail

instance=${1:?usage: run-selfmon-fsck.sh <selfmon instance>}
scripts=$(cd "$(dirname "$0")" && pwd)
state="${scripts}/../../state"
hold="${state}/${instance}.fsck-hold"
timer="pond-selfmon@${instance}.timer"
service="pond-selfmon@${instance}.service"

mkdir -p "${state}"
if ! mkdir "${hold}"; then
    echo "ERROR: cannot start Selfmon audit; review ${hold} before retrying" >&2
    systemctl --user stop "${timer}"
    exit 1
fi
trap 'echo "ERROR: Selfmon audit incomplete; ${timer} held for review at ${hold}" >&2' ERR

previous=$(systemctl --user show "${timer}" -p ActiveState --value)
case "${previous}" in
    active|inactive|failed) ;;
    *) echo "ERROR: unexpected ${timer} state: ${previous}" >&2; exit 1 ;;
esac
systemctl --user stop "${timer}"
# A running oneshot reports "activating" until its command finishes.
while true; do
    current=$(systemctl --user show "${service}" -p ActiveState --value)
    case "${current}" in
        inactive|failed) break ;;
        activating|active|deactivating) sleep 5 ;;
        *) echo "ERROR: unexpected ${service} state: ${current}" >&2; exit 1 ;;
    esac
done

exec 9>"${state}/${instance}.lock"
flock -n 9
"${scripts}/pond-native.sh" "${instance}" fsck --verbose
flock -u 9
rmdir "${hold}"
trap - ERR
if [[ "${previous}" == active ]]; then
    systemctl --user start "${timer}"
fi
