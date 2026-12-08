package engine

import "strings"

// Setup errors (F-TRN-16): a turn Pi never started because of the
// helper's own setup gets v0.1.20's "setup issue on my side" notice with
// its class (bridge.go infraLaunchFailureNotice,
// missingNodeRuntimeFailureNotice, codexConfigurationFailureNotice). Every
// notice says the request did not run and how to run it again; the helper
// never retries it by itself. The diagnostic is the error without internal
// ids or paths (userError).

// errLaunchPrefix is the agent's error for an app-server that could not be
// started by the backend.
const errLaunchPrefix = "Pi could not be started"

// setupClass names the class of a not-started turn's error ("" when it is
// not a setup error).
func setupClass(errText string) string {
	lower := strings.ToLower(errText)
	switch {
	case strings.Contains(lower, "‘node’: no such file or directory"),
		strings.Contains(lower, "'node': no such file or directory"),
		strings.Contains(lower, `"node": executable file not found`),
		strings.Contains(lower, "node: not found"),
		strings.Contains(lower, "node.exe is not recognized"):
		return "node"
	case strings.Contains(lower, "cloudconfigbundle"):
		return "config-route"
	case strings.HasPrefix(errText, errLaunchPrefix):
		return "launch"
	}
	return ""
}

// diagnostic is the admin diagnostic line of a setup notice.
func diagnostic(errText string) string {
	return catalogText("setuperr.diagnostic.diagnostic-for-the-admin", userError(errText))
}

// textNotStartedTurn is the notice of a turn Pi did not start.
func textNotStartedTurn(errText string) string {
	switch setupClass(errText) {
	case "node":
		return catalogText("setuperr.not-started-turn.codex-did-not-start-because-the", diagnostic(errText))
	case "config-route":
		return catalogText("setuperr.not-started-turn.codex-could-not-load-the-workspace", diagnostic(errText))
	case "launch":
		return textSetupIssue(errText)
	}
	return catalogText("setuperr.not-started-turn.codex-did-not-start-this-request", userError(errText))
}

// textSetupIssue is v0.1.20's infraLaunchFailureNotice.
func textSetupIssue(errText string) string {
	return catalogText("setuperr.setup-issue.i-couldn-t-start-codex-due", diagnostic(errText))
}

// textFailedTurn is the notice of a turn that failed in Pi. A setup
// class (an app-server that exited before the turn began) reads as one.
func textFailedTurn(errText string) string {
	if c := setupClass(errText); c == "node" || c == "config-route" {
		return textNotStartedTurn(errText)
	}
	return catalogText("setuperr.failed-turn.codex-reported-an-error-and-the", userError(errText))
}
