"""Exercise the sidebar helper with synthetic process metadata and temporary files."""
from pathlib import Path
from unittest import TestCase, main, mock
import os
import runpy
import tempfile

api = runpy.run_path(str(Path(__file__).resolve().parents[1] / "tools/dev/agent_shells.py"))
scan = api["scan"]
log_source = api["log_source"]


class Shells(TestCase):
    def test_scan(self):
        with tempfile.TemporaryDirectory() as path:
            root = Path(path)
            (root / "10/fd").mkdir(parents=True)
            (root / "20/fd").mkdir(parents=True)
            (root / "20/cwd").symlink_to(root / "sample-worktree")
            (root / "10/cwd").symlink_to(root)
            log = root / "dev-web.log"
            log.write_text("synthetic output")
            (root / "20/fd/1").symlink_to(log)
            processes = ({1: [2], 2: [10, 11, 12], 10: [20]},
                         {1:"wrapper", 2:"claude", 10:"bash", 11:"sh", 12:"uv", 20:"node"},
                         {10:12, 11:1, 12:40})
            with mock.patch.dict(scan.__globals__, PROC=root, processes=lambda: processes,
                                 listeners=lambda: {20:{3000,3001}}, process=lambda _: 123):
                result = list(scan({"terminal": 1}))
                self.assertEqual(len(result), 1)
                self.assertEqual(result[0]["title"], "web · sample-worktree")
                self.assertEqual(result[0]["ports"], [3000, 3001])
                self.assertTrue(result[0]["logs"])
                log.unlink()
                os.mkfifo(log)
                self.assertIsNone(log_source([20]))


if __name__ == "__main__":
    main()
