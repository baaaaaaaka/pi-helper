// Command pih is the pi-helper CLI, daemon and TUI entry point.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/baaaaaaaka/pi-helper/internal/cli"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := cli.RunMain(ctx, os.Args[1:])
	stop()
	os.Exit(code)
}
