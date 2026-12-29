#!/usr/bin/env bash
# Usage: bash collector/build-deb.sh armhf|arm64|amd64 REVISION OUTPUT_DIR
set -euo pipefail

arch=${1:?Debian architecture required}
revision=${2:?Debian revision required}
mkdir -p "${3:?output directory required}"
out=$(cd "$3" && pwd)
case "$arch" in
    armhf) goarch=arm; export GOARM=7 ;;
    arm64|amd64) goarch=$arch ;;
    *) echo "Unsupported Debian architecture: $arch" >&2; exit 1 ;;
esac
[[ $revision =~ ^[0-9]+$ ]] || { echo "Expected a numeric revision" >&2; exit 1; }

cd "$(dirname "$0")"
source_sha=$(git rev-parse HEAD)
sparkplug=$(git rev-parse HEAD:opentelemetry-mqtt-sparkplug)
checkout=$(git -C ../opentelemetry-mqtt-sparkplug rev-parse HEAD)
if [[ $checkout != "$sparkplug" ]]; then
    echo "Expected Sparkplug $sparkplug, found $checkout" >&2
    exit 1
fi

# Keep the generated Go module one directory below collector/ for the
# relative replacements in build.yaml. Never use a station's build output.
work=$(mktemp -d "$PWD/collector.deb.XXXXXXXX")
trap 'rm -r -- "$work"' EXIT
base=$(awk '$1 == "version:" {print $2}' build.yaml)
[[ $base =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo "Invalid distribution version: $base" >&2; exit 1; }
version="$base-$revision"
name="watermon_${version}_${arch}"
sed -e "s/^  version: .*/  version: $version/" \
    -e "s|^  output_path: .*|  output_path: ./${work##*/}|" \
    build.yaml > "$work/manifest.yaml"
make build MANIFEST="$work/manifest.yaml"

cd "$work"
mkdir -p deb/usr/bin deb/DEBIAN
CGO_ENABLED=0 GOOS=linux GOARCH="$goarch" go build -mod=readonly \
    -trimpath -ldflags="-s -w" -o deb/usr/bin/watermon .
cat > deb/DEBIAN/control <<EOF
Package: watermon
Version: $version
Architecture: $arch
Maintainer: Caspar Water <jmacd@users.noreply.github.com>
Description: Caspar Water OpenTelemetry Collector
Watermon-Source: $source_sha
Watermon-Sparkplug: $sparkplug
EOF

# Pumphouse runs Debian 10, whose dpkg predates zstd support.
SOURCE_DATE_EPOCH=$(git log -1 --format=%ct)
export SOURCE_DATE_EPOCH
dpkg-deb --root-owner-group -Zxz -z3 --build deb "$out/$name.deb"
checksum=$(sha256sum "$out/$name.deb")
go version -m -json deb/usr/bin/watermon | jq \
    --arg version "$version" --arg architecture "$arch" --arg file "$name.deb" \
    --arg source "$source_sha" --arg sparkplug "$sparkplug" --arg sha256 "${checksum%% *}" \
    '{version: $version, architecture: $architecture, file: $file, source: $source,
      sparkplug: $sparkplug, sha256: $sha256, build: .}' > "$out/$name.json"
