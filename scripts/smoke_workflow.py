"""Shared real-HTTP acceptance flow. Credentials live in memory, never artifacts."""
import concurrent.futures
import datetime
import json
import os
import pty
import secrets
import select
import subprocess
import sys
import time
import urllib.error
import urllib.request
from zoneinfo import ZoneInfo
from pathlib import Path


class Failure(RuntimeError):
    pass


def require(condition, message):
    if not condition:
        raise Failure(message)


def run_private(command, env=None, input_data=None):
    result = subprocess.run(command, env=env, input=input_data,
                            stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=120)
    if result.returncode:
        raise Failure("A private setup/maintenance command failed")
    return result.stdout


def bootstrap(command, password, env=None, prompts=(b"Root password (12-128 bytes): ", b"Confirm root password: ")):
    """Drive the real private terminal prompts without password argv/env/files."""
    master, slave = pty.openpty()
    process = subprocess.Popen(command, env=env, stdin=slave, stdout=slave, stderr=slave)
    os.close(slave)
    output, sent = b"", 0
    try:
        deadline = time.monotonic() + 30
        while time.monotonic() < deadline:
            if not select.select([master], [], [], 1)[0]:
                if process.poll() is not None:
                    break
                continue
            try:
                chunk = os.read(master, 4096)
            except OSError:
                break
            if not chunk:
                break
            output += chunk
            if sent < len(prompts) and prompts[sent] in output:
                os.write(master, password.encode() + b"\n")
                sent += 1
        require(process.wait(timeout=5) == 0 and sent == len(prompts), "Private terminal command failed")
        require(password.encode() not in output, "Password was echoed at the terminal")
    finally:
        if process.poll() is None:
            process.kill()
            process.wait()
        os.close(master)


def seed_demo(api, workflow):
    command = [sys.executable, str(Path(__file__).with_name("dev_seed.py")),
               "--allow-dev-seed", "--base-url", api.base, "--username", workflow.username]
    for _ in range(2):
        bootstrap(command, workflow.password, prompts=(b"Root password: ",))


class API:
    def __init__(self, base):
        self.base = base

    def request(self, method, path, body=None, token=None, key=None, expected=200):
        headers = {"Content-Type": "application/json"}
        if token:
            headers["Authorization"] = "Bearer " + token
        if key:
            headers["Idempotency-Key"] = key
        request = urllib.request.Request(
            self.base + "/api/v1" + path,
            data=None if body is None else json.dumps(body).encode(),
            headers=headers, method=method)
        try:
            response = urllib.request.urlopen(request, timeout=12)
        except urllib.error.HTTPError as error:
            response = error
        with response:
            allowed = {expected} if isinstance(expected, int) else expected
            require(response.status in allowed, "Unexpected HTTP status in acceptance flow")
            require(response.headers.get("X-Request-ID"), "Missing request ID")
            require(response.headers.get("Cache-Control") == "no-store", "Missing no-store")
            raw = response.read()
            return response.status, json.loads(raw) if raw else None

    def wait_ready(self):
        deadline = time.monotonic() + 30
        while time.monotonic() < deadline:
            try:
                status, _ = self.request("GET", "/health/ready", expected={200, 503})
                if status == 200:
                    return
            except (OSError, urllib.error.URLError):
                pass
            time.sleep(0.1)
        raise Failure("Application did not become ready")


