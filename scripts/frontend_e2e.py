"""Browser acceptance test: real UI build, real Go server, disposable PostgreSQL (Docker)."""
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


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--dev", action="store_true", help="test the Vite dev server instead of the production build")
    args = parser.parse_args()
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
            node_env = dict(os.environ, API_PROXY_TARGET="http://" + env["HTTP_ADDR"], E2E_BASE_URL=base,
                            E2E_USERNAME=username, E2E_PASSWORD=password)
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
            return subprocess.run(["node", "node_modules/@playwright/test/cli.js", "test"], cwd=FRONTEND, env=node_env).returncode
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
