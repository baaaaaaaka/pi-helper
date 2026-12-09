package piagent

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/agent/pitranscript"
	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
	"github.com/baaaaaaaka/pi-helper/internal/core/engine"
	"github.com/baaaaaaaka/pi-helper/internal/core/exchange"
)

func TestTranscriptTargetResolvesAliasAndChecksHeader(t *testing.T) {
	dir := t.TempDir()
	path := dir + string(filepath.Separator) + "." + string(filepath.Separator) + "work.jsonl"
	if err := os.WriteFile(path, []byte(s2aHeader), 0600); err != nil {
		t.Fatal(err)
	}
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, read := range []func(context.Context, session.SessionID) (*pitranscript.Tree, error){
		readTarget, readRecentTarget,
	} {
		id := session.SessionID{Path: path, HeaderID: "work"}
		tree, err := read(t.Context(), id)
		if err != nil || tree.Session.Path != canonical {
			t.Fatalf("aliased transcript: tree=%+v err=%v", tree, err)
		}
		id.HeaderID = "replaced"
		if _, err := read(t.Context(), id); err == nil {
			t.Fatal("accepted a transcript with the wrong session header")
		}
	}
}

func TestS2ACancelPinsExecutionBeforeSelectingCurrentAttempt(t *testing.T) {
	a := New(Config{})
	r := newAttempt(target{}, "input-B", Endpoint{})
	defer r.stopWait()
	if err := a.register(1, r); err != nil {
		t.Fatal(err)
	}
	err := a.InterruptExecution(t.Context(), 1, "input-A")
	if err != nil || !r.begin() {
		t.Fatalf("execution B was cancelled by the cancellation of A: %v", err)
	}
}

func TestS2ASteerFindsEvidenceBeyondTreeLimit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "large.jsonl")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	const header = `{"type":"session","version":3,"id":"large","cwd":"/work"}` + "\n"
	if _, err := f.WriteString(header); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Seek(513<<20, 0); err != nil {
		t.Fatal(err)
	}
	const tail = `
{"type":"message","id":"user","parentId":null,"message":{"role":"user","content":"redirect"}}
{"type":"custom","customType":"pih.input","id":"mapping","parentId":"user","data":{"inputId":"steer","entryId":"user","source":"teams"}}
`
	if _, err := f.WriteString(tail); err != nil {
		t.Fatal(err)
	}
	a := New(Config{})
	thread := ThreadID(session.SessionID{Path: path, HeaderID: "large"})
	got, _, err := a.ObserveSteer(t.Context(), 1, thread, "steer", "active")
	if err != nil || got != "active" {
		t.Fatalf("steer evidence = %q, %v", got, err)
	}
}

func TestS2ARemoteRecoveryFollowsPendingAndRunningRequests(t *testing.T) {
	id := session.SessionID{Path: filepath.Join(t.TempDir(), "work.jsonl"), HeaderID: "work"}
	mail, err := exchange.Open(filepath.Join(t.TempDir(), "core.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer mail.Close()
	route := func(session.SessionID) (string, string, error) { return "peer", "work.jsonl", nil }
	a := New(Config{Remote: &Remote{Mailbox: mail, Route: route}})
	req := exchange.HostRequest{ID: "request", Host: "peer", SessionPath: "work.jsonl", SessionID: "work"}
	if err := mail.SubmitHost(req); err != nil {
		t.Fatal(err)
	}
	const header = `{"type":"session","version":3,"id":"work","cwd":"/work"}` + "\n"
	const live = `{"type":"message","id":"user","parentId":null,"message":{"role":"user","content":"request"}}
{"type":"custom","customType":"pih.input","id":"mapping","parentId":"user","data":{"inputId":"request","entryId":"user","source":"teams"}}
`
	thread := ThreadID(id)
	t.Run("pending", func(t *testing.T) {
		if err := os.WriteFile(id.Path, []byte(header), 0600); err != nil {
			t.Fatal(err)
		}
		out, found, watch, err := a.LookupRecovery(t.Context(), 1, thread, req.ID)
		if err != nil || found || !watch {
			t.Fatalf("pending remote request: outcome=%+v found=%v watch=%v err=%v", out, found, watch, err)
		}
	})
	t.Run("running", func(t *testing.T) {
		err := mail.DeliverHost(t.Context(), req.Host, req.ID, time.Unix(1, 0), func(context.Context, exchange.HostRequest) (exchange.CLIResult, error) {
			return exchange.CLIResult{}, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(id.Path, []byte(header+live), 0600); err != nil {
			t.Fatal(err)
		}
		out, found, watch, err := a.LookupRecovery(t.Context(), 1, thread, req.ID)
		if err != nil || !found || out.Status != engine.StatusInProgress || !watch {
			t.Fatalf("running remote request: outcome=%+v found=%v watch=%v err=%v", out, found, watch, err)
		}
	})
}

func TestS2ARemoteAdmissionCarriesSharedFilesRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "core-files")
	r := Remote{FilesDir: root}
	req, err := r.request(engine.TurnRequest{TurnKey: "input", Text: "Attachment " + filepath.Join(root, "uploads", "sample.pdf")},
		"peer", "work.jsonl", "work")
	if err != nil {
		t.Fatal(err)
	}
	peerRoot := filepath.Join(t.TempDir(), "core-files")
	if req.MessageAtFilesDir(peerRoot) != "Attachment "+filepath.Join(peerRoot, "uploads", "sample.pdf") {
		t.Fatal("remote prompt still uses the owner's mount path")
	}
}
