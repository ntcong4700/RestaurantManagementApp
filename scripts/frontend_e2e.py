"""Browser acceptance test: real UI, real Go server, disposable PostgreSQL (Docker).

--docker runs the shipped images through the project's own Compose files instead.
"""
import argparse
import os
from pathlib import Path
import secrets
import signal
import socket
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
    try:
        response = urllib.request.urlopen(url, timeout=5)
    except urllib.error.HTTPError as error:
        response = error
    with response:
        return response.status, response.headers, response.read()


def docker_stack():
    project = "rma-ui-" + secrets.token_hex(5)
    username, password, db_password = "ui_owner", secrets.token_urlsafe(24), secrets.token_hex(24)
    env = dict(os.environ, POSTGRES_USER="restaurant_test", POSTGRES_DB="restaurant_ui", POSTGRES_PASSWORD=db_password,
               APP_DATABASE_URL="postgres://restaurant_test:" + db_password + "@postgres:5432/restaurant_ui?sslmode=disable",
               POSTGRES_PORT="0", APP_PORT="0", WEB_PORT="0", WEB_BIND="127.0.0.1",
               APP_IMAGE=project + "-app", WEB_IMAGE=project + "-web")
    compose = ["docker", "compose", "--env-file", os.devnull, "-p", project, "-f", "compose.yaml", "-f", "compose.app.yaml"]

    def run(*args):
        subprocess.run(compose + list(args), cwd=ROOT, env=env, check=True)

    try:
        run("build", "--quiet", "app", "web")
        run("up", "-d", "--wait", "postgres")
        run("run", "--rm", "migrate", "up")
        os.chdir(ROOT)
        bootstrap(compose + ["run", "--rm", "admin", "bootstrap-root", "--username", username], password, env)
        run("up", "-d", "--wait", "app", "web")
        base = "http://" + run_private(compose + ["port", "web", "8080"], env=env).decode().strip()

        status, headers, page = fetch(base + "/admin/reports")
        require(status == 200 and b'id="root"' in page, "Deep links must return the UI")
        require(headers["Cache-Control"] == "no-cache" and "script-src 'self'" in headers["Content-Security-Policy"],
                "UI page headers are wrong")
        asset = page.decode().split('src="/assets/')[1].split('"')[0]
        status, headers, _ = fetch(base + "/assets/" + asset)
        require(status == 200 and "immutable" in headers["Cache-Control"], "Assets must be cacheable")
        require(fetch(base + "/assets/missing.js")[0] == 404, "Missing assets must be 404")
        status, headers, _ = fetch(base + "/api/v1/tables")
        require(status == 401 and headers.get_all("Cache-Control") == ["no-store"], "API must pass through unchanged")

        code = playwright(base, username, password)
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
    args = parser.parse_args()
    if args.docker:
        return docker_stack()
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
