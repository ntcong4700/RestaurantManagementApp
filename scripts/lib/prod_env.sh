# Shared by the production backup and restore. Reads plain KEY=value lines; never executes the file.
setting() { sed -n "s/^$1=//p" "$config" | tail -n 1; }
prod_env_init() {
    [[ -r "$config" ]] || { echo "Cannot read $config; run make prod-init first" >&2; return 1; }
    project=${COMPOSE_PROJECT_NAME:-restaurant}
    export PGHOST=postgres PGPORT=5432 PGSSLMODE=disable # private Docker network on this host
    export PG_NETWORK="${project}_default"
    PGUSER=$(setting POSTGRES_USER) PGDATABASE=$(setting POSTGRES_DB) PGPASSWORD=$(setting POSTGRES_PASSWORD)
    export PGUSER PGDATABASE PGPASSWORD
    unset PGPASSFILE PGSSLROOTCERT
}
