#!/usr/bin/env bash
# Installs a systemd timer for the daily backup. --print DIR only writes the units there.
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
user=$(id -un)
[[ "$root" =~ ^[A-Za-z0-9/._-]+$ ]] || { echo "Use a checkout path without spaces or special characters" >&2; exit 1; }
units=$(mktemp -d)
trap 'rm -rf -- "$units"' EXIT
cat > "$units/restaurant-backup.service" <<EOF
[Unit]
Description=Encrypted restaurant database backup
Wants=network-online.target
After=network-online.target docker.service

[Service]
Type=oneshot
User=$user
WorkingDirectory=$root
ExecStart=/usr/bin/env bash $root/scripts/backup_daily.sh
TimeoutStartSec=1h
EOF
cat > "$units/restaurant-backup.timer" <<EOF
[Unit]
Description=Daily restaurant database backup

[Timer]
OnCalendar=*-*-* 04:30:00 Europe/Berlin
RandomizedDelaySec=10min
Persistent=true

[Install]
WantedBy=timers.target
EOF
if [[ "${1:-}" == --print ]]; then
    cp -- "$units"/restaurant-backup.* "${2:?Give a directory}"
    exit
fi
[[ "$user" != root ]] || { echo "Run as the deployment user, not with sudo" >&2; exit 1; }
# One real backup first: installing a timer that cannot work would be worse than none.
bash "$root/scripts/backup_daily.sh"
sudo install -m 0644 "$units"/restaurant-backup.* /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now restaurant-backup.timer
systemctl list-timers restaurant-backup.timer --no-pager
