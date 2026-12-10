"""Read `go test -list` output and print an exact -run pattern for one shard.

Shards are balanced by the recorded scenario durations (e2e/scenarios/durations.txt):
the longest recorded scenarios are placed first, each on the shard with the least work so
far. The cold-cache control runs a second time in shard 2, so that shard starts with its
cost. The plan depends only on the durations file, so a new scenario never moves existing
ones; a scenario without a recorded duration goes to the shard its name hashes to.
"""

import argparse
import hashlib
import pathlib
import re
import sys


SHARD_COUNT = 3
COLD_SHARD = 2
COLD_CONTROL = "TestR01_R02_R03_AnswerExactlyOnce"
MAX_PATTERN_BYTES = 64 * 1024
MAX_LISTING_BYTES = 1024 * 1024
DURATIONS = pathlib.Path(__file__).resolve().parents[2] / "e2e" / "scenarios" / "durations.txt"


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("index", type=int, choices=range(SHARD_COUNT))
    args = parser.parse_args()

    listing = sys.stdin.buffer.read(MAX_LISTING_BYTES + 1)
    if len(listing) > MAX_LISTING_BYTES:
        parser.error("scenario test listing is too large")
    names = {line for line in listing.decode().splitlines() if re.fullmatch(r"Test\w*", line)}
    plan = assign(durations())
    selected = sorted(name for name in names if plan.get(name, hash_shard(name)) == args.index)
    if not selected:
        parser.error(f"shard {args.index} selected no tests")
    pattern = "^(" + "|".join(selected) + ")$"
    if len(pattern.encode()) > MAX_PATTERN_BYTES:
        parser.error("scenario filter exceeds the command-line budget")
    print(pattern)


def durations():
    known = {}
    for line in DURATIONS.read_text().splitlines():
        if line.strip() and not line.startswith("#"):
            name, seconds = line.split()
            known[name] = float(seconds)
    return known


def assign(known):
    load = [0.0] * SHARD_COUNT
    shards = {}
    if COLD_CONTROL in known:
        shards[COLD_CONTROL] = COLD_SHARD
        load[COLD_SHARD] += 2 * known[COLD_CONTROL]
    for name in sorted(known, key=lambda n: (-known[n], n)):
        if name in shards:
            continue
        index = min(range(SHARD_COUNT), key=lambda i: (load[i], i))
        shards[name] = index
        load[index] += known[name]
    return shards


def hash_shard(name):
    digest = hashlib.sha256(name.encode()).digest()
    return int.from_bytes(digest[:4], "big") % SHARD_COUNT


if __name__ == "__main__":
    main()
