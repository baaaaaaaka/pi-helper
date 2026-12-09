package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/baaaaaaaka/pi-helper/internal/core/exchange"
)

func TestUpgradeRC3AbsoluteMailboxTarget(t *testing.T) {
	dir := t.TempDir()
	inbox := hostInbox{pool: &hostPool{cfg: Config{AgentDir: dir}}}
	root := inbox.pool.cfg.SessionsDir()
	path := filepath.Join(root, "old.jsonl")
	testOK(t, os.Mkdir(root, 0700))
	testOK(t, os.WriteFile(path, nil, 0600))
	canonical, err := filepath.EvalSymlinks(path)
	testOK(t, err)

	id, err := inbox.target(exchange.HostRequest{SessionPath: canonical, SessionID: "old"})
	if err != nil || id.Path != canonical || id.HeaderID != "old" {
		t.Fatalf("old mailbox target: %+v, %v", id, err)
	}
	other := filepath.Join(filepath.Dir(filepath.Dir(canonical)), "outside.jsonl")
	if _, err := inbox.target(exchange.HostRequest{SessionPath: other, SessionID: "old"}); err == nil {
		t.Fatal("an absolute request escaped the sessions directory")
	}
}
