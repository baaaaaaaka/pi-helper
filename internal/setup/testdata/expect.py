"""Drive the built pih and its installed Pi SDK in an offline Linux container."""

import errno
import http.server
import json
import os
import pathlib
import pty
import re
import subprocess
import tempfile
import threading
import urllib.request

MAX_OUTPUT = 1 << 20


class Terminal:
    def __init__(self, binary, args, env):
        self.output = bytearray()
        self.pid, self.fd = pty.fork()
        if self.pid == 0:
            os.execve(binary, [binary, *args], env)

    def expect(self, text, reply):
        token = text.encode()
        start = max(0, len(self.output) - len(token) + 1)
        for _ in range(MAX_OUTPUT):
            if not self.read():
                break
            if token in self.output[start:]:
                answer = reply(self.output.decode()) if callable(reply) else reply
                os.write(self.fd, (answer + "\n").encode())
                return
        raise AssertionError((text, self.output.decode()))

    def read(self):
        try:
            block = os.read(self.fd, 4096)
        except OSError as error:
            if error.errno != errno.EIO:
                raise
            block = b""
        self.output.extend(block)
        assert len(self.output) <= MAX_OUTPUT
        return bool(block)

    def finish(self, code):
        while self.read():
            pass
        os.close(self.fd)
        _, status = os.waitpid(self.pid, 0)
        transcript = self.output.decode()
        assert os.waitstatus_to_exitcode(status) == code, transcript
        return transcript


def with_home(root):
    return dict(os.environ, HOME=str(root), XDG_CONFIG_HOME=str(root / "config"),
                PI_CODING_AGENT_DIR=str(root / "agent"), PI_OFFLINE="1")


def run_existing_credentials(binary, home):
    env = with_home(home)
    env["OPENAI_API_KEY"] = "fixture-key"
    terminal = Terminal(binary, ["setup"], env)
    terminal.expect("Use SSH proxy for Pi? (y/n) [n]: ", "n")
    terminal.expect("Choose a default model [1]: ", "0")
    transcript = terminal.finish(0)
    assert "Pi credentials" not in transcript
    assert "Apply recommended configuration" not in transcript
    terminal = Terminal(binary, ["teams", "setup"], env)
    terminal.expect("Choose a default model [1]: ", "1")
    terminal.expect("Choose a reasoning effort [", "")
    transcript = terminal.finish(0)
    assert "Teams setup checklist" in transcript
    saved = json.loads((home / "agent/settings.json").read_text())
    assert saved["defaultProvider"] == "openai"
    assert saved["defaultModel"] and saved["defaultThinkingLevel"]
    terminal = Terminal(binary, ["teams", "setup"], env)
    assert "Choose a default model" not in terminal.finish(0)
    print("PASS real Pi credentials, skip and Teams defaults", flush=True)


def run_native_login(binary, home):
    terminal = Terminal(binary, ["setup"], with_home(home))
    terminal.expect("Use SSH proxy for Pi? (y/n) [n]: ", "n")
    terminal.expect("Choose how to configure Pi credentials [1]: ", "1")
    terminal.expect("Choose a provider [1]: ",
                    lambda text: re.search(r" (\d+)\) OpenAI API key \(openai\)", text)[1])
    terminal.expect("Enter OpenAI API key: ", "fixture-key")
    terminal.expect("Choose a default model [1]: ", "0")
    transcript = terminal.finish(0)
    assert "Saved API key for OpenAI" in transcript and "ready" in transcript
    print("PASS real Pi auth login and auth check", flush=True)


