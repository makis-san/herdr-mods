"""Interactive dev client. All project operations go through the sibling CLI."""
import asyncio
from collections import deque
import json
import os
from pathlib import Path
import runpy

from rich.text import Text
from textual import on, work
from textual.app import App, ComposeResult
from textual.binding import Binding
from textual.containers import Horizontal, Vertical, VerticalScroll
from textual.screen import ModalScreen
from textual.widgets import Button, Input, Label, OptionList, RichLog, Static
from textual.widgets.option_list import Option

HERE = Path(__file__).resolve().parent
DEV = HERE / "dev"
fmt = runpy.run_path(str(HERE / "log_format.py"))
MINT, LILAC, BLUE = "#62deb2", "#b8a1ff", "#80bdff"
INK, SOFT, MUTED, GOLD = "#f0f3fc", "#b3bfd4", "#8594ad", "#ffc584"


def live(item):
    return item["status"] in ("running", "external", "activating", "reloading")


def clean(value):
    return fmt["render"](str(value), False).replace("\n", " ")


def compact_path(path):
    folder = Path(path)
    if folder.is_relative_to(Path.home()):
        folder = Path("~") / folder.relative_to(Path.home())
    return clean(folder)


def details(item):
    state = item["status"]
    if state == "external":
        return (item.get("agent") or "external").capitalize(), LILAC
    if state == "missing":
        return "Missing", GOLD
    return state.capitalize(), MINT if live(item) else MUTED


def project_option(item):
    label, color = details(item)
    line = Text(no_wrap=True, overflow="ellipsis")
    line.append("● " if live(item) else "○ ", color)
    line.append(clean(item["name"]), "bold " + (INK if live(item) else SOFT))
    line.append("\n  " + label, color)
    if item["ports"]:
        line.append("  " + " ".join(f":{p}" for p in item["ports"]), BLUE)
    if item.get("memory_mib") is not None:
        line.append(f"  {item['memory_mib']} MiB", MUTED)
    return Option(line, id=item["name"])


async def run_cli(*args):
    env = dict(os.environ, GIT_TERMINAL_PROMPT="0")
    if args[0] == "clone" and "GIT_SSH" not in env:
        env.setdefault("GIT_SSH_COMMAND", "ssh -o BatchMode=yes")
    proc = await asyncio.create_subprocess_exec(
        DEV, *args, stdin=asyncio.subprocess.DEVNULL, stdout=asyncio.subprocess.PIPE,
        stderr=asyncio.subprocess.PIPE, env=env)
    out, err = await proc.communicate()
    text = out.decode(errors="replace").strip()
    errors = err.decode(errors="replace").strip()
    if proc.returncode:
        raise RuntimeError(errors or text or "Command failed")
    return text, errors


def button(label, key, **kwargs):
    return Button(label, id=key, compact=True, flat=True, **kwargs)


class Projects(OptionList):
    def on_click(self, event):
        # In split view a single click previews the project in place.
        index = event.style.meta.get("option")
        if index is not None and not self.screen.has_class("narrow") and event.chain == 1:
            event.prevent_default()
            self.highlighted = index


class Dialog(ModalScreen):
    BINDINGS = [("escape", "cancel", "Cancel")]

    def action_cancel(self):
        self.dismiss(None)

    @on(Button.Pressed, "#cancel")
    def close_dialog(self):
        self.action_cancel()


class Confirm(Dialog):
    AUTO_FOCUS = "#cancel"

    def __init__(self, verb, item):
        super().__init__()
        self.verb, self.item = verb, item

    def compose(self):
        with VerticalScroll(classes="dialog"):
            yield Label(Text(f"{self.verb.capitalize()} {clean(self.item['name'])}?"), classes="heading")
            hint = {"forget": "Remove from the registry and keep the files.",
                    "stop": "Stop this service and its child processes.",
                    "restart": "Stop the service and run its saved command again.",
                    "start": "Run the project command as your user. Only start trusted code."}
            yield Static(hint[self.verb])
            yield Static(Text(compact_path(self.item["path"])), classes="subtle")
            with Horizontal(classes="buttons"):
                yield button("Cancel", "cancel")
                yield button(self.verb.capitalize(), "yes", classes="primary")

    @on(Button.Pressed, "#yes")
    def accept(self):
        self.dismiss([self.verb, self.item["path"]])


