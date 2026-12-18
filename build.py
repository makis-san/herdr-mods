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
ACCOUNT_MODS = ("acct", "folder-account")
REVISION = "5b698f57a68e86d279f06847f166fff4ce347603"


def run(*args, cwd):
    subprocess.run(args, cwd=cwd, check=True)


def omit_accounts(node):
    if node.get("children"):
        node["children"] = [child for child in node["children"]
                            if child.get("content", {}).get("mod") != "acct"]
        for child in node["children"]:
            omit_accounts(child)


def build(out, check, with_accounts):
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
        if with_accounts:
            run("git", "apply", "--no-index", ROOT / "patches/accounts.patch", cwd=stage)
        for file in sorted((ROOT / "mods").glob("*/*")):
            if not with_accounts and file.parent.name in ACCOUNT_MODS:
                continue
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
        layout = ROOT / "layout/herdr-powertools.json"
        tree = json.loads(layout.read_text())
        if not with_accounts:
            omit_accounts(tree)
        (stage / "layouts" / layout.name).write_text(json.dumps(tree, indent=2, ensure_ascii=False) + "\n")
        keys = ROOT / "layout/keys.json"
        json.loads(keys.read_text())
        shutil.copy2(keys, stage / keys.name)
        for file in ("LICENSE", "NOTICE"):
            shutil.copy2(ROOT / file, stage / file)
        if check:
            # Herdr writes editor settings and type definitions during checks.
            # Validate a copy so the new profile stays portable.
            validation = Path(tmp) / "validation"
            shutil.copytree(stage, validation)
            names = ("docker", "spaces-sidebar", "tabs-names")
            for name in names + (ACCOUNT_MODS if with_accounts else ()):
                run("herdr-app", "check", validation / "mods" / name, cwd=validation)
        stage.rename(out)
    print(f"Staged Herdr files in {out}")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("directory", type=Path, help="new directory outside the active Herdr profile")
    parser.add_argument("--check", action="store_true", help="validate customized modules with herdr-app")
    parser.add_argument("--with-accounts", action="store_true", help="include the optional acct panels and menu")
    args = parser.parse_args()
    build(args.directory.expanduser().absolute(), args.check, args.with_accounts)
