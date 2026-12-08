package scenarios

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

func readyMirror(s *scenario) string {
	s.T.Helper()
	readyControlChat(s)
	waitMirrorReady(s)
	before := knownChats(s)
	answer := "Probe answer " + s.Token("probe")
	seedLivePiSession(s, 1, "probe-1", "", "Probe session", answer)
	probe := waitNewWorkChat(s, before, "history watcher probe mirrored")
	awaitMessage(s, probe.ID, answer)
	path := entryStore(s)
	waitOutboxSettled(s, path)
	return path
}

func waitMirrorReady(s *scenario) {
	s.T.Helper()
	// The initial scan silently baselines existing sessions.
	db, err := openMirrorStore(s)
	testOK(s.T, err)
	defer func() { testOK(s.T, db.Close()) }()
	s.Require("mirror initial scan committed", commandLimit, func() (bool, string) {
		var ready string
		err := db.QueryRowContext(s.T.Context(), "SELECT value FROM meta WHERE key='engine_mirror_initialized'").Scan(&ready)
		return err == nil && ready == "1", fmt.Sprint(ready, err)
	})
}

func openMirrorStore(s *scenario) (*sql.DB, error) {
	address := url.URL{Scheme: "file", Path: entryStore(s), RawQuery: "mode=ro&_pragma=busy_timeout(1000)"}
	return sql.Open("sqlite", address.String())
}

// cxp restart/progress_catchup_test.go
func TestMirrorOfflineProgressAndCompaction(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "restart", "MIR-PROGRESS-CATCHUP", harness.Options{
		Guarantees: []string{"F-MIR-4", "R-1", "R-2"},
		Title:      "commentary written while helper is stopped is caught up once before its answer",
		Budget:     90 * time.Second,
	})
	store := readyMirror(s)
	control := readyControlChat(s)
	before := knownChats(s)
	first := "live answer " + s.Token("liveanswer")
	local := seedLivePiSession(s, 2, "progress-catchup", "live commentary", "A local prompt", first)
	work := waitNewWorkChat(s, before, "the local session has a work chat")
	awaitMessage(s, work.ID, first)
	waitOutboxSettled(s, store)
	s.StopSUT()

	prompt := "history prompt " + s.Token("oldprompt")
	progress := "history progress " + s.Token("oldprogress")
	answer := "history answer " + s.Token("oldanswer")
	appendPiRecords(s, local.path, 3, prompt, progress, answer)
	appendPiBytes(s, local.path, []byte("{\"type\":\"compaction\",\"id\":\"00000007\",\"parentId\":\"00000006\",\"firstKeptEntryId\":\"00000004\",\"summary\":\"Private compacted context\",\"tokensBefore\":10}\n"))
	s.StartSUT()
	awaitMessage(s, work.ID, answer)
	awaitMessage(s, work.ID, "Context compacted")
	waitOutboxSettled(s, store)
	s.StopSUT()
	s.StartSUT()
	pollAfter(s, control.ID)
	pollAfter(s, work.ID)

	var all strings.Builder
	for _, m := range s.SUTMessages(work.ID) {
		all.WriteString(m.PlainText())
		all.WriteByte('\n')
	}
	text := all.String()
	checkImportedOnce(s, work.ID, prompt, progress, answer, "Context compacted")
	s.Check("compaction notice omits its private summary", !strings.Contains(text, "Private compacted context"), "no private summary", text)
	inOrder := orderedPair(text, prompt, progress) && orderedPair(text, progress, answer)
	s.Check("history preserves complete source order across two restarts", inOrder, "prompt, progress, answer", fmt.Sprint(inOrder))
	modelCount(s, 0)
}

type mirrorRewrite struct {
	s        *scenario
	db       *sql.DB
	path     string
	inode    int64
	expected string
}

