#!/bin/bash
set -euo pipefail
cd "$HOME/watertown"
repo=ghcr.io/jmacd/watertown/watertown
pin=state/watertown-production.digest
arch=$(dpkg --print-architecture)
case "$1" in
    staging) tier=staging; selected=latest-$arch ;;
    production)
        tier=prod
        selected=prod-$arch
        if [[ -e $pin || -L $pin ]]; then
            selected=$(cat "$pin")
            [[ $selected =~ ^sha256:[0-9a-f]{64}$ ]] || { echo "Invalid $pin" >&2; exit 1; }
        fi
        ;;
    *) exit 2 ;;
esac
printf 'selected %s\n' "$selected"
shopt -s nullglob
jobs=(env/*-"$tier".env)
(( ${#jobs[@]} )) || { echo "No $tier instances on Watershop" >&2; exit 1; }
observed=false
for file in "${jobs[@]}"; do
    instance=${file#env/}
    instance=${instance%.env}
    record=state/$instance.image
    if [[ -e $record || -L $record ]]; then
        value=$(cat "$record")
        observed=true
    else
        value='unobserved - -'
    fi
    printf '%s %s\n' "$instance" "$value"
done

# Older installations have no run evidence. Identify the local image without
# pulling a tag or treating the cache as a successful staging run.
if [[ $observed == false ]]; then
    case "$selected" in
        sha256:*) ref=$repo@$selected ;;
        *) ref=$repo:$selected ;;
    esac
    podman image inspect --format 'cache {{.Digest}} {{index .Labels "org.opencontainers.image.version"}}' "$ref"
fi
