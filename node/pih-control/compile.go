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

var option = " --import=data:text/javascript;base64," + base64.StdEncoding.EncodeToString([]byte(preload))

// Set enables early caching without changing the child's arguments.
func Set(cmd *exec.Cmd, pihCache, piEntry string) {
	cmd.Env = append(cmd.Environ(),
		"NODE_OPTIONS="+os.Getenv("NODE_OPTIONS")+option,
		"PIH_COMPILE_CACHE_ROOT="+Root(pihCache),
		"PIH_COMPILE_CACHE_PI="+piEntry)
}

// SetUser uses the platform cache directory when no cache root is configured.
func SetUser(cmd *exec.Cmd, piEntry string) {
	if dir, err := os.UserCacheDir(); err == nil && filepath.IsAbs(dir) {
		Set(cmd, filepath.Join(dir, "pih"), piEntry)
	}
}

// Root is the compile cache directory under the configured pih cache.
func Root(pihCache string) string { return filepath.Join(pihCache, "node-compile") }
