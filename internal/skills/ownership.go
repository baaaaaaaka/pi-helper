package skills

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const (
	cxpManifest             = ".cxp-skill-manifest.sqlite"
	cxpJSONManifest         = ".cxp-skill-manifest.json"
	maxSkillRootEntries     = 4096
	maxCxpJSONManifestBytes = 4 << 20
)

func isManifestName(name string) bool {
	return name == manifestFilename || name == cxpManifest || name == cxpJSONManifest
}

func cxpManifestPath(dir string) (string, error) {
	for _, marker := range []string{cxpManifest, cxpJSONManifest} {
		path := filepath.Join(dir, marker)
		if _, err := os.Lstat(path); err == nil {
			return path, nil
		} else if !os.IsNotExist(err) {
			return "", err
		}
	}
	return "", nil
}

func readOwnedManifest(dir string) (exportManifest, bool, error) {
	info, err := os.Lstat(dir)
	if os.IsNotExist(err) || err == nil && !info.IsDir() {
		return exportManifest{}, false, nil
	}
	if err != nil {
		return exportManifest{}, false, err
	}
	foreign, err := cxpManifestPath(dir)
	if err != nil || foreign != "" {
		return exportManifest{}, false, err
	}
	return readExportManifest(filepath.Join(dir, manifestFilename))
}

func readSkillRoot(root string) ([]os.DirEntry, error) {
	dir, err := os.Open(root)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	entries, err := dir.ReadDir(maxSkillRootEntries + 1)
	if len(entries) > maxSkillRootEntries {
		return nil, fmt.Errorf("skill root exceeds %d entries: %s", maxSkillRootEntries, root)
	}
	if errors.Is(err, io.EOF) {
		err = nil
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	return entries, err
}

func (m *Manager) cxpEntries() ([]StatusEntry, error) {
	if m.HomeDir == "" {
		return nil, nil
	}
	root, err := m.TargetRoot(TargetAgents)
	if err != nil {
		return nil, err
	}
	dirs, err := readSkillRoot(root)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return readCxpEntries(root, dirs)
}

func readCxpEntries(root string, dirs []os.DirEntry) ([]StatusEntry, error) {
	var entries []StatusEntry
	bySource := make(map[string]int)
	for _, dir := range dirs {
		if !dir.IsDir() || strings.HasPrefix(dir.Name(), ".") {
			continue
		}
		skillDir := filepath.Join(root, dir.Name())
		path, err := cxpManifestPath(skillDir)
		if err != nil {
			return nil, err
		}
		if path == "" {
			continue
		}
		manifest, err := readCxpManifest(path)
		if err != nil {
			return nil, fmt.Errorf("read cxp skill manifest %s: %w", path, err)
		}
		if manifest.SourceID == "" || manifest.SourceID == "builtin:cxp" {
			continue
		}
		index, ok := bySource[manifest.SourceID]
		if !ok {
			index = len(entries)
			bySource[manifest.SourceID] = index
			entries = append(entries, cxpStatusEntry(root, manifest))
		}
		state := &entries[index].State
		state.InstalledSkills = append(state.InstalledSkills, InstalledSkill{
			Name: manifest.SkillName, ExportName: dir.Name(),
			SourcePath: manifest.SourcePath, TargetPath: skillDir,
		})
	}
	return entries, nil
}

func cxpStatusEntry(root string, manifest exportManifest) StatusEntry {
	return StatusEntry{
		Source: Source{ID: manifest.SourceID, Name: manifest.SourceName,
			RemoteURL: RedactURLSecrets(manifest.RemoteURL), Ref: manifest.Ref,
			TargetKind: TargetAgents, TargetRoot: root},
		State: SourceState{ID: manifest.SourceID, Status: StatusManagedByCxp,
			LastCommit: manifest.Commit, LastSyncAt: manifest.ExportedAt},
	}
}

func readCxpManifest(path string) (exportManifest, error) {
	var manifest exportManifest
	if filepath.Base(path) == cxpManifest {
		manifest, _, err := readExportManifest(path)
		return manifest, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return manifest, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxCxpJSONManifestBytes {
		return manifest, fmt.Errorf("invalid cxp manifest file")
	}
	file, err := os.Open(path)
	if err != nil {
		return manifest, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxCxpJSONManifestBytes+1))
	if err != nil {
		return manifest, err
	}
	if len(data) > maxCxpJSONManifestBytes {
		return manifest, fmt.Errorf("cxp manifest is too large")
	}
	err = json.Unmarshal(data, &manifest)
	return manifest, err
}
