"""Disposable container + encrypted backup/restore acceptance test. Linux/Docker."""
import argparse
import contextlib
import json
import os
from pathlib import Path
import secrets
import subprocess
import tempfile
import time
import urllib.parse

from smoke_workflow import API, Failure, Workflow, bootstrap, require, run_private, seed_demo

ROOT = Path(__file__).resolve().parents[1]
TABLES = ["users", "restaurant_tables", "dining_sessions", "menu_categories", "menu_items",
          "order_items", "order_item_cancellations", "payments", "payment_allocations",
          "refunds", "refund_allocations", "idempotency_keys", "audit_logs", "goose_db_version"]


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--image", required=True)
    args = parser.parse_args()
    prefix = "rma-release-" + secrets.token_hex(5)
    network = prefix + "-net"
    source, target = prefix + "-src", prefix + "-dst"
    containers = []
    network_created = False
    workflow = Workflow()
    env = dict(os.environ, POSTGRES_USER="restaurant_test", POSTGRES_DB="restaurant_e2e",
               POSTGRES_PASSWORD=secrets.token_urlsafe(24), HTTP_ADDR=":8080")
    client_image = env.get("PG_CLIENT_IMAGE", "postgres:17-alpine")
    logs = bytearray()

    def dsn(host):
        return "postgres://restaurant_test:" + urllib.parse.quote(env["POSTGRES_PASSWORD"], safe="") + \
               "@" + host + ":5432/restaurant_e2e?sslmode=disable"

    def client_env(host):
        # Never inherit/mount an operator's pgpass/CA/service settings in a test.
        clean = {key: value for key, value in env.items() if not key.startswith("PG")}
        return dict(clean, PGHOST=host, PGPORT="5432", PGUSER="restaurant_test",
                    PGPASSWORD=env["POSTGRES_PASSWORD"], PGDATABASE="restaurant_e2e",
                    PGSSLMODE="disable", PG_NETWORK=network, PG_CLIENT_IMAGE=client_image)

    def sql(host, query):
        return run_private(["docker", "run", "--rm", "--network", network,
                            "--env", "PGHOST", "--env", "PGPORT", "--env", "PGUSER",
                            "--env", "PGPASSWORD", "--env", "PGDATABASE", "--env", "PGSSLMODE",
                            client_image, "psql", "-X", "-At", "--set", "ON_ERROR_STOP=1",
                            "--command", query], env=client_env(host)).strip()

    def snapshot(host):
        # Full fixture rows compared in memory, never printed or written plaintext.
        parts = ["'" + table + "',(SELECT coalesce(jsonb_agg(to_jsonb(t) ORDER BY to_jsonb(t)::text),'[]'::jsonb) FROM " +
                 table + " t)" for table in TABLES]
        return json.loads(sql(host, "SELECT jsonb_build_object(" + ",".join(parts) + ")::text"))

    def db_start(name):
        run_private(["docker", "run", "-d", "--name", name, "--network", network,
                     "--env", "POSTGRES_USER", "--env", "POSTGRES_PASSWORD", "--env", "POSTGRES_DB",
                     "--tmpfs", "/var/lib/postgresql/data:rw,nosuid,size=256m",
                     "--health-cmd", 'pg_isready -U "$POSTGRES_USER" -d "$POSTGRES_DB"',
                     "--health-interval", "1s", "--health-timeout", "3s", "--health-retries", "30",
                     client_image], env=env)
        containers.append(name)
        deadline = time.monotonic() + 45
        while time.monotonic() < deadline:
            if run_private(["docker", "inspect", "-f", "{{.State.Health.Status}}", name]).strip() == b"healthy":
                return
            time.sleep(0.2)
        raise Failure("Disposable PostgreSQL did not become ready")

    def app_start(host, suffix):
        name = prefix + "-" + suffix
        app_env = dict(env, DATABASE_URL=dsn(host))
        run_private(["docker", "run", "-d", "--name", name, "--network", network,
                     "-p", "127.0.0.1::8080", "--read-only", "--cap-drop", "ALL",
                     "--security-opt", "no-new-privileges:true", "--pids-limit", "128", "--memory", "512m",
                     "--env", "DATABASE_URL", "--env", "HTTP_ADDR", args.image], env=app_env)
        containers.append(name)
        address = run_private(["docker", "port", name, "8080/tcp"]).decode().strip()
        api = API("http://" + address)
        api.wait_ready()
        return name, api

    def app_stop(name):
        run_private(["docker", "stop", "--time", "20", name])
        logs.extend(run_private(["docker", "logs", name]))
        require(run_private(["docker", "inspect", "-f", "{{.State.ExitCode}}", name]).strip() == b"0",
                "Container did not stop gracefully")

    try:
        inspect = json.loads(run_private(["docker", "image", "inspect", args.image]))[0]
        require(inspect["Config"].get("User") == "65532:65532", "Image must run non-root")
        require(bool(inspect["Config"].get("Healthcheck")), "Image has no readiness probe")
        run_private(["docker", "network", "create", network])
        network_created = True
        db_start(source)
        db_start(target)
        app_env = dict(env, DATABASE_URL=dsn(source))
        one_off = ["docker", "run", "--rm", "--no-healthcheck", "--network", network,
                   "--read-only", "--cap-drop", "ALL", "--env", "DATABASE_URL"]
        run_private(one_off + [args.image, "/app/migrate", "up"], env=app_env)
        bootstrap(one_off + ["-it", args.image, "/app/admin", "bootstrap-root", "--username", workflow.username],
                  workflow.password, app_env)
        source_app, source_api = app_start(source, "app-src")
        seed_demo(source_api, workflow)
        workflow.exercise(source_api)
        app_stop(source_app)  # Quiesce writes before recording the restore baseline.
        original = snapshot(source)
        with tempfile.TemporaryDirectory(prefix="rma-restore-", dir=os.environ.get("TMPDIR")) as directory, contextlib.ExitStack() as cleanup:
            home = Path(directory) / "gnupg"
            home.mkdir(mode=0o700)
            backup_env = dict(client_env(source), GNUPGHOME=str(home), TMPDIR=directory)
            cleanup.callback(subprocess.run, ["gpgconf", "--kill", "gpg-agent"], env=backup_env,
                             stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=10)
            # Disposable test key only. Operators supply their own verified, protected recipient key.
            run_private(["gpg", "--batch", "--pinentry-mode", "loopback", "--passphrase", "",
                         "--quick-generate-key", "Disposable restore test <restore@example.invalid>",
                         "rsa2048", "encr", "1d"], env=backup_env)
            key_data = run_private(["gpg", "--batch", "--with-colons", "--list-keys"], env=backup_env).decode()
            recipient = next(line.split(":")[9] for line in key_data.splitlines() if line.startswith("fpr:"))
            archive = Path(directory) / "restaurant.dump.gpg"
            run_private(["bash", str(ROOT / "scripts/backup.sh"), str(archive), recipient], env=backup_env)
            require(archive.stat().st_mode & 0o077 == 0, "Backup permissions are not private")
            # Refuse overwrites without damaging the existing encrypted backup.
            overwrite = subprocess.run(["bash", str(ROOT / "scripts/backup.sh"), str(archive), recipient],
                                       env=backup_env, stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=30)
            require(overwrite.returncode != 0, "Backup overwrote an existing archive")
            restore_env = dict(client_env(target), GNUPGHOME=str(home), TMPDIR=directory,
                               ALLOW_RESTORE_TO_EMPTY_DATABASE="1")
            damaged = Path(directory) / "damaged.gpg"
            damaged.write_bytes(archive.read_bytes()[:64])
            bad = subprocess.run(["bash", str(ROOT / "scripts/restore.sh"), str(damaged)], env=restore_env,
                                 stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=60)
            require(bad.returncode != 0, "Corrupt backup was accepted")
            require(sql(target, "SELECT to_regclass('public.users') IS NULL") == b"t",
                    "Corrupt backup changed the target")
            sql(target, "CREATE SCHEMA pgx_private")
            schema_refusal = subprocess.run(["bash", str(ROOT / "scripts/restore.sh"), str(archive)],
                                            env=restore_env, stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=60)
            require(schema_refusal.returncode != 0 and
                    sql(target, "SELECT to_regclass('public.users') IS NULL") == b"t",
                    "Target with a user schema was accepted")
            sql(target, "DROP SCHEMA pgx_private")
            run_private(["bash", str(ROOT / "scripts/restore.sh"), str(archive)], env=restore_env)
            require(snapshot(target) == original, "Restored business rows/receipts/audits differ from source")
            require(sql(target, "SELECT count(*) FROM auth_sessions WHERE revoked_at IS NULL") == b"0",
                    "Restored tokens were not revoked")
            not_empty = subprocess.run(["bash", str(ROOT / "scripts/restore.sh"), str(archive)],
                                       env=restore_env, stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=60)
            require(not_empty.returncode != 0 and snapshot(target) == original,
                    "Nonempty target was modified")
            target_app, target_api = app_start(target, "app-dst")
            workflow.verify_restored(target_api)
            app_stop(target_app)
        workflow.secrets += [env["POSTGRES_PASSWORD"]]
        workflow.check_logs(bytes(logs))
        print("PASS: non-root image, real HTTP E2E, encrypted backup, corrupt/nonempty refusal, "
              "exact financial/cache restore, token revocation, restored API and clean shutdown")
    finally:
        for name in reversed(containers):
            subprocess.run(["docker", "rm", "-f", "-v", name], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=30)
        if network_created:
            subprocess.run(["docker", "network", "rm", network], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=30)


if __name__ == "__main__":
    try:
        main()
    except Exception:
        raise SystemExit("Release smoke failed; private command output/credentials were not printed")
