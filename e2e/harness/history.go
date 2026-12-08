package harness

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"time"
)

const maxHistoryBytes = 128 << 20
const maxHistoryFixtures = 64
const maxHistoryRecords = 10_000

type HistoryRecord struct {
	At         time.Time
	Kind, Text string
}

type historyFixture struct {
	path    string
	prefix  []byte
	records []HistoryRecord
}

// TrackHistory remembers a scenario-written JSONL prefix. The SUT can append
// to it while the records already on disk stay byte-for-byte intact.
func (s *Scenario) TrackHistory(path string, records ...HistoryRecord) {
	s.T.Helper()
	if len(s.history) >= maxHistoryFixtures || len(records) > maxHistoryRecords {
		s.T.Fatal("history fixture limit reached")
	}
	data, err := readLimitedFile(path, maxHistoryBytes)
	if err != nil {
		s.T.Fatal(err)
	}
	s.history = append(s.history, historyFixture{path, data, append([]HistoryRecord(nil), records...)})
}

// ExpectOrder registers unique transcript tokens in source order.
func (s *Scenario) ExpectOrder(tokens ...string) {
	s.T.Helper()
	if len(s.order) >= maxHistoryFixtures || len(tokens) > maxHistoryRecords {
		s.T.Fatal("transcript order fixture limit reached")
	}
	s.order = append(s.order, append([]string(nil), tokens...))
}

func (s *Scenario) checkHistory(res *invResults) {
	for _, h := range s.history {
		if err := h.intact(); err != nil {
			res.add(InvLocalHistory, "%s: %v", h.path, err)
		}
	}
}

func (h historyFixture) intact() error {
	f, err := os.Open(h.path)
	if err != nil {
		return err
	}
	got := make([]byte, len(h.prefix))
	_, err = io.ReadFull(f, got)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if !bytes.Equal(got, h.prefix) {
		return fmt.Errorf("Pi session history prefix changed")
	}
	return closeErr
}

func readLimitedFile(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	data, readErr := io.ReadAll(io.LimitReader(f, limit+1))
	closeErr := f.Close()
	if readErr != nil {
		return nil, readErr
	}
	if closeErr != nil {
		return nil, closeErr
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%s exceeds %d bytes", path, limit)
	}
	return data, nil
}
