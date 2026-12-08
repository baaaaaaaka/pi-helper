package scenarios

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp cost/cost_test.go
func TestDelegationInboxReadPressure(t *testing.T) {
	harness.Parallel(t)
	host, err := os.Hostname()
	testOK(t, err)
	s := newScenario(t, "cost", "INBOX", harness.Options{
		Guarantees: []string{"F-XM-2", "R-14", "R-12"}, Budget: 120 * time.Second,
		Hostname: host, Seam: harness.Seam{ProductionTiming: true, Hostname: host},
		Args: []string{"--machine-registry"}, Title: "idle helper with machine registry: inbox reads <= 1/min, no idle writes",
	})
	control := readyControlChat(s)
	var inbox string
	s.Require("machine inbox created", commandLimit, func() (bool, string) {
		for _, c := range s.Graph.Chats() {
			if strings.Contains(c.Topic, "Machine Inbox") {
				inbox = c.ID
			}
		}
		return inbox != "", fmt.Sprint(s.Graph.Chats())
	})
	s.Require("initial registry card is published", commandLimit, func() (bool, string) {
		count := countIn(s, "", "PIH_REGISTRY_CARD_V1")
		return count == 1, fmt.Sprint(count)
	})
	waitOutboxSettled(s, entryStore(s))
	probe := measureIdle(s, control.ID)
	reads := len(s.Graph.Requests(fakegraph.RequestFilter{Since: probe.from, Method: "GET", ChatID: inbox}))
	s.Check("at most one idle inbox read in the observation window", reads <= 1, "≤1 read", fmt.Sprint(reads))
	s.Check("no idle Graph writes", probe.writes == 0, "0", fmt.Sprint(probe.writes))
}

const idleWindow = 30 * time.Second

func TestIdleCost(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "cost", "IDLE", harness.Options{
		Guarantees: []string{"R-14", "R-22"}, Budget: 150 * time.Second,
		Seam:  harness.Seam{ProductionTiming: true},
		Title: "6 recently created work chats: bounded reads, no writes, CPU <= 1% of a core",
	})
	control := readyControlChat(s)
	modelCount(s, 0)
	work := createIdleChats(s, control.ID)
	waitOutboxSettled(s, entryStore(s))
	probe := measureIdle(s, control.ID)
	for _, chat := range work {
		reads := len(s.Graph.Requests(fakegraph.RequestFilter{Since: probe.from, Method: "GET", ChatID: chat}))
		maxReads := int(probe.span/(2*time.Second)) + 2
		s.Check("recent chat stays within its 2s read tier", reads >= 1 && reads <= maxReads, fmt.Sprintf("1..%d", maxReads), fmt.Sprint(reads))
	}
	s.Check("no idle Graph writes", probe.writes == 0, "0", fmt.Sprint(probe.writes))
	s.Check("idle CPU is at most 1% of a core", probe.cpu <= probe.span/100, "≤1%", fmt.Sprintf("%s in %s", probe.cpu, probe.span))
}

func createIdleChats(s *scenario, control string) []string {
	s.T.Helper()
	const chats = 6
	before := knownChats(s)
	for i := range chats {
		post(s, control, "new "+s.Env.WorkDir(s.T, fmt.Sprintf("idle-%d", i)))
	}
	work := make([]string, 0, chats)
	s.Require("six Work chats are ready and announced after the burst", time.Minute, func() (bool, string) {
		work = work[:0]
		for _, chat := range s.Graph.Chats() {
			if !before[chat.ID] && countIn(s, chat.ID, "Work chat is ready") == 1 {
				work = append(work, chat.ID)
			}
		}
		announced := countIn(s, control, "Work chat created")
		return len(work) == chats && announced == chats, fmt.Sprintf("%d ready, %d announced", len(work), announced)
	})
	return work
}

type idleObservation struct {
	from      int64
	writes    int
	span, cpu time.Duration
}

func measureIdle(s *scenario, control string) idleObservation {
	s.T.Helper()
	const maxPolls = 64
	proc := s.SUT.(*harness.ProcessSUT)
	from, initial := s.Graph.LastSeq(), proc.CPUTime()
	begin := from
	start := time.Now()
	for range maxPolls {
		next, ok := s.WaitPolled(control, from, commandLimit)
		if !ok {
			s.T.Fatal("control polling stopped during the idle observation")
		}
		from = next
		if time.Since(start) >= idleWindow {
			break
		}
	}
	// Poll events bound the interval for the live process measurement.
	span := time.Since(start)
	if span < idleWindow {
		s.T.Fatalf("observed %s of a %s idle window", span, idleWindow)
	}
	return idleObservation{from: begin, writes: countGraphWrites(s, s.SUT.Instance(), begin), span: span, cpu: proc.CPUTime() - initial}
}
