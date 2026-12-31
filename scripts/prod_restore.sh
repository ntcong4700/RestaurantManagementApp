#!/usr/bin/env bash
# Restores a trusted backup into the new, empty production database. The app must be stopped.
set -euo pipefail
file=$(realpath -- "${1:?Usage: bash scripts/prod_restore.sh BACKUP.dump.gpg}")
cd "$(dirname "$0")/.."
config=${2:-.env.production}
source scripts/lib/prod_env.sh
prod_env_init
if [[ -n $(docker ps -q --filter "label=com.docker.compose.project=$project" --filter "label=com.docker.compose.service=app") ]]; then
    echo "The app is running; stop it before restoring" >&2
    exit 1
fi
ALLOW_RESTORE_TO_EMPTY_DATABASE=1 bash scripts/restore.sh "$file"
