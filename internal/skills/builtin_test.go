package skills

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func TestInstallBuiltinsPublishesPihSkill(t *testing.T) {
	mgr := newBuiltinTestManager(t)

	results, err := mgr.InstallBuiltins(context.Background(), BuiltinInstallOptions{Name: BuiltinPihSkillName})
	if err != nil {
		t.Fatalf("InstallBuiltins: %v", err)
	}
	if len(results) != 1 || len(results[0].Installed) != 1 {
		t.Fatalf("results = %#v, want one installed skill", results)
	}
	installed := results[0].Installed[0]
	if installed.Name != BuiltinPihSkillName || installed.ExportName != BuiltinPihSkillName {
		t.Fatalf("installed skill = %#v", installed)
	}
	if _, err := os.Stat(filepath.Join(installed.TargetPath, "SKILL.md")); err != nil {
		t.Fatalf("installed SKILL.md missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(installed.TargetPath, "references", "commands.md")); err != nil {
		t.Fatalf("installed command reference missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(installed.TargetPath, "references", "delegation.md")); err != nil {
		t.Fatalf("installed delegation reference missing: %v", err)
	}
	manifest, ok, err := readExportManifest(filepath.Join(installed.TargetPath, manifestFilename))
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	if !ok {
		t.Fatal("manifest missing")
	}
	if manifest.SourceID != builtinPihSourceID || manifest.SourceName != BuiltinPihSkillName || manifest.RemoteURL != "builtin://pih" {
		t.Fatalf("manifest source fields = %#v", manifest)
	}
	if !strings.HasPrefix(manifest.Commit, "builtin:pih:") {
		t.Fatalf("manifest commit = %q", manifest.Commit)
	}
}

func TestInstallBuiltinsRefusesLocalModifications(t *testing.T) {
	mgr := newBuiltinTestManager(t)
	results, err := mgr.InstallBuiltins(context.Background(), BuiltinInstallOptions{})
	if err != nil {
		t.Fatalf("initial InstallBuiltins: %v", err)
	}
	target := results[0].Installed[0].TargetPath
	if err := os.WriteFile(filepath.Join(target, "SKILL.md"), []byte("---\nname: pih\ndescription: local\n---\nlocal edit\n"), 0o644); err != nil {
		t.Fatalf("write local modification: %v", err)
	}

	_, err = mgr.InstallBuiltins(context.Background(), BuiltinInstallOptions{})
	if err == nil || !strings.Contains(err.Error(), "local modifications") {
		t.Fatalf("InstallBuiltins with local edit error = %v, want local modifications", err)
	}
	if strings.Contains(err.Error(), "pih skills push") {
		t.Fatalf("builtin local edit guidance should not suggest git-backed skill push: %v", err)
	}
	data, readErr := os.ReadFile(filepath.Join(target, "SKILL.md"))
	if readErr != nil {
		t.Fatalf("read local SKILL.md: %v", readErr)
	}
	if !strings.Contains(string(data), "local edit") {
		t.Fatalf("local edit was overwritten:\n%s", string(data))
	}
}

func TestInstallBuiltinsRefusesUnmanagedExistingSkill(t *testing.T) {
	mgr := newBuiltinTestManager(t)
	target := filepath.Join(mgr.HomeDir, ".agents", "skills", BuiltinPihSkillName)
	if err := os.MkdirAll(target, 0o700); err != nil {
		t.Fatalf("mkdir unmanaged target: %v", err)
	}
	if err := os.WriteFile(filepath.Join(target, "SKILL.md"), []byte("---\nname: pih\ndescription: user\n---\nuser skill\n"), 0o644); err != nil {
		t.Fatalf("write unmanaged SKILL.md: %v", err)
	}

	_, err := mgr.InstallBuiltins(context.Background(), BuiltinInstallOptions{})
	if err == nil || !strings.Contains(err.Error(), "already exists and is not managed") {
		t.Fatalf("InstallBuiltins unmanaged target error = %v, want unmanaged target refusal", err)
	}
	data, readErr := os.ReadFile(filepath.Join(target, "SKILL.md"))
	if readErr != nil {
		t.Fatalf("read unmanaged SKILL.md: %v", readErr)
	}
	if !strings.Contains(string(data), "user skill") {
		t.Fatalf("unmanaged skill was overwritten:\n%s", string(data))
	}
}

func TestBuiltinPihSkillDocumentsCommandMapAndDisruptiveHandoffs(t *testing.T) {
	files := builtinPihSkillTestFiles(t)
	skill := files["SKILL.md"]
	reference := files["references/commands.md"]
	delegation := files["references/delegation.md"]
	for _, want := range []string{
		"$PIH_CLI_PATH",
		"references/delegation.md",
		"pih delegate resolve/start/status/wait/cancel --json",
		"helper restart now",
		"do not restart, update, kill, replace, or background the helper from a child Pi turn",
	} {
		if !strings.Contains(skill, want) {
			t.Fatalf("SKILL.md missing %q:\n%s", want, skill)
		}
	}
	for _, want := range []string{
		"pih run [profile] -- <cmd args...>",
		"pih run -- pi",
		"pih init",
		"pih proxy doctor",
		"pih proxy reset",
		"pih teams auth config --tenant-id <tenant-id> --read-client-id <read-id> --client-id <write-id>",
		"pih teams auth read` and `pih teams auth full",
		"pih teams auth read-status` and `pih teams auth full-status",
		"pih teams service bootstrap",
		"pih teams service restart",
		"pih teams workflow status|enable|disable|test",
		"pih delegate resolve --query <text> --json",
		"pih delegate start --candidate-token <token> --task-file <path> --json",
		"pih delegate wait --id <delegation-id> --timeout <duration> --json",
		"pih delegate claim --id <delegation-id> --machine-id <machine>",
		"pih delegate progress --id <delegation-id> --claim-id <claim>",
		"pih delegate question --id <delegation-id> --claim-id <claim>",
		"pih delegate result --id <delegation-id> --claim-id <claim>",
		"pih delegate machine publish-once --machine-id <machine>",
		"new <directory>",
		"helper model <model> [effort]",
		"helper cancel all",
		"update prerelease",
		"pi update now",
		"pih skills install-builtin",
		"pih history tui",
		"pih upgrade --include-prerelease",
		"Built-in skills are installed into `$HOME/.agents/skills`, but they are not git subscriptions",
	} {
		if !strings.Contains(reference, want) {
			t.Fatalf("commands.md missing %q:\n%s", want, reference)
		}
	}
	for _, want := range []string{
		"Cross-Machine Delegation",
		"pih delegate resolve --query",
		"pih delegate start --candidate-token",
		"pih delegate claim --id",
		"pih delegate progress --id",
		"pih delegate question --id",
		"pih delegate result --id",
		"pih delegate machine publish-once",
		"bounded task delegation",
		"start is idempotent",
		"Claims and terminal results are epoch-fenced",
	} {
		if !strings.Contains(delegation, want) {
			t.Fatalf("delegation.md missing %q:\n%s", want, delegation)
		}
	}
}

func TestBuiltinPihSkillTriggerDescriptionCoversImplicitRequestsWithoutTokenBloat(t *testing.T) {
	files := builtinPihSkillTestFiles(t)
	skill := files["SKILL.md"]
	description := builtinSkillDescriptionForTest(t, skill)
	for _, want := range []string{
		"installed pih/pi-helper",
		"SSH/proxy profiles",
		"Teams",
		"delegation",
		"upgrades",
		"operational Pi history",
		"pih-managed skills",
		"Exclude conceptual history",
		"skill authoring",
		"source changes",
		"unrelated scheduler/GPU work",
	} {
		if !strings.Contains(description, want) {
			t.Fatalf("frontmatter description missing trigger %q:\n%s", want, description)
		}
	}
	for _, want := range []string{
		"even if they do not",
		"name pih",
		"cross-machine delegation",
		"operational Pi history through the pih CLI/store",
		"pih-managed skill operations",
		"install-builtin, list, add, sync",
		"doctor, push, or remove",
		"Do not trigger for conceptual history",
		"source changes",
		"unrelated GPU/scheduler work",
		"For the command map and workflows, load `references/commands.md`",
		"For natural-language cross-machine requests, load `references/delegation.md`",
	} {
		if !strings.Contains(skill, want) {
			t.Fatalf("SKILL.md missing progressive trigger guidance %q:\n%s", want, skill)
		}
	}
	if got, max := len([]rune(skill)), 2800; got > max {
		t.Fatalf("SKILL.md length = %d runes, want <= %d so the trigger stays token-efficient", got, max)
	}
}

func TestBuiltinPihSkillScenarioMatrix(t *testing.T) {
	files := builtinPihSkillTestFiles(t)
	all := files["SKILL.md"] + "\n" + files["references/commands.md"] + "\n" + files["references/delegation.md"]
	scenarios := []struct {
		name     string
		required []string
	}{
		{
			name: "teams child with pih missing from path",
			required: []string{
				"$PIH_CLI_PATH",
				"`pih` is not visible in the current process PATH",
				"`type pih`, `command -v pih`, and `echo $PATH`",
			},
		},
		{
			name: "launch and models",
			required: []string{
				"pih run -- pi",
				"helper model <model> [effort]",
				"Ctrl+K",
				"Ctrl+K",
			},
		},
		{
			name: "natural language cross machine delegation",
			required: []string{
				"cross-machine delegation",
				"pih delegate resolve --query <text> --json",
				"pih delegate start --candidate-token <token> --task-file <path> --json",
				"pih delegate result --id <delegation-id> --claim-id <claim>",
				"bounded task delegation",
				"do not scan raw Teams registry messages",
			},
		},
		{
			name: "teams helper lifecycle is control chat handoff",
			required: []string{
				"helper restart now",
				"helper update now",
				"do not restart, update, kill, replace, or background the helper from a child Pi turn",
			},
		},
		{
			name: "auth and skill push stay local",
			required: []string{
				"For auth prompts and skill pushes",
				"direct the user to run the local `pih ...` command in their terminal",
				"pih skills push [name]",
			},
		},
		{
			name: "upgrade in teams child is not self managed",
			required: []string{
				"pih upgrade --include-prerelease",
				"From a Teams child turn, do not self-manage the running helper process",
				"Use control chat update or restart commands for installed helpers",
			},
		},
	}
	for _, scenario := range scenarios {
		t.Run(scenario.name, func(t *testing.T) {
			for _, want := range scenario.required {
				if !strings.Contains(all, want) {
					t.Fatalf("scenario %q missing %q", scenario.name, want)
				}
			}
		})
	}
}

func TestInstallBuiltinsRejectsUnknownName(t *testing.T) {
	mgr := newBuiltinTestManager(t)
	if _, err := mgr.InstallBuiltins(context.Background(), BuiltinInstallOptions{Name: "missing"}); err == nil {
		t.Fatal("InstallBuiltins unknown name succeeded, want error")
	}
}

func newBuiltinTestManager(t *testing.T) *Manager {
	t.Helper()
	root := t.TempDir()
	mgr, err := NewManager(ManagerOptions{
		ConfigDir: filepath.Join(root, "config"),
		CacheDir:  filepath.Join(root, "cache"),
		HomeDir:   filepath.Join(root, "home"),
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	t.Cleanup(func() { mgr.Store.Close() })
	return mgr
}

func builtinPihSkillTestFiles(t *testing.T) map[string]string {
	t.Helper()
	tree, _, err := builtinSkillTree(BuiltinPihSkillName)
	if err != nil {
		t.Fatalf("builtinSkillTree: %v", err)
	}
	files := map[string]string{}
	for _, file := range tree.Files {
		files[file.RelPath] = string(file.Data)
	}
	if files["SKILL.md"] == "" || files["references/commands.md"] == "" || files["references/delegation.md"] == "" {
		t.Fatalf("builtin pih skill files = %v, want SKILL.md and references", sortedBuiltinTestKeys(files))
	}
	return files
}

func builtinSkillDescriptionForTest(t *testing.T, skill string) string {
	t.Helper()
	if !strings.HasPrefix(skill, "---\n") {
		t.Fatalf("skill missing YAML frontmatter:\n%s", skill)
	}
	rest := strings.TrimPrefix(skill, "---\n")
	frontmatter, _, ok := strings.Cut(rest, "\n---")
	if !ok {
		t.Fatalf("skill frontmatter is not closed:\n%s", skill)
	}
	for _, line := range strings.Split(frontmatter, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "description:") {
			return strings.TrimSpace(strings.TrimPrefix(line, "description:"))
		}
	}
	t.Fatalf("skill frontmatter has no description:\n%s", frontmatter)
	return ""
}

func sortedBuiltinTestKeys(files map[string]string) []string {
	keys := make([]string, 0, len(files))
	for key := range files {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
