package scenarios

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
	"github.com/baaaaaaaka/pi-helper/e2e/vtclient"
)

const managedTestVersion = "1.8.0"

// cxp lifecycle/codex_managed_test.go
func TestTeamsRunsManagedPi(t *testing.T) {
	harness.Parallel(t)
	external := t.TempDir()
	s := newScenario(t, "lifecycle", "CODEX-MANAGED", harness.Options{
		Guarantees: []string{"R-24", "UX:B3"},
		Title:      "without --codex-path the helper runs the CXP-managed Codex, not an older `codex` first on PATH: answered, no too-old notice",
		Budget:     90 * time.Second,
		NoStart:    true,
		UserEnv:    map[string]string{"PATH": external + string(os.PathListSeparator) + os.Getenv("PATH")},
	})
	modelCount(s, 2)
	bin := filepath.Join(external, "pi")
	const initial = "#!/bin/sh\nprintf 'older external Pi\\n'\nexit 44\n"
	testOK(t, os.WriteFile(bin, []byte(initial), 0o700))
	marker := filepath.Join(s.Env.Root, "managed-load")
	installManagedPiFixture(s, marker)
	s.StartSUT()
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "managed")
	for i, prefix := range [...]string{"First request ", "Second request "} {
		token := s.Token(fmt.Sprintf("managed%d", i+1))
		answer := "Answered by the managed Codex " + token
		enqueue(s, fakemodel.Text(answer))
		post(s, work.ID, prefix+token)
		checkModelPrompt(s, i+1, token)
		awaitMessage(s, work.ID, answer)
		awaitMessage(s, control.ID, token)
		s.Check("managed Pi answered the request once", countIn(s, work.ID, answer) == 1, "one final", fmt.Sprint(s.Transcript(work.ID, 8)))
	}
	load, err := readDocument(marker)
	testOK(t, err)
	contents, err := readDocument(bin)
	testOK(t, err)
	s.Check("on-disk managed runtime was loaded and external Pi was untouched", strings.Contains(load, managedTestVersion) && contents == initial,
		"managed runtime loaded; external executable unchanged", load)
	s.Check("no update notice during managed work", countIn(s, work.ID, "needs an update") == 0 &&
		countIn(s, control.ID, "Pi CLI upgrade") == 0, "0 upgrade notices", fmt.Sprint(s.Transcript(control.ID, 6)))
}

func installManagedPiFixture(s *scenario, marker string) {
	realPi := s.Opts.UserEnv["PIH_PI_ENTRY"]
	s.Opts.UserEnv["PIH_PI_ENTRY"] = ""
	stageManagedPiFixture(s, realPi, managedTestVersion, marker)
	root := filepath.Join(filepath.Dir(s.Env.Vars["PIH_CONFIG"]), "pi")
	testOK(s.T, os.WriteFile(filepath.Join(root, "current"), []byte(managedTestVersion+"\n"), 0o600))
}

func stageManagedPiFixture(s *scenario, realPi, tag, marker string) {
	t := s.T
	root := filepath.Join(filepath.Dir(s.Env.Vars["PIH_CONFIG"]), "pi")
	version := filepath.Join(root, "versions", tag)
	pkg := filepath.Join(version, "node_modules", "@earendil-works", "pi-coding-agent")
	dist := filepath.Join(pkg, "dist")
	testOK(t, os.MkdirAll(filepath.Join(dist, "bundle"), 0o700))
	testOK(t, os.WriteFile(filepath.Join(version, ".ready"), nil, 0o600))
	testOK(t, os.WriteFile(filepath.Join(pkg, "package.json"), []byte(`{"type":"module"}`), 0o600))
	cli := fmt.Sprintf("import %q;\n", filepath.Join(filepath.Dir(realPi), "bundle", "cli.js"))
	testOK(t, os.WriteFile(filepath.Join(dist, "bundle", "cli.js"), []byte(cli), 0o600))
	module := fmt.Sprintf("import {appendFileSync} from 'node:fs';\nappendFileSync(%q, %q);\nexport * from %q;\n",
		marker, tag+"\n", realPi)
	testOK(t, os.WriteFile(filepath.Join(dist, "index.js"), []byte(module), 0o600))
}

