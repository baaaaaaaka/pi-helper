package piagent

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
)

type realEnv struct {
	agent *Adapter
	hosts *fixtureHosts
	model *fakemodel.Server
	cwd   string
}

type fixtureHosts struct {
	t              testing.TB
	node, entry    string
	root, cwd, dir string
	mu             sync.Mutex
	parent         *fixtureHost
	child          *fixtureHost
}

type fixtureHost struct {
	target target
	ep     Endpoint
	cmd    *exec.Cmd
}

func (h *fixtureHost) Endpoint() Endpoint { return h.ep }
func (h *fixtureHost) Release()           {}

func realFixture(t testing.TB) realEnv {
	t.Helper()
	if os.Getenv("PIH_M07B_REAL") != "1" {
		t.Skip("set PIH_M07B_REAL=1 inside the isolated Pi fixture container")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	h := &fixtureHosts{t: t, node: node, entry: os.Getenv("PIH_PI_ENTRY"), root: root,
		dir: filepath.Join(root, "agent"), cwd: filepath.Join(root, "project")}
	model := fakemodel.New()
	t.Cleanup(model.Close)
	writeFixtureConfig(t, h, model.URL())
	agent := New(Config{Hosts: h, Pi: PiModels{Node: node, Entry: h.entry, Cwd: h.cwd, AgentDir: h.dir}})
	t.Cleanup(agent.Close)
	return realEnv{agent: agent, hosts: h, model: model, cwd: h.cwd}
}

func writeFixtureConfig(t testing.TB, h *fixtureHosts, url string) {
	t.Helper()
	for _, dir := range []string{h.dir, h.cwd, filepath.Join(h.dir, "sessions")} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	models := `{"providers":{"fake":{"baseUrl":"` + url + `","api":"openai-completions","apiKey":"fixture","models":[{"id":"probe","name":"Probe","reasoning":true,"input":["text","image"]}]}}}`
	settings := `{"defaultProvider":"fake","defaultModel":"probe","defaultThinkingLevel":"low","retry":{"enabled":false},"tuiMode":"fullscreen"}`
	for name, body := range map[string]string{"models.json": models, "settings.json": settings} {
		if err := os.WriteFile(filepath.Join(h.dir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func (f realEnv) reply(t *testing.T, steps ...fakemodel.Step) {
	t.Helper()
	if err := f.model.Enqueue(fakemodel.Reply{Steps: steps}); err != nil {
		t.Fatal(err)
	}
}

func (h *fixtureHosts) Prepare(context.Context) error { return nil }
func (h *fixtureHosts) Maintain()                     {}
func (h *fixtureHosts) Close()                        {}

func (h *fixtureHosts) Acquire(ctx context.Context, _ int64, id session.SessionID, _ string) (HostLease, error) {
	if id.Path == "" {
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.parent == nil {
			var err error
			h.parent, err = h.start("p", "")
			if err != nil {
				return nil, err
			}
		}
		return h.parent, nil
	}
	lease, ok, err := h.Find(ctx, id)
	if !ok && err == nil {
		err = errors.New("fixture session is unavailable")
	}
	return lease, err
}

func (h *fixtureHosts) Find(_ context.Context, id session.SessionID) (HostLease, bool, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, host := range []*fixtureHost{h.parent, h.child} {
		if host != nil && host.target.session() == id {
			return host, true, nil
		}
	}
	return nil, false, nil
}

func (h *fixtureHosts) Fork(_ context.Context, snapshot ForkSnapshot) (session.SessionID, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	path := filepath.Join(h.dir, "sessions", "child.jsonl")
	if err := snapshot.Write(path, "forked-test-session", time.Unix(0, 0)); err != nil {
		return session.SessionID{}, err
	}
	child, err := h.start("c", path)
	if err != nil {
		return session.SessionID{}, err
	}
	h.child = child
	return child.target.session(), nil
}

func (h *fixtureHosts) Kill(int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.parent.cmd.Process.Kill(); err != nil {
		h.t.Error(err)
	}
}

func (h *fixtureHosts) start(name, file string) (*fixtureHost, error) {
	ep := Endpoint{Socket: filepath.Join(h.root, name), Token: "private-fixture-token"}
	args := []string{"testdata/host.ts", ep.Socket, h.cwd, filepath.Join(h.dir, "sessions"), h.dir}
	if file != "" {
		args = append(args, file)
	}
	cmd := exec.CommandContext(h.t.Context(), h.node, args...)
	cmd.Env = append(os.Environ(), "PIH_HOST_TOKEN="+ep.Token, "PI_CODING_AGENT_DIR="+h.dir)
	cmd.Stderr = os.Stderr
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	h.t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	in := bufio.NewScanner(pipe)
	if !in.Scan() {
		return nil, errors.Join(errors.New("Pi fixture did not report ready"), in.Err())
	}
	var target target
	if err := json.Unmarshal(in.Bytes(), &target); err != nil {
		return nil, err
	}
	return &fixtureHost{target, ep, cmd}, nil
}
