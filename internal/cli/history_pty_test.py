"""Q2 real-binary history tests. Run inside the offline E2E container."""

import base64
import contextlib
import hashlib
import json
import os
from pathlib import Path
import re
import select
import socketserver
import subprocess
import sys
import tempfile
import threading
import time

TIMEOUT = 45
MAX_OUTPUT = 2 << 20
BUDGET_NS = 100_000_000
WARM_RUNS = 10
ESC = b"\x1b"
QUIT = b"q"
DETACH = ESC + b"[113;7u"
TITLE = b"Q2 history selection"
TRANSCRIPT = b"Q2 Pi transcript"
HEADER = "11111111-2222-4444-8888-555555555555"
LEGEND = (b"[?]", b"Help", ESC + b"[32m" + "●".encode(), ESC + b"[90m" + "○".encode())
ASCII_LEGEND = (b"[?]", b"Help", b"Teams", b"Local", b"Ask", b"Idle")
SYNC_BEGIN = ESC + b"[?2026h"
SYNC_END = ESC + b"[?2026l"
SGR = rb"(?:\x1b\(B|\x1b\[[0-9;]*m)"
STATUS_ROWS = (
    ("Q4 Teams", "teams", "●", 32, "T"),
    ("Q4 Local", "local", "●", 94, "R"),
    ("Q4 Question", "waiting", "●", 93, "?"),
    ("Q4 Linked", "idle", "○", 90, "I"),
    ("Q4 Unlinked", "idle", " ", None, " "),
)


class Output:
    def __init__(self, stream):
        self.stream = stream
        self.pending = b""

    def until(self, *markers):
        deadline = time.monotonic() + TIMEOUT
        patterns = [re.compile(re.escape(marker)) if isinstance(marker, bytes) else marker for marker in markers]
        while True:
            matches = [pattern.search(self.pending) for pattern in patterns]
            if all(matches):
                break
            if len(self.pending) >= MAX_OUTPUT:
                raise AssertionError("terminal output limit")
            ready, _, _ = select.select([self.stream], [], [], max(0, deadline - time.monotonic()))
            chunk = os.read(self.stream.fileno(), 65536) if ready else b""
            if not chunk:
                raise AssertionError(f"missing {markers!r}: {self.pending[-4096:]!r}")
            self.pending += chunk
        end = max(match.end() for match in matches)
        matched, self.pending = self.pending[:end], self.pending[end:]
        return matched


@contextlib.contextmanager
def child(argv, env, cwd):
    with subprocess.Popen(argv, env=env, cwd=cwd, stdin=subprocess.PIPE,
                          stdout=subprocess.PIPE, stderr=subprocess.STDOUT) as proc:
        try:
            yield proc, Output(proc.stdout)
        finally:
            if proc.poll() is None:
                proc.terminate()
                try:
                    proc.wait(timeout=TIMEOUT)
                except subprocess.TimeoutExpired:
                    proc.kill()


def send(proc, data):
    proc.stdin.write(data)
    proc.stdin.flush()


def exit_code(proc, want=0):
    if (got := proc.wait(timeout=TIMEOUT)) != want:
        raise AssertionError(f"{proc.args} exit {got}, want {want}: {proc.stdout.read(MAX_OUTPUT)!r}")


def isolated_env(home, agent):
    return dict(os.environ, HOME=str(home), XDG_CONFIG_HOME=str(home / "config"),
                XDG_CACHE_HOME=str(home / "cache"), XDG_STATE_HOME=str(home / "state"),
                XDG_RUNTIME_DIR=str(home / "run"), PIH_STATE_DIR=str(home / "state" / "pih"),
                PIH_CONFIG=str(home / "config" / "pih" / "config.sqlite"),
                PI_CODING_AGENT_DIR=str(agent), TERM="xterm-256color", NO_COLOR="", PI_OFFLINE="1")


def pi_settings(agent):
    settings = {"defaultProvider": "fake", "defaultModel": "probe", "tuiMode": "fullscreen"}
    provider = {"baseUrl": "http://127.0.0.1:1", "api": "openai-completions", "apiKey": "fixture",
                "models": [{"id": "probe", "name": "Probe", "input": ["text"]}]}
    (agent / "settings.json").write_text(json.dumps(settings))
    (agent / "models.json").write_text(json.dumps({"providers": {"fake": provider}}))


def session_fixture(agent, project, filename="history", title=TITLE.decode()):
    sessions = agent / "sessions"
    sessions.mkdir(exist_ok=True)
    ts = "2026-07-24T00:00:00.000Z"
    records = [
        {"type": "session", "version": 3, "id": HEADER,
         "timestamp": ts, "cwd": str(project)},
        {"type": "message", "id": "aaaabbbb", "parentId": None, "timestamp": ts,
         "message": {"role": "user", "content": [{"type": "text", "text": TRANSCRIPT.decode()}],
                     "timestamp": 1784851200000}},
        {"type": "session_info", "id": "bbbbcccc", "parentId": "aaaabbbb", "timestamp": ts,
         "name": title},
    ]
    path = sessions / (filename + ".jsonl")
    path.write_text("".join(json.dumps(record) + "\n" for record in records))
    return path


