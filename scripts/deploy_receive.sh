#!/usr/bin/env bash
# Server side of .github/workflows/deploy.yml. The deploy SSH key can run only this script.
# Request (SSH_ORIGINAL_COMMAND): TAG COMMIT APP_DIGEST WEB_DIGEST. Registry token: first stdin line.
# Everything is inside functions so bash has read the whole file before git replaces it.
set -euo pipefail
umask 077

compose() {
    VCS_REF=$(git rev-parse HEAD) docker compose --env-file .env.production \
        -f compose.yaml -f compose.app.yaml -f compose.prod.yaml "$@"
}
fail() { echo "DEPLOY FAILED: $*" >&2; exit 1; }

running_image() {
    local container
    container=$(compose ps -q "$1") && [[ -n "$container" ]] && docker inspect -f '{{.Image}}' "$container"
}
database_version() {
    compose exec -T postgres psql -X -U "$(setting POSTGRES_USER)" -d "$(setting POSTGRES_DB)" -Atc \
        "SELECT coalesce(max(version_id),0) FROM goose_db_version WHERE is_applied"
}
code_version() {
    local latest
    latest=$(git ls-tree --name-only "$1" backend/migrations/ | sed -nE 's#.*/([0-9]{5})_[^/]*\.sql$#\1#p' | sort | tail -n 1)
    [[ -n "$latest" ]] && echo $((10#$latest))
}
# Explicit "|| return 1": errexit is off inside a function used as a condition.
start() { # COMMIT APP_IMAGE WEB_IMAGE
    git checkout --quiet --detach "$1" || return 1
    docker tag "$2" "$app_name" || return 1
    docker tag "$3" "$web_name" || return 1
    compose up -d --wait --wait-timeout 180 app web caddy || return 1
}

main() {
    cd "$(dirname "${BASH_SOURCE[0]}")/.."
    local token="" request=${SSH_ORIGINAL_COMMAND:-}
    IFS= read -r token || true
    exec </dev/null
    # A dropped SSH connection must not stop a deployment halfway.
    trap '' HUP PIPE
    exec > >(tee -a --output-error=warn deploy.log) 2>&1
    exec 9>.deploy.lock
    flock -n 9 || fail "another deployment is running"

    [[ "$request" =~ ^(v[0-9]{1,4}\.[0-9]{1,4}\.[0-9]{1,4})\ ([0-9a-f]{40})\ (sha256:[0-9a-f]{64})\ (sha256:[0-9a-f]{64})$ ]] ||
        fail "invalid request"
    local tag=${BASH_REMATCH[1]} commit=${BASH_REMATCH[2]} app_digest=${BASH_REMATCH[3]} web_digest=${BASH_REMATCH[4]}
    echo "$(date -u +%FT%TZ) Deploying $tag ($commit)"

    config=.env.production
    [[ -r "$config" ]] || fail "no .env.production; do the first installation by hand"
    source scripts/lib/prod_env.sh
    app_name=$(setting APP_IMAGE) web_name=$(setting WEB_IMAGE)
    [[ -n "$app_name" && -n "$web_name" ]] || fail "APP_IMAGE and WEB_IMAGE must be set in .env.production"
    [[ -z $(git status --porcelain --untracked-files=no) ]] || fail "tracked files were edited on the server"

    # Only released code: the tag must be this commit, and the commit must be on main.
    git fetch --quiet --force origin "+refs/heads/main:refs/remotes/origin/main" "+refs/tags/$tag:refs/tags/$tag" ||
        fail "could not fetch $tag"
    [[ $(git rev-parse "refs/tags/$tag^{commit}") == "$commit" ]] || fail "$tag is not the requested commit"
    git merge-base --is-ancestor "$commit" refs/remotes/origin/main || fail "$tag is not on main"

    local registry
    registry=$(setting DEPLOY_REGISTRY)
    if [[ -z "$registry" ]]; then
        registry=$(git remote get-url origin | sed -nE 's#^(https://github\.com/|git@github\.com:)([A-Za-z0-9._-]+/[A-Za-z0-9._-]+)$#\2#p' | sed 's/\.git$//' | tr '[:upper:]' '[:lower:]')
        [[ -n "$registry" ]] || fail "cannot derive the image location from the git remote"
        registry="ghcr.io/$registry"
    fi
    local app_ref="$registry/app@$app_digest" web_ref="$registry/web@$web_digest"

    local old_commit old_app old_web before target
    old_commit=$(git rev-parse HEAD)
    old_app=$(running_image app) && old_web=$(running_image web) || fail "the app is not running; run make prod-up first"
    before=$(database_version) || fail "cannot read the database version"
    target=$(code_version "$commit") || fail "cannot read the migrations in $tag"
    ((before <= target)) || fail "database is at version $before but $tag only knows $target; restore a backup to go back this far"

    # Short-lived token, kept in a private directory only while pulling.
    local login
    login=$(mktemp -d)
    # shellcheck disable=SC2064
    trap "rm -rf -- '$login'" EXIT
    if [[ -n "$token" ]]; then
        printf '%s' "$token" | docker --config "$login" login "${registry%%/*}" -u github-actions --password-stdin >/dev/null 2>&1 ||
            fail "registry login was refused"
    fi
    docker --config "$login" pull --quiet "$app_ref" && docker --config "$login" pull --quiet "$web_ref" || fail "could not download the images"
    rm -rf -- "$login"
    local image
    for image in "$app_ref" "$web_ref"; do
        [[ $(docker image inspect -f '{{index .Config.Labels "org.opencontainers.image.revision"}}' "$image") == "$commit" ]] ||
            fail "an image was not built from $tag"
    done

    bash scripts/backup_daily.sh || fail "backup failed; nothing was changed"

    # From here the running system changes.
    local ok=1
    if ((before < target)); then
        git checkout --quiet --detach "$commit" && docker tag "$app_ref" "$app_name" &&
            compose run --rm migrate up || ok=0
    fi
    if ((ok)); then start "$commit" "$app_ref" "$web_ref" || ok=0; fi
    if ((!ok)); then
        compose logs --no-color --tail 20 app || true
        if [[ $(database_version) == "$before" ]]; then
            echo "Release did not start; returning to the previous version"
            start "$old_commit" "$old_app" "$old_web" || fail "$tag did not start and the previous version could not be restored"
            fail "$tag did not start; the previous version is running again"
        fi
        fail "$tag did not start after changing the database; fix it or restore the backup made above"
    fi

    # Drop our superseded images only; older releases can be downloaded again.
    docker image rm "$app_ref" "$web_ref" >/dev/null 2>&1 || true
    docker image prune --force --filter "label=org.opencontainers.image.title=Restaurant Management Backend" >/dev/null || true
    docker image prune --force --filter "label=org.opencontainers.image.title=Restaurant Management Frontend" >/dev/null || true
    echo "Deployed $tag"
    echo "URL https://$(setting DOMAIN)"
}

main
exit
