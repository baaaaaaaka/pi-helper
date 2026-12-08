"""Measure cache-to-frame startup in a Unix PTY using the compiled Go test."""

import errno
import fcntl
import os
import pty
import select
import struct
import subprocess
import sys
import termios
import time

BUDGET_NS = 100_000_000
TIMEOUT = 5
WARM_RUNS = 10


def first_frame(binary):
    with_pty, terminal = pty.openpty()
    try:
        fcntl.ioctl(terminal, termios.TIOCSWINSZ, struct.pack("HHHH", 24, 100, 0, 0))
        start = time.perf_counter_ns()
        with subprocess.Popen(
            [binary, "-test.run=^TestPTYFirstFrame$"], stdin=terminal,
            stdout=terminal, stderr=terminal,
            env=dict(os.environ, TERM="xterm-256color"),
            start_new_session=True,
            preexec_fn=lambda: fcntl.ioctl(0, termios.TIOCSCTTY, 0),
        ) as child:
            try:
                os.close(terminal)
                terminal = None
                first = read_frame(with_pty, start)
                if child.wait(timeout=TIMEOUT) != 0:
                    raise RuntimeError("PTY test failed")
                return first
            finally:
                if child.poll() is None:
                    child.kill()
    finally:
        os.close(with_pty)
        if terminal is not None:
            os.close(terminal)


def read_frame(fd, start):
    chunks = bytearray()
    for _ in range(128):
        if not select.select([fd], [], [], TIMEOUT)[0]:
            raise RuntimeError("PTY test produced no complete frame")
        try:
            chunks.extend(os.read(fd, 65536))
        except OSError as error:
            if error.errno != errno.EIO:
                raise
            break
        # The permanent legend is the last row written on the first Show.
        if b"[?] Help" in chunks and b"[current]" in chunks and b"(New Session)" in chunks:
            return time.perf_counter_ns() - start
    raise RuntimeError(f"cached PTY frame missing: {bytes(chunks[-512:])!r}")


def main():
    binary, fixture = sys.argv[1:]
    os.environ["PIH_TEST_L_INDEX"] = os.path.abspath(fixture)
    cache = os.path.join(fixture, "cache.sqlite")
    # Drop this file's cached pages only. The test uses a disposable fixture.
    with open(cache, "rb") as db:
        os.posix_fadvise(db.fileno(), 0, 0, os.POSIX_FADV_DONTNEED)
    cold = first_frame(binary)
    warm = [first_frame(binary) for _ in range(WARM_RUNS)]
    print(f"B-LAT-1 cache cold={cold/1e6:.3f} ms warm max={max(warm)/1e6:.3f} ms ({WARM_RUNS} runs)")
    return int(max([cold, *warm]) > BUDGET_NS)


if __name__ == "__main__":
    sys.exit(main())
