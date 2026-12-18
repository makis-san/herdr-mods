#!/usr/bin/python3 -I
"""Find long-running local jobs below Herdr agents and follow regular log files."""
from collections import defaultdict
from pathlib import Path
import json
import os
import re
import stat
import runpy
import subprocess
import sys
import time

PROC = Path("/proc")
AGENTS = {"claude", "codex", "opencode", "gemini", "amp", "pi", "grok"}
SHELLS = {"bash", "dash", "sh", "zsh", "fish", "nu", "pwsh"}


def process(pid):
    fields = (PROC / str(pid) / "stat").read_text().rsplit(") ", 1)[1].split()
    if fields[0] in ("Z", "X"):
        raise ProcessLookupError
    return int(fields[19])


def processes():
    cmd = ["ps", "-u", str(os.getuid()), "-o", "pid=,ppid=,etimes=,comm="]
    children, names, age = defaultdict(list), {}, {}
    for line in subprocess.check_output(cmd, text=True, errors="replace").splitlines():
        parts = line.split(None, 3)
        if len(parts) != 4 or not all(x.isdigit() for x in parts[:3]):
            continue
        pid, parent, seconds = map(int, parts[:3])
        children[parent].append(pid)
        names[pid], age[pid] = parts[3], seconds
    return children, names, age


def tree(children, root):
    queue = [root]
    for pid in queue:
        queue.extend(children.get(pid, ()))
    return queue


def listeners():
    out = defaultdict(set)
    for line in subprocess.check_output(["ss", "-Hltnp"], text=True, errors="replace").splitlines():
        fields = line.split()
        if len(fields) < 5:
            continue
        port = fields[3].split(":")[-1]
        if port.isdigit():
            for pid in re.findall(r"pid=(\d+)", line):
                out[int(pid)].add(int(port))
    return out


def log_source(pids):
    # Only inspect regular, user-owned stdout/stderr destinations. Never read a
    # pipe, TTY or socket, which could steal output from the owning agent.
    best = None
    seen = set()
    for pid in pids:
        for fd in (1, 2):
            path = PROC / str(pid) / "fd" / str(fd)
            try:
                target = os.readlink(path)
                if not target.startswith("/") or target in seen:
                    continue
                seen.add(target)
                info = path.stat()
                if not stat.S_ISREG(info.st_mode) or info.st_uid != os.getuid():
                    continue
                if not target.endswith((".log", ".output", ".out", ".txt")):
                    continue
                rank = (bool(info.st_size), target.endswith(".log"))
                if best is None or rank > best[0]:
                    best = rank, path, info
            except OSError:
                continue
    return best


def scan(roots):
    children, names, age = processes()
    ports = listeners()
    for terminal, root in roots.items():
        if not isinstance(root, int) or root not in names:
            continue
        # The foreground process can be an account wrapper around Claude.
        agent = next((p for p in tree(children, root) if names[p] in AGENTS), root)
        for pid in children.get(agent, ()):
            if age[pid] < 4:
                continue
            group = tree(children, pid)
            bound = sorted({port for p in group for port in ports.get(p, ())})
            if names[pid] not in SHELLS and not bound:
                continue
            try:
                started = process(pid)
                folder = Path(os.readlink(PROC / str(pid) / "cwd"))
                source = log_source(group)
                service = ""
                if source:
                    folder = Path(os.readlink(source[1].parents[1] / "cwd"))
                    match = re.fullmatch(r"dev-([\w.-]+)\.log", Path(os.readlink(source[1])).name)
                    if match:
                        service = match[1] + " · "
                yield dict(terminal=terminal, pid=pid, started=started,
                           title=service + (folder.name or names[pid]), ports=bound, logs=bool(source))
            except OSError:
                continue


def follow(pid, started, lines=80, live=True):
    children, names, _ = processes()
    if process(pid) != started or pid not in names:
        raise ProcessLookupError
    group = tree(children, pid)
    ports = listeners()
    bound = sorted({p for child in group for p in ports.get(child, ())})
    if live:
        print(f"AI shell · {names[pid]} · PID {pid}", flush=True)
    if live and bound:
        print("Listening on " + "   ".join(f":{p}" for p in bound), flush=True)
    source = log_source(group)
    if not source:
        print("No readable log. The originating agent owns this shell's output.", flush=True)
        while live and process(pid) == started:
            time.sleep(2)
        return
    _, path, info = source
    # Keep a private read offset on the original inode, even if the log rotates.
    fd = os.open(path, os.O_RDONLY | os.O_NONBLOCK | os.O_NOCTTY)
    with os.fdopen(fd, "rb") as stream:
        if not os.path.samestat(os.fstat(fd), info) or process(pid) != started:
            return
        stream.seek(max(0, info.st_size - 65536) if lines > 0 else info.st_size)
        writer = runpy.run_path(str(Path(__file__).with_name("log_format.py")))["Writer"]()
        initial = True
        while process(pid) == started:
            if os.fstat(fd).st_size < stream.tell():
                stream.seek(0)
            data = stream.read(65536)
            if data:
                if initial:
                    data = b"".join(data.splitlines(keepends=True)[-lines:])
                writer.write(data)
            if not live:
                writer.write(b"", flush=True)
                return
            if not data:
                writer.write(b"", flush=True)
                time.sleep(0.6)
            initial = False


if __name__ == "__main__":
    if sys.argv[1] == "scan":
        print(json.dumps(list(scan(json.loads(sys.argv[2])))))
    elif sys.argv[1] in ("follow", "tail"):
        try:
            follow(int(sys.argv[2]), int(sys.argv[3]),
                   int(sys.argv[4]) if len(sys.argv) > 4 else 80, sys.argv[1] == "follow")
        except (FileNotFoundError, ProcessLookupError, KeyboardInterrupt, BrokenPipeError):
            pass
