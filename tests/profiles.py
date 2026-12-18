"""Exercise both builds in a checkout, including the pinned upstream patches."""
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]


class Profiles(unittest.TestCase):
    def test_profiles(self):
        (ROOT / "build").mkdir(exist_ok=True)
        with tempfile.TemporaryDirectory(dir=ROOT / "build") as tmp:
            for accounts in (False, True):
                with self.subTest(accounts=accounts):
                    path = Path(tmp) / ("accounts" if accounts else "default")
                    cmd = [sys.executable, ROOT / "build.py", path]
                    if accounts:
                        cmd.append("--with-accounts")
                    subprocess.run(cmd, check=True)
                    mods = path / "mods"
                    sidebar = mods / "spaces-sidebar"
                    layout = (path / "layouts/herdr-powertools.json").read_text()
                    json.loads(layout)
                    self.assertIn("devRows(", (sidebar / "main.js").read_text())
                    self.assertIn("toggle-docker", (mods / "tabs-names/main.js").read_text())
                    self.assertEqual("folder-account" in (sidebar / "menu.js").read_text(), accounts)
                    self.assertEqual('"acct"' in layout, accounts)
                    for name in ("acct", "folder-account"):
                        self.assertEqual((mods / name / "mod.json").exists(), accounts)
                    self.assertTrue((sidebar / "helpers/agent_shells.py").stat().st_mode & 0o100)
                    self.assertIn((ROOT / "upstream/NOTICE").read_text(), (path / "NOTICE").read_text())
                    again = subprocess.run(cmd, capture_output=True, text=True)
                    self.assertNotEqual(again.returncode, 0)
                    self.assertIn("exists", again.stderr)


if __name__ == "__main__":
    unittest.main()
