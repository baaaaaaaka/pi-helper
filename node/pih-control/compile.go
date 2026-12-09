// Package nodecache configures the compile cache for pih-owned Node commands.
package nodecache

import (
	_ "embed"
	"encoding/base64"
	"os"
	"os/exec"
	"path/filepath"
)

// PiGCFlag limits idle compaction. The host and other Pi commands must also
// use the same V8 flags to share the bytecode they compile.
const PiGCFlag = "--memory-reducer-gc-count=1"

//go:embed src/compile-cache.mjs
var preload string

const proxyWarningOption = " --disable-warning=UNDICI-EHPA"

var (
	option   = " --import=data:text/javascript;base64," + base64.StdEncoding.EncodeToString([]byte(preload))
	piOption = proxyWarningOption + option
)

// Set enables early caching without changing the child's arguments.
func Set(cmd *exec.Cmd, pihCache, piEntry string) {
	set(cmd, Root(pihCache), piEntry)
}

func set(cmd *exec.Cmd, cacheDir, piEntry string) {
	flags := option
	if piEntry != "" {
		flags = piOption
	}
	cmd.Env = append(cmd.Environ(),
		"NODE_OPTIONS="+os.Getenv("NODE_OPTIONS")+flags,
		"PIH_COMPILE_CACHE_ROOT="+cacheDir,
		"PIH_COMPILE_CACHE_PI="+piEntry)
}

// SetUser uses the platform cache directory when no cache root is configured.
func SetUser(cmd *exec.Cmd, piEntry string) {
	if dir, err := os.UserCacheDir(); err == nil && filepath.IsAbs(dir) {
		Set(cmd, filepath.Join(dir, "pih"), piEntry)
		return
	}
	if piEntry != "" {
		set(cmd, "", piEntry)
	}
}

// Root is the compile cache directory under the configured pih cache.
func Root(pihCache string) string { return filepath.Join(pihCache, "node-compile") }
