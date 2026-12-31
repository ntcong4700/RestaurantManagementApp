"""Run real binaries against a schema-isolated DSN supplied by the Go E2E test."""
import argparse
import os
from pathlib import Path
import signal
import socket
import subprocess
import tempfile

from smoke_workflow import API, Workflow, bootstrap, require, run_private, seed_demo


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--bin-dir", required=True)
    args = parser.parse_args()
    require(os.environ.get("TEST_DATABASE_URL"), "A dedicated test DSN is required")
    binaries = Path(args.bin_dir)
    env = dict(os.environ, DATABASE_URL=os.environ["TEST_DATABASE_URL"])
    workflow = Workflow()
    run_private([str(binaries / "migrate"), "up"], env=env)
    bootstrap([str(binaries / "admin"), "bootstrap-root", "--username", workflow.username], workflow.password, env)
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        port = sock.getsockname()[1]
    env["HTTP_ADDR"] = "127.0.0.1:" + str(port)
    api = API("http://" + env["HTTP_ADDR"])
    with tempfile.TemporaryFile() as logs:
        process = None
        try:
            process = subprocess.Popen([str(binaries / "server")], env=env, stdout=logs, stderr=logs)
            api.wait_ready()
            seed_demo(api, workflow)
            workflow.exercise(api)
            process.send_signal(signal.SIGTERM)
            require(process.wait(timeout=20) == 0, "Server did not stop gracefully")
            process = subprocess.Popen([str(binaries / "server")], env=env, stdout=logs, stderr=logs)
            api.wait_ready()
            workflow.verify(api, workflow.root_access)
            process.send_signal(signal.SIGTERM)
            require(process.wait(timeout=20) == 0, "Restarted server did not stop gracefully")
            logs.seek(0)
            workflow.check_logs(logs.read())
        finally:
            if process is not None and process.poll() is None:
                process.kill()
                process.wait()
    print("Real-binary E2E passed, including restart and secret-safe logs")


if __name__ == "__main__":
    try:
        main()
    except Exception:
        raise SystemExit("Real-binary E2E failed; private diagnostics were not printed")
