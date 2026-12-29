#!/bin/bash
# Read on the station via SSH. Never invoke a path supplied by configuration.
set -euo pipefail
export LC_ALL=C

arch=$(dpkg --print-architecture)
printf 'Debian=%s\n' "$arch"
# Listing the database distinguishes a missing package from a failed query.
dpkg-query -W -f='${Package}|${db:Status-Status}|${Architecture}|${Version}|${Watermon-Source}|${Watermon-Sparkplug}\n' |
    awk -F '|' '$1 == "watermon" {print "Package=" $0}'

systemctl show collector.service -p LoadState -p ActiveState -p SubState
pid=$(systemctl show collector.service -p MainPID --value)
if [[ $pid == 0 ]]; then
    exit 0
fi
exe=/proc/$pid/exe
path=$(readlink "$exe")
if [[ $exe -ef /usr/bin/watermon ]]; then
    kind=package
elif [[ $exe -ef /home/debian/bin/collector || $exe -ef /usr/local/bin/caspar-water-collector ]]; then
    kind=standalone
else
    echo "collector.service is running an unexpected or replaced executable: $path" >&2
    exit 1
fi
version=$("$exe" --version)
current=$(systemctl show collector.service -p MainPID --value)
[[ $current == "$pid" ]] || { echo "collector restarted during inspection" >&2; exit 1; }
printf 'Path=%s\nKind=%s\nVersion=%s\n' "$path" "$kind" "$version"
