#!/usr/bin/env bash
# Run on the server as the deployment user: lets one SSH public key run deployments and nothing else.
set -euo pipefail
umask 077
root=$(cd "$(dirname "$0")/.." && pwd)
key=${1:-}
[[ "$key" =~ ^ssh-ed25519\ [A-Za-z0-9+/=]{60,80}(\ [A-Za-z0-9@._-]+)?$ ]] ||
    { echo 'Usage: make deploy-key KEY="ssh-ed25519 AAAA... name"  (the .pub file, never the private key)' >&2; exit 1; }
[[ "$root" =~ ^[A-Za-z0-9/._-]+$ ]] || { echo "Use a checkout path without spaces or special characters" >&2; exit 1; }
[[ $(id -u) != 0 ]] || { echo "Run as the deployment user, not root" >&2; exit 1; }
[[ -r "$root/.env.production" ]] || { echo "Install the app first: make prod-init and make prod-up" >&2; exit 1; }
mkdir -p -- "$HOME/.ssh"
chmod 700 -- "$HOME/.ssh"
file="$HOME/.ssh/authorized_keys"
touch -- "$file"
chmod 600 -- "$file"
body=$(cut -d' ' -f1,2 <<<"$key")
if grep -qF -- "$body" "$file"; then
    echo "This key is already in authorized_keys; remove its line first to change it" >&2
    exit 1
fi
[[ ! -s "$file" || -z $(tail -c 1 -- "$file") ]] || echo >> "$file"
printf 'restrict,command="/usr/bin/env bash %s/scripts/deploy_receive.sh" %s\n' "$root" "$key" >> "$file"
domain=$(sed -n 's/^DOMAIN=//p' "$root/.env.production" | tail -n 1)
echo "Key installed. GitHub secrets for the \"production\" environment:"
echo "  SSH_HOST         $domain"
echo "  SSH_USER         $(id -un)"
echo "  SSH_KNOWN_HOSTS  $domain $(cut -d' ' -f1,2 "${HOST_KEY_FILE:-/etc/ssh/ssh_host_ed25519_key.pub}")"
echo "  SSH_PRIVATE_KEY  the private key file on your own computer"
