package tui

import (
	"context"
	"testing"

	"github.com/baaaaaaaka/pi-helper/internal/history"
	"github.com/gdamore/tcell/v2"
)

func TestSelectSessionCtrlNDuringBlockedInitialLoad(t *testing.T) {
	screen := tcell.NewSimulationScreen("UTF-8")

	started, stopped := make(chan struct{}), make(chan struct{})
	cwd := t.TempDir()
	selection, err := SelectSession(context.Background(), Options{Screen: screen,
		DefaultCwd: cwd,
		LoadProjects: func(ctx context.Context) ([]history.Project, error) {
			close(started)
			<-ctx.Done()
			close(stopped)
			return nil, ctx.Err()
		},
		OnReady: func() error {
			receive(t, started)
			return screen.PostEvent(tcell.NewEventKey(tcell.KeyCtrlN, 0, tcell.ModNone))
		},
	})
	if err != nil || selection == nil || selection.Cwd != cwd || selection.Session.SessionID != "" {
		t.Fatalf("blocked loader prevented new session: %+v %v", selection, err)
	}
	receive(t, stopped)
}
