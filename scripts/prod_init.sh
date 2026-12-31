#!/usr/bin/env bash
# Creates .env.production with a random database password. Never overwrites.
set -euo pipefail
umask 077
domain=${1:-}
output=${2:-.env.production}
if [[ ! "$domain" =~ ^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$ ]]; then
    echo "Usage: bash scripts/prod_init.sh app.example.com" >&2
    exit 1
fi
password=$(od -An -N24 -tx1 /dev/urandom | tr -d ' \n')
[[ ${#password} == 48 ]] || { echo "Could not generate a password" >&2; exit 1; }
set -o noclobber
if ! cat > "$output" <<EOF
# Server settings. Keep private; losing POSTGRES_PASSWORD means losing database access.
DOMAIN=$domain
POSTGRES_USER=restaurant
POSTGRES_DB=restaurant
POSTGRES_PASSWORD=$password
APP_DATABASE_URL=postgres://restaurant:$password@postgres:5432/restaurant?sslmode=disable
APP_IMAGE=restaurant-management:prod
WEB_IMAGE=restaurant-management-web:prod
LOG_LEVEL=INFO
IDEMPOTENCY_RETENTION_HOURS=168
# Private Docker network. Change only if it collides with another network.
APP_SUBNET=172.30.57.0/24
# Full fingerprint of the GPG public key that encrypts backups (required for backups).
BACKUP_RECIPIENT=
BACKUP_DIR=backups
BACKUP_KEEP_DAYS=30
# Off-server copy, for example "storage:restaurant-backups" from rclone config.
BACKUP_REMOTE=
# Optional URL requested after each success, so a monitor can alert when backups stop.
BACKUP_PING_URL=
EOF
then
    echo "$output already exists; not changed" >&2
    exit 1
fi
echo "Created $output for $domain"
