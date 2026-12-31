#!/bin/bash
# Run as root via SSH with the destination's .deb on stdin.
set -euo pipefail
export LC_ALL=C DEBIAN_FRONTEND=noninteractive
station=$1 arch=$2 previous=$3 version=$4 source_sha=$5 sparkplug=$6 checksum=$7
unit=collector.service
dropin=/etc/systemd/system/collector.service.d/90-watermon.conf
binary=/usr/bin/watermon
case "$station" in
    gateway)
        config=/etc/caspar-water-collector/config.yaml
        standalone=/usr/local/bin/caspar-water-collector
        command -v ss >/dev/null
        ;;
    septicstation|pumphouse)
        config=/home/debian/etc/config.yaml
        standalone=/home/debian/bin/collector
        ;;
    *) exit 2 ;;
esac

fail() { echo "watermon: $*" >&2; exit 1; }
pid() { systemctl show "$unit" -p MainPID --value; }

# Wait for one stable process, not just systemd's successful fork. Both
# receiver sockets must belong to that process, not another listener.
ready() {
    local expected=$1 first current port listeners
    first=$(pid)
    [[ $first != 0 ]] || fail "no main process"
    for _ in {1..30}; do
        sleep 1
        current=$(pid)
        [[ $current == "$first" && /proc/$current/exe -ef $expected ]] ||
            fail "collector exited, restarted or ran the wrong executable"
        if [[ $station == gateway ]]; then
            for port in 4317 4319; do
                listeners=$(ss -Hlnpt "sport = :$port")
                [[ $listeners == *"pid=$current,"* ]] || continue 2
            done
        fi
        if (( SECONDS - started >= 5 )); then
            systemctl is-active --quiet "$unit"
            return
        fi
    done
    fail "gateway did not open both listeners"
}

restart() {
    systemctl daemon-reload
    systemctl restart "$unit"
    started=$SECONDS
    ready "$1"
}

install -d -m 0700 /var/lib/caspar-watermon
cd /var/lib/caspar-watermon
exec 9>install.lock
flock -n 9 || fail "another install is in progress"
tmp=$(mktemp -d .stage.XXXXXXXX)
activating=false
finish() {
    local rc=$?
    trap - EXIT
    if [[ $activating == true ]]; then
        echo "Activation failed; restoring $previous" >&2
        trap 'echo "ROLLBACK FAILED: check collector.service immediately" >&2' ERR
        if [[ $previous == standalone ]]; then
            rm -f "$dropin"
            dpkg --remove watermon
            restart "$standalone"
        else
            dpkg -i "$previous.deb"
            restart "$binary"
        fi
        echo "Restored $previous; deployment failed" >&2
        rm "$version.deb" "$version.sha256"
    fi
    rm -f "$tmp/incoming.deb" "$tmp/dropin"
    rmdir "$tmp"
    exit "$rc"
}
trap finish EXIT
trap 'exit 1' HUP INT TERM

cat > "$tmp/incoming.deb"
printf '%s  %s\n' "$checksum" "$tmp/incoming.deb" | sha256sum -c -
[[ $(dpkg --print-architecture) == "$arch" ]] || fail "host architecture changed"
field() { dpkg-deb -f "$tmp/incoming.deb" "$1"; }
[[ $(field Package) == watermon && $(field Version) == "$version" &&
   $(field Architecture) == "$arch" && $(field Watermon-Source) == "$source_sha" &&
   $(field Watermon-Sparkplug) == "$sparkplug" ]] || fail "package metadata mismatch"

# Recheck after the transfer. The drop-in changes only ExecStart, retaining
# Terraform's service user, environment, mount checks and queue directories.
[[ -r $config ]] || fail "cannot read $config"
current=$(pid)
systemctl is-active --quiet "$unit"
if [[ $previous == standalone ]]; then
    [[ /proc/$current/exe -ef $standalone && ! -e $dropin && ! -e $binary ]] ||
        fail "expected the standalone collector with no existing Watermon override"
else
    [[ /proc/$current/exe -ef $binary && -f $dropin &&
       $(dpkg-query -W -f='${Version}' watermon) == "$previous" ]] ||
        fail "installed collector changed or is not managed by deploy"
    sha256sum -c "$previous.sha256"
fi

mv "$tmp/incoming.deb" "$version.deb"
printf '%s  %s.deb\n' "$checksum" "$version" > "$version.sha256"
activating=true
dpkg -i "$version.deb"
[[ $(dpkg-query -W -f='${db:Status-Status}|${Architecture}|${Version}' watermon) == "installed|$arch|$version" ]] ||
    fail "installed package mismatch"
[[ $("$binary" --version) == "watermon version $version" ]] || fail "installed version mismatch"
if [[ $previous == standalone ]]; then
    install -d -m 0755 "$(dirname "$dropin")"
    printf '[Service]\nExecStart=\nExecStart=%s --config %s\n' "$binary" "$config" > "$tmp/dropin"
    install -m 0644 "$tmp/dropin" "$dropin"
fi
restart "$binary"
activating=false
if [[ $previous != standalone ]]; then
    rm "$previous.deb" "$previous.sha256"
fi
