"""Browser acceptance test: real UI, real Go server, disposable PostgreSQL (Docker).

--docker runs the shipped images through the project's own Compose files instead.
--prod adds the server overlay: HTTPS, client addresses and the daily backup.
"""
import argparse
import json
import os
from pathlib import Path
import secrets
import signal
import socket
import ssl
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request

from smoke_workflow import API, Failure, bootstrap, require, run_private

ROOT = Path(__file__).resolve().parents[1]
FRONTEND = ROOT / "frontend"


def free_port():
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


def stop(process):
    if process is None or process.poll() is not None:
        return
    process.send_signal(signal.SIGTERM)
    try:
        process.wait(timeout=20)
    except subprocess.TimeoutExpired:
        process.kill()
        process.wait()


def playwright(base, username, password):
    env = dict(os.environ, E2E_BASE_URL=base, E2E_USERNAME=username, E2E_PASSWORD=password)
    return subprocess.run(["node", "node_modules/@playwright/test/cli.js", "test"], cwd=FRONTEND, env=env).returncode


def fetch(url):
    # Test stacks use Caddy's own certificate authority for localhost.
    context = ssl._create_unverified_context() if url.startswith("https:") else None
    try:
        response = urllib.request.urlopen(url, timeout=5, context=context)
    except urllib.error.HTTPError as error:
        response = error
    with response:
        return response.status, response.headers, response.read()


