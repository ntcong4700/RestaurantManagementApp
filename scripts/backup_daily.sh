#!/usr/bin/env bash
# Encrypted backup of the production stack, optional off-server copy, then rotation.
set -euo pipefail
umask 077
cd "$(dirname "$0")/.."
config=${1:-.env.production}
source scripts/lib/prod_env.sh
prod_env_init

recipient=$(setting BACKUP_RECIPIENT)
directory=$(setting BACKUP_DIR); directory=${directory:-backups}
keep=$(setting BACKUP_KEEP_DAYS); keep=${keep:-30}
remote=$(setting BACKUP_REMOTE)
ping=$(setting BACKUP_PING_URL)
[[ -n "$recipient" ]] || { echo "Set BACKUP_RECIPIENT in $config" >&2; exit 1; }
[[ "$keep" =~ ^[1-9][0-9]{0,3}$ ]] || { echo "BACKUP_KEEP_DAYS must be a number of days, at least 1" >&2; exit 1; }

mkdir -p -- "$directory"
file="$directory/restaurant-$(date -u +%Y%m%dT%H%M%SZ).dump.gpg"
bash scripts/backup.sh "$file" "$recipient"

if [[ -n "$remote" ]]; then
    command -v rclone >/dev/null || { echo "Backup saved locally, but rclone is missing: no off-server copy" >&2; exit 1; }
    rclone copy --immutable -- "$file" "$remote" || { echo "Backup saved locally, but the off-server copy failed" >&2; exit 1; }
else
    echo "Warning: BACKUP_REMOTE is empty; this backup exists only on this server" >&2
fi
# Reached only after success, so failing backups never delete the good ones.
find "$directory" -maxdepth 1 -type f -name 'restaurant-????????T??????Z.dump.gpg' -mtime "+$((keep - 1))" -delete
if [[ -n "$ping" ]]; then
    curl -fsS --max-time 15 --retry 3 -o /dev/null -- "$ping" || echo "Warning: backup succeeded but the monitor was not reachable" >&2
fi
echo "Daily backup finished: $file"
