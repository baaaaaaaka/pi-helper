//go:build windows

package sessionlease_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/baaaaaaaka/pi-helper/internal/core/lease"
	"golang.org/x/mod/semver"
	"golang.org/x/sys/windows/registry"
)

func TestS2EWindowsNodeLeaseUsesNativeProcessIdentity(t *testing.T) {
	t.Setenv(lease.MachineKindEnv, "interactive")
	dir := t.TempDir()
	node, sources := windowsNode(t)
	const script = `import { join } from "node:path";
import { pathToFileURL } from "node:url";
const [root, sources, key, goPID] = process.argv.slice(1);
const load = (file) => import(pathToFileURL(join(sources, file)).href);
const { processIdentity } = await load("identity.ts");
const { createSessionLeases } = await load("session-lease.ts");
const identity = processIdentity("fixture", process.pid);
createSessionLeases(root, { ...identity, now: () => 1800000000000, nonce: () => "node" }).acquire("id", key);
console.log(JSON.stringify(processIdentity("fixture", Number(goPID)).owner));`
	cmd := exec.CommandContext(t.Context(), node, "--input-type=module", "-e", script, dir, sources, sessionID, strconv.Itoa(os.Getpid()))
	output, err := cmd.Output()
	if err != nil {
		t.Fatalf("native lease writer: %v", err)
	}
	var nodeView lease.Ident
	if err := json.Unmarshal(output, &nodeView); err != nil {
		t.Fatal(err)
	}
	self := lease.Local("fixture", windowsBoot(t))
	if self.Start == "" || self != nodeView {
		t.Fatalf("different Go process identity: Go=%+v Node=%+v", self, nodeView)
	}
	local := manager(t, dir, self, fixedClock)
	old := inspect(t, local, sessionID)
	if old.Owner.Start == "" || old.Owner.Boot != self.Boot || !local.WriterGone(old) {
		t.Fatalf("exited Node writer was not identified: %+v", old)
	}
	mustRelease(t, acquire(t, local, sessionID))
}

func windowsNode(t *testing.T) (string, string) {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("native Node is unavailable")
	}
	version, err := exec.CommandContext(t.Context(), node, "--version").Output()
	if err != nil || semver.Compare(strings.TrimSpace(string(version)), "v22.19.0") < 0 {
		t.Skip("native Node 22.19 or later is required")
	}
	sources := os.Getenv("PIH_TEST_NODE_CONTROL_DIR")
	if sources == "" {
		sources, err = filepath.Abs("../../../node/pih-control/src")
		if err != nil {
			t.Fatal(err)
		}
	}
	return node, sources
}

func windowsBoot(t *testing.T) string {
	t.Helper()
	k, err := registry.OpenKey(registry.LOCAL_MACHINE,
		`SYSTEM\CurrentControlSet\Control\Session Manager\Memory Management\PrefetchParameters`, registry.QUERY_VALUE)
	if err != nil {
		t.Skipf("Windows boot counter is unavailable: %v", err)
	}
	defer k.Close()
	n, _, err := k.GetIntegerValue("BootId")
	if err != nil {
		t.Skipf("Windows boot counter is unavailable: %v", err)
	}
	return "win-boot-" + strconv.FormatUint(n, 10)
}
