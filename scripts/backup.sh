#!/usr/bin/env bash
set -euo pipefail
umask 077
if [[ $# != 2 || ! "$2" =~ ^([A-Fa-f0-9]{40}|[A-Fa-f0-9]{64})$ ]]; then
    echo "Usage: bash scripts/backup.sh OUTPUT.dump.gpg VERIFIED_RECIPIENT_FINGERPRINT" >&2
    exit 1
fi
command -v gpg >/dev/null || { echo "GnuPG is required" >&2; exit 1; }
source "$(dirname "$0")/lib/pg_client.sh"
pg_client_init
output=$1
[[ ! -e "$output" && ! -L "$output" ]] || { echo "Output already exists; refusing to overwrite" >&2; exit 1; }
temporary=$(mktemp -- "${output}.tmp.XXXXXX")
diagnostic=$(mktemp -- "${output}.log.XXXXXX")
trap 'rm -f -- "$temporary" "$diagnostic"' EXIT
# Stream the plaintext archive directly into established public-key encryption.
# Full fingerprint verification/trust is the operator's responsibility.
if ! pg_client pg_dump --format=custom --no-owner --no-acl --no-password 2>"$diagnostic" |
    gpg --batch --yes --quiet --auto-key-locate clear --no-auto-key-retrieve \
        --trust-model always --encrypt --recipient "$2" --output "$temporary" 2>>"$diagnostic"; then
    echo "Backup failed; no backup installed" >&2
    exit 1
fi
[[ -s "$temporary" ]] || { echo "Backup is empty" >&2; exit 1; }
# Hard-link creation is atomic and refuses even a racing existing destination.
ln -- "$temporary" "$output"
echo "Encrypted backup created"
