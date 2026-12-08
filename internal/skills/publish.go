package skills

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gofrs/flock"
)

func publishSkills(root string, source Source, commit string, trees []skillTree, now time.Time) ([]InstalledSkill, error) {
	if root == "" {
		return nil, fmt.Errorf("empty skill target root")
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, fmt.Errorf("create skill target root: %w", err)
	}
	var installed []InstalledSkill
	err := withPublishLock(root, func() error {
		if err := refuseLocalChangesForSource(root, source.ID); err != nil {
			return err
		}
		var err error
		installed, err = publishTrees(root, source, commit, trees, now)
		return err
	})
	return installed, err
}

func withPublishLock(root string, fn func() error) (err error) {
	// cxp and pih share a target root and must serialize collision checks.
	lock := flock.New(filepath.Join(root, ".cxp-skill-publish.lock"))
	if err := lock.Lock(); err != nil {
		return fmt.Errorf("lock skill target root: %w", err)
	}
	defer func() { err = errors.Join(err, lock.Unlock()) }()
	return fn()
}

func publishTrees(root string, source Source, commit string, trees []skillTree, now time.Time) ([]InstalledSkill, error) {
	seen := make(map[string]bool, len(trees))
	for _, tree := range trees {
		key := strings.ToLower(tree.ExportName)
		if seen[key] {
			return nil, fmt.Errorf("duplicate export directory %s", tree.ExportName)
		}
		seen[key] = true
		if err := ensureManagedOrAbsent(filepath.Join(root, tree.ExportName), source.ID); err != nil {
			return nil, err
		}
	}
	installed := make([]InstalledSkill, 0, len(trees))
	for _, tree := range trees {
		skill, err := publishTree(root, source, commit, tree, now)
		if err != nil {
			return nil, err
		}
		installed = append(installed, skill)
	}
	if err := pruneRemovedManagedSkills(root, source.ID, seen); err != nil {
		return nil, err
	}
	return installed, nil
}

func publishTree(root string, source Source, commit string, tree skillTree, now time.Time) (skill InstalledSkill, err error) {
	staging, err := os.MkdirTemp(root, ".pih-skill-staging-")
	if err != nil {
		return skill, fmt.Errorf("stage skill %s: %w", tree.ExportName, err)
	}
	defer func() { err = errors.Join(err, os.RemoveAll(staging)) }()
	next := filepath.Join(staging, "next")
	if err := writeSkillTree(next, tree); err != nil {
		return skill, err
	}
	manifest := manifestForTree(source, commit, tree, now)
	if err := writeManifest(filepath.Join(next, manifestFilename), manifest); err != nil {
		return skill, err
	}
	target := filepath.Join(root, tree.ExportName)
	// Keep the backup outside the staging cleanup so a failed rollback
	// leaves the original data available for recovery.
	backup := filepath.Join(root, filepath.Base(staging)+"-backup")
	if err := swapSkillTree(os.Rename, next, target, backup); err != nil {
		return skill, err
	}
	if err := os.RemoveAll(backup); err != nil {
		return skill, fmt.Errorf("remove skill backup: %w", err)
	}
	return InstalledSkill{
		Name: tree.Name, ExportName: tree.ExportName, SourcePath: tree.SourceDir,
		TargetPath: target, Files: manifest.Files,
	}, nil
}

func swapSkillTree(rename func(string, string) error, next, target, backup string) error {
	_, err := os.Lstat(target)
	hadTarget := err == nil
	if hadTarget {
		if err := rename(target, backup); err != nil {
			return fmt.Errorf("backup existing skill %s: %w", target, err)
		}
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("stat existing skill %s: %w", target, err)
	}
	if err := rename(next, target); err != nil {
		if hadTarget {
			err = errors.Join(err, rename(backup, target))
		}
		return fmt.Errorf("publish skill %s: %w", target, err)
	}
	return nil
}
