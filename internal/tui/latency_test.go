package tui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/history"
	"github.com/gdamore/tcell/v2"
)

func TestPTYFirstFrame(t *testing.T) {
	root := os.Getenv("PIH_TEST_L_INDEX")
	if root == "" {
		t.Skip("PIH_TEST_L_INDEX is unset")
	}
	cfg := history.Config{
		Root: filepath.Join(root, "sessions"), CachePath: filepath.Join(root, "cache.sqlite"),
		Report: func(err error) { t.Log(err) },
	}
	catalog, err := history.NewCatalog(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if os.Getenv("PIH_TEST_INDEX_BUILD") != "" {
		start := time.Now()
		published := false
		projects, err := catalog.Initial(ctx, func(projects []history.Project) {
			published = len(projects) > 0
			t.Logf("recent page at %s", time.Since(start))
		})
		if err != nil || len(projects) != 100 {
			t.Fatalf("L-INDEX projects %d: %v", len(projects), err)
		}
		t.Logf("indexed %d projects at %s, fallback=%v", len(projects), time.Since(start), published)
		return
	}
	done := errors.New("first frame shown")
	_, _, err = RunHistory(ctx, catalog, Options{DefaultCwd: "/bench/index/00", OnReady: func() error {
		return done
	}}, AttachOptions{})
	if !errors.Is(err, done) {
		t.Fatal(err)
	}
}

// Replay cxp's navigation against a populated simulation screen. Measure the
// response distribution as well as the standard allocation counters.
func BenchmarkReplayKeyP95(b *testing.B) {
	const samples = 4096
	project := history.Project{Path: "/bench/index/00"}
	for i := range 1000 {
		project.Sessions = append(project.Sessions, history.Session{SessionID: time.Unix(int64(i), 0).String(), FirstPrompt: "Fixture message"})
	}
	screen := tcell.NewSimulationScreen("UTF-8")
	if err := screen.Init(); err != nil {
		b.Fatal(err)
	}
	defer screen.Fini()
	screen.SetSize(160, 50)
	state := newTestState([]history.Project{project})
	state.focus = "sessions"
	opts := Options{}
	ch := make(chan previewEvent, 1)
	if err := draw(screen, state, opts, ch); err != nil {
		b.Fatal(err)
	}
	keys := [...]tcell.Key{tcell.KeyDown, tcell.KeyUp, tcell.KeyTab, tcell.KeyLeft, tcell.KeyRight}
	durations := make([]time.Duration, min(samples, b.N))
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		start := time.Now()
		key := tcell.NewEventKey(keys[i%len(keys)], 0, 0)
		if _, err := handleKey(context.Background(), screen, state, opts, key); err != nil {
			b.Fatal(err)
		}
		if err := draw(screen, state, opts, ch); err != nil {
			b.Fatal(err)
		}
		durations[i%len(durations)] = time.Since(start)
	}
	b.StopTimer()
	slices.Sort(durations)
	p95 := durations[(95*len(durations)+99)/100-1]
	b.ReportMetric(float64(p95)/float64(time.Millisecond), "p95-ms")
	if b.N >= samples && p95 > 5*time.Millisecond {
		b.Fatalf("B-LAT-2 P95 = %s", p95)
	}
}
