"""Explicit, local-only demo menu/table seeding through the authenticated API."""
import argparse
import getpass
import json
import sys
import urllib.error
import urllib.parse
import urllib.request


def local_url(value):
    url = urllib.parse.urlsplit(value)
    if url.scheme != "http" or url.hostname not in {"127.0.0.1", "localhost", "::1"} or \
            url.username or url.password or url.path not in {"", "/"} or url.query or url.fragment:
        raise ValueError("Dev seed only accepts a plain loopback HTTP origin")
    return value.rstrip("/")


class API:
    def __init__(self, base):
        self.base, self.token = base, None

    def request(self, method, path, body=None):
        headers = {"Content-Type": "application/json"}
        if self.token:
            headers["Authorization"] = "Bearer " + self.token
        req = urllib.request.Request(self.base + "/api/v1" + path,
                                     data=None if body is None else json.dumps(body).encode(),
                                     headers=headers, method=method)
        # Never forward credentials through a redirect, even on loopback.
        class NoRedirect(urllib.request.HTTPRedirectHandler):
            def redirect_request(self, *args, **kwargs):
                return None
        with urllib.request.build_opener(NoRedirect).open(req, timeout=10) as response:
            raw = response.read()
            return json.loads(raw) if raw else None

    def all(self, path):
        result, offset = [], 0
        while True:
            page = self.request("GET", path + ("&" if "?" in path else "?") + "limit=100&offset=" + str(offset))
            result.extend(page["items"])
            if len(result) >= page["total"]:
                return result
            if not page["items"] or offset >= 10000:
                raise ValueError("Dev inventory exceeds the supported page range")
            offset += 100


def seed(api):
    categories = [c for c in api.all("/menu/categories?active=all") if c["name"] == "Demo food"]
    if len(categories) > 1:
        raise ValueError("Ambiguous demo category")
    category = categories[0] if categories else api.request("POST", "/menu/categories", {"name": "Demo food"})
    if not category["active"]:
        raise ValueError("Demo category is inactive; no existing data will be changed")
    for number, name, price in [("D01", "Demo meal", 1299), ("D02", "Demo drink", 299)]:
        items = api.request("GET", "/menu/items?active=all&number=" + number)["items"]
        if items:
            item = items[0]
            if not (item["name"] == name and item["price_cents"] == price and item["active"] and
                    item["category"]["id"] == category["id"]):
                raise ValueError("A demo number is already reserved by different/inactive data")
        else:
            api.request("POST", "/menu/items", {"menu_number": number, "name": name,
                                                "price_cents": price, "category_id": category["id"]})
    tables = {t["number"]: t for t in api.all("/tables?active=all")}
    for number in ["Demo 01", "Demo 02"]:
        if number in tables:
            if not tables[number]["active"]:
                raise ValueError("Demo table is inactive; no existing data will be changed")
        else:
            api.request("POST", "/tables", {"number": number})


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--allow-dev-seed", action="store_true", required=True)
    parser.add_argument("--base-url", type=local_url, default="http://127.0.0.1:8080")
    parser.add_argument("--username", default="owner")
    args = parser.parse_args()
    if not sys.stdin.isatty():
        raise ValueError("A private interactive terminal is required")
    api = API(args.base_url)
    grant = api.request("POST", "/auth/login", {"username": args.username, "password": getpass.getpass("Root password: ")})
    api.token = grant["access_token"]
    try:
        if grant["user"]["role"] != "root" or grant["user"]["must_change_password"]:
            raise ValueError("Root with completed password change is required")
        seed(api)
        print("Demo menu/tables available; existing records were not overwritten")
    finally:
        api.request("POST", "/auth/logout")


if __name__ == "__main__":
    try:
        main()
    except Exception:
        raise SystemExit("Dev seed failed; no credentials or private response was printed")
