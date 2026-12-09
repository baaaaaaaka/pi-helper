package scenarios

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

const (
	bulkImageBytes  = 10_800_000
	bulkOutputBytes = 3_000_000
	hugeOutputBytes = 17 << 20
	maxGraphWrite   = 100_000
)

// cxp restart/mirror_records_test.go
func TestMirrorSurvivesBadRecords(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "restart", "MIR-BAD-RECORDS", harness.Options{
		Guarantees: []string{"F-MIR-9", "R-1", "R-44"},
		Title:      "a live TUI session with a 10.8 MB screenshot, 3 MB and 17 MiB tool outputs, a malformed line and a half-written record keeps mirroring",
		Budget:     120 * time.Second,
		Invariants: harness.Invariants{CPUBudget: 8 * time.Second},
	})
	readyMirror(s)
	control := readyControlChat(s)
	p1, a1 := s.Token("firstprompt"), s.Token("firstanswer")
	local := seedLivePiSession(s, 2, "bad-records", "", "Earlier question "+p1, "Earlier answer "+a1)
	work := waitMirrorAnswer(s, a1)
	waitOutboxSettled(s, entryStore(s))

	p2, c2, a2 := s.Token("shotprompt"), s.Token("shotcommentary"), s.Token("shotanswer")
	prompt := "What is wrong in this screenshot? " + p2
	appendBulkPiTurn(s, local.path, prompt, "Reading the logs "+c2, "The screenshot shows a crash "+a2)
	awaitMessage(s, work.ID, a2)
	p3, a3 := s.Token("splitprompt"), s.Token("splitanswer")
	final := "First half of the answer, " + strings.Repeat("then more text, ", 40) + "and the end " + a3
	appendSplitPiTurn(s, work.ID, local.path, "And now? "+p3, final)
	pollAfter(s, control.ID)
	for _, text := range [...]string{a1, prompt, c2, a2, p3, final} {
		n := countIn(s, work.ID, text)
		s.Check("mirrored once: "+text, n == 1, "1", fmt.Sprint(n))
	}
	checkBulkGraphWrites(s)
}

const (
	imageMark  = "iVBORw0KGgoAAAANSUhEUgAA"
	toolMark   = "E2E-TOOL-OUTPUT-LINE "
	hugeMark   = "E2E-HUGE-OUTPUT-LINE "
	badMark    = "E2E-MALFORMED-RECORD"
	futureMark = "E2E-UNKNOWN-RECORD"
)

func appendBulkPiTurn(s *scenario, path, prompt, progress, answer string) {
	at := s.Opts.Now().UTC()
	user := piEntry(at, 3, prompt)
	user["message"].(map[string]any)["content"] = []map[string]string{
		{"type": "text", "text": prompt},
		{"type": "image", "mimeType": "image/png", "data": strings.Repeat(imageMark, bulkImageBytes/len(imageMark))},
	}
	step := piEntry(at, 4, progress)
	step["message"].(map[string]any)["stopReason"] = "toolUse"
	for _, row := range [...]map[string]any{user, step,
		bulkToolResult(at, 5, toolMark, bulkOutputBytes),
		bulkToolResult(at, 6, hugeMark, hugeOutputBytes),
		{"type": "e2e-future-record", "text": futureMark},
	} {
		appendPiBytes(s, path, encodePiEntry(s, row))
	}
	appendPiBytes(s, path, []byte(`{"type":"message","message":"`+badMark+"\n"))
	last := piEntry(at, 8, answer)
	appendPiBytes(s, path, []byte(`{"type":"message","id":"00000007","parentId":"00000006","message":{"role":42}}`+"\n"))
	last["parentId"] = "00000007"
	appendPiBytes(s, path, encodePiEntry(s, last))
	s.TrackHistory(path,
		harness.HistoryRecord{At: at, Kind: "user", Text: prompt},
		harness.HistoryRecord{At: at, Kind: "commentary", Text: progress},
		harness.HistoryRecord{At: at, Kind: "assistant", Text: answer},
	)
}

func piEntry(at time.Time, id int, text string) map[string]any {
	entry, _ := seedLocalMessage(at, fmt.Sprintf("%08x", id), fmt.Sprintf("%08x", id-1), text, id-1)
	return entry
}

