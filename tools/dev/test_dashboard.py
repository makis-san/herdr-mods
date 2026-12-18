"""Headless interaction tests with synthetic projects. No real services are touched."""
import asyncio
import json
import unittest
from unittest.mock import AsyncMock, patch

try:
    import textual
except ImportError:
    raise unittest.SkipTest("Install requirements-tui.txt to run dashboard tests")

import dashboard as ui


def project(name, status, port=None):
    external = status == "external"
    return dict(name=name, path="/work/" + name, status=status, branch="main",
                external_pid=1234 if external else None, agent="claude" if external else None,
                ports=[port] if port else [], last_started=None, memory_mib=None)


class DashboardTests(unittest.IsolatedAsyncioTestCase):
    async def asyncSetUp(self):
        self.items = [project("docs", "stopped"), project("site", "running", 3000),
                      project("api", "external", 3001)]
        self.actions = []

        async def cli(*args):
            if args[0] == "list":
                return json.dumps(self.items), ""
            self.actions.append(args)
            return "", ""

        self.enterContext(patch.object(ui, "run_cli", cli))
        self.reader = AsyncMock()
        self.reader.stdout.readline.side_effect = [b"INFO [test] ready\n", b""] * 20
        self.reader.returncode = 0
        self.spawn = self.enterContext(patch.object(asyncio, "create_subprocess_exec",
                                                    return_value=self.reader))
        self.app = ui.Dashboard()
        self.pilot = await self.enterAsyncContext(self.app.run_test(size=(80, 24)))
        await self.pilot.pause()

    async def test_empty_registry_shortcuts(self):
        self.items.clear()
        await self.pilot.press("ctrl+r", "c")
        self.assertIsNone(self.app.current)
        self.assertEqual(self.app.screen.mode, "clone")
        await self.pilot.press("escape", "a")
        self.assertEqual(self.app.screen.mode, "add")

    async def test_external_and_output(self):
        app = self.app
        self.assertEqual(app.current["name"], "api")
        self.assertFalse(app.query_one("#toggle").display)
        await self.pilot.press("s", "r", "enter")
        self.assertTrue(app.full)
        self.assertEqual(self.actions, [])
        await asyncio.wait_for(app.workers.wait_for_complete(), timeout=2)
        self.assertEqual(self.spawn.call_args.args[1:], ("logs", "/work/api", "-n", "120", "-f"))
        self.assertIn("ready", app.history[0].plain)
        await self.pilot.press("pageup")
        self.assertTrue(app.paused)
        count = len(app.logs.lines)
        app.append_line("new output")
        self.assertEqual(len(app.logs.lines), count)
        await self.pilot.press("space", "enter")
        self.assertFalse(app.paused)
        self.assertFalse(app.full)
        self.assertGreater(len(app.logs.lines), count)
        await self.pilot.press("h", "t")
        self.assertEqual(self.actions, [("show", "/work/api"), ("shell", "/work/api")])

    async def test_search_filter_and_resize(self):
        app, pilot = self.app, self.pilot
        await pilot.press("slash", "x")
        self.assertIsNone(app.current)
        await pilot.press("escape", "slash", "colon", "3", "0", "0", "0", "enter")
        self.assertEqual(app.current["name"], "site")
        await pilot.press("escape", "ctrl+r")
        self.assertEqual(app.current["name"], "site")
        await pilot.resize_terminal(76, 24)
        self.assertLessEqual(app.query_one("#shell").region.right, app.query_one("#commands").region.right)
        await pilot.resize_terminal(52, 18)
        self.assertFalse(app.query_one("#detail").display)
        await pilot.press("enter")
        self.assertTrue(app.query_one("#detail").display)
        self.assertFalse(app.query_one("#side").display)
        await pilot.press("escape", "f", "f")
        self.assertEqual(app.current["name"], "docs")
        await pilot.resize_terminal(110, 30)
        self.assertTrue(app.query_one("#detail").display)
        self.assertTrue(app.query_one("#side").display)

    async def test_confirm_and_cancel(self):
        app, pilot = self.app, self.pilot
        await pilot.click("#projects", offset=(5, 2))
        self.assertEqual(app.current["name"], "site")
        self.assertFalse(app.full)
        await pilot.press("s", "enter")
        self.assertEqual(self.actions, [])
        for key, verb in (("s", "stop"), ("r", "restart")):
            await pilot.press(key)
            self.assertEqual(app.screen.verb, verb)
            await pilot.press("tab", "enter")
            self.assertEqual(self.actions[-1], (verb, "/work/site"))
        await pilot.press("j", "s")
        await pilot.click("#yes")
        self.assertEqual(self.actions[-1], ("start", "/work/docs"))
        await pilot.press("d")
        await pilot.click("#yes")
        self.assertEqual(self.actions[-1], ("forget", "/work/docs"))

    async def test_registration(self):
        app, pilot = self.app, self.pilot
        await pilot.press("a", "enter")
        self.assertIsInstance(app.screen, ui.Register)
        app.screen.query_one("#folder").value = "./my app"
        app.screen.query_one("#pid").value = "1234"
        await pilot.press("enter")
        self.assertEqual(self.actions[-1], ("add", "./my app", "--watch-pid", "1234"))
        await pilot.press("c")
        app.screen.query_one("#repo").value = "/local/repo"
        app.screen.query_one("#branch").value = "fix/issue"
        await pilot.press("enter")
        self.assertEqual(self.actions[-1], ("clone", "/local/repo", "--branch", "fix/issue"))
        await pilot.press("n")
        app.screen.query_one("#folder").value = "./new"
        app.screen.query_one("#cmd").value = "npm start"
        await pilot.press("enter")
        self.assertEqual(self.actions[-1], ("init", "./new", "--cmd", "npm start"))
