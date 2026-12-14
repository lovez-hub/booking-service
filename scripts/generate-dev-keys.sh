#!/bin/sh
set -eu
umask 077
dir=${1:-secrets}
mkdir -p "$dir"
tmp=$(mktemp -d "$dir/.generate.XXXXXX")
trap 'rm -rf "$tmp"' EXIT

if [ ! -s "$dir/private.pem" ]; then
    openssl genpkey -algorithm RSA -pkeyopt rsa_keygen_bits:2048 -out "$tmp/private.pem"
    # Concurrent launches must agree on one signing key.
    ln "$tmp/private.pem" "$dir/private.pem" || test -s "$dir/private.pem"
fi
openssl pkey -in "$dir/private.pem" -pubout -out "$tmp/public.pem"
mv "$tmp/public.pem" "$dir/public.pem"
