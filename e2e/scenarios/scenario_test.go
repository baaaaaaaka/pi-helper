package scenarios

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
	nodecache "github.com/baaaaaaaka/pi-helper/node/pih-control"
)

const (
	containerEnv = "PIH_SCENARIO_CONTAINER"
	binaryEnv    = "PIH_SCENARIO_BINARY"
	baselineEnv  = "PIH_CXP_BASELINE_REPO"
	startupLimit = 30 * time.Second
	commandLimit = 30 * time.Second
)

type scenario struct {
	*harness.Scenario
	expectedCalls int
}

func newScenario(t *testing.T, family, id string, opts harness.Options) *scenario {
	t.Helper()
	if os.Getenv(containerEnv) != "1" {
		t.Skip("real Pi scenarios run in a disposable offline container")
	}
	requireContainer(t)
	scale, err := strconv.ParseFloat(os.Getenv("PIH_SCENARIO_CPU_SCALE"), 64)
	if err != nil {
		t.Fatalf("PIH_SCENARIO_CPU_SCALE must come from the offline CPU calibration: %v", err)
	}
	opts.CPUScale = scale
	opts.Binary = requiredFile(t, binaryEnv)
	pi := requiredFile(t, "PIH_PI_ENTRY")
	host := requiredFile(t, "PIH_HOST_ENTRY")
	opts.Seam = harness.Seam{Hostname: harness.MachineLabel}.With(opts.Seam)
	if opts.UserEnv == nil {
		opts.UserEnv = make(map[string]string)
	}
	opts.UserEnv["PIH_PI_ENTRY"], opts.UserEnv["PIH_HOST_ENTRY"] = pi, host
	// Wrapper entries outside the pinned Pi package still use that package's TUI.
	opts.UserEnv["NODE_PATH"] = filepath.Join(filepath.Dir(filepath.Dir(pi)), "node_modules")
	opts.UserEnv["PI_OFFLINE"] = "1"
	opts.Model = fakemodel.New()
	t.Cleanup(opts.Model.Close)
	root, err := os.MkdirTemp(os.Getenv("TMPDIR"), "p25-")
	testOK(t, err)
	t.Cleanup(func() { testOK(t, os.RemoveAll(root)) })
	installOfflineNPM(t, root, opts.UserEnv)
	opts.Factory = daemonFactory(root, opts.Binary)
	s := &scenario{}
	opts.CheckModel = func() { checkModelRequests(t, opts.Model, s.expectedCalls) }
	if opts.Golden.Skip == "" {
		opts.Golden.Compare = func(actual string) (string, error) {
			return compareTranscript(t, family, id, actual)
		}
	}
	start, workflow := !opts.NoStart, opts.WorkflowWebhook
	opts.NoStart, opts.WorkflowWebhook = true, false
	s.Scenario = harness.NewScenario(t, id, opts)
	if shared := os.Getenv("PIH_SCENARIO_NODE_CACHE"); shared != "" {
		testOK(t, seedCompileCache(s.Env.CacheDir, shared))
	}
	if workflow {
		s.WorkflowWebhookURL = s.Graph.NewWorkflowWebhook()
		s.EnableWorkflow(s.WorkflowWebhookURL)
	}
	if start {
		s.StartSUT()
	}
	return s
}

func installOfflineNPM(t *testing.T, dir string, env map[string]string) {
	t.Helper()
	// The container has no registry or formula packages. The formula scenario
	// supplies its own installer to exercise the install and render paths.
	const unavailable = "process.exitCode = 1;\n"
	testOK(t, os.WriteFile(filepath.Join(dir, "npm"), []byte(unavailable), 0o700))
	path := env["PATH"]
	if path == "" {
		path = os.Getenv("PATH")
	}
	env["PATH"] = dir + string(os.PathListSeparator) + path
}

func seedCompileCache(cacheHome, seed string) error {
	cache := filepath.Join(cacheHome, "pih")
	if err := os.MkdirAll(cache, 0o700); err != nil {
		return err
	}
	// The prewarmer bounds the seed. Node prunes its copy, so a different
	// scenario cannot evict bytecode still needed by this one.
	return os.CopyFS(nodecache.Root(cache), os.DirFS(seed))
}

func TestCompileCacheSeedStaysPrivate(t *testing.T) {
	t.Parallel()
	seed, first, second := t.TempDir(), t.TempDir(), t.TempDir()
	const cachedFile = "compiled"
	testOK(t, os.WriteFile(filepath.Join(seed, cachedFile), []byte("seed"), 0o600))
	testOK(t, seedCompileCache(first, seed))
	testOK(t, seedCompileCache(second, seed))

	testOK(t, os.WriteFile(filepath.Join(nodecache.Root(filepath.Join(first, "pih")), cachedFile), []byte("changed"), 0o600))
	for _, dir := range []string{seed, nodecache.Root(filepath.Join(second, "pih"))} {
		data, err := os.ReadFile(filepath.Join(dir, cachedFile))
		testOK(t, err)
		if string(data) != "seed" {
			t.Fatalf("cache in %s changed to %q", dir, data)
		}
	}
}

