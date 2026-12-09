package scenarios

import (
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
	"github.com/baaaaaaaka/pi-helper/internal/proxy/config"
	"github.com/baaaaaaaka/pi-helper/internal/proxy/sqlitestate"
)

const rc3Fixture = "../../internal/provider/testdata/rc3"
const rc3TestKey = "rc3-test-key"

func TestUpgradeRC3ManagedPi(t *testing.T) {
	s := newScenario(t, "lifecycle", "UPGRADE-RC3", harness.Options{
		Title:   "The managed Pi reads credentials approved before the helper upgrade",
		NoStart: true, Budget: 90 * time.Second,
		Golden: harness.GoldenOptions{Skip: "pih credential format has no Codex equivalent"},
	})
	modelCount(s, 1)
	endpoint := rc3AuthEndpoint(t, s.Model.URL())
	seedRC3Home(s, endpoint)
	marker := filepath.Join(s.Env.Root, "upgraded-managed-pi")
	installManagedPiFixture(s, marker)
	s.Opts.UserEnv["PATH"] = filepath.Dir(s.Opts.Binary) + string(os.PathListSeparator) + s.Opts.UserEnv["PATH"]
	s.StartSUT()

	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "upgraded")
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("Work chat: %v", s.Transcript(work.ID, 8))
		}
	})
	token := s.Token("upgrade")
	const answer = "Approved rc.3 credential accepted"
	enqueue(s, fakemodel.Text(answer))
	post(s, work.ID, "Reply to "+token)
	checkModelPrompt(s, 1, token)
	awaitMessage(s, work.ID, answer)
	_, err := os.Stat(marker)
	testOK(t, err)
	cfg, err := config.LoadPathReadOnly(s.Env.Vars["PIH_CONFIG"])
	testOK(t, err)
	if len(cfg.Profiles) != 1 || cfg.Profiles[0].ID != "upgrade-profile" {
		t.Fatal("rc.3 proxy profile was lost")
	}

	out := s.RunCLIAs(commandLimit, harness.CLIAs{Poll: true}, "secret", "get", "fixture-key")
	s.Check("secret get prints the retained rc.3 credential", out.Code == 0 && out.Stdout == rc3TestKey+"\n",
		"the original key", "CLI output checked")
	msg, code := s.RunCLI(commandLimit, "--upgrade-pi", managedTestVersion)
	if code != 0 {
		t.Fatalf("reuse rc.3 managed Pi: %s", msg)
	}
	settings := readSettings(t, filepath.Join(s.Env.PiHome, "settings.json"))
	if settings["defaultModel"] != "probe" || settings["defaultThinkingLevel"] != "medium" || settings["selfUpdateCommand"] == nil {
		t.Fatalf("existing Pi defaults were lost: %+v", settings)
	}
}

func seedRC3Home(s *scenario, origin string) {
	t := s.T
	path := s.Env.Vars["PIH_CONFIG"]
	testOK(t, os.MkdirAll(filepath.Dir(path), 0700))
	seedRC3Database(t, path, "config.sql", origin)
	seedRC3Database(t, path, "provider.sql", origin)
	seedRC3Database(t, filepath.Join(filepath.Dir(path), "secrets.sqlite"), "secrets.sql", origin)
	models, err := os.ReadFile(filepath.Join(rc3Fixture, "models.json"))
	testOK(t, err)
	models = []byte(strings.ReplaceAll(string(models), "https://model.example", origin))
	testOK(t, os.WriteFile(filepath.Join(s.Env.PiHome, "models.json"), models, 0600))
}

func seedRC3Database(t *testing.T, path, file, origin string) {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(rc3Fixture, file))
	testOK(t, err)
	db, err := sqlitestate.Open(path, false)
	testOK(t, err)
	defer func() { testOK(t, db.Close()) }()
	_, err = db.ExecContext(t.Context(), strings.ReplaceAll(string(body), "https://model.example", origin))
	testOK(t, err)
}

func rc3AuthEndpoint(t *testing.T, endpoint string) string {
	t.Helper()
	upstream, err := url.Parse(endpoint)
	testOK(t, err)
	upstream.Path = ""
	model := httputil.NewSingleHostReverseProxy(upstream)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+rc3TestKey {
			http.Error(w, "expected the rc.3 key", http.StatusUnauthorized)
			return
		}
		model.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	return server.URL
}
