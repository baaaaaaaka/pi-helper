//go:build !unix

package app

import "os"

func stackSignals() (<-chan os.Signal, func()) { return nil, func() {} }
