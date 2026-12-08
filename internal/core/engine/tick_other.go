//go:build !linux

package engine

import "time"

func threadCPU() (int, time.Duration) { return 0, -1 }
