package exchange

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestTeamsExchangeSQLiteAtomicCompletionAndConditionalAck(t *testing.T) {
	anchor := filepath.Join(t.TempDir(), "core.sqlite")
	s, err := Open(anchor)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	r := CLIRequest{ID: "one", Op: "send-file", ChatID: "chat", File: "路径", Message: "plain JSON {}", Force: true}
	if err = s.Submit(r); err != nil {
		t.Fatal(err)
	}
	if err = s.Submit(r); err == nil {
		t.Fatal("request ID admitted twice")
	}
	result := CLIResult{Lines: []string{"first", "第二行"}}
	checkAtomicRollback(t, s, r, result)
	if err = s.Complete(r.ID, result, time.Unix(1, 0)); err != nil {
		t.Fatal(err)
	}
	if pending, err := s.Pending(); err != nil || pending {
		t.Fatalf("completed request pending: %v %v", pending, err)
	}
	if got, ok, err := s.Result(r.ID); err != nil || !ok || !reflect.DeepEqual(got, result) {
		t.Fatalf("result order: %+v %v", got, err)
	}
	checkWorkflowAck(t, s)
	checkQuietReadsAndAck(t, s, anchor, r.ID)
}

func checkAtomicRollback(t *testing.T, s *Store, r CLIRequest, result CLIResult) {
	t.Helper()
	if _, err := s.db.Exec(`CREATE TRIGGER fail_line BEFORE INSERT ON result_lines BEGIN SELECT RAISE(ABORT,'fail'); END`); err != nil {
		t.Fatal(err)
	}
	if err := s.Complete(r.ID, result, time.Unix(1, 0)); err == nil {
		t.Fatal("injected child failure accepted")
	}
	if got, ok, err := s.Request(r.ID); err != nil || !ok || got != r {
		t.Fatalf("request lost after rollback: %+v %v", got, err)
	}
	if _, ok, err := s.Result(r.ID); err != nil || ok {
		t.Fatalf("partial result published: %v %v", ok, err)
	}
	if _, err := s.db.Exec(`DROP TRIGGER fail_line`); err != nil {
		t.Fatal(err)
	}
}

func checkWorkflowAck(t *testing.T, s *Store) {
	t.Helper()
	if err := s.SetWorkflow("older", WorkflowRequest{Enabled: true, WebhookURLFile: "old"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetWorkflow("newer", WorkflowRequest{Enabled: false}); err != nil {
		t.Fatal(err)
	}
	if err := s.ClearWorkflow("older"); err != nil {
		t.Fatal(err)
	}
	if _, rev, ok, err := s.Workflow(); err != nil || !ok || rev != "newer" {
		t.Fatalf("older acknowledgement erased new request: %q %v", rev, err)
	}
}

func checkQuietReadsAndAck(t *testing.T, s *Store, anchor, id string) {
	t.Helper()
	before, err := os.Stat(Path(anchor))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 10; i++ {
		if _, err = s.Expire(time.Unix(0, 0)); err != nil {
			t.Fatal(err)
		}
		if _, _, err = s.Result(id); err != nil {
			t.Fatal(err)
		}
	}
	after, err := os.Stat(Path(anchor))
	if err != nil {
		t.Fatal(err)
	}
	if !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("quiet reads/cleanup wrote state")
	}
	if err = s.Ack(id); err != nil {
		t.Fatal(err)
	}
	var children int
	if err = s.db.QueryRow(`SELECT COUNT(*) FROM result_lines`).Scan(&children); err != nil {
		t.Fatal(err)
	}
	if children != 0 {
		t.Fatal("result acknowledgement left children", children)
	}
}