def prewarm(pih, env, project):
    subprocess.run([pih, "history", "list"], cwd=project, env=env,
                   stdout=subprocess.DEVNULL, timeout=TIMEOUT, check=True)


def choose_existing(proc):
    send(proc, ESC + b"[C" + ESC + b"[B" + b"\r")


def history_frame(output):
    output.until(SYNC_BEGIN)
    return output.until(SYNC_END)


def first_history_frame(output, *markers, legend=LEGEND):
    frame = history_frame(output)
    for marker in (*markers, *legend):
        if marker not in frame:
            raise AssertionError(f"first cached frame missing {marker!r}: {frame[-2048:]!r}")
    return frame


def first_run_without_daemon(pih, pty, env, project):
    with child([pty, pih], env, project) as (proc, output):
        output.until(b"Use SSH proxy for Pi?")
        send(proc, b"n\n")
        first_history_frame(output, b"[current]", TITLE)
        choose_existing(proc)
        output.until(b"pih daemon is unavailable", b"pih daemon run")
        exit_code(proc, 1)
    print("pih: first-run setup, cached history, R5 legend, stopped-daemon hint")


def enter_detach(pih, pty, env, project):
    with child([pih, "daemon", "run"], env, project) as (_, daemon):
        daemon.until(b"pih daemon ready")
        with child([pty, pih], env, project) as (proc, output):
            first_history_frame(output, b"[current]", TITLE)
            choose_existing(proc)
            output.until(b"Starting/attaching Pi...")
            output.until(TRANSCRIPT)
            send(proc, DETACH)
            output.until(ESC + b"[?1049l")
            first_history_frame(output, b"[current]", TITLE)
            send(proc, QUIT)
            exit_code(proc)
    print("pih: cached history -> Enter -> real Pi -> detach -> history")


def thread_id(path, header):
    return base64.urlsafe_b64encode(f"{path.resolve()}\0{header}".encode()).decode().rstrip("=")


def bindings_fixture(env, ids):
    tenant, profile = "q4-tenant", "q4"
    domain = hashlib.sha256(f"{tenant}\0{profile}".encode()).hexdigest()
    folder = Path(env["PIH_STATE_DIR"]) / "teams" / domain
    folder.mkdir(parents=True)
    snapshot = {"Generation": 1, "WrittenAt": "2026-07-24T00:00:00Z", "Threads": ids}
    (folder / "history-bindings.json").write_text(json.dumps(snapshot))
    return dict(env, PIH_TEAMS_FULL_TENANT_ID=tenant, PIH_TEAMS_AUTH_PROFILE=profile)


@contextlib.contextmanager
def history_broker(env, activity):
    runtime = Path(env["XDG_RUNTIME_DIR"]) / "pih"
    runtime.mkdir(parents=True, exist_ok=True)
    token = "q4-history-fixture"
    (runtime / "attach.token").write_text(token)

    class Broker(socketserver.StreamRequestHandler):
        def handle(self):
            request = json.loads(self.rfile.readline(MAX_OUTPUT))
            assert request["Token"] == token and request["Kind"] == "history-status", request
            self.wfile.write(json.dumps(activity).encode() + b"\n")

    path = runtime / "daemon.sock"
    with socketserver.UnixStreamServer(str(path), Broker) as server:
        worker = threading.Thread(target=server.serve_forever)
        worker.start()
        try:
            yield
        finally:
            server.shutdown()
            worker.join()
            path.unlink()


def row_markers(frame, monochrome):
    for title, _, glyph, fg, letter in STATUS_ROWS:
        mark = (letter if monochrome else glyph).encode()
        color = b"" if monochrome or fg is None else ESC + f"[{fg}m".encode()
        pattern = re.escape(color + mark) + SGR + rb"* {4}" + title.encode()
        if not re.search(pattern, frame):
            return False
    return True