// cxp lifecycle/codex_update_test.go
func TestPiUpdateCommandAndManualRetry(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "lifecycle", "CODEX-UPGRADE", harness.Options{
		Guarantees: []string{"F-SVC-12", "UX:G1"},
		Title:      "Codex rejects a request as too old: one notice, no automatic retry, `helper retry last` answers; `codex update now` with --codex-path is refused with the reason",
		Budget:     120 * time.Second,
	})
	modelCount(s, 2)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "tooold")
	token := s.Token("tooold")
	answer := "Answered after the update " + token
	const diagnostic = "The 'gpt-9' model requires a newer version of Pi. Please upgrade to the latest app or CLI and try again."
	testOK(t, s.Model.Enqueue(fakemodel.Reply{Status: 400, Error: diagnostic}))
	post(s, work.ID, "Use the newest model "+token)
	checkModelPrompt(s, 1, token)
	notice := awaitReply(s, work.ID, "Pi CLI needs an update")
	s.Check("too-old diagnostic gives the reason and manual retry", strings.Contains(notice, "requires a newer version of Pi") &&
		strings.Contains(notice, "helper retry last") && countPrompts(s, token) == 1, "one call, reason and retry command", notice)
	enqueue(s, fakemodel.Text(answer))
	expectCommand(s, work.ID, "helper retry last", "again as", token)
	checkModelPrompt(s, 2, token)
	awaitMessage(s, work.ID, answer)
	awaitMessage(s, control.ID, token)
	s.Check("manual retry answers once", countIn(s, work.ID, answer) == 1, "1", fmt.Sprint(countIn(s, work.ID, answer)))
	expectCommand(s, control.ID, "pi update now", "Pi CLI update", "not available")
	expectCommand(s, control.ID, "pi update", "Pi CLI update", "waits for active Pi work", "pi update now")
}

func TestPiSelfUpdateUsesManagedUpgrade(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "local", "PI-UPDATE-ENTRYPOINTS", harness.Options{
		Guarantees: []string{"UX:E8", "UX:R7"},
		Title:      "Pi and pih update through the same managed runtime",
		NoStart:    true,
		Budget:     60 * time.Second,
		Golden:     harness.GoldenOptions{Skip: "Pi update entry points have no Codex equivalent"},
	})
	installManagedPiFixture(s, filepath.Join(s.Env.Root, "managed-load"))
	out, code := s.RunCLI(commandLimit, "--upgrade-pi", managedTestVersion)
	s.Check("the explicit pih command selects the installed managed version", code == 0 &&
		strings.Contains(out, "Pi upgraded: "+managedTestVersion), managedTestVersion, out)

	settings := readSettings(t, filepath.Join(s.Env.PiHome, "settings.json"))
	argv, ok := settings["selfUpdateCommand"].([]any)
	s.Check("Pi's native update action delegates to the pih installer", ok && len(argv) == 3 &&
		argv[0] == "pih" && argv[1] == "--upgrade-pi" && argv[2] == "{version}",
		"pih --upgrade-pi {version}", fmt.Sprint(argv))
}

func TestPiUpgradeKeepsOpenTerminalAndStartsNewVersion(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "local", "PI-UPGRADE-LIVE", harness.Options{
		Guarantees: []string{"UX:R7"}, Title: "an existing Pi terminal survives activation and a new host selects the new version",
		NoStart: true, Budget: 90 * time.Second,
		Golden: harness.GoldenOptions{Skip: "Pi version activation has no Codex equivalent"},
	})
	modelCount(s, 1)
	const next = "1.8.1"
	entry := s.Opts.UserEnv["PIH_PI_ENTRY"]
	firstMarker := filepath.Join(s.Env.Root, "first-version")
	nextMarker := filepath.Join(s.Env.Root, "next-version")
	installManagedPiFixture(s, firstMarker)
	stageManagedPiFixture(s, entry, next, nextMarker)
	s.StartSUT()
	readyControlChat(s)
	old := attachTerminal(s, "history-new:"+s.Env.WorkDir(t, "before-upgrade"))
	msg, code := s.RunCLI(commandLimit, "--upgrade-pi", next)
	if code != 0 {
		t.Fatalf("activate Pi %s: %s", next, msg)
	}
	const draft = "draft on the old terminal"
	old.input(s, draft)
	old.awaitFrame(s, func(frame vtclient.Snapshot) bool {
		return strings.Contains(strings.Join(frame.Lines, "\n"), draft)
	})
	const answer = "The old Pi host finished working after activation"
	enqueue(s, fakemodel.Text(answer))
	old.input(s, "\r")
	checkModelPrompt(s, 1, draft)
	old.awaitFrame(s, func(frame vtclient.Snapshot) bool {
		return strings.Contains(strings.Join(frame.Lines, "\n"), answer)
	})
	attachTerminal(s, "history-new:"+s.Env.WorkDir(t, "after-upgrade"))
	before, err := readDocument(firstMarker)
	testOK(t, err)
	after, err := readDocument(nextMarker)
	testOK(t, err)
	s.Check("the two hosts use their respective Pi versions", strings.TrimSpace(before) == managedTestVersion &&
		strings.TrimSpace(after) == next, managedTestVersion+" then "+next, before+after)
}
