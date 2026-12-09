//go:build !windows

package cli

import "syscall"

// A regular file can be replaced with a FIFO before open.
const teamsOpenNonblock = syscall.O_NONBLOCK
