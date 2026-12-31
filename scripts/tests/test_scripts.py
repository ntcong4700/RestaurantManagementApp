import importlib.util
from pathlib import Path
import subprocess
import unittest

ROOT = Path(__file__).resolve().parents[2]
spec = importlib.util.spec_from_file_location("dev_seed", ROOT / "scripts/dev_seed.py")
seed = importlib.util.module_from_spec(spec)
spec.loader.exec_module(seed)


class FakeAPI:
    def __init__(self):
        self.categories, self.items, self.tables = [], [], []

    def all(self, path):
        return self.categories if path.startswith("/menu/categories") else self.tables

    def request(self, method, path, body=None):
        if method == "GET":
            number = path.split("number=")[1]
            return {"items": [i for i in self.items if i["menu_number"] == number]}
        result = dict(body, id=str(len(self.categories) + len(self.items) + len(self.tables)), active=True)
        if path == "/menu/categories":
            self.categories.append(result)
        elif path == "/menu/items":
            result["category"] = {"id": body["category_id"]}
            self.items.append(result)
        elif path == "/tables":
            self.tables.append(result)
        return result


class ScriptTests(unittest.TestCase):
    def test_seed_is_repeatable_and_refuses_overwrite(self):
        api = FakeAPI()
        seed.seed(api)
        seed.seed(api)
        self.assertEqual((len(api.categories), len(api.items), len(api.tables)), (1, 2, 2))
        api.items[0]["price_cents"] = 1
        with self.assertRaises(ValueError):
            seed.seed(api)
        self.assertEqual(api.items[0]["price_cents"], 1)

    def test_dev_origin_is_loopback_only(self):
        for origin in ["https://example.com", "http://example.com", "http://user:pass@localhost",
                       "http://localhost/path", "http://127.0.0.1?x=1", "http://localhost#fragment"]:
            with self.assertRaises(ValueError):
                seed.local_url(origin)
        self.assertEqual(seed.local_url("http://127.0.0.1:8080/"), "http://127.0.0.1:8080")

    def test_backup_restore_require_explicit_valid_arguments(self):
        for script, args in [("backup.sh", []), ("backup.sh", ["ignored", "short-key"]),
                             ("restore.sh", ["missing.dump.gpg"])]:
            result = subprocess.run(["bash", str(ROOT / "scripts" / script)] + args,
                                    stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=5,
                                    env={"PATH": "/usr/bin:/bin"})
            self.assertNotEqual(result.returncode, 0)


if __name__ == "__main__":
    unittest.main()
