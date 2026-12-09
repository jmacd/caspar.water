#!/usr/bin/env bash
# Run from the monitor root. Only these public artifacts leave Watershop.
set -euo pipefail
files=(site-prod/run.json)
for pond in water septic noyo; do
    files+=("${pond}-prod/status.json" "${pond}-prod/run.json")
done

# Default rsync temp-then-rename preserves complete JSON for concurrent readers.
# Remove missing reports on reset rather than serving a retired pond's status.
rsync -rtpcR --chmod=D755,F644 --delete-missing-args "${files[@]}" "${1:?missing status destination}"
for file in "${files[@]}"; do
    if [ ! -f "${file}" ]; then
        echo "ERROR: Missing production monitor artifact: ${file}" >&2
        exit 1
    fi
done