class Workflow:
    username = "e2e_owner"

    def __init__(self):
        self.password = secrets.token_urlsafe(24)
        self.temporary = secrets.token_urlsafe(24)
        self.permanent = secrets.token_urlsafe(24)
        self.secrets = [self.password, self.temporary, self.permanent]

    def grant(self, api, username, password):
        _, grant = api.request("POST", "/auth/login", {"username": username, "password": password})
        self.secrets += [grant["access_token"], grant["refresh_token"]]
        return grant

    def exercise(self, api):
        root = self.grant(api, self.username, self.password)
        self.root_access = r = root["access_token"]
        api.request("POST", "/users", {"username": "e2e_waiter", "password": self.temporary}, r, expected=201)
        initial = self.grant(api, "e2e_waiter", self.temporary)
        api.request("GET", "/tables", token=initial["access_token"], expected=403)
        api.request("POST", "/auth/change-password",
                    {"current_password": self.temporary, "new_password": self.permanent},
                    initial["access_token"], expected=204)
        staff = self.grant(api, "e2e_waiter", self.permanent)
        _, rotated = api.request("POST", "/auth/refresh", {"refresh_token": staff["refresh_token"]})
        self.secrets += [rotated["access_token"], rotated["refresh_token"]]
        api.request("GET", "/auth/me", token=staff["access_token"], expected=401)
        w = rotated["access_token"]
        api.request("GET", "/reports/revenue/daily?unknown=1", token=w, expected=403)
        _, category = api.request("POST", "/menu/categories", {"name": "E2E Food"}, r, expected=201)
        _, menu = api.request("POST", "/menu/items",
                            {"menu_number": "01", "name": "Snapshot meal", "category_id": category["id"], "price_cents": 1299},
                            r, expected=201)
        api.request("POST", "/menu/items",
                    {"menu_number": "02", "name": "Free sample", "category_id": category["id"], "price_cents": 0},
                    r, expected=201)
        _, found = api.request("GET", "/menu/items?number=01", token=w)
        require(found["total"] == 1, "Exact menu search failed")
        _, table = api.request("POST", "/tables", {"number": "E2E T1"}, r, expected=201)
        _, session = api.request("POST", "/tables/" + table["id"] + "/sessions", {}, w, expected=201)
        self.session = base = "/sessions/" + session["id"]
        _, line = api.request("POST", base + "/items", {"menu_number": "01", "quantity": 3}, w, expected=201)
        api.request("POST", base + "/items", {"menu_number": "02", "quantity": 1}, w, expected=201)
        api.request("PATCH", "/menu/items/" + menu["id"], {"price_cents": 1499}, r)
        _, cancelled = api.request("POST", base + "/items", {"menu_item_id": menu["id"], "quantity": 1}, w, expected=201)
        cancellation = base + "/items/" + cancelled["id"] + "/cancellations"
        api.request("POST", cancellation, {"quantity": 1, "reason": "Not permitted"}, w, expected=403)
        api.request("POST", cancellation, {"quantity": 1, "reason": "E2E cancellation"}, r, expected=201)
        api.request("POST", base + "/close", {}, w, expected=409)
        _, first = api.request("POST", base + "/payments",
                              {"method": "cash", "items": [{"order_item_id": line["id"], "quantity": 1}]},
                              w, "e2e-first", 201)
        require(first["payment"]["amount_cents"] == 1299, "Old price snapshot changed")
        _, added = api.request("POST", base + "/items", {"menu_number": "01", "quantity": 1}, w, expected=201)
        self.payment_body = {"method": "card", "pay_all": True}
        _, self.payment_receipt = api.request("POST", base + "/payments", self.payment_body, r, "e2e-rest", 201)
        require(self.payment_receipt["payment"]["amount_cents"] == 4097, "Split/pay-all total incorrect")
        api.request("POST", base + "/close", {}, w)
        _, self.new_session = api.request("POST", "/tables/" + table["id"] + "/sessions", {}, r, expected=201)
        self.refund_path = "/payments/" + first["payment"]["id"] + "/refunds"
        self.refund_body = {"reason": "E2E refund", "refund_all": True}
        with concurrent.futures.ThreadPoolExecutor(max_workers=2) as executor:
            repeats = list(executor.map(lambda _: api.request(
                "POST", self.refund_path, self.refund_body, r, "e2e-refund", 201), range(2)))
        self.refund_receipt = repeats[0][1]
        require(repeats[0][1] == repeats[1][1], "Concurrent refund replay diverged")
        self.refund_race_body = {"reason": "E2E final refund unit", "items": [{
            "payment_allocation_id": next(a["id"] for a in self.payment_receipt["payment"]["allocations"]
                                          if a["order_item_id"] == added["id"]), "quantity": 1}]}
        race_path = "/payments/" + self.payment_receipt["payment"]["id"] + "/refunds"
        with concurrent.futures.ThreadPoolExecutor(max_workers=2) as executor:
            results = list(executor.map(lambda key: api.request(
                "POST", race_path, self.refund_race_body, r, key, {201, 409}),
                ["e2e-refund-race-a", "e2e-refund-race-b"]))
        require(sorted(status for status, _ in results) == [201, 409], "Refund final unit had multiple winners")
        _, race_table = api.request("POST", "/tables", {"number": "E2E race"}, r, expected=201)
        _, race_session = api.request("POST", "/tables/" + race_table["id"] + "/sessions", {}, w, expected=201)
        race_base = "/sessions/" + race_session["id"]
        api.request("POST", race_base + "/items", {"menu_number": "01", "quantity": 1}, w, expected=201)
        with concurrent.futures.ThreadPoolExecutor(max_workers=2) as executor:
            results = list(executor.map(lambda pair: api.request(
                "POST", race_base + "/payments", {"method": "cash", "pay_all": True},
                pair[0], pair[1], {201, 409}), [(r, "e2e-pay-race-a"), (w, "e2e-pay-race-b")]))
        require(sorted(status for status, _ in results) == [201, 409], "Payment final unit had multiple winners")
        api.request("POST", race_base + "/close", {}, r)
        api.request("PATCH", "/users/" + staff["user"]["id"] + "/status", {"status": "disabled"}, r)
        self.staff_id = staff["user"]["id"]
        today = datetime.datetime.now(ZoneInfo("Europe/Berlin")).date()
        self.report_path = "/reports/revenue/daily?from=" + (today - datetime.timedelta(days=1)).isoformat() + \
                           "&to=" + (today + datetime.timedelta(days=1)).isoformat()
        self.expected_totals = {"gross_collected_cents": 6895, "refunds_cents": 2798,
                                "net_collected_cents": 4097, "payment_count": 3, "refund_count": 2}
        self.verify(api, r)
        api.request("GET", "/tables", token=w, expected=401)

    def verify(self, api, access):
        _, report = api.request("GET", self.report_path, token=access)
        require(report["totals"] == self.expected_totals and report["total"] == 2, "Collection report changed")
        require(next(c for c in report["items"] if c["id"] == self.staff_id)["status"] == "disabled",
                "Disabled collector missing from report")
        _, replay = api.request("POST", self.session + "/payments", self.payment_body, access, "e2e-rest", 201)
        require(replay == self.payment_receipt, "Payment receipt did not survive restart/restore")
        _, replay = api.request("POST", self.refund_path, self.refund_body, access, "e2e-refund", 201)
        require(replay == self.refund_receipt, "Refund receipt did not survive restart/restore")
        _, detail = api.request("GET", self.session, token=access)
        require(detail["status"] == "closed" and detail["totals"]["remaining_qty"] == 0 and
                detail["table"]["current_session_id"] == self.new_session["id"], "Dining history/occupancy changed")

    def verify_restored(self, api):
        api.request("GET", "/auth/me", token=self.root_access, expected=401)
        root = self.grant(api, self.username, self.password)
        self.verify(api, root["access_token"])
        api.request("POST", "/auth/login", {"username": "e2e_waiter", "password": self.permanent}, expected=401)

    def check_logs(self, data):
        for secret in self.secrets:
            require(secret.encode() not in data, "Credentials leaked into application logs")
        for value in [b"gross_collected_cents", b"E2E refund"]:
            require(value not in data, "Private business payload leaked into logs")
