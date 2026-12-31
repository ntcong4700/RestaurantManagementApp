#!/usr/bin/env bash
set -euo pipefail
umask 077
if [[ $# != 1 || "${ALLOW_RESTORE_TO_EMPTY_DATABASE:-}" != 1 ]]; then
    echo "Usage: ALLOW_RESTORE_TO_EMPTY_DATABASE=1 bash scripts/restore.sh TRUSTED_BACKUP.dump.gpg" >&2
    exit 1
fi
[[ -f "$1" && -r "$1" ]] || { echo "Backup is not readable" >&2; exit 1; }
command -v gpg >/dev/null || { echo "GnuPG is required" >&2; exit 1; }
source "$(dirname "$0")/lib/pg_client.sh"
pg_client_init
[[ "$PGDATABASE" != postgres && "$PGDATABASE" != template0 && "$PGDATABASE" != template1 ]] ||
    { echo "Refusing a system database" >&2; exit 1; }
staging=$(mktemp -d)
diagnostic="$staging/diagnostic"
trap 'rm -f -- "$staging/archive.gpg" "$diagnostic"; rmdir -- "$staging"' EXIT
cp -- "$1" "$staging/archive.gpg"
# Validate the entire encrypted snapshot before executing any archived SQL.
# The second pass reads this private, unchanged encrypted copy; no plaintext file.
if ! gpg --batch --quiet --no-auto-key-retrieve --decrypt --output /dev/null \
    "$staging/archive.gpg" 2>"$diagnostic"; then
    echo "Backup could not be authenticated/decrypted; target unchanged" >&2
    exit 1
fi
# Empty target only; no --clean, DROP DATABASE, CREATE DATABASE or role changes.
empty_sql="SELECT CASE WHEN
 NOT EXISTS (SELECT 1 FROM pg_namespace WHERE left(nspname,3)<>'pg_' AND nspname NOT IN ('public','information_schema'))
 AND NOT EXISTS (SELECT 1 FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE left(n.nspname,3)<>'pg_' AND n.nspname<>'information_schema')
 AND NOT EXISTS (SELECT 1 FROM pg_proc p JOIN pg_namespace n ON n.oid=p.pronamespace WHERE left(n.nspname,3)<>'pg_' AND n.nspname<>'information_schema')
 AND NOT EXISTS (SELECT 1 FROM pg_type t JOIN pg_namespace n ON n.oid=t.typnamespace WHERE left(n.nspname,3)<>'pg_' AND n.nspname<>'information_schema')
 THEN 'empty' ELSE 'not_empty' END"
if ! state=$(pg_client psql -X --no-password -At --set ON_ERROR_STOP=1 --command "$empty_sql" 2>"$diagnostic"); then
    echo "Could not verify an empty target" >&2
    exit 1
fi
[[ "$state" == empty ]] || { echo "Target is not empty; restore refused" >&2; exit 1; }
if ! gpg --batch --quiet --no-auto-key-retrieve --decrypt -- "$staging/archive.gpg" 2>"$diagnostic" |
    pg_client pg_restore --dbname="$PGDATABASE" --single-transaction --exit-on-error \
        --no-owner --no-acl --no-password 2>>"$diagnostic"; then
    echo "Restore failed; inspect the isolated target before retrying" >&2
    exit 1
fi
# Keep all application traffic stopped until this succeeds. A stale backup must
# not resurrect tokens revoked after the backup was taken.
if ! pg_client psql -X --no-password --set ON_ERROR_STOP=1 --command \
    "UPDATE public.auth_sessions SET revoked_at=clock_timestamp() WHERE revoked_at IS NULL" \
    > /dev/null 2>"$diagnostic"; then
    echo "Data restored but session revocation failed; DO NOT start the application" >&2
    exit 1
fi
echo "Restore completed; restored sessions revoked; verify before switching traffic"
