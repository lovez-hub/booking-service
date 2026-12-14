#!/bin/sh
# Compose mounts the file into a non-root container. The private directory
# limits host access while the mounted file is readable by Grafana.
set -eu
umask 077
dir=secrets/monitoring
mkdir -p "$dir"
chmod 700 "$dir"
if [ -s "$dir/grafana-admin" ]; then
    exit 0
fi
tmp=$(mktemp "$dir/.grafana.XXXXXX")
trap 'rm -f "$tmp"' EXIT
openssl rand -hex 32 > "$tmp"
chmod 444 "$tmp"
ln "$tmp" "$dir/grafana-admin" || test -s "$dir/grafana-admin"
