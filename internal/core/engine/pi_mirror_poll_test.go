package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/engine/transcript"
	"github.com/baaaaaaaka/pi-helper/internal/core/store"
)

func TestPiMirrorBatchKeepsProvenanceAcrossSlices(t *testing.T) {
	t.Parallel()
	f, fh := piBatchFixture(t, piPromptRecord("tui-user")+
		`{"type":"custom","id":"tui-input","parentId":"tui-user","customType":"pih.input","data":{"inputId":"local","entryId":"tui-user","source":"tui"}}`+"\n")
	e := &Engine{mirror: &mirrorState{startedAt: time.Unix(0, 0)}}
	info := piBatchInfo(t, fh)
	out, err := e.readMirrorBatch(context.Background(), f, fh, info)
	if err != nil || len(out) != 1 || out[0].Kind != transcript.OutputPrompt {
		t.Fatalf("TUI provenance: %#v, %v", out, err)
	}
	appendFile(t, f.src.Path, []byte(piAnswerRecord("tui-answer", "tui-input")))
	info = piBatchInfo(t, fh)
	out, err = e.readMirrorBatch(context.Background(), f, fh, info)
	if err != nil || len(out) != 0 {
		t.Fatalf("assistant before run boundary: %#v, %v", out, err)
	}
	appendFile(t, f.src.Path, []byte(piRunRecord("tui-answer")+piPromptRecord("teams-user")+
		`{"type":"custom","id":"teams-input","parentId":"teams-user","customType":"pih.input","data":{"inputId":"remote","entryId":"teams-user","source":"teams"}}`+"\n"+
		piAnswerRecord("teams-answer", "teams-input")+piRunRecord("teams-answer")))
	out, err = e.readMirrorBatch(context.Background(), f, fh, piBatchInfo(t, fh))
	if err != nil || len(out) != 1 || out[0].Kind != transcript.OutputFinal || out[0].RecordID != "tui-answer" {
		t.Fatalf("completed local and Teams runs: %#v, %v", out, err)
	}
}

func TestPiMirrorBatchContinuesPartialLineWithoutAdvancingCursor(t *testing.T) {
	t.Parallel()
	partial := `{"type":"custom","id":"large","parentId":null,"customType":"unrelated","data":"` +
		strings.Repeat("x", 3*mirrorPassMax)
	f, fh := piBatchFixture(t, partial)
	e := &Engine{mirror: &mirrorState{startedAt: time.Unix(0, 0)}}
	info := piBatchInfo(t, fh)
	for range 3 {
		out, err := e.readMirrorBatch(context.Background(), f, fh, info)
		if err != nil || len(out) != 0 {
			t.Fatalf("partial record: %#v, %v", out, err)
		}
		if f.scanPosition() >= info.Size || f.readOffset() >= info.Size {
			t.Fatal("reader stopped before the fourth slice")
		}
		f.info = info
	}
	// Allow one conservative probe after the slice that reaches the tail.
	for range 2 {
		if _, err := e.readMirrorBatch(context.Background(), f, fh, info); err != nil {
			t.Fatal(err)
		}
	}
	if f.scanPosition() != info.Size || f.readOffset() >= info.Size {
		t.Fatal("reader did not distinguish the scanned end from the complete cursor")
	}
	checkPiPartialIdle(t, e, f, info)
	appendFile(t, f.src.Path, []byte("\"}\n"))
	info = piBatchInfo(t, fh)
	if _, err := e.readMirrorBatch(context.Background(), f, fh, info); err != nil || f.readOffset() != info.Size {
		t.Fatalf("completed record: cursor %d, want %d, error %v", f.readOffset(), info.Size, err)
	}
}

func checkPiPartialIdle(t *testing.T, e *Engine, f *mirrorFile, info transcript.FileInfo) {
	t.Helper()
	e.t = ProductionTiming()
	e.convs = map[int64]*convState{1: {kind: store.KindWork, state: store.ConvParked}}
	e.statFile = func(string) (transcript.FileInfo, error) { return info, nil }
	f.src.ConvID, f.src.Inode = 1, info.Inode
	f.proof.Window = []byte{1}
	now := info.MTime.Add(time.Hour)
	at, read := e.pollMirrorFile(context.Background(), f, now, mirrorDeadline)
	if read || !at.Equal(now.Add(e.t.MirrorParkedStat)) || e.convs[1].state != store.ConvParked {
		t.Fatalf("partial record at EOF: read %t, next deadline %v, state %s", read, at, e.convs[1].state)
	}
}

func TestPiMirrorBatchCompletesForkAtItsCutoff(t *testing.T) {
	t.Parallel()
	f, fh := piBatchFixture(t, piPromptRecord("user")+
		`{"type":"custom","id":"input","parentId":"user","customType":"pih.input","data":{"inputId":"local","entryId":"user","source":"tui"}}`+"\n"+
		piAnswerRecord("answer", "input"))
	info := piBatchInfo(t, fh)
	f.historyEnd, f.historyKind = info.Size, importFork
	e := &Engine{mirror: &mirrorState{startedAt: time.Unix(0, 0)}}
	out, err := e.readMirrorBatch(context.Background(), f, fh, info)
	if err != nil || len(out) != 2 || out[1].Kind != transcript.OutputFinal || out[1].End != info.Size {
		t.Fatalf("fork final at cutoff %d: %#v, %v", info.Size, out, err)
	}
}

func piBatchFixture(t *testing.T, records string) (*mirrorFile, *os.File) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "daily.jsonl")
	header := `{"type":"session","version":3,"id":"daily","timestamp":"2026-01-01T00:00:00.000Z","cwd":"/work"}` + "\n"
	if err := os.WriteFile(path, []byte(header+records), 0600); err != nil {
		t.Fatal(err)
	}
	meta, err := transcript.ReadMeta(path)
	if err != nil {
		t.Fatal(err)
	}
	fh, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { fh.Close() })
	f := &mirrorFile{src: store.TranscriptSource{Path: meta.Path, ThreadID: meta.ID},
		tracker: transcript.NewTracker(meta.ID, 0, 0, func(string, string) bool { return false })}
	return f, fh
}

func piBatchInfo(t *testing.T, fh *os.File) transcript.FileInfo {
	t.Helper()
	info, err := transcript.StatOpen(fh)
	if err != nil {
		t.Fatal(err)
	}
	return info
}

func piPromptRecord(id string) string {
	return `{"type":"message","id":"` + id + `","parentId":null,"message":{"role":"user","content":"question"}}` + "\n"
}

func piAnswerRecord(id, parent string) string {
	return `{"type":"message","id":"` + id + `","parentId":"` + parent + `","message":{"role":"assistant","stopReason":"stop","content":[{"type":"text","text":"answer"}]}}` + "\n"
}

func piRunRecord(answer string) string {
	return `{"type":"custom","id":"run-` + answer + `","parentId":"` + answer + `","customType":"pih.run","data":{"runId":"` + answer + `","entryId":"` + answer + `","outcome":"completed"}}` + "\n"
}
