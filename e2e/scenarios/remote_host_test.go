package scenarios

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
	"github.com/baaaaaaaka/pi-helper/e2e/vtclient"
)

func TestTeamsHandsOffToRemotePiHost(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "turns", "REMOTE-HOST-INPUT", harness.Options{
		Guarantees: []string{"UX:F1", "UX:F5"},
		Title:      "the Teams owner sends and cancels input on the standby host",
		Budget:     120 * time.Second,
		Seam:       sharedLeaseSeam("host-a"),
		Golden:     harness.GoldenOptions{Skip: "pih's shared session across hosts"},
	})
	modelCount(s, 3)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "remote-input")
	warmActiveWriterChat(s, control.ID, work.ID)
	path := nativeWorkPath(s, work.ID)
	retireManagedPiWriter(s, path)
	runtime := filepath.Join(s.Env.Vars["XDG_RUNTIME_DIR"], "remote")
	peer := s.NewPeer("B", harness.PeerOptions{
		Seam:    sharedLeaseSeam("host-b"),
		UserEnv: map[string]string{"XDG_RUNTIME_DIR": runtime},
	})
	testOK(t, peer.Start(s.Ctx()))
	waitLeaseReport(s, peer)
	terminal, err := connectTerminal(s, runtime, path)
	testOK(t, err)
	terminal.awaitFrame(s, func(frame vtclient.Snapshot) bool { return frame.Frames > 0 })
	checkRemoteTurnCancellation(s, work.ID)
	next := s.Token("next")
	answerPrompt(s, work.ID, "Request on the standby "+next, next)
	assertSingleFinal(s, work.ID, next)
	assertPeerQuiet(s, peer, 0)
}

func checkRemoteTurnCancellation(s *scenario, chat string) {
	s.T.Helper()
	token := s.Token("stuck")
	gate := fakemodel.NewBarrier()
	defer gate.Release()
	enqueue(s, gate, fakemodel.Text("late answer "+token))
	post(s, chat, "Remote task "+token)
	awaitBarrier(s, gate)
	checkModelPrompt(s, 2, token)
	expectCommand(s, chat, "helper cancel running", "cancel requested for running turn")
	s.Require("the standby Pi stream was cancelled", commandLimit, func() (bool, string) {
		return s.Model.InFlight() == 0, fmt.Sprint(s.Model.InFlight())
	})
	awaitMessage(s, chat, "Pi request canceled.")
}
