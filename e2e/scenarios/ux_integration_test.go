package scenarios

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"
)

type uxIntegration struct {
	file, test string
	items      []string
}

// These black-box cases already run in their owning packages. Keep a single
// test for each fixture so the UX inventory does not duplicate it in Teams.
func integrationClaims(t *testing.T) map[string][]string {
	t.Helper()
	refs := [...]uxIntegration{
		{"internal/cli/root_command_test.go", "TestCommandExitAndOutput", []string{"A1", "B7", "G5", "J1"}},
		{"internal/update/pi/node_test.go", "TestPrivateNodeFallback", []string{"B2"}},
		{"internal/setup/setup_linux_test.go", "TestFirstRunTerminal", []string{"B4", "R6", "R10"}},
		{"internal/provider/manager_test.go", "TestP115InstallAndSecretGuard", []string{"B5", "R1"}},
		{"node/pi-launcher/test/trust.test.ts", "P1-9 global bridge trusts undecided projects and honors a saved parent denial", []string{"B6"}},
		{"internal/proxy/localproxy/http_proxy_integration_test.go", "TestHTTPProxy_CONNECT_GoesThroughSOCKS", []string{"D1", "附录A/代理"}},
		{"internal/proxy/localproxy/routes_test.go", "TestCONNECTRoutesUseSOCKSOrDirectWithoutFallback", []string{"D3"}},
		{"internal/tui/tui_4_test.go", "TestHandleKeyCtrlNStartsNewSessionInProject", []string{"E2"}},
		{"internal/history/history_test.go", "TestCatalogRecoveryAndIdentity", []string{"E3"}},
		{"e2e/vtclient/host_test.go", "TestHostShellSurvivesDisconnect", []string{"E4"}},
		{"internal/tui/history_test.go", "TestStatusMarksOnNarrowScreen", []string{"E5", "R5"}},
		{"node/pi-launcher/test/attach.test.ts", "an actual pih-host lease redirects to the configured pih open command", []string{"E7"}},
		{"e2e/vtclient/host_test.go", "TestHostAttachResizeReplaceSuspendAndReconnect", []string{"F2", "F3", "R8"}},
		{"internal/core/engine/questions_test.go", "TestQuestionFormattingAndOperations", []string{"附录A/Questions"}},
		{"internal/update/self/runtime_linux_test.go", "TestUpgradeAndRollbackWhileOldProcessRuns", []string{"I1"}},
		{"internal/update/pi/upgrade_test.go", "TestTwoUpgradesAndCollectAfterRelease", []string{"I2"}},
		{"internal/local/hostctl/controller_test.go", "TestPoolWarmReap", []string{"R4"}},
		{"internal/tui/tui_3_test.go", "TestSelectSessionInitialLoadDoesNotBlockScreenInit", []string{"附录A/历史 TUI"}},
	}
	claims := make(map[string][]string)
	for _, r := range refs {
		if !integrationExists(t, r) {
			t.Errorf("UX mapping points to missing scenario %q in %s", r.test, r.file)
			continue
		}
		for _, item := range r.items {
			claims[item] = append(claims[item], r.test)
		}
	}
	return claims
}

func integrationExists(t *testing.T, ref uxIntegration) bool {
	t.Helper()
	src, err := readDocument("../../" + ref.file)
	testOK(t, err)
	if strings.HasSuffix(ref.file, ".test.ts") {
		return strings.Contains(src, "test(\""+ref.test+"\",")
	}
	file, err := parser.ParseFile(token.NewFileSet(), ref.file, src, 0)
	testOK(t, err)
	for _, d := range file.Decls {
		if decl, ok := d.(*ast.FuncDecl); ok && decl.Recv == nil && decl.Name.Name == ref.test {
			return true
		}
	}
	return false
}
