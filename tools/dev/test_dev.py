"""End-to-end tests use disposable Git repos, random ports and real user services."""
import json
import os
import runpy
from pathlib import Path
import subprocess
import tempfile
import unittest
import urllib.request

DEV = Path(__file__).resolve().with_name("dev")


class DevTests(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory(prefix="dev-check-")
        self.addCleanup(temp.cleanup)
        self.base = Path(temp.name)
        self.env = dict(os.environ, DEV_HERDR="0", XDG_DATA_HOME=str(self.base / "data"),
                        DEV_ROOT=str(self.base / "My Projects"),
                        MISE_DATA_DIR=str(Path.home() / ".local/share/mise"))
        self.db = self.base / "data/dev/projects.json"
        self.addCleanup(self.stop_services)

    def stop_services(self):
        if self.db.exists():
            for p in json.loads(self.db.read_text()).values():
                subprocess.run(["systemctl", "--user", "stop", f"dev-{p['id']}.service"],
                               capture_output=True)

    def dev(self, *args, fail=False):
        r = subprocess.run([DEV, *args], env=self.env, cwd=self.base, text=True,
                           capture_output=True, timeout=25)
        self.assertEqual(r.returncode != 0, fail, (args, r.stdout, r.stderr))
        return r.stdout.strip()

    def test_plain_output(self):
        self.assertEqual(self.dev(), self.dev("list"))
        self.dev("tui", fail=True)

    def test_watch_existing_app(self):
        folder = self.base / "web"
        folder.mkdir()
        log = self.base / "web.log"
        with log.open("wb") as output:
            proc = subprocess.Popen(["python3", "-u", "-c",
                "import socket,time; s=socket.socket(); s.bind(('127.0.0.1',0)); "
                "s.listen(); print(s.getsockname()[1]); print('ready', file=__import__('sys').stderr); time.sleep(45)"],
                cwd=folder, stdout=output, stderr=subprocess.PIPE)
            try:
                self.assertEqual(proc.stderr.readline(), b"ready\n")
                port = int(log.read_text())
                self.dev("add", self.base, "--watch-pid", str(proc.pid), fail=True)
                self.dev("add", folder, "--watch-pid", str(proc.pid))
                item, = json.loads(self.dev("list", "--json"))
                self.assertEqual((item["status"], item["ports"]), ("external", [port]))
                self.assertEqual(self.dev("logs", "web", "-n", "1"), str(port))
                for action in ("start", "restart", "stop"):
                    self.dev(action, "web", fail=True)
                self.assertIsNone(proc.poll())
                original = json.loads(self.db.read_text())
                for field, value in [("boot", "other"), ("started", -1)]:
                    changed = json.loads(json.dumps(original))
                    changed["web"]["watch"][field] = value
                    self.db.write_text(json.dumps(changed))
                    self.assertIn("stopped", self.dev("list"))
                self.db.write_text(json.dumps(original))
            finally:
                proc.terminate()
                proc.wait(timeout=5)
                proc.stderr.close()
        self.assertIn("stopped", self.dev("list"))

    def test_space_selection(self):
        api = runpy.run_path(str(DEV))
        choose = api["choose_space"]
        outer = dict(id="A", name="one", folder=str(self.base),
                     tabs=[dict(terminals=[dict(terminal="t9")])])
        inner = dict(id="B", name="two", folder=str(self.base / "repo"), tabs=[])
        remote = dict(inner, machine="remote")
        spaces = [outer, inner, remote]
        folder = self.base / "repo/src"
        folder.mkdir(parents=True)
        self.assertIs(choose(spaces, folder, None, None), inner)
        self.assertIs(choose(spaces, folder, None, "t9"), outer)
        self.assertIs(choose(spaces, folder, "two", "t9"), inner)
        self.assertRaises(api["Error"], choose, [remote], folder, None, None)
        self.assertRaises(api["Error"], choose, [outer, outer], folder, None, None)

    def test_lifecycle(self):
        repo = self.base / "source/demo"
        repo.mkdir(parents=True)
        (repo / ".nvmrc").write_text("24\n")
        (repo / "package.json").write_text(json.dumps({"scripts": {"dev": "node server.js"}}))
        (repo / "server.js").write_text("""
const server = require('http').createServer((req,res) => res.end(process.version));
server.listen(0,'127.0.0.1', () => console.log('ready', server.address().port));
""")
        for args in [["init", "-b", "main"], ["add", "."],
                     ["-c", "user.name=Test", "-c", "user.email=test@example.invalid",
                      "-c", "commit.gpgsign=false", "commit", "-m", "local fixture"]]:
            subprocess.run(["git", *args], cwd=repo, check=True, capture_output=True)
        self.dev("clone", repo)
        dest = self.base / "My Projects/demo"
        self.assertEqual(self.dev("path", "demo"), str(dest))
        self.assertEqual(self.db.stat().st_mode & 0o777, 0o600)
        self.assertNotIn(str(repo), self.db.read_text())
        self.dev("clone", repo, fail=True)
        self.dev("start", dest)
        info, = json.loads(self.dev("list", "--json"))
        self.assertEqual(info["status"], "running")
        self.assertEqual(info["branch"], "main")
        self.assertTrue(info["ports"], self.dev("logs", dest))
        port = info["ports"][0]
        with urllib.request.urlopen(f"http://127.0.0.1:{port}", timeout=3) as response:
            self.assertTrue(response.read().startswith(b"v24."))
        self.assertIn("ready", self.dev("logs", dest))
        self.dev("start", dest, fail=True)
        self.dev("forget", dest, fail=True)
        self.dev("restart", dest)
        self.dev("stop", dest)
        self.assertIn("stopped", self.dev("list"))
        self.dev("new", "fix/abc", "--from", dest)
        self.assertIn("fix/abc", self.dev("ls"))
        self.dev("forget", dest)
        self.assertTrue((dest / "package.json").exists())

    def test_folder_and_custom(self):
        folder = self.base / "local app"
        folder.mkdir()
        self.dev("start", folder, "--cmd", "python3 -m http.server 0 --bind 127.0.0.1")
        self.assertIn("running", self.dev("ls"))
        self.dev("stop", "local-app")
        self.dev("start", "local-app")
        self.dev("stop", "local-app")
        self.dev("start", "local-app", "--", "/usr/bin/false", fail=True)
        self.assertIn("stopped", self.dev("ls"))
        folder.rmdir()
        self.dev("clean")
        self.assertIn("missing", self.dev("ls"))
        self.dev("clean", "--apply")
        self.assertEqual(self.dev("ls", "--json"), "[]")

    def test_init_and_collisions(self):
        self.dev("init", "a/app")
        self.dev("init", "b/app", fail=True)
        self.assertFalse((self.base / "b/app").exists())
        self.dev("init", "b/app", "--name", "other")
        self.assertEqual(self.dev("list", "--names"), "app\nother")
        self.dev("start", "other", fail=True)
        self.dev("add", "a/app", "--name", "duplicate", fail=True)
        self.dev("add", "a/app")
        (self.base / "app").mkdir()
        self.dev("start", "app", fail=True)
        self.dev("path", "app", fail=True)
        (self.base / "app").rmdir()
        self.dev("forget", "app")
        self.assertTrue((self.base / "a/app").exists())

    def test_two_projects(self):
        for name in ("one", "two"):
            self.dev("init", name)
            self.dev("start", name, "--", "python3", "-m", "http.server", "0", "--bind", "127.0.0.1")
        self.dev("stop", "one")
        first, second = json.loads(self.dev("list", "--json"))
        self.assertEqual(first["status"], "stopped")
        self.assertEqual(second["status"], "running")
        self.assertTrue(second["ports"])
        self.dev("stop", "two")


if __name__ == "__main__":
    unittest.main()
