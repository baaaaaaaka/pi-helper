FROM golang:1.25.11-bookworm
RUN apt-get update && apt-get install -y --no-install-recommends \
    ncurses-term python3 strace tmux xz-utils \
    && rm -rf /var/lib/apt/lists/*