def check_production(compose, env, project, directory):
    """Assertions that only make sense with compose.prod.yaml."""
    config = json.loads(run_private(compose + ["config", "--format", "json"], env=env))
    published = {name for name, service in config["services"].items() if service.get("ports")}
    require(published == {"caddy"}, "Only Caddy may publish ports")

    http = run_private(compose + ["port", "caddy", "80"], env=env).decode().strip()

    class NoRedirect(urllib.request.HTTPRedirectHandler):
        def redirect_request(self, *args, **kwargs):
            return None
    try:
        urllib.request.build_opener(NoRedirect).open(
            urllib.request.Request("http://" + http + "/", headers={"Host": "localhost"}), timeout=5)
        raise Failure("HTTP was not redirected")
    except urllib.error.HTTPError as error:
        require(error.code == 308 and error.headers["Location"].startswith("https://"), "HTTP must redirect to HTTPS")

    # Two devices behind the proxies: one exhausting its limit, even with a
    # forged address, must not affect the other.
    def device(count):
        script = "for i in $(seq " + str(count) + "); do curl -sk -o /dev/null -w '%{http_code} ' " \
                 "--connect-to localhost:443:caddy:443 -H \"X-Forwarded-For: 203.0.113.$i\" -H 'Content-Type: application/json' " \
                 "-d '{\"username\":\"nobody.here\",\"password\":\"wrong-password-1\"}' https://localhost/api/v1/auth/login; done"
        name = project + "-device-" + secrets.token_hex(3)
        run_private(["docker", "run", "-d", "--rm", "--name", name, "--network", project + "_default",
                     "--entrypoint", "sleep", env["WEB_IMAGE"], "300"])
        return name, run_private(["docker", "exec", name, "sh", "-c", script]).split()
    first, codes = device(6)
    try:
        require(codes == [b"401"] * 5 + [b"429"], "Per-device login limit is wrong")
        second, codes = device(1)
        subprocess.run(["docker", "rm", "-f", second], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        require(codes == [b"401"], "One device locked out another")
    finally:
        subprocess.run(["docker", "rm", "-f", first], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)

    # Daily backup with a throwaway key, then rotation.
    home, backups = Path(directory) / "gnupg", Path(directory) / "backups"
    home.mkdir(mode=0o700)
    backups.mkdir()
    gpg_env = dict(env, GNUPGHOME=str(home), COMPOSE_PROJECT_NAME=project)
    try:
        run_private(["gpg", "--batch", "--passphrase", "", "--quick-generate-key", "test@example.invalid", "default", "default", "never"], env=gpg_env)
        listing = run_private(["gpg", "--batch", "--with-colons", "--list-keys"], env=gpg_env).decode()
        fingerprint = next(line.split(":")[9] for line in listing.splitlines() if line.startswith("fpr"))
        settings = Path(directory) / "env"
        settings.write_text("".join(key + "=" + value + "\n" for key, value in {
            "POSTGRES_USER": env["POSTGRES_USER"], "POSTGRES_DB": env["POSTGRES_DB"], "POSTGRES_PASSWORD": env["POSTGRES_PASSWORD"],
            "BACKUP_RECIPIENT": fingerprint, "BACKUP_DIR": str(backups), "BACKUP_KEEP_DAYS": "7"}.items()))
        old, recent, other = [backups / name for name in
                              ["restaurant-20200101T000000Z.dump.gpg", "restaurant-20200102T000000Z.dump.gpg", "keep-me.txt"]]
        for path, days in [(old, 9), (recent, 3), (other, 99)]:
            path.write_text("x")
            os.utime(path, (time.time() - days * 86400,) * 2)
        broken = Path(directory) / "broken"
        broken.write_text(settings.read_text().replace("POSTGRES_PASSWORD=", "POSTGRES_PASSWORD=wrong"))
        failed = subprocess.run(["bash", "scripts/backup_daily.sh", str(broken)], cwd=ROOT, env=gpg_env,
                                stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        require(failed.returncode != 0 and old.exists(), "A failed backup must report failure and delete nothing")
        run_private(["bash", "scripts/backup_daily.sh", str(settings)], env=gpg_env)
        created = [path for path in backups.glob("*.dump.gpg") if path not in (old, recent)]
        require(len(created) == 1 and created[0].stat().st_mode & 0o777 == 0o600, "Expected one private backup")
        require(not old.exists() and recent.exists() and other.exists(), "Backup rotation is wrong")
        archive = run_private(["gpg", "--batch", "--quiet", "--decrypt", str(created[0])], env=gpg_env)
        contents = run_private(["docker", "run", "--rm", "-i", "postgres:17-alpine", "pg_restore", "--list"], input_data=archive)
        require(b"TABLE DATA public payments" in contents, "Backup does not contain the payments")

        # Disaster recovery: refuse while the app runs, then restore into an empty database.
        psql = compose + ["exec", "-T", "postgres", "psql", "-At", "-U", env["POSTGRES_USER"], "-d"]
        run_private(psql + [env["POSTGRES_DB"], "-c", "CREATE DATABASE recovered"], env=env)
        target = Path(directory) / "target"
        target.write_text(settings.read_text().replace("POSTGRES_DB=" + env["POSTGRES_DB"], "POSTGRES_DB=recovered"))
        restore = ["bash", "scripts/prod_restore.sh", str(created[0]), str(target)]
        require(subprocess.run(restore, env=gpg_env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL).returncode != 0,
                "Restore must refuse while the app is running")
        run_private(compose + ["stop", "app"], env=env)
        run_private(restore, env=gpg_env)
        query = "SELECT count(*), sum(amount_cents) FROM payments"
        before, after = [run_private(psql + [name, "-c", query], env=env).strip() for name in [env["POSTGRES_DB"], "recovered"]]
        require(before == after == b"2|2598", "Restored payments differ")
    finally:
        subprocess.run(["gpgconf", "--kill", "gpg-agent"], env=gpg_env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)


def docker_stack(production=False):
    project = "rma-ui-" + secrets.token_hex(5)
    username, password, db_password = "ui_owner", secrets.token_urlsafe(24), secrets.token_hex(24)
    env = dict(os.environ, POSTGRES_USER="restaurant_test", POSTGRES_DB="restaurant_ui", POSTGRES_PASSWORD=db_password,
               APP_DATABASE_URL="postgres://restaurant_test:" + db_password + "@postgres:5432/restaurant_ui?sslmode=disable",
               POSTGRES_PORT="0", APP_PORT="0", WEB_PORT="0", WEB_BIND="127.0.0.1",
               APP_IMAGE=project + "-app", WEB_IMAGE=project + "-web")
    compose = ["docker", "compose", "--env-file", os.devnull, "-p", project, "-f", "compose.yaml", "-f", "compose.app.yaml"]
    if production:
        compose += ["-f", "compose.prod.yaml"]
        env.update(DOMAIN="localhost", HTTP_PORT="127.0.0.1:0", HTTPS_PORT="127.0.0.1:0", E2E_SELF_SIGNED="1",
                   APP_SUBNET="172.30." + str(100 + secrets.randbelow(100)) + ".0/24")
        os.environ["E2E_SELF_SIGNED"] = "1"

    def run(*args):
        subprocess.run(compose + list(args), cwd=ROOT, env=env, check=True)

    try:
        run("build", "--quiet", "app", "web")
        run("up", "-d", "--wait", "postgres")
        run("run", "--rm", "migrate", "up")
        os.chdir(ROOT)
        bootstrap(compose + ["run", "--rm", "admin", "bootstrap-root", "--username", username], password, env)
        run("up", "-d", "--wait", "app", "web", *(["caddy"] if production else []))
        if production:
            address = run_private(compose + ["port", "caddy", "443"], env=env).decode().strip()
            base = "https://localhost:" + address.rsplit(":", 1)[1]
        else:
            base = "http://" + run_private(compose + ["port", "web", "8080"], env=env).decode().strip()

        status, headers, page = fetch(base + "/admin/reports")
        require(status == 200 and b'id="root"' in page, "Deep links must return the UI")
        require(headers["Cache-Control"] == "no-cache" and "script-src 'self'" in headers["Content-Security-Policy"],
                "UI page headers are wrong")
        require(bool(headers["Strict-Transport-Security"]) == production, "HSTS belongs to HTTPS only")
        asset = page.decode().split('src="/assets/')[1].split('"')[0]
        status, headers, _ = fetch(base + "/assets/" + asset)
        require(status == 200 and "immutable" in headers["Cache-Control"], "Assets must be cacheable")
        require(fetch(base + "/assets/missing.js")[0] == 404, "Missing assets must be 404")
        status, headers, _ = fetch(base + "/api/v1/tables")
        require(status == 401 and headers.get_all("Cache-Control") == ["no-store"], "API must pass through unchanged")

        code = playwright(base, username, password)
        if code:
            return code
        if production:
            with tempfile.TemporaryDirectory(prefix="rma-prod-", dir=os.environ.get("TMPDIR")) as directory:
                check_production(compose, env, project, directory)
        # The UI must find a recreated backend without being restarted itself.
        run("up", "-d", "--wait", "--force-recreate", "--no-deps", "app")
        deadline = time.monotonic() + 30
        while fetch(base + "/api/v1/health/ready")[0] != 200:
            require(time.monotonic() < deadline, "UI lost the backend after it was recreated")
            time.sleep(0.5)
        logs = run_private(compose + ["logs", "--no-color", "web", "app"], env=env)
        require(password.encode() not in logs and b"from=" not in logs, "Private data leaked into container logs")
        return code
    finally:
        quiet = {"stdout": subprocess.DEVNULL, "stderr": subprocess.DEVNULL}
        subprocess.run(compose + ["down", "--volumes", "--remove-orphans"], cwd=ROOT, env=env, **quiet)
        subprocess.run(["docker", "image", "rm", env["APP_IMAGE"], env["WEB_IMAGE"]], **quiet)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--dev", action="store_true", help="test the Vite dev server instead of the production build")
    parser.add_argument("--docker", action="store_true", help="test the full Compose stack")
    parser.add_argument("--prod", action="store_true", help="test the server deployment with HTTPS")
    args = parser.parse_args()
    if args.docker or args.prod:
        return docker_stack(production=args.prod)
    name = "rma-ui-" + secrets.token_hex(5)
    username, password = "ui_owner", secrets.token_urlsafe(24)
    db_password = secrets.token_hex(24)
    env = dict(os.environ, POSTGRES_USER="restaurant_test", POSTGRES_DB="restaurant_ui", POSTGRES_PASSWORD=db_password)
    server = preview = None
    started = False
    with tempfile.TemporaryDirectory(prefix="rma-ui-", dir=os.environ.get("TMPDIR")) as directory:
        try:
            for command in ["server", "migrate", "admin"]:
                subprocess.run(["go", "build", "-o", str(Path(directory) / command), "./cmd/" + command],
                               cwd=ROOT / "backend", check=True)
            if not args.dev:
                subprocess.run(["npm", "run", "build"], cwd=FRONTEND, check=True, stdout=subprocess.DEVNULL)
            run_private(["docker", "run", "-d", "--name", name, "-p", "127.0.0.1::5432",
                         "--env", "POSTGRES_USER", "--env", "POSTGRES_PASSWORD", "--env", "POSTGRES_DB",
                         "--tmpfs", "/var/lib/postgresql/data:rw,nosuid,size=256m",
                         # TCP check: the image's setup phase only listens on the unix socket.
                         "--health-cmd", 'pg_isready -h 127.0.0.1 -U "$POSTGRES_USER" -d "$POSTGRES_DB"',
                         "--health-interval", "1s", "--health-retries", "45", "postgres:17-alpine"], env=env)
            started = True
            deadline = time.monotonic() + 45
            while run_private(["docker", "inspect", "-f", "{{.State.Health.Status}}", name]).strip() != b"healthy":
                require(time.monotonic() < deadline, "Disposable PostgreSQL did not become ready")
                time.sleep(0.3)
            address = run_private(["docker", "port", name, "5432/tcp"]).decode().split()[0]
            env["DATABASE_URL"] = "postgres://restaurant_test:" + db_password + "@" + address + "/restaurant_ui?sslmode=disable"
            run_private([directory + "/migrate", "up"], env=env)
            bootstrap([directory + "/admin", "bootstrap-root", "--username", username], password, env)
            env["HTTP_ADDR"] = "127.0.0.1:" + str(free_port())
            server = subprocess.Popen([directory + "/server"], env=env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
            API("http://" + env["HTTP_ADDR"]).wait_ready()

            base = "http://127.0.0.1:" + str(free_port())
            node_env = dict(os.environ, API_PROXY_TARGET="http://" + env["HTTP_ADDR"])
            preview = subprocess.Popen(["node", "node_modules/vite/bin/vite.js", "dev" if args.dev else "preview", "--host", "127.0.0.1",
                                        "--port", base.rsplit(":", 1)[1]], cwd=FRONTEND, env=node_env, stdout=subprocess.DEVNULL)
            deadline = time.monotonic() + 30
            while True:
                try:
                    urllib.request.urlopen(base, timeout=2).close()
                    break
                except OSError:
                    require(time.monotonic() < deadline and preview.poll() is None, "Frontend preview did not start")
                    time.sleep(0.2)
            return playwright(base, username, password)
        finally:
            stop(preview)
            stop(server)
            if started:
                subprocess.run(["docker", "rm", "-f", "-v", name], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)


if __name__ == "__main__":
    try:
        sys.exit(main())
    except Failure as failure:
        raise SystemExit(str(failure))
