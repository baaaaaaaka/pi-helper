package installtest

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestReleaseWorkflowKeepsResumedRCPrerelease(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("release workflow runs on Linux")
	}
	step := releasePublishStep(t)
	root := t.TempDir()
	payload := "asset"
	release := filepath.Join(root, "release")
	must(t, os.Mkdir(release, 0o700))
	write(t, filepath.Join(release, "asset"), payload)
	write(t, filepath.Join(release, "checksums.txt"), fmt.Sprintf("%x  asset\n", sha256.Sum256([]byte(payload))))
	write(t, filepath.Join(root, "gh"), "#!/bin/sh\ncase \"$2\" in view) echo true ;; *) printf '%s\\n' \"$*\" >> \"$RUNNER_TEMP/calls\" ;; esac\n")
	cmd := exec.CommandContext(t.Context(), "bash", "-eu", "-c", step)
	cmd.Env = append(os.Environ(), "RUNNER_TEMP="+root, "PATH="+root+":"+os.Getenv("PATH"),
		"GITHUB_REF_NAME=v1.2.3-rc.4", "GITHUB_REPOSITORY=owner/project")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("publish step: %v\n%s", err, out)
	}
	for line := range strings.SplitSeq(read(t, filepath.Join(root, "calls")), "\n") {
		if strings.HasPrefix(line, "release edit ") {
			if !strings.Contains(line, "--prerelease") || !strings.Contains(line, "--latest=false") {
				t.Fatalf("resumed release edit: %s", line)
			}
			return
		}
	}
	t.Fatal("draft was not published")
}

func releasePublishStep(t *testing.T) string {
	t.Helper()
	var workflow struct {
		Jobs map[string]struct {
			Steps []struct{ Run string }
		}
	}
	must(t, yaml.Unmarshal([]byte(read(t, "../../.github/workflows/release.yml")), &workflow))
	for _, step := range workflow.Jobs["publish"].Steps {
		if strings.Contains(step.Run, "gh release edit") {
			return step.Run
		}
	}
	t.Fatal("publish workflow step missing")
	return ""
}