func (r *mirrorRewrite) checkpoint() (inode, offset int64, err error) {
	err = r.db.QueryRowContext(r.s.T.Context(), "SELECT inode,offset FROM transcript_sources WHERE path=?", r.path).Scan(&inode, &offset)
	return
}

func (r *mirrorRewrite) replace(lines func([][]byte) [][]byte) {
	r.s.T.Helper()
	r.checkFile()
	replacement := bytes.Join(lines(bytes.Split([]byte(r.expected), []byte{'\n'})), []byte{'\n'})
	tmp := r.path + ".tmp"
	testOK(r.s.T, os.WriteFile(tmp, replacement, 0600))
	testOK(r.s.T, os.Rename(tmp, r.path))
	r.expected = string(replacement)
	r.s.Require("replacement checkpoint committed before live append", commandLimit, func() (bool, string) {
		inode, offset, err := r.checkpoint()
		done := err == nil && inode != r.inode && offset >= int64(len(replacement))
		if done {
			r.inode = inode
		}
		return done, fmt.Sprintf("inode=%d offset=%d err=%v", inode, offset, err)
	})
}

func (r *mirrorRewrite) appendTurn(previous int, prompt, answer string) {
	r.s.T.Helper()
	r.checkFile()
	body, _ := piTurnRecords(r.s, previous, prompt, "", answer)
	appendPiBytes(r.s, r.path, body)
	r.expected += string(body)
}

func (r *mirrorRewrite) checkFile() {
	r.s.T.Helper()
	actual, err := readDocument(r.path)
	testOK(r.s.T, err)
	r.s.Check("mirror leaves the rewritten Pi source intact", actual == r.expected, "the exact fixture bytes", fmt.Sprint(len(actual)))
}

// cxp restart/mirror_records_test.go
func TestMirrorFollowsReplacedPiSession(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "restart", "MIR-REWRITE", harness.Options{
		Guarantees: []string{"F-MIR-7", "R-2", "R-44"},
		Title:      "Codex replaces a mirrored rollout (shorter, then longer, new inode): only new turns are posted, once",
		Budget:     120 * time.Second,
	})
	readyMirror(s)
	control := readyControlChat(s)
	var turns []string
	for _, label := range []string{"one", "two", "three", "four"} {
		turns = append(turns, "Question "+label+" "+s.Token(label+"prompt"), "Answer "+label+" "+s.Token(label+"answer"))
	}
	before := knownChats(s)
	at := time.Now().UTC()
	local, _ := createLocalSession(s, 2, s.Env.WorkDir(t, "rewrite"), at, "", turns[:4]...)
	expected, err := readDocument(local.path)
	testOK(t, err)
	testOK(t, os.Chtimes(local.path, at, at))
	work := waitNewWorkChat(s, before, "the session is mirrored into a work chat")
	waitMirrorPost(s, work.ID, turns[3])
	waitMirrorTitleNotice(s, control.ID, work.ID, 3, turns[0])
	db, err := openMirrorStore(s)
	testOK(t, err)
	defer func() { testOK(t, db.Close()) }()
	r := mirrorRewrite{s: s, db: db, path: local.path, expected: expected}
	r.inode, _, err = r.checkpoint()
	testOK(t, err)

	r.rewriteTurns(control.ID, work.ID, turns)
	r.checkFile()
	pollAfter(s, control.ID)
	assertLocalTurns(s, work.ID, turns)
	for _, answer := range [...]string{turns[1], turns[3], turns[5], turns[7]} {
		chats := chatsWithSUTText(s, answer)
		s.Check("the replaced file keeps its work chat", len(chats) == 1 && chats[0].ID == work.ID, "one unchanged work chat", fmt.Sprint(chats))
	}
	checkImportedOnce(s, work.ID, turns...)
	s.Check("turns appended after recovery stay live", len(s.SUTMessagesContaining(work.ID, "Recovered history")) == 0, "0 recovery posts", "replacement catch-up")
	s.Check("the replaced session stays in its one chat", len(knownChats(s)) == len(before)+1, "one new chat", fmt.Sprint(len(knownChats(s))-len(before)))
	modelCount(s, 0)
}

