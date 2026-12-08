package scenarios

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

const reportName = "quarterly report.csv"

type artifactFixture struct {
	name, file string
	data       []byte
}

// cxp chats/r37_outbound_test.go
func TestR37_AgentFilesReachChat(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "chats", "R-37-out", harness.Options{
		Guarantees:      []string{"R-37", "F-RND-10", "R-1", "UX:附录A/输入"},
		Title:           "files the agent lists in its artifact manifest reach the chat once, byte-identical, with the right names",
		WorkflowWebhook: true,
		Budget:          120 * time.Second,
	})
	modelCount(s, 2)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "r37-out")
	first, conflict := s.Token("artifacts"), s.Token("conflict")
	small := []byte(strings.Repeat("id,value\n", 200) + "end " + first + "\n")
	large := make([]byte, 12<<20+12345)
	rng := rand.New(rand.NewSource(37))
	_, err := rng.Read(large)
	testOK(t, err)
	report := artifactFixture{reportName, "report.csv", small}
	dataset := artifactFixture{"dataset-large.bin", "large.bin", large}
	updated := artifactFixture{reportName, "updated.csv", []byte(strings.Repeat("id,value,extra\n", 150) + "end " + conflict + "\n")}

	artifactTurn(s, work.ID, 1, first, "Export the report and the dataset as files ", "E2EANSWER here are the two files you asked for ", report, dataset)
	checkArtifact(s, work.ID, report, reportName, "put")
	checkArtifact(s, work.ID, dataset, dataset.name, "session")
	s.Require("the answer sends the Workflow completion card", commandLimit, func() (bool, string) {
		for _, card := range s.Graph.AcceptedWorkflowCards() {
			if strings.Contains(card.Text(), "✅ Pi finished") && strings.Contains(card.Text(), first) {
				return true, ""
			}
		}
		return false, "completion card not delivered"
	})
	artifactTurn(s, work.ID, 2, conflict, "Send an updated report under the same name ", "E2EANSWER here is the updated report ", updated)
	checkArtifact(s, work.ID, report, reportName, "put")
	checkArtifact(s, work.ID, updated, "", "put")
}

func artifactTurn(s *scenario, chat string, seq int, token, question, answer string, files ...artifactFixture) {
	s.T.Helper()
	var manifest []map[string]string
	for _, f := range files {
		manifest = append(manifest, map[string]string{"path": f.file, "name": f.name})
	}
	body, err := json.Marshal(map[string]any{"version": 2, "files": manifest})
	testOK(s.T, err)
	gate := fakemodel.NewBarrier()
	defer gate.Release()
	enqueue(s, gate, fakemodel.Text(answer+token+"\n\n```codex-helper-artifacts\n"+string(body)+"\n```\n"))
	post(s, chat, question+token)
	checkModelPrompt(s, seq, token)
	awaitBarrier(s, gate)
	prompt := modelPrompt(s, modelRequest(s, seq))
	_, rest, found := strings.Cut(prompt, "write them under this local directory:\n")
	path := strings.TrimSpace(strings.SplitN(rest, "\n", 2)[0])
	rel, err := filepath.Rel(s.Env.Root, path)
	testOK(s.T, err)
	if !found || !filepath.IsLocal(rel) {
		s.T.Fatalf("expected the outbound directory inside the scenario root, got %q", path)
	}
	testOK(s.T, os.MkdirAll(path, 0o700))
	for _, f := range files {
		testOK(s.T, os.WriteFile(filepath.Join(path, f.file), f.data, 0o600))
	}
	gate.Release()
	awaitMessage(s, chat, answer+token)
	finals := s.SUTMessagesContaining(chat, answer+token)
	s.Check("one final for "+token, len(finals) == 1 && strings.Contains(finals[0].Content, "🤖 ✅ Pi answer:"),
		"1 final", fmt.Sprint(len(finals)))
	s.Check("artifact manifests stay out of the visible reply", len(s.SUTMessagesContaining(chat, string(body))) == 0, "0 manifests", "manifest check")
}

func checkArtifact(s *scenario, chat string, want artifactFixture, display, mode string) {
	s.T.Helper()
	var matches []fakegraph.OutboundFile
	s.Require("one attachment with the bytes of "+want.file, commandLimit, func() (bool, string) {
		matches = nil
		for _, f := range s.Graph.OutboundFiles(chat) {
			if bytes.Equal(f.Item.Data, want.data) {
				matches = append(matches, f)
			}
		}
		return len(matches) == 1, fmt.Sprintf("%d matching attachments", len(matches))
	})
	got := matches[0]
	conflict := regexp.MustCompile(`^quarterly report ?(?:\(\d{1,3}\)|[-_ ]\d{1,3})\.csv$`)
	nameOK := got.Name == display || display == "" && (got.Name == reportName || conflict.MatchString(got.Name))
	s.Check("the uploader preserves the file name and writes it once", nameOK && len(got.Item.Writes) == 1 && got.Item.Writes[0] == mode,
		"manifest name and one "+mode, fmt.Sprintf("%s: %v", got.Name, got.Item.Writes))
}
