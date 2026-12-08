package skills

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCxpNativeAndJSONExportsAreReadOnly(t *testing.T) {
	mgr := newTestManager(t)
	root, err := mgr.TargetRoot(TargetAgents)
	if err != nil {
		t.Fatal(err)
	}
	own := Source{ID: "same-id", Name: "demo", TargetKind: TargetAgents, TargetRoot: root}
	addCxpExports(t, root, own)
	entries, err := mgr.List(t.Context())
	if err != nil || len(entries) != 1 {
		t.Fatalf("List = %#v, %v", entries, err)
	}
	if entry := entries[0]; entry.Source.ID != own.ID || entry.State.Status != StatusManagedByCxp || len(entry.State.InstalledSkills) != 2 {
		t.Fatalf("cxp entry = %#v", entry)
	}
	if changes, err := mgr.LocalChanges(t.Context(), ""); err != nil || len(changes) != 0 {
		t.Fatalf("LocalChanges = %#v, %v", changes, err)
	}
	if err := mgr.Store.PutSubscription(own, SourceState{ID: own.ID, Status: StatusReady}); err != nil {
		t.Fatal(err)
	}
	collision := skillTree{Name: "review", ExportName: "cxp-native"}
	if _, err := publishSkills(root, own, "pih", []skillTree{collision}, fixedSkillTime()); err == nil || !strings.Contains(err.Error(), StatusManagedByCxp) {
		t.Fatalf("publish over cxp = %v", err)
	}
	if _, err := mgr.Remove(t.Context(), own.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "cxp-old", manifestFilename)); !os.IsNotExist(err) {
		t.Fatalf("legacy manifest acquired a pih marker: %v", err)
	}
	entries, err = mgr.List(t.Context())
	if err != nil || len(entries) != 1 || len(entries[0].State.InstalledSkills) != 2 {
		t.Fatalf("after Remove, List = %#v, %v", entries, err)
	}
}

func addCxpExports(t *testing.T, root string, source Source) {
	t.Helper()
	old := filepath.Join(root, "cxp-old")
	text := fmt.Sprintf(`{"version":1,"source_id":%q,"source_name":%q,"commit":"old","skill_name":"review"}`, source.ID, source.Name)
	writeFile(t, filepath.Join(old, cxpJSONManifest), text, 0o600)
	native := filepath.Join(root, "cxp-native")
	if err := os.Mkdir(native, 0o700); err != nil {
		t.Fatal(err)
	}
	manifest := exportManifest{Version: 1, SourceID: source.ID, SourceName: source.Name, Commit: "native", SkillName: "review"}
	if err := writeManifest(filepath.Join(native, cxpManifest), manifest); err != nil {
		t.Fatal(err)
	}
}

func TestPushRefusesCxpExport(t *testing.T) {
	mgr := newTestManager(t)
	mgr.Git = panicGitRunner{}
	root, err := mgr.TargetRoot(TargetAgents)
	if err != nil {
		t.Fatal(err)
	}
	source := Source{ID: "same-id"}
	addCxpExports(t, root, source)
	changes := []LocalChange{{Skill: InstalledSkill{TargetPath: filepath.Join(root, "cxp-native")}, Commit: "native"}}
	_, err = PushConfirmedLocalChanges(t.Context(), mgr, source, changes, PushLocalChangesOptions{})
	if err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Fatalf("push from cxp export = %v", err)
	}
}

func TestPublishRefusesAReservedManifestSidecar(t *testing.T) {
	tree := skillTree{ExportName: "example", Files: []treeFile{{RelPath: ".CXP-SKILL-MANIFEST.JSON"}}}
	_, err := publishSkills(t.TempDir(), Source{ID: "example"}, "commit", []skillTree{tree}, fixedSkillTime())
	if err == nil || !strings.Contains(err.Error(), "reserved skill manifest path") {
		t.Fatalf("publish with reserved sidecar = %v", err)
	}
}
