# Shared Linux/Docker PostgreSQL 17 client configuration. No credentials in argv.
pg_client_init() {
    command -v docker >/dev/null || { echo "Docker is required" >&2; return 1; }
    : "${PGHOST:?Set PGHOST}"
    : "${PGUSER:?Set PGUSER}"
    : "${PGDATABASE:?Set PGDATABASE to a plain database name, not a URL}"
    [[ "$PGDATABASE" =~ ^[A-Za-z_][A-Za-z0-9_]{0,62}$ ]] || { echo "Unsupported database name" >&2; return 1; }
    [[ -n "${PGPASSWORD:-}" || -n "${PGPASSFILE:-}" ]] || { echo "Set PGPASSWORD or a private PGPASSFILE" >&2; return 1; }
    export PGPORT="${PGPORT:-5432}" PGSSLMODE="${PGSSLMODE:-verify-full}" PGCONNECT_TIMEOUT=5
    PG_CLIENT_ARGS=(run --rm -i --network "${PG_NETWORK:-host}"
        --env PGHOST --env PGPORT --env PGUSER --env PGDATABASE --env PGPASSWORD
        --env PGSSLMODE --env PGCONNECT_TIMEOUT)
    if [[ -n "${PGPASSFILE:-}" ]]; then
        [[ -f "$PGPASSFILE" && -r "$PGPASSFILE" ]] || { echo "PGPASSFILE is not readable" >&2; return 1; }
        PG_CLIENT_ARGS+=(-v "$PGPASSFILE:/run/pgpass:ro" --env PGPASSFILE=/run/pgpass)
    fi
    if [[ -n "${PGSSLROOTCERT:-}" ]]; then
        [[ -f "$PGSSLROOTCERT" && -r "$PGSSLROOTCERT" ]] || { echo "PGSSLROOTCERT is not readable" >&2; return 1; }
        PG_CLIENT_ARGS+=(-v "$PGSSLROOTCERT:/run/pg-root.crt:ro" --env PGSSLROOTCERT=/run/pg-root.crt)
    fi
}
pg_client() {
    docker "${PG_CLIENT_ARGS[@]}" "${PG_CLIENT_IMAGE:-postgres:17-alpine}" "$@"
}