func (r *mirrorRewrite) rewriteTurns(control, work string, turns []string) {
	s := r.s
	s.T.Helper()
	r.replace(func(lines [][]byte) [][]byte {
		// Keep the original first prompt for the third answer's notice.
		return append([][]byte{lines[0], lines[1], bytes.Replace(lines[3], []byte(`"parentId":"00000002"`), []byte(`"parentId":"00000001"`), 1)}, lines[4:]...)
	})
	const unread = "POST /chats/{chat}/markChatUnreadForUser"
	waitMirrorRequest(s, "both initial unread marks", 2, func(req fakegraph.Request) bool {
		return req.ChatID == work && req.Route == unread && req.Status == 204
	})

	// The sender computes the title after the unread mark. Pause that mark
	// until the longer replacement is committed so the title reads that file.
	reached, resume := make(chan struct{}), make(chan struct{})
	s.Graph.AddFault(fakegraph.Fault{Kind: fakegraph.FaultLatency, Route: unread, ChatID: work, Times: 1,
		Pause: func(ctx context.Context) {
			close(reached)
			select {
			case <-resume:
			case <-ctx.Done():
			}
		},
	})
	func() {
		defer close(resume)
		r.appendTurn(4, turns[4], turns[5])
		ctx, cancel := context.WithTimeout(s.T.Context(), commandLimit)
		defer cancel()
		select {
		case <-reached:
		case <-ctx.Done():
			s.T.Fatalf("third unread mark did not reach fake Graph: %v", ctx.Err())
		}
		r.replace(r.longer)
	}()

	waitMirrorPost(s, work, turns[5])
	waitMirrorTitleNotice(s, control, work, 4, turns[0])
	r.appendTurn(6, turns[6], turns[7])
	waitMirrorPost(s, work, turns[7])
	waitMirrorTitleNotice(s, control, work, 5, turns[2])
}

func (r *mirrorRewrite) longer(lines [][]byte) [][]byte {
	lines[2] = bytes.Replace(lines[2], []byte(`"parentId":"00000001"`), []byte(`"parentId":null`), 1)
	lines = append(lines[:1], lines[2:]...)
	padding := bytes.Repeat([]byte{' '}, len(r.expected)/len(lines)+1)
	for i, line := range lines[:len(lines)-1] {
		lines[i] = append(append([]byte(nil), line...), padding...)
	}
	return lines
}

func waitMirrorPost(s *scenario, chat, text string) {
	s.T.Helper()
	waitMirrorRequest(s, text, 1, func(req fakegraph.Request) bool {
		return mirrorPost(req, chat) && strings.Contains(req.Body, text)
	})
}

func waitMirrorTitleNotice(s *scenario, control, work string, n int, want string) {
	s.T.Helper()
	link := teamsChatURL(work)
	req := waitMirrorRequest(s, "mirror notices linking to "+work, n, func(req fakegraph.Request) bool {
		return mirrorPost(req, control) && strings.Contains(req.Body, link)
	})
	if !strings.Contains(req.Body, want) {
		s.T.Fatalf("mirror notice %d: want chat title %q, got %s", n, want, req.Body)
	}
}

func mirrorPost(req fakegraph.Request, chat string) bool {
	return req.ChatID == chat && req.Route == "POST /chats/{chat}/messages" && req.Status == 201
}

func waitMirrorRequest(s *scenario, label string, n int, match func(fakegraph.Request) bool) fakegraph.Request {
	s.T.Helper()
	ctx, cancel := context.WithTimeout(s.T.Context(), commandLimit)
	defer cancel()
	req, ok := s.Graph.WaitRequest(ctx, n, match)
	if !ok {
		s.T.Fatalf("waiting for Graph request %d for %s: %v", n, label, ctx.Err())
	}
	return req
}
