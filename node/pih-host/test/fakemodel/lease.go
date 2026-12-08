package main

import (
	"errors"
	"os"
	"strings"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/lease"
	"github.com/baaaaaaaka/pi-helper/internal/core/sessionlease"
)

func lockCommand(q command, held map[string]*sessionlease.Holder) map[string]bool {
	if q.Op == "unlease" {
		err := held[q.Key].Release()
		if err != nil {
			panic(err)
		}
		delete(held, q.Key)
		return map[string]bool{"released": true}
	}
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		panic(err)
	}
	manager, err := sessionlease.New(q.Root, lease.Local("pih-test", strings.TrimSpace(string(boot))), time.Now)
	if err != nil {
		panic(err)
	}
	holder, err := manager.Acquire(q.Key)
	if errors.Is(err, sessionlease.ErrBusy) {
		return map[string]bool{"held": false}
	}
	if err != nil {
		panic(err)
	}
	held[q.Key] = holder
	return map[string]bool{"held": true}
}
