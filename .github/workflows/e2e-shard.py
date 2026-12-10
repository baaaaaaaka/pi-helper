"""Read `go test -list` output and print an exact -run pattern for one shard."""

import argparse
import hashlib
import re
import sys


SHARD_COUNT = 3
MAX_PATTERN_BYTES = 64 * 1024
MAX_LISTING_BYTES = 1024 * 1024


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("index", type=int, choices=range(SHARD_COUNT))
    args = parser.parse_args()

    listing = sys.stdin.buffer.read(MAX_LISTING_BYTES + 1)
    if len(listing) > MAX_LISTING_BYTES:
        parser.error("scenario test listing is too large")
    names = {line for line in listing.decode().splitlines() if re.fullmatch(r"Test\w*", line)}
    selected = [name for name in sorted(names) if shard_of(name) == args.index]
    if not selected:
        parser.error(f"shard {args.index} selected no tests")
    pattern = "^(" + "|".join(selected) + ")$"
    if len(pattern.encode()) > MAX_PATTERN_BYTES:
        parser.error("scenario filter exceeds the command-line budget")
    print(pattern)


def shard_of(name):
    digest = hashlib.sha256(name.encode()).digest()
    return int.from_bytes(digest[:4], "big") % SHARD_COUNT


if __name__ == "__main__":
    main()
