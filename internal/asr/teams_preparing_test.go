package asr_test

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/internal/asr"
	"github.com/baaaaaaaka/pi-helper/internal/channel/teams"
	"github.com/baaaaaaaka/pi-helper/internal/core/engine"
	"github.com/baaaaaaaka/pi-helper/internal/core/store"
	"github.com/baaaaaaaka/pi-helper/internal/core/voice"
	"github.com/baaaaaaaka/pi-helper/internal/testseam"
)

const (
	voiceChat        = "voice-setup"
	preparingText    = "Voice transcription pending: voice recognition is still being prepared (first-time download). nothing to do; the message will be transcribed when setup finishes."
	graphPostMessage = "POST /chats/{chat}/messages"
)

func TestTeamsFirstVoicePreparationNotice(t *testing.T) {
	recognizer, release := asr.NewGatedSetupFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	graph := startVoiceEngine(t, ctx, recognizer)
	waitVoiceGraph(t, ctx, graph, "GET /chats/{chat}/messages", "")

	_, err := graph.PostVoiceAsUser(voiceChat, "first.ogg", []byte("first voice sample"))
	checkVoiceE2E(t, err)
	waitVoiceGraph(t, ctx, graph, graphPostMessage, preparingText)
	checkOnePreparingNotice(t, graph)
	release()
	waitVoiceGraph(t, ctx, graph, graphPostMessage, "heard first voice sample")

	_, err = graph.PostVoiceAsUser(voiceChat, "second.ogg", []byte("second voice sample"))
	checkVoiceE2E(t, err)
	waitVoiceGraph(t, ctx, graph, graphPostMessage, "heard second voice sample")
	checkOnePreparingNotice(t, graph)
}

func startVoiceEngine(t *testing.T, ctx context.Context, recognizer asr.Transcriber) *fakegraph.Server {
	t.Helper()
	graph := fakegraph.New(fakegraph.Options{})
	t.Cleanup(graph.Close)
	token, _ := graph.IssueTokens("voice-e2e")
	seam, err := testseam.Parse("endpoint=" + graph.URL())
	checkVoiceE2E(t, err)
	ch, err := teams.New(teams.Config{HTTP: seam.Client(&http.Client{}), Tokens: voiceToken(token)})
	checkVoiceE2E(t, err)
	t.Cleanup(func() { checkVoiceE2E(t, ch.Close()) })
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "core.sqlite"))
	checkVoiceE2E(t, err)
	t.Cleanup(func() { checkVoiceE2E(t, st.Close()) })
	_, err = st.Acquire(store.Ident{Host: "voice-e2e", BootID: "test", PID: 1})
	checkVoiceE2E(t, err)
	graph.SeedChat(voiceChat, "Voice setup")
	checkVoiceE2E(t, st.Update(func(tx *store.Tx) error {
		id, err := tx.CreateConversation(store.NewConversation{
			Label: "s001", Kind: store.KindWork, Channel: "teams", ExtChatID: voiceChat,
			Title: "Voice setup", TitleSource: "user",
		})
		if err != nil {
			return err
		}
		return tx.Bind(store.Thread{ConvID: id, ThreadID: "voice-thread", Cwd: dir})
	}))

	e, err := engine.New(engine.Config{
		Store: st, Channel: ch, Agent: voiceAgent{}, FilesDir: filepath.Join(dir, "files"),
		Transcriber: voice.New(recognizer, ""), Timing: engine.FastTiming(50 * time.Millisecond),
	})
	checkVoiceE2E(t, err)
	ctx, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- e.Run(ctx) }()
	t.Cleanup(func() {
		stop()
		if err := <-done; !errors.Is(err, ctx.Err()) {
			t.Errorf("engine shutdown: %v", err)
		}
	})
	return graph
}

func waitVoiceGraph(t *testing.T, ctx context.Context, graph *fakegraph.Server, route, text string) {
	t.Helper()
	if _, ok := graph.WaitRequest(ctx, 1, func(r fakegraph.Request) bool {
		return r.ChatID == voiceChat && r.Route == route && r.Status/100 == 2 && strings.Contains(r.Body, text)
	}); !ok {
		t.Fatalf("no successful %s containing %q in %s: %v", route, text, voiceChat, graph.Requests(fakegraph.RequestFilter{ChatID: voiceChat, Route: route}))
	}
}

func checkOnePreparingNotice(t *testing.T, graph *fakegraph.Server) {
	t.Helper()
	var notices []string
	for _, msg := range graph.Messages(voiceChat) {
		text := msg.PlainText()
		if strings.Contains(text, "Voice transcription pending:") || strings.Contains(text, "Voice recognition is being set up") {
			notices = append(notices, text)
		}
	}
	if len(notices) != 1 || !strings.HasSuffix(strings.TrimSpace(notices[0]), preparingText) {
		t.Fatalf("got %q, want one notice with %q", notices, preparingText)
	}
}

func checkVoiceE2E(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

type voiceToken string

func (s voiceToken) Token(context.Context) (string, error)           { return string(s), nil }
func (s voiceToken) Refresh(context.Context, string) (string, error) { return string(s), nil }

type voiceAgent struct{ engine.Agent }

func (voiceAgent) Prepare(context.Context) error { return nil }
func (voiceAgent) Maintain()                     {}
func (voiceAgent) Close()                        {}

func (voiceAgent) Run(_ context.Context, req engine.TurnRequest, hooks engine.TurnHooks) (engine.TurnOutcome, error) {
	hooks.Started(req.TurnKey)
	for _, spoken := range [...]string{"first voice sample", "second voice sample"} {
		if strings.Contains(req.Text, spoken) {
			return engine.TurnOutcome{CodexTurnID: req.TurnKey, Status: engine.StatusCompleted, Final: "heard " + spoken}, nil
		}
	}
	return engine.TurnOutcome{}, errors.New("model did not receive the voice transcript")
}
