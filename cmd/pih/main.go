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
	args := os.Args[1:]
	handled, code := cli.StartInstalled(ctx, args)
	if !handled {
		code = cli.Execute(ctx, args, os.Stdin, os.Stdout, os.Stderr)
	}
	stop()
	os.Exit(code)
}