def verify_status_rows(pih, pty, env, project, monochrome):
    legend = ASCII_LEGEND if monochrome else LEGEND
    env = dict(env, NO_COLOR="1" if monochrome else "")
    argv = [pty, "sh", "-c", 'tty; exec "$@"', "sh", pih, "tui"]
    with child(argv, env, project) as (proc, output):
        tty = output.until(b"\n").strip().decode()
        titles = [row[0].encode() for row in STATUS_ROWS]
        frame = first_history_frame(output, *titles, legend=legend)
        if not row_markers(frame, monochrome):
            # The first frame may win the race with the socket read. The next
            # green status repaint is the barrier before a full terminal redraw.
            marker = re.compile(rb"\x1b\[[0-9]+;32H" + SGR + rb"*T") if monochrome else ESC + b"[32m" + "●".encode()
            output.until(marker, SYNC_END)
            subprocess.run(["stty", "-F", tty, "rows", "31"], timeout=TIMEOUT, check=True)
            frame = output.until(SYNC_END, *titles)
        if not row_markers(frame, monochrome):
            rows = [line for line in frame.split(ESC + b"[") if b"Q4 " in line]
            raise AssertionError(f"wrong session marks with NO_COLOR={monochrome}: {rows!r}")
        send(proc, b"?")
        output.until(b"Session status", b"Running", b"background", b"answer", b"dialog", b"Teams,", b"idle")
        send(proc, QUIT)
        exit_code(proc)


def session_marks(pih, pty, env, agent, project):
    ids, activity = [], []
    for i, (title, state, _, _, _) in enumerate(STATUS_ROWS):
        path = session_fixture(agent, project, f"q4-{i}", title)
        activity.append({"Session": {"Path": str(path.resolve()), "HeaderID": HEADER}, "State": state})
        if state in ("local", "waiting") or title == "Q4 Linked":
            ids.append(thread_id(path, HEADER))
    env = bindings_fixture(env, ids)
    prewarm(pih, env, project)
    with history_broker(env, activity):
        for monochrome in (False, True):
            verify_status_rows(pih, pty, env, project, monochrome)
    print("pih tui R5: four per-session colors, no marker for unlinked idle, ASCII, and help")


def e2e(pih, pty, root):
    agent, project = root / "agent", root / "project"
    agent.mkdir()
    project.mkdir()
    env = isolated_env(root, agent)
    pi_settings(agent)
    session_fixture(agent, project)
    prewarm(pih, env, project)
    first_run_without_daemon(pih, pty, env, project)
    enter_detach(pih, pty, env, project)
    for argv in (["tui"], ["history", "tui"]):
        prewarm(pih, env, project)
        with child([pty, pih, *argv], env, project) as (proc, output):
            first_history_frame(output, b"[current]", TITLE)
            send(proc, QUIT)
            exit_code(proc)
        print(f"pih {' '.join(argv)}: cached history and R5 legend")
    session_marks(pih, pty, env, agent, project)


def measure_frame(pih, pty, env, cwd):
    start = time.perf_counter_ns()
    with child([pty, pih], env, cwd) as (proc, output):
        first_history_frame(output, b"[current]", b"Fixture")
        duration = time.perf_counter_ns() - start
        send(proc, QUIT)
        exit_code(proc)
    return duration


def bench(pih, pty, root, fixture):
    env = isolated_env(root, fixture)
    pi_settings(fixture)
    with child([pty, pih, "setup"], env, root) as (proc, output):
        output.until(b"Use SSH proxy for Pi?")
        send(proc, b"n\n")
        exit_code(proc)
    prewarm(pih, env, root)
    cache = root / "cache" / "pih" / "history" / "cache.sqlite"
    project = Path("/bench/index/00")
    project.mkdir(parents=True, exist_ok=True)
    measure_batch(pih, pty, env, project, cache, "without status")
    ids = []
    with (fixture / "work-chats.jsonl").open() as chats:
        for line in chats:
            binding = json.loads(line)
            ids.append(thread_id(fixture / binding["sessionPath"], binding["sessionId"]))
    env = bindings_fixture(env, ids)
    with history_broker(env, []):
        measure_batch(pih, pty, env, project, cache, "with 10,000 Teams links")


def measure_batch(pih, pty, env, project, cache, label):
    with cache.open("rb") as db:
        os.posix_fadvise(db.fileno(), 0, 0, os.POSIX_FADV_DONTNEED)
    cold = measure_frame(pih, pty, env, project)
    warm = [measure_frame(pih, pty, env, project) for _ in range(WARM_RUNS)]
    print(f"B-LAT-1 pih {label}: cold {cold/1e6:.3f} ms, warm max {max(warm)/1e6:.3f} ms ({WARM_RUNS} runs)")
    if max(cold, *warm) > BUDGET_NS:
        raise AssertionError("B-LAT-1 exceeds 100 ms")


def main():
    if os.environ.get("PIH_SCENARIO_CONTAINER") != "1":
        sys.exit("Run history_pty_test.py in the offline disposable E2E container")
    pih, pty, *fixture = map(Path, sys.argv[1:])
    with tempfile.TemporaryDirectory(prefix="q2-") as temp:
        if fixture:
            bench(pih, pty, Path(temp), fixture[0])
        else:
            e2e(pih, pty, Path(temp))


if __name__ == "__main__":
    main()
