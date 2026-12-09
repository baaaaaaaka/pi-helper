package scenarios

import (
	"bytes"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

func TestS2EExistingHostLoadsUpdatedModelCatalog(t *testing.T) {
	s := newScenario(t, "local", "S2E-MODEL-REFRESH", harness.Options{
		Title:   "an existing Pi host can select a model added to disk",
		NoStart: true,
		Golden:  harness.GoldenOptions{Skip: "Pi provider model refresh"},
	})
	endpoint, err := url.Parse(s.Model.URL())
	testOK(t, err)
	writeS2EProviderPolicy(s, "fake", endpoint.Scheme+"://"+endpoint.Host)
	s.StartSUT()
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "catalog-refresh")
	first := s.Token("before")
	answerPrompt(s, work.ID, first, first)
	attachTerminal(s, onePiSession(s))

	path := filepath.Join(s.Env.Vars["PI_CODING_AGENT_DIR"], "models.json")
	data, err := os.ReadFile(path)
	testOK(t, err)
	next := bytes.Replace(data, []byte(`{"id":"quick"`), []byte(`{"id":"added","name":"Added"},{"id":"quick"`), 1)
	if bytes.Equal(data, next) {
		t.Fatal("model fixture did not change")
	}
	testOK(t, os.WriteFile(path+".new", next, 0600))
	testOK(t, os.Rename(path+".new", path))
	expectCommand(s, work.ID, "model use fake/added", "Model profile switched", "fake/added")
	second := s.Token("after")
	answerPrompt(s, work.ID, second, second)
	checkModelProfile(s, 2, "added", "")
	modelCount(s, 2)
}
