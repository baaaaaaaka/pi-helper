//go:build unix

package app

import (
	"os"
	"os/signal"
	"syscall"
)

func stackSignals() (<-chan os.Signal, func()) {
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGUSR1)
	return signals, func() { signal.Stop(signals) }
}
