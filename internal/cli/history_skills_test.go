package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/baaaaaaaka/pi-helper/internal/skills"
)

func TestPrintSkillEntriesRedactsHTTPSecretsAndKeepsSSHUser(t *testing.T) {
	var out bytes.Buffer
	printSkillEntries(&out, []skills.StatusEntry{
		{Source: skills.Source{Name: "secret", RemoteURL: "https://token:secret@git.example.com/acme/private.git"}},
		{Source: skills.Source{Name: "ssh", RemoteURL: "ssh://git@gitlab-master.nvidia.com:12051/jawei/fgx_tin_skill.git"}},
	})
	text := out.String()
	if strings.Contains(text, "token:secret") {
		t.Fatalf("skill list leaked credential:\n%s", text)
	}
	if !strings.Contains(text, "https://<redacted>@git.example.com/acme/private.git") {
		t.Fatalf("skill list missing redacted URL:\n%s", text)
	}
	if !strings.Contains(text, "ssh://git@gitlab-master.nvidia.com:12051/jawei/fgx_tin_skill.git") {
		t.Fatalf("skill list should keep SSH user visible:\n%s", text)
	}
}