class Register(Dialog):
    def __init__(self, mode):
        super().__init__()
        self.mode = mode

    def compose(self):
        with VerticalScroll(classes="dialog"):
            yield Label("Add a project", classes="heading")
            with Horizontal(classes="buttons"):
                for key, label in [("add", "Existing"), ("clone", "Clone"), ("init", "New folder")]:
                    yield button(label, key)
            yield Input(placeholder="Git URL or local repository", id="repo")
            yield Input(placeholder="Project folder", id="folder")
            yield Input(placeholder="Git branch (optional)", id="branch")
            yield Input(placeholder="Short name (optional)", id="name")
            yield Input(placeholder="Saved start command (optional)", id="cmd")
            yield Input(placeholder="Watch existing PID (optional)", id="pid", type="integer")
            yield Static("Use Git credentials. Keep secrets out of URLs and commands.", classes="subtle")
            yield Static("", id="invalid", markup=False)
            with Horizontal(classes="buttons"):
                yield button("Cancel", "cancel")
                yield button("Add project", "save", classes="primary")

    def on_mount(self):
        self.choose(self.mode)

    def choose(self, mode):
        self.mode = mode
        for key in ("add", "clone", "init"):
            self.query_one("#" + key).set_class(mode == key, "primary")
        self.query_one("#repo").display = mode == "clone"
        self.query_one("#pid").display = mode == "add"
        self.query_one("#branch").display = mode == "clone"
        self.query_one("#folder", Input).placeholder = (
            "Destination (optional)" if mode == "clone" else "Folder path, e.g. ~/Projects/app")
        self.query_one("#repo" if mode == "clone" else "#folder").focus()

    @on(Button.Pressed, "#add, #clone, #init")
    def switch_mode(self, event):
        self.choose(event.button.id)

    @on(Input.Submitted)
    @on(Button.Pressed, "#save")
    def submit(self):
        values = {i.id: i.value.strip() for i in self.query(Input)}
        source = values["repo" if self.mode == "clone" else "folder"]
        if not source or source.startswith("-") or values["folder"].startswith("-"):
            self.query_one("#invalid", Static).update("Enter a valid path or repository.")
            return
        if self.mode == "clone" and source.startswith("~/"):
            source = os.path.expanduser(source)
        args = [self.mode, source]
        if self.mode == "clone" and values["folder"]:
            args.append(values["folder"])
        if self.mode == "clone" and values["branch"]:
            args.extend(["--branch", values["branch"]])
        for field in ("name", "cmd"):
            if values[field]:
                args.extend(["--" + field, values[field]])
        if self.mode == "add" and values["pid"]:
            args.extend(["--watch-pid", values["pid"]])
        self.dismiss(args)


class Help(Dialog):
    def compose(self):
        with VerticalScroll(classes="dialog"):
            yield Label("Keyboard shortcuts", classes="heading")
            for key, description in [
                ("↑ ↓  j k", "Select a project"), ("/", "Search names, branches, paths or ports"),
                ("f", "Cycle all, live and inactive projects"), ("Enter  l", "Expand or restore output"),
                ("Space", "Pause or resume output"), ("PgUp/Dn", "Scroll output"),
                ("h  t", "Open logs or a terminal in Herdr"), ("s  r", "Start / stop or restart"),
                ("a  c  n", "Add a folder, clone or create"), ("d", "Forget a stopped or external project"),
                ("Ctrl+R", "Refresh now"), ("Esc  q", "Go back or quit")]:
                yield Static(Text.assemble((key.ljust(12), "bold " + BLUE), description))
            yield Static("External apps stay under their launcher's control.", classes="subtle")
            yield button("Close", "cancel", classes="primary")


