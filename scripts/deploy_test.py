"""Rehearses .github/workflows/deploy.yml against a pretend server: local registry, git origin and full HTTPS stack."""
import os
from pathlib import Path
import secrets
import shutil
import subprocess
import tempfile

ROOT = Path(__file__).resolve().parents[1]


def run(command, cwd=None, env=None, check=True, stdin=""):
    result = subprocess.run(command, cwd=cwd, env=env, input=stdin, text=True,
                            stdout=subprocess.PIPE, stderr=subprocess.STDOUT, timeout=600)
    if check and result.returncode:
        raise SystemExit("Command failed: " + " ".join(map(str, command)) + "\n" + result.stdout[-4000:])
    return result.stdout.strip() if check else result


def require(condition, message, detail=""):
    if not condition:
        raise SystemExit("FAILED: " + message + "\n" + detail[-4000:])


def main():
    project = "rma-deploy-" + secrets.token_hex(4)
    registry = project + "-registry"
    built = set()
    with tempfile.TemporaryDirectory(prefix="rma-deploy-", dir=os.environ.get("TMPDIR")) as directory:
        base = Path(directory)
        source, origin, server, home = base / "source", base / "origin.git", base / "server", base / "home"
        gnupg = home / ".gnupg"
        gnupg.mkdir(parents=True, mode=0o700)
        env = dict(os.environ, GNUPGHOME=str(gnupg), COMPOSE_PROJECT_NAME=project,
                   GIT_AUTHOR_NAME="Test", GIT_AUTHOR_EMAIL="test@example.invalid",
                   GIT_COMMITTER_NAME="Test", GIT_COMMITTER_EMAIL="test@example.invalid")

        def git(*args, cwd=source):
            return run(["git", *args], cwd=cwd, env=env)

        def release(tag, dockerfile_extra="", branch="main"):
            """Commit, tag and publish, like the workflow's publish job."""
            git("commit", "--allow-empty", "-qm", tag)
            git("tag", tag)
            git("push", "-q", "origin", branch, tag)
            commit, digests = git("rev-parse", "HEAD"), []
            for name, args in [("app", ["-f", "backend/Dockerfile", "."]), ("web", ["frontend"])]:
                image = images + "/" + name + ":" + tag
                run(["docker", "build", "-q", "--build-arg", "VCS_REF=" + commit, "-t", image, *args], cwd=source)
                built.add(image)
                if name == "app" and dockerfile_extra:
                    run(["docker", "build", "-q", "-t", image, "-"], stdin="FROM " + image + "\n" + dockerfile_extra)
                run(["docker", "push", "-q", image])
                digests.append(run(["docker", "image", "inspect", "-f", "{{index .RepoDigests 0}}", image]).split("@")[1])
            return " ".join([tag, commit, *digests])

        def deploy(request):
            return run(["bash", str(server / "scripts/deploy_receive.sh")], cwd=base, check=False,
                       env=dict(env, SSH_ORIGINAL_COMMAND=request), stdin="\n")

        def compose(*args):
            return run(["docker", "compose", "--env-file", ".env.production", "-f", "compose.yaml", "-f", "compose.app.yaml",
                        "-f", "compose.prod.yaml", *args], cwd=server, env=env)

        def running():
            commits = {run(["docker", "inspect", "-f", '{{index .Config.Labels "org.opencontainers.image.revision"}}',
                            compose("ps", "-q", service)]) for service in ["app", "web"]}
            require(len(commits) == 1, "app and web run different versions")
            commit = commits.pop()
            require(git("rev-parse", "HEAD", cwd=server) == commit, "Checkout and running version differ")
            port = compose("port", "caddy", "443").rsplit(":", 1)[1]
            ready = run(["curl", "-ksS", "--retry", "5", "--retry-all-errors", "https://localhost:" + port + "/api/v1/health/ready"])
            require('"ok"' in ready, "Site is not healthy", ready)
            return commit

        def sql(query):
            return compose("exec", "-T", "postgres", "psql", "-U", "restaurant", "-d", "restaurant", "-Atc", query)

        def backups():
            return len(list((server / "backups").glob("*.dump.gpg")))

        try:
            run(["docker", "run", "-d", "--name", registry, "-p", "127.0.0.1::5000", "registry:2"])
            images = "localhost:" + run(["docker", "port", registry, "5000/tcp"]).rsplit(":", 1)[1] + "/test"
            source.mkdir()
            for name in run(["git", "ls-files", "-co", "--exclude-standard"], cwd=ROOT).splitlines():
                if (ROOT / name).is_file():
                    (source / name).parent.mkdir(parents=True, exist_ok=True)
                    shutil.copy2(ROOT / name, source / name)
            git("init", "-qb", "main")
            git("init", "-q", "--bare", str(origin))
            git("remote", "add", "origin", str(origin))
            git("add", "-A")
            first = release("v0.0.1")

            # First installation by hand, as documented.
            git("clone", "-q", "-b", "main", str(origin), str(server), cwd=base)
            run(["bash", "scripts/prod_init.sh", "app.example.com"], cwd=server)
            run(["gpg", "--batch", "--passphrase", "", "--quick-generate-key", "test@example.invalid", "default", "default", "never"], env=env)
            fingerprint = next(line.split(":")[9] for line in run(["gpg", "--batch", "--with-colons", "--list-keys"], env=env).splitlines()
                               if line.startswith("fpr"))
            settings = server / ".env.production"
            changes = {"DOMAIN": "localhost", "BACKUP_RECIPIENT": fingerprint, "APP_IMAGE": project + "-app", "WEB_IMAGE": project + "-web",
                       "APP_SUBNET": "172.31." + str(100 + secrets.randbelow(100)) + ".0/24"}
            lines = [line if line.split("=")[0] not in changes else line.split("=")[0] + "=" + changes[line.split("=")[0]]
                     for line in settings.read_text().splitlines()]
            settings.write_text("\n".join(lines + ["HTTP_PORT=127.0.0.1:0", "HTTPS_PORT=127.0.0.1:0", "DEPLOY_REGISTRY=" + images, ""]))
            run(["make", "prod-up"], cwd=server, env=env)
            v1 = running()
            sql("INSERT INTO menu_categories (id,name) VALUES (gen_random_uuid(),'Survives deployments')")

            # Requests that must be refused without touching anything.
            second = release("v0.0.2")
            tag, commit, app, web = second.split()
            git("checkout", "-qb", "side")
            side = release("v0.0.9", branch="side")
            git("checkout", "-q", "main")
            for request, reason in [("", "invalid request"), ("bash -i", "invalid request"), (second + "; id", "invalid request"),
                                    (tag + " " + "0" * 40 + " " + app + " " + web, "not the requested commit"),
                                    (side, "not on main"), (" ".join([tag, commit, *first.split()[2:]]), "not built from")]:
                result = deploy(request)
                require(result.returncode != 0 and reason in result.stdout, "Should refuse: " + reason, result.stdout)
            settings.write_text(settings.read_text().replace(fingerprint, "0" * 40))
            result = deploy(second)
            require(result.returncode != 0 and "nothing was changed" in result.stdout, "Must stop when the backup fails", result.stdout)
            settings.write_text(settings.read_text().replace("0" * 40, fingerprint))
            require(running() == v1 and backups() == 0, "A refused deployment changed the server")

            result = deploy(second)
            require(result.returncode == 0 and "URL https://localhost" in result.stdout, "Deployment failed", result.stdout)
            v2 = running()
            require(v2 == commit and backups() == 1, "Expected v0.0.2 and one backup", result.stdout)

            broken = release("v0.0.3", 'CMD ["/app/does-not-exist"]\n')
            result = deploy(broken)
            require(result.returncode != 0 and "previous version is running again" in result.stdout, "Expected automatic return", result.stdout)
            require(running() == v2, "Previous version was not restored")

            result = deploy(first)
            require(result.returncode == 0 and running() == v1, "Rollback without schema changes failed", result.stdout)

            # A release with a migration. Afterwards the old code cannot use that database, so going back is refused.
            (source / "backend/migrations/99999_deploy_test.sql").write_text(
                "-- +goose Up\nCREATE TABLE deploy_test (id int);\n-- +goose Down\nDROP TABLE deploy_test;\n")
            embed = source / "backend/migrations/embed.go"
            versions = embed.read_text()
            require(versions.count("} }") == 1, "Update this test for the new form of Versions()")
            embed.write_text(versions.replace("} }", ", 99999} }"))
            git("add", "-A")
            result = deploy(release("v0.1.0"))
            require(result.returncode == 0, "Deployment with a migration failed", result.stdout)
            v4 = running()
            require(sql("SELECT to_regclass('deploy_test') IS NOT NULL") == "t", "Migration did not run")
            result = deploy(second)
            require(result.returncode != 0 and "restore a backup" in result.stdout, "Must refuse a newer database", result.stdout)
            require(running() == v4 and sql("SELECT count(*) FROM menu_categories") == "1", "Refused rollback changed the server")

            # The deploy key may only run the receiver.
            run(["ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", "github-deploy", "-f", str(base / "key")])
            public = (base / "key.pub").read_text().strip()
            setup_env = dict(env, HOME=str(home), HOST_KEY_FILE=str(base / "key.pub"))
            output = run(["make", "deploy-key", "KEY=" + public], cwd=server, env=setup_env)
            line = (home / ".ssh/authorized_keys").read_text()
            require(line == 'restrict,command="/usr/bin/env bash ' + str(server) + '/scripts/deploy_receive.sh" ' + public + "\n", "Wrong key entry", line)
            require("SSH_KNOWN_HOSTS  localhost ssh-ed25519 " in output, "Missing setup values", output)
            for bad in [public, (base / "key").read_text(), 'ssh-ed25519 AAAA" x']:
                require(run(["bash", "scripts/deploy_setup.sh", bad], cwd=server, env=setup_env, check=False).returncode != 0, "Bad key accepted")
            print("PASS: refusals, backup gate, deployment, automatic return, rollback, migration, newer-database guard and restricted key")
        finally:
            subprocess.run(["gpgconf", "--kill", "gpg-agent"], env=env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
            if (server / ".env.production").exists():
                subprocess.run(["docker", "compose", "--env-file", ".env.production", "-f", "compose.yaml", "-f", "compose.app.yaml", "-f",
                                "compose.prod.yaml", "down", "--volumes", "--remove-orphans"], cwd=server, env=env,
                               stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
            subprocess.run(["docker", "rm", "-f", "-v", registry], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
            subprocess.run(["docker", "image", "rm", "-f", project + "-app", project + "-web", *built],
                           stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)


if __name__ == "__main__":
    main()