class Package(http.server.BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def send_json(self, data):
        encoded = json.dumps(data).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(encoded)))
        self.end_headers()
        self.wfile.write(encoded)

    def do_GET(self):
        url = f"http://127.0.0.1:{self.server.server_port}"
        if self.path == "/models":
            assert self.headers["Authorization"] == "Bearer fixture-key"
            self.send_json({"object": "list", "data": []})
            return
        assert self.path in ("/manifest.json", "/missing-import.json")
        assert "Authorization" not in self.headers
        secret = {"name": "fixture-key", "hint": "Enter fixture key"}
        if self.path == "/missing-import.json":
            secret["import"] = {"file": "/fixture-missing.key"}
        self.send_json({
            "schemaVersion": 1, "id": "fixture", "version": "1", "name": "Fixture",
            "api": "openai-completions", "baseUrl": url, "origins": [url],
            "secret": secret,
            "models": [{
                "id": "chat", "name": "Fixture Chat", "reasoning": False,
                "contextWindow": 4096, "maxTokens": 64, "input": ["text"],
                "cost": {"input": 0, "output": 0, "cacheRead": 0, "cacheWrite": 0},
            }],
            "recommended": ["chat"], "defaultModel": "chat", "defaultThinkingLevel": "off",
            "probe": {"list": url + "/models", "generate": ["chat"]},
        })

    def do_POST(self):
        assert self.path == "/chat/completions"
        assert self.headers["Authorization"] == "Bearer fixture-key"
        size = min(int(self.headers["Content-Length"]), 8192)
        assert json.loads(self.rfile.read(size))["stream"]
        chunk = json.dumps({"id": "fixture-response", "object": "chat.completion.chunk",
                            "created": 1, "model": "chat",
                            "choices": [{"index": 0, "delta": {"content": "OK"}, "finish_reason": "stop"}]})
        payload = f"data: {chunk}\n\ndata: [DONE]\n\n".encode()
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.send_header("Content-Length", str(len(payload)))
        self.end_headers()
        self.wfile.write(payload)


def run_provider(binary, home, url, decision, bad_address=None):
    terminal = Terminal(binary, ["setup"], with_home(home))
    terminal.expect("Use SSH proxy for Pi? (y/n) [n]: ", "n")
    terminal.expect("Choose how to configure Pi credentials [1]: ", "2")
    if bad_address is not None:
        terminal.expect("Provider package address: ", bad_address)
    terminal.expect("Provider package address: ", url)
    terminal.expect("Approve these addresses? (y/n) [n]: ", decision)
    if decision == "n":
        assert "provider package approval declined" in terminal.finish(1)
        assert not (home / "agent/models.json").exists()
        print("PASS provider origin declined", flush=True)
        return
    terminal.expect("API key: ", "fixture-key")
    terminal.expect("Choose a default model [1]: ", "1")
    terminal.expect("Choose a reasoning effort [off]: ", "")
    transcript = terminal.finish(0)
    assert "Installed provider fixture" in transcript and "(recommended)" in transcript
    if bad_address is not None:
        assert "Could not add provider package" in transcript
    assert "API key: fixture-key" not in transcript
    key = subprocess.check_output([binary, "secret", "get", "fixture-key"], env=with_home(home), text=True)
    assert key == "fixture-key\n"
    if url.endswith("/missing-import.json"):
        assert "Could not import the provider key" in transcript
        print("PASS provider key import failure and terminal fallback", flush=True)
    else:
        print("PASS provider approval, hidden input, probe, publication and defaults", flush=True)


def run_local_provider(binary, root, url):
    manifest = root / "fixture #1.json"
    with urllib.request.urlopen(url) as response:
        manifest.write_bytes(response.read(MAX_OUTPUT))
    missing = str(root / "missing.json")
    run_provider(binary, root / "local", str(manifest), "y", bad_address=missing)
    run_provider(binary, root / "file-url", manifest.as_uri(), "y", bad_address="https://")
    print("PASS local path and file URL after invalid address", flush=True)


if __name__ == "__main__":
    import sys
    binary, alias = sys.argv[1:3]
    with tempfile.TemporaryDirectory() as scratch:
        root = pathlib.Path(scratch)
        assert subprocess.check_output([binary, "--version"]) == subprocess.check_output([alias, "--version"])
        failure = subprocess.run([alias, "app"], env=with_home(root), capture_output=True, check=False)
        assert failure.returncode == 1 and b"unknown command" in failure.stderr
        print("PASS pih and pi-helper entry points", flush=True)
        exited = subprocess.run([alias, "run", "--", "sh", "-c", "exit 17"],
                                env=with_home(root), capture_output=True, check=False)
        assert exited.returncode == 17, exited.stderr
        run_existing_credentials(binary, root / "existing")
        run_native_login(binary, root / "native")
        with http.server.HTTPServer(("127.0.0.1", 0), Package) as server:
            threading.Thread(target=server.serve_forever, daemon=True).start()
            url = f"http://127.0.0.1:{server.server_port}/manifest.json"
            run_provider(binary, root / "declined", url, "n")
            run_provider(binary, root / "approved", url, "y")
            run_provider(binary, root / "import", url.replace("manifest.json", "missing-import.json"), "y")
            run_local_provider(binary, root, url)
            server.shutdown()
