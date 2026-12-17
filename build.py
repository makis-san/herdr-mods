#!/usr/bin/env python3
"""Stage an independent Herdr app home. Never writes to an existing folder."""
import argparse
import json
from pathlib import Path
import shutil
import subprocess
import tempfile

ROOT = Path(__file__).resolve().parent
SOURCE = "https://github.com/stefanoginella/herdr-powertools.git"
REVISION = "5b698f57a68e86d279f06847f166fff4ce347603"


def run(*args, cwd):
    subprocess.run(args, cwd=cwd, check=True)


def build(out, check):
    if out.exists() or out.is_symlink():
        raise SystemExit(f"Choose a new output folder. {out} exists.")
    out.parent.mkdir(exist_ok=True, parents=True)
    with tempfile.TemporaryDirectory(dir=out.parent) as tmp:
        src, stage = Path(tmp) / "source", Path(tmp) / "home"
        src.mkdir()
        run("git", "init", "-q", cwd=src)
        run("git", "fetch", "--depth=1", "-q", SOURCE, REVISION, cwd=src)
        run("git", "checkout", "-q", "--detach", REVISION, cwd=src)
        modules = stage / "mods"
        for manifest in sorted(src.glob("packages/*/mods/*/mod.json")):
            mod = manifest.parent
            shutil.copytree(mod, modules / mod.name)
        if len(list(modules.iterdir())) != 23:
            raise SystemExit("Unexpected upstream module count")
        run("git", "apply", "--no-index", ROOT / "patches/power-tools.patch", cwd=stage)
        for file in sorted((ROOT / "mods").glob("*/*")):
            if file.suffix not in (".js", ".svg", ".json") or file.name == "jsconfig.json":
                continue
            dest = modules / file.parent.name / file.name
            dest.parent.mkdir(exist_ok=True)
            shutil.copy2(file, dest)
        helpers = modules / "spaces-sidebar/helpers"
        helpers.mkdir()
        for filename in ("agent_shells.py", "log_format.py"):
            shutil.copy2(ROOT / "tools/dev" / filename, helpers)
        (stage / "layouts").mkdir()
        for name in ("herdr-powertools.json", "keys.json"):
            path = ROOT / "layout" / name
            json.loads(path.read_text())
            shutil.copy2(path, (stage if name == "keys.json" else stage / "layouts") / name)
        for file in ("LICENSE", "NOTICE"):
            shutil.copy2(src / file, stage / file)
        if check:
            for name in ("acct", "docker", "folder-account", "spaces-sidebar", "tabs-names"):
                run("herdr-app", "check", modules / name, cwd=stage)
        stage.rename(out)
    print(f"Staged Herdr files in {out}")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("directory", type=Path, help="new directory outside the active Herdr profile")
    parser.add_argument("--check", action="store_true", help="validate customized modules with herdr-app")
    args = parser.parse_args()
    build(args.directory.expanduser().absolute(), args.check)
