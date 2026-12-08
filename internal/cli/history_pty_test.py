"""Q2 real-binary history tests. Run inside the offline E2E container."""

import contextlib
import json
import os
from pathlib import Path
import select
import subprocess
import sys
import tempfile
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
LEGEND = (b"[?]", b"Help", ESC + b"[32m" + "●".encode(), ESC + b"[90m" + "○".encode())
SYNC_BEGIN = ESC + b"[?2026h"
SYNC_END = ESC + b"[?2026l"


class Output:
    def __init__(self, stream):
        self.stream = stream
        self.pending = b""

    def until(self, *markers):
        deadline = time.monotonic() + TIMEOUT
        while not all(marker in self.pending for marker in markers):
            if len(self.pending) >= MAX_OUTPUT:
                raise AssertionError("terminal output limit")
            ready, _, _ = select.select([self.stream], [], [], max(0, deadline - time.monotonic()))
            chunk = os.read(self.stream.fileno(), 65536) if ready else b""
            if not chunk:
                raise AssertionError(f"missing {markers!r}: {self.pending[-4096:]!r}")
            self.pending += chunk
        end = max(self.pending.index(marker) + len(marker) for marker in markers)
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


def session_fixture(agent, project):
    sessions = agent / "sessions"
    sessions.mkdir()
    ts = "2026-07-24T00:00:00.000Z"
    records = [
        {"type": "session", "version": 3, "id": "11111111-2222-4444-8888-555555555555",
         "timestamp": ts, "cwd": str(project)},
        {"type": "message", "id": "aaaabbbb", "parentId": None, "timestamp": ts,
         "message": {"role": "user", "content": [{"type": "text", "text": TRANSCRIPT.decode()}],
                     "timestamp": 1784851200000}},
        {"type": "session_info", "id": "bbbbcccc", "parentId": "aaaabbbb", "timestamp": ts,
         "name": TITLE.decode()},
    ]
    (sessions / "history.jsonl").write_text("".join(json.dumps(record) + "\n" for record in records))


def prewarm(pih, env, project):
    subprocess.run([pih, "history", "list"], cwd=project, env=env,
                   stdout=subprocess.DEVNULL, timeout=TIMEOUT, check=True)


def choose_existing(proc):
    send(proc, ESC + b"[C" + ESC + b"[B" + b"\r")


def first_history_frame(output, *markers):
    output.until(SYNC_BEGIN)
    frame = output.until(SYNC_END)
    for marker in (*markers, *LEGEND):
        if marker not in frame:
            raise AssertionError(f"first cached frame missing {marker!r}: {frame[-2048:]!r}")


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
    with cache.open("rb") as db:
        os.posix_fadvise(db.fileno(), 0, 0, os.POSIX_FADV_DONTNEED)
    project = Path("/bench/index/00")
    project.mkdir(parents=True, exist_ok=True)
    cold = measure_frame(pih, pty, env, project)
    warm = [measure_frame(pih, pty, env, project) for _ in range(WARM_RUNS)]
    print(f"B-LAT-1 pih: cold {cold/1e6:.3f} ms, warm max {max(warm)/1e6:.3f} ms ({WARM_RUNS} runs)")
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