func bulkToolResult(at time.Time, id int, mark string, size int) map[string]any {
	entry := piEntry(at, id, "")
	entry["message"] = map[string]any{"role": "toolResult", "toolCallId": fmt.Sprintf("tool-%d", id),
		"toolName": "bash", "content": []map[string]string{{"type": "text", "text": strings.Repeat(mark, size/len(mark))}},
		"isError": false, "timestamp": at.UnixMilli()}
	return entry
}

func encodePiEntry(s *scenario, entry map[string]any) []byte {
	data, err := json.Marshal(entry)
	testOK(s.T, err)
	return append(data, '\n')
}

func appendPiBytes(s *scenario, path string, data []byte) {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	testOK(s.T, err)
	_, err = f.Write(data)
	testOK(s.T, errors.Join(err, f.Close()))
}

func appendSplitPiTurn(s *scenario, chat, path, prompt, final string) {
	at := s.Opts.Now().UTC()
	user, assistant := piEntry(at, 9, prompt), piEntry(at, 10, final)
	user["parentId"], assistant["parentId"] = "00000008", "split-input"
	appendPiBytes(s, path, encodePiEntry(s, user))
	appendPiBytes(s, path, encodePiEntry(s, map[string]any{"type": "custom", "customType": "pih.input", "id": "split-input",
		"parentId": "00000009", "data": map[string]string{"inputId": "split-run", "source": "tui", "entryId": "00000009"}}))
	data := encodePiEntry(s, assistant)
	cut := bytes.Index(data, []byte("then more text"))
	if cut < 0 {
		s.T.Fatal("split point absent from Pi record")
	}
	appendPiBytes(s, path, data[:cut])
	awaitMessage(s, chat, prompt)
	info, err := os.Stat(path)
	testOK(s.T, err)
	s.Require("mirror sees the incomplete tail before the remaining bytes arrive", commandLimit, func() (bool, string) {
		_, _, size, err := piSourceCheckpoint(s, path)
		return err == nil && size >= info.Size(), fmt.Sprintf("size=%d err=%v", size, err)
	})
	n := countIn(s, chat, "First half of the answer")
	s.Check("a partial JSON record is never posted", n == 0, "0 posts", fmt.Sprint(n))
	appendPiBytes(s, path, data[cut:])
	appendPiBytes(s, path, encodePiEntry(s, map[string]any{"type": "custom", "customType": "pih.run", "id": "split-end",
		"parentId": "0000000a", "data": map[string]string{"runId": "split-run", "outcome": "completed", "entryId": "0000000a"}}))
	s.TrackHistory(path,
		harness.HistoryRecord{At: at, Kind: "user", Text: prompt},
		harness.HistoryRecord{At: s.Opts.Now().UTC(), Kind: "assistant", Text: final},
	)
	awaitMessage(s, chat, final)
}

func checkBulkGraphWrites(s *scenario) {
	var leaks []string
	largest := 0
	for _, req := range s.Graph.Requests(fakegraph.RequestFilter{}) {
		if req.Method == "GET" {
			continue
		}
		largest = max(largest, len(req.Body))
		for _, mark := range [...]string{imageMark + imageMark, toolMark, hugeMark, badMark, futureMark} {
			if strings.Contains(req.Body, mark) {
				leaks = append(leaks, req.Route+" contains "+mark)
			}
		}
	}
	s.Check("large data and invalid records stay out of Teams", len(leaks) == 0, "0 leaks", fmt.Sprint(leaks))
	s.Check("Graph writes stay below 100 KB", largest < maxGraphWrite, "<100 KB", fmt.Sprint(largest))
}

func piSourceCheckpoint(s *scenario, path string) (inode, offset, size int64, err error) {
	address := url.URL{Scheme: "file", Path: entryStore(s), RawQuery: "mode=ro&_pragma=busy_timeout(1000)"}
	db, err := sql.Open("sqlite", address.String())
	if err != nil {
		return 0, 0, 0, err
	}
	defer func() { testOK(s.T, db.Close()) }()
	err = db.QueryRowContext(s.T.Context(), "SELECT inode, offset, size FROM transcript_sources WHERE path=?", path).Scan(&inode, &offset, &size)
	return
}