class Dashboard(App):
    BINDINGS = [
        Binding("pageup", "page(-1)", "Page up", priority=True),
        Binding("pagedown", "page(1)", "Page down", priority=True),
    ]
    CSS_PATH = "dashboard.tcss"
    ENABLE_COMMAND_PALETTE = False
    TITLE = "dev"
    AUTO_FOCUS = "#projects"

    def __init__(self):
        super().__init__()
        self.items = []
        self.visible_items = []
        self.current = None
        self.mode = 0
        self.full = self.paused = self.loading = self.busy = False
        self.history = deque(maxlen=800)
        self.stream_key = None
        self.last_error = None
        self.prefer = None

    def compose(self) -> ComposeResult:
        with Horizontal(id="bar"):
            yield Static("[bold #0d1822] ❯_ dev [/]", id="brand")
            yield Static("Local projects", id="caption")
            yield Static("Connecting…", id="summary")
            yield button("+ Add", "create", classes="primary")
        with Horizontal(id="body"):
            with Vertical(id="side"):
                with Horizontal(classes="line", id="sidehead"):
                    yield Static("PROJECTS", id="sidecount")
                    yield button("All ▾", "filter")
                yield Input(placeholder="/ Search projects", id="search", compact=True)
                yield Static("", id="empty", markup=False)
                yield Projects(id="projects", markup=False)
            with Vertical(id="detail"):
                with Vertical(id="info"):
                    with Horizontal(classes="line"):
                        yield Static(id="title", markup=False)
                        yield Static(id="state")
                    yield Static(id="path", markup=False)
                    yield Static(id="meta", markup=False)
                    with Horizontal(classes="buttons", id="commands"):
                        yield button("Start", "toggle", classes="primary")
                        yield button("Restart", "restart")
                        yield button("Herdr ↗", "show", classes="primary")
                        yield button("Shell ↗", "shell")
                        yield button("Forget", "forget")
                with Horizontal(classes="line", id="logbar"):
                    yield Static("OUTPUT", id="outtitle")
                    yield button("Pause", "pause")
                    yield button("Expand", "expand")
                yield RichLog(id="logs", max_lines=4000, wrap=True, min_width=1, markup=False)
        yield Static(id="keys")

    def on_mount(self):
        self.options = self.query_one("#projects", OptionList)
        self.search = self.query_one("#search", Input)
        self.logs = self.query_one("#logs", RichLog)
        self.query_one("#detail").add_class("empty")
        self.set_interval(3, self.poll)
        self.resize_view(self.size)
        self.poll()

    def on_resize(self, event):
        if hasattr(self, "logs"):
            self.resize_view(event.size)

    def resize_view(self, size):
        self.default_screen.set_class(size.width < 76, "narrow")
        self.default_screen.set_class(size.height < 26, "short")
        self.default_screen.set_class(size.width < 94, "compact")
        self.update_keys(size.width)
        self.call_after_refresh(self.redraw_logs)

    def update_keys(self, width):
        if width < 56:
            hints = ([("Esc", "Back"), ("Space", "Pause")] if self.full else [("Enter", "Logs")])
            hints += [("?", "Help"), ("q", "Quit")]
        elif self.full:
            hints = [("Esc", "Back"), ("Space", "Pause"), ("PgUp/Dn", "Scroll"), ("h", "Herdr"), ("q", "Quit")]
        else:
            hints = [("↑↓", "Move"), ("/", "Find"), ("Enter", "Logs"), ("?", "Help"), ("q", "Quit")]
            if width >= 90:
                hints[3:3] = [("a", "Add"), ("s", "Start/stop"), ("h", "Herdr")]
        row = Text(no_wrap=True, overflow="ellipsis")
        for key, label in hints:
            row.append(key, "bold " + BLUE)
            row.append(" " + label + "   ", SOFT)
        self.query_one("#keys", Static).update(row)

    def poll(self):
        if not self.loading and not self.busy and len(self.screen_stack) == 1:
            self.loading = True
            self.refresh_projects()

    @work(group="registry")
    async def refresh_projects(self):
        try:
            data, _ = await run_cli("list", "--json")
            items = sorted(json.loads(data), key=lambda i: (not live(i), i["name"].casefold()))
            if items != self.items or self.last_error or self.prefer or not items:
                self.items = items
                self.last_error = None
                self.rebuild()
        except (RuntimeError, OSError, ValueError) as err:
            self.last_error = clean(err)
            self.query_one("#summary", Static).update(Text("Offline · Ctrl+R", style=GOLD))
            if not self.visible_items:
                self.query_one("#empty", Static).update(Text(self.last_error))
        finally:
            self.loading = False

    def rebuild(self):
        selected = self.prefer or (self.current or {}).get("name")
        self.prefer = None
        query = self.search.value.strip().casefold()
        self.visible_items = [
            i for i in self.items if (not self.mode or live(i) == (self.mode == 1))
            and query in " ".join([i["name"], i["path"], i["branch"], i["agent"] or "",
                                     *(f":{port}" for port in i["ports"])]).casefold()]
        active = sum(map(live, self.items))
        if not self.last_error:
            self.query_one("#summary", Static).update(Text.assemble(
                (f"● {active} live", "bold " + MINT), (f"   ○ {len(self.items)-active} inactive", SOFT)))
        self.query_one("#filter", Button).label = ["All ▾", "Live ▾", "Inactive ▾"][self.mode]
        self.query_one("#sidecount", Static).update(f"PROJECTS  {len(self.visible_items)}")
        index = next((n for n, i in enumerate(self.visible_items) if i["name"] == selected), 0)
        with self.options.prevent(OptionList.OptionHighlighted):
            self.options.set_options([project_option(i) for i in self.visible_items])
            self.options.highlighted = index if self.visible_items else None
        self.options.scroll_to_highlight()
        empty = not self.visible_items
        self.query_one("#empty").display = empty
        self.query_one("#empty", Static).update(self.last_error or (
            "No matches. Clear the search or change the filter." if self.items else
            "No projects yet. Press a to add a folder or c to clone a repository."))
        self.select_item(None if empty else self.visible_items[index])

    @on(OptionList.OptionHighlighted)
    def selected(self, event):
        if event.option_index < len(self.visible_items):
            self.select_item(self.visible_items[event.option_index])

    @on(OptionList.OptionSelected)
    def expand_item(self):
        self.expand()

    def select_item(self, item):
        self.current = item
        self.query_one("#detail").set_class(not item, "empty")
        if not item:
            if self.full:
                self.expand()
            self.stream_key = None
            self.workers.cancel_group(self, "output")
            return
        label, color = details(item)
        title = clean(item["name"])
        self.query_one("#title", Static).update(Text(title, style="bold " + INK, no_wrap=True, overflow="ellipsis"))
        status = f"External · {label}" if item["status"] == "external" and item["agent"] else label
        self.query_one("#state", Static).update(Text(("● " if live(item) else "○ ") + status, style=color))
        path = compact_path(item["path"])
        self.query_one("#path", Static).update(Text(path, style=MUTED, no_wrap=True, overflow="ellipsis"))
        self.query_one("#path").tooltip = Text(path)
        meta = Text(no_wrap=True, overflow="ellipsis")
        if item["ports"]:
            meta.append("  ".join(f":{p}" for p in item["ports"]) + "   ", "bold " + BLUE)
        if item.get("external_pid"):
            meta.append(f"PID {item['external_pid']}   ", SOFT)
        if item["memory_mib"] is not None:
            meta.append(f"{item['memory_mib']} MiB   ", SOFT)
        if item["branch"]:
            meta.append("⎇ " + clean(item["branch"]), LILAC)
        self.query_one("#meta", Static).update(meta)
        self.query_one("#meta").tooltip = meta
        state = item["status"]
        self.query_one("#toggle", Button).label = "Stop" if live(item) else "Start"
        self.query_one("#toggle").display = state in ("stopped", "running")
        self.query_one("#restart").display = state == "running"
        self.query_one("#show").display = live(item)
        self.query_one("#shell").display = state != "missing"
        self.query_one("#forget").display = state in ("missing", "stopped", "external")
        key = (title, item["path"], state, item["external_pid"], item["last_started"])
        if key != self.stream_key:
            self.stream_key = key
            self.history.clear()
            self.logs.clear()
            self.paused = False
            self.read_output(item, key)
        self.output_bar()

    def output_bar(self):
        if not self.current:
            return
        active = live(self.current)
        title = clean(self.current["name"]) if self.full else "OUTPUT"
        mode = "PAUSED" if self.paused else ("LIVE" if active else "HISTORY")
        self.query_one("#outtitle", Static).update(Text.assemble(
            (mode + "  ", GOLD if self.paused else MINT if active else MUTED), (title, "bold " + SOFT)))
        self.query_one("#pause").display = active
        self.query_one("#pause", Button).label = "Resume" if self.paused else "Pause"
        self.query_one("#expand", Button).label = "Back" if self.full else "Expand"

    def redraw_logs(self):
        if not self.paused:
            self.logs.clear()
            for text in self.history:
                self.logs.write(text, scroll_end=False)
            self.logs.scroll_end(animate=False)

    def append_line(self, line):
        text = Text.from_ansi(fmt["render"](line[:4096]))
        self.history.append(text)
        if not self.paused and (self.full or not self.default_screen.has_class("narrow")):
            self.logs.write(text)

    @work(exclusive=True, group="output")
    async def read_output(self, item, key):
        if not live(item) and not item["last_started"]:
            self.append_line("Folder missing. Check its path or forget the registration." if item["status"] == "missing"
                             else "No recorded output. Start the project to follow its logs.")
            return
        await asyncio.sleep(.12)
        args = ["logs", item["path"], "-n", "120"]
        if live(item):
            args.append("-f")
        proc = None
        try:
            proc = await asyncio.create_subprocess_exec(
                DEV, *args, stdin=asyncio.subprocess.DEVNULL, stdout=asyncio.subprocess.PIPE,
                stderr=asyncio.subprocess.STDOUT, limit=1024*1024)
            received = 0
            while key == self.stream_key:
                line = await proc.stdout.readline()
                if not line:
                    if not self.history:
                        self.append_line("No recent output.")
                    break
                if key == self.stream_key:
                    self.append_line(line.decode(errors="replace").rstrip("\r\n"))
                    received += 1
                    if received % 32 == 0:
                        # Let navigation and cancellation run during bursts of buffered output.
                        await asyncio.sleep(0)
        except (ValueError, OSError) as err:
            if key == self.stream_key:
                self.append_line(str(err))
        finally:
            if proc:
                # dev logs replaces itself with its reader. Never signal the app.
                if proc.returncode is None:
                    try:
                        proc.terminate()
                    except ProcessLookupError:
                        pass
                await proc.communicate()

    def expand(self):
        if not self.current and not self.full:
            return
        self.full = not self.full
        self.default_screen.set_class(self.full, "full")
        self.output_bar()
        self.update_keys(self.size.width)
        (self.logs if self.full else self.options).focus()
        self.call_after_refresh(self.redraw_logs)

    def pause(self):
        if self.current and live(self.current):
            self.paused = not self.paused
            self.output_bar()
            if not self.paused:
                self.redraw_logs()

    @on(Input.Changed, "#search")
    def find(self):
        self.rebuild()

    @on(Input.Submitted, "#search")
    def search_done(self):
        self.options.focus()

    @on(Button.Pressed)
    def clicked(self, event):
        self.command(event.button.id)

    def command(self, action):
        if action == "filter":
            if self.full:
                self.expand()
            self.mode = (self.mode + 1) % 3
            self.rebuild()
            self.options.focus()
        elif action in ("add", "create", "clone", "init"):
            if self.busy:
                self.notify("Please wait for the current command.", severity="warning")
                return
            self.push_screen(Register("add" if action == "create" else action), self.submit)
        elif action == "help":
            self.push_screen(Help())
        elif action == "expand":
            self.expand()
        elif action == "pause":
            self.pause()
        elif self.current:
            item = self.current
            if self.busy or self.last_error:
                self.notify(self.last_error or "Please wait for the current command.", severity="warning")
            elif action == "shell" or (action == "show" and live(item)):
                self.submit([action, item["path"]])
            elif action in ("toggle", "restart", "forget"):
                if not self.query_one("#" + action).display:
                    self.notify("External apps stay under the launcher's control." if item["status"] == "external"
                                else "That action is unavailable for this project.", severity="warning")
                    return
                if action == "toggle":
                    action = "stop" if live(item) else "start"
                self.push_screen(Confirm(action, item), self.submit)
            else:
                self.notify("Start the project to open live output in Herdr.")

    def submit(self, args):
        if args and not self.busy:
            self.busy = True
            self.execute(args)

    @work(group="action")
    async def execute(self, args):
        self.query_one("#caption", Static).update(args[0].capitalize() + "…")
        try:
            out, err = await run_cli(*args)
            if args[0] in ("add", "init", "clone"):
                if self.full:
                    self.expand()
                self.mode = 0
                self.search.value = ""
                self.prefer = out.removeprefix("Tracking ").partition(" at ")[0]
            # Git writes ordinary clone progress to stderr.
            warning = err if args[0] != "clone" else ""
            self.notify(clean(warning or out or "Done")[-300:],
                        severity="warning" if warning else "information")
        except (RuntimeError, OSError) as err:
            self.notify(clean(err)[-400:], title="Command failed", severity="error", timeout=7)
        finally:
            self.busy = False
            self.query_one("#caption", Static).update("Local projects")
            self.poll()

    def check_action(self, action, parameters):
        if action == "page":
            return len(self.screen_stack) == 1 and self.current is not None and not self.search.has_focus
        return super().check_action(action, parameters)

    def action_page(self, direction):
        if direction < 0 and not self.paused:
            self.pause()
        scroll = self.logs.scroll_page_up if direction < 0 else self.logs.scroll_page_down
        scroll(animate=False)

    def on_key(self, event):
        if len(self.screen_stack) > 1:
            return
        key = event.key
        if key == "escape":
            if self.full:
                self.expand()
            elif self.search.value or self.search.has_focus:
                self.search.value = ""
                self.options.focus()
            elif self.mode:
                self.mode = 0
                self.rebuild()
            else:
                self.options.focus()
            return
        if self.search.has_focus:
            return
        if key == "q":
            self.exit()
        elif key == "enter" and self.full and self.logs.has_focus:
            self.expand()
        elif key == "ctrl+r":
            self.poll()
        elif key == "slash":
            if self.full:
                self.expand()
            self.search.focus()
        elif key in ("j", "k") and not self.full:
            self.options.focus()
            if key == "j":
                self.options.action_cursor_down()
            else:
                self.options.action_cursor_up()
        else:
            action = {"a": "add", "c": "clone", "n": "init", "f": "filter", "l": "expand",
                      "s": "toggle", "r": "restart", "d": "forget", "t": "shell",
                      "h": "show", "space": "pause", "question_mark": "help"}.get(key)
            if action:
                self.command(action)


if __name__ == "__main__":
    Dashboard().run()
