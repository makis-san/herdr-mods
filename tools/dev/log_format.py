"""Render trusted style codes and highlight common plain-text server output."""
import json
import os
import re
import sys
import zlib

RESET = "\033[0m"
SGR = re.compile(r"\033\[[0-9;:]{0,64}m")
CONTROL = re.compile(
    r"\033\][^\a\033\n]*(?:\a|\033\\|$)|\033\[[0-?]*[ -/]*[@-~]|"
    r"[\x00-\x08\x0b-\x1f\x7f-\x9f]"
)
PREFIX = re.compile(r"^(?:@[\w.-]+/)?([\w.-]+)[: ](dev|start:dev|start|build|test|watch):\s*")
FRAME = re.compile(r"^(\s*at\s+\S+|[^\s@]*@)(.*)$")
TIME = re.compile(r"^(\d\d:\d\d:\d\d(?:\.\d+)?)\s+")
LEVELS = {"TRACE": 245, "DEBUG": 141, "INFO": 81, "WARN": 220, "WARNING": 220,
          "ERROR": 203, "FATAL": 197, "SUCCESS": 78, "READY": 78}
TOKENS = re.compile(
    r"(?P<level>\b(?:" + "|".join(LEVELS) + r")\b)|"
    r"(?P<method>\b(?:GET|HEAD|PUT|POST|PATCH|DELETE|OPTIONS)\b)|"
    r"(?P<tag>\[[A-Za-z][\w./:-]{0,45}\])|"
    r"(?P<url>https?://[^\s)]+)|(?P<elapsed>\b\d+(?:\.\d+)?\s?ms\b)|"
    r"(?P<status>\b[1-5]\d\d\b)|(?P<key>\b[\w.]+(?==))"
)
SERVICES = {"api": 79, "web": 111, "templates": 177}
PALETTE = [75, 80, 147, 174, 180, 215]


def paint(s, color, bold=False):
    return f"\033[{'1;' if bold else ''}38;5;{color}m{s}{RESET}"


def allowed(match):
    # Keep ordinary text styles and colors. Discard erase, cursor, OSC and
    # other control codes. Do not let a conceal or blink escape hide output.
    seq = match[0]
    if not SGR.fullmatch(seq):
        return ""
    params = [int(p or 0) for p in re.split("[;:]", seq[2:-1])]
    i = 0
    while i < len(params):
        p = params[i]
        i += 1
        if p in (38, 48, 58):
            if i >= len(params) or params[i] not in (2, 5):
                return ""
            count = 3 if params[i] == 2 else 1
            i += 1
            if i + count > len(params) or max(params[i:i+count]) > 255:
                return ""
            i += count
        elif p not in (0, 1, 2, 3, 4, 7, 9, 21, 22, 23, 24, 27, 29, 39, 49, 59) and not (
            30 <= p <= 37 or 40 <= p <= 47 or 90 <= p <= 97 or 100 <= p <= 107
        ):
            return ""
    return seq


def render(line, color=True):
    if not color:
        return CONTROL.sub("", line)
    text = CONTROL.sub(allowed, line)
    prefix = ""
    if m := PREFIX.match(text):
        name, task = m.groups()
        hue = SERVICES.get(name, PALETTE[zlib.crc32(name.encode()) % len(PALETTE)])
        label = name if task == "dev" else name + ":" + task
        prefix = paint(f"{label:>10}", hue, True) + paint(" │ ", 240)
        text = text[m.end():]
        inner = PREFIX.match(text)
        if inner and inner[1] == name:
            text = text[inner.end():]
    if "\033" in text:
        return prefix + text + RESET
    if text.startswith("{") and text.endswith("}"):
        try:
            obj = json.loads(text)
        except (ValueError, RecursionError):
            obj = None
        if isinstance(obj, dict) and ("severity" in obj or "level" in obj):
            parts = []
            for key in ("timestamp", "severity", "level", "event.name", "message"):
                if key in obj:
                    value = str(obj.pop(key))
                    if key in ("level", "severity"):
                        value = value.upper()
                    parts.append(value)
            parts.extend(f"{key}={value}" for key, value in obj.items())
            # JSON escape decoding can reintroduce control characters.
            text = CONTROL.sub("", "  ".join(parts)).replace("\n", " ")
    if m := FRAME.match(text):
        return prefix + "  " + paint(m[1], 146) + paint(m[2], 245)
    if m := TIME.match(text):
        prefix += paint(m[1], 247) + "  "
        text = text[m.end():]
    http = bool(re.search(r"\[HTTP\]|http.request.method=|\b(?:GET|HEAD|PUT|POST|PATCH|DELETE|OPTIONS)\s+/", text))

    def token(match):
        kind, s = match.lastgroup, match[0]
        if kind == "level":
            return paint(s, LEVELS[s], True)
        if kind == "status":
            if not http:
                return s
            return paint(s, {"1": 75, "2": 78, "3": 111, "4": 220, "5": 203}[s[0]], True)
        return paint(s, {"tag": 180, "method": 117, "url": 81, "elapsed": 114, "key": 246}[kind],
                     kind == "method")
    return prefix + TOKENS.sub(token, text)


class Writer:
    def __init__(self):
        self.pending = b""
        self.color = sys.stdout.isatty() and not os.getenv("NO_COLOR")

    def write(self, data, flush=False):
        pieces = (self.pending + data).split(b"\n")
        self.pending = pieces.pop()
        for piece in pieces:
            print(render(piece.decode("utf-8", "replace"), self.color))
        if self.pending and (flush or len(self.pending) > 65536):
            print(render(self.pending.decode("utf-8", "replace"), self.color), end="")
            self.pending = b""
        sys.stdout.flush()


if __name__ == "__main__":
    writer = Writer()
    try:
        while data := sys.stdin.buffer.read1(65536):
            writer.write(data)
        writer.write(b"", flush=True)
    except (KeyboardInterrupt, BrokenPipeError):
        pass