func checkModelRequests(t *testing.T, model *fakemodel.Server, expected int) {
	t.Helper()
	got := len(model.RequestTimes())
	if got != expected {
		t.Errorf("Pi model calls: got %d, want %d", got, expected)
	}
	for seq := 1; seq <= got; seq++ {
		r, ok := model.WaitRequest(t.Context(), seq)
		var body struct {
			Model    string            `json:"model"`
			Messages []json.RawMessage `json:"messages"`
			Stream   bool              `json:"stream"`
		}
		if !ok || json.Unmarshal([]byte(r.Body), &body) != nil {
			t.Errorf("Pi model request %d is missing or does not contain valid JSON", seq)
			continue
		}
		if r.Path != "/v1/chat/completions" || body.Model == "" || len(body.Messages) == 0 || !body.Stream {
			t.Errorf("Pi model request %d: path=%q, model=%q, messages=%d, stream=%t", seq, r.Path, body.Model, len(body.Messages), body.Stream)
		}
	}
}

func requireContainer(t *testing.T) {
	t.Helper()
	if _, err := os.Stat("/.dockerenv"); err == nil {
		return
	}
	if _, err := os.Stat("/run/.containerenv"); err == nil {
		return
	}
	t.Fatal("no Docker or Podman container marker")
}

func requiredFile(t *testing.T, key string) string {
	t.Helper()
	path := os.Getenv(key)
	if !filepath.IsAbs(path) {
		t.Fatalf("%s must name an absolute path inside the container", key)
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		t.Fatalf("%s must name a regular file: %s (%v)", key, path, err)
	}
	return path
}

func daemonFactory(root, binary string) harness.SUTFactory {
	return func(cfg harness.SUTConfig) (harness.SUT, error) {
		runtime := cfg.UserEnv["XDG_RUNTIME_DIR"]
		if runtime == "" {
			var err error
			runtime, err = os.MkdirTemp(root, "run-")
			if err != nil {
				return nil, err
			}
		}
		if cfg.Peer == "" {
			cfg.Env.Vars["XDG_RUNTIME_DIR"] = runtime
			if err := writePiConfig(cfg.Env.PiHome, cfg.Model.URL()); err != nil {
				return nil, err
			}
		}
		env := func(instance string) []string {
			keep := cfg.ProcessEnv(instance)
			for i, pair := range keep {
				if strings.HasPrefix(pair, "XDG_RUNTIME_DIR=") {
					keep[i] = "XDG_RUNTIME_DIR=" + runtime
					break
				}
			}
			return keep
		}
		name := "pih"
		if cfg.Peer != "" {
			name += "-" + cfg.Peer
		}
		entry := []string{"daemon", "run"}
		if len(cfg.Args) != 0 {
			entry = []string{"teams", "run"}
		}
		return harness.NewProcessSUT(cfg, harness.ProcessSpec{
			Name: name, Binary: binary, Args: append(entry, cfg.Args...), Env: env, Now: cfg.Now,
		}), nil
	}
}

func writePiConfig(dir, endpoint string) error {
	models := fmt.Sprintf(`{"providers":{"fake":{"baseUrl":%q,"api":"openai-completions","apiKey":"fixture","models":[{"id":"probe","name":"Probe","reasoning":true,"input":["text","image"]},{"id":"quick","name":"Quick","reasoning":true,"thinkingLevelMap":{"high":null}}]}}}`, endpoint)
	settings := `{"defaultProvider":"fake","defaultModel":"probe","defaultThinkingLevel":"medium","modelThinkingLevels":{"fake/quick":"low"},"retry":{"enabled":false},"tuiMode":"fullscreen"}`
	if err := os.WriteFile(filepath.Join(dir, "models.json"), []byte(models), 0o600); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "settings.json"), []byte(settings), 0o600)
}

func testOK(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func enqueue(s *scenario, steps ...fakemodel.Step) {
	s.T.Helper()
	testOK(s.T, s.Model.Enqueue(fakemodel.Reply{Steps: steps}))
}

func awaitBarrier(s *scenario, barrier *fakemodel.Barrier) {
	s.T.Helper()
	ctx, cancel := context.WithTimeout(s.T.Context(), commandLimit)
	defer cancel()
	if !barrier.Wait(ctx) {
		s.T.Fatalf("model did not reach stream barrier\n%s", s.OutputTail(3000))
	}
}

func modelRequest(s *scenario, seq int) fakemodel.Request {
	s.T.Helper()
	ctx, cancel := context.WithTimeout(s.T.Context(), commandLimit)
	defer cancel()
	req, ok := s.Model.WaitRequest(ctx, seq)
	if !ok {
		s.T.Fatalf("model request %d not received\n%s", seq, s.OutputTail(30))
	}
	return req
}

func post(s *scenario, chat, text string) fakegraph.Message {
	s.T.Helper()
	msg, err := s.Graph.PostAsUser(chat, text)
	testOK(s.T, err)
	return msg
}
