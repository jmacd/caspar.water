#!/usr/bin/env bash
# Hold the same host lock across the entire operation, including child
# processes: maintenance can retire files a read-only snapshot still needs.
lock_pond() {
    local instance=$1 mode=$2 timeout=$3
    exec 8>"${XDG_RUNTIME_DIR:-/tmp}/watertown-${UID}-${instance}.lock"
    flock "--${mode}" --timeout "$timeout" 8 || {
        echo "ERROR: could not acquire ${mode} lock for ${instance} within ${timeout}s" >&2
        return 1
    }
}
