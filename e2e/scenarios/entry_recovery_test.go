package scenarios

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
	"github.com/baaaaaaaka/pi-helper/internal/app"
	"github.com/baaaaaaaka/pi-helper/internal/core/store"
	"github.com/baaaaaaaka/pi-helper/internal/service"
	"github.com/baaaaaaaka/pi-helper/internal/update/self"
)

// cxp entry/entry_test.go
func TestEntryOldAnswerAlreadyInChat(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "entry", "ENTRY-OLDANSWER", harness.Options{
		Guarantees: []string{"R-2", "R-5a", "R-7"}, Budget: 120 * time.Second,
		Title: "recover a SQLite send already present in Teams without sending it or running it again",
	})
	modelCount(s, 1)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "old-answer")
	token := s.Token("old")
	answerPrompt(s, work.ID, "Recorded request "+token, token)
	awaitMessage(s, control.ID, token)
	existing := s.SUTMessagesContaining(work.ID, answerFor(token))[0].ID
	path := entryStore(s)
	waitOutboxSettled(s, path)
	s.StopSUT()
	db := openEntryFixture(s, path)
	result, err := db.ExecContext(t.Context(), "UPDATE outbox SET state='sending',ext_msg_id=NULL,sent_at=NULL WHERE kind='final' AND body LIKE ?", "%"+token+"%")
	testOK(t, err)
	rows, err := result.RowsAffected()
	testOK(t, err)
	if rows != 1 {
		t.Fatalf("expected one delivered final in SQLite, got %d", rows)
	}
	var createdAt int64
	testOK(t, db.QueryRowContext(t.Context(), "SELECT created_at FROM outbox WHERE kind='final' AND body LIKE ?", "%"+token+"%").Scan(&createdAt))
	filter := "lastModifiedDateTime gt " + time.UnixMilli(createdAt).UTC().Add(-time.Minute).Format(time.RFC3339Nano)
	for attempt := range 2 {
		from := s.Graph.LastSeq()
		s.StartSUT()
		s.Require("the native outbox records the existing Graph message", commandLimit, func() (bool, string) {
			var state, id string
			err := db.QueryRowContext(t.Context(), "SELECT state,coalesce(ext_msg_id,'') FROM outbox WHERE kind='final' AND body LIKE ?", "%"+token+"%").Scan(&state, &id)
			return err == nil && state == "sent" && id == existing, fmt.Sprint(state, "/", id, " ", err)
		})
		pollAfter(s, work.ID)
		s.StopSUT()
		if attempt == 1 {
			reads := matchingHistoryReads(s, work.ID, filter, from)
			s.Check("restart does not request a dedicated read-back for a resolved send", reads == 0, "0", strconv.Itoa(reads))
		}
	}
	assertSingleFinal(s, work.ID, token)
	s.Check("the old answer is not posted or read as a prompt again", len(answerPosts(s, work.ID, token)) == 1 && countPrompts(s, token) == 1, "1 POST and 1 model call", fmt.Sprint(s.RequestTail(10)))
}

func matchingHistoryReads(s *scenario, chat, filter string, from int64) int {
	s.T.Helper()
	var reads int
	for _, r := range s.Graph.Requests(fakegraph.RequestFilter{Since: from, Method: "GET", ChatID: chat}) {
		query, err := url.ParseQuery(r.Query)
		testOK(s.T, err)
		if query.Get("$filter") == filter {
			reads++
		}
	}
	return reads
}

func openEntryFixture(s *scenario, path string) *sql.DB {
	s.T.Helper()
	address := url.URL{Scheme: "file", Path: path, RawQuery: "mode=rw&_pragma=busy_timeout(1000)"}
	db, err := sql.Open("sqlite", address.String())
	testOK(s.T, err)
	s.T.Cleanup(func() { testOK(s.T, db.Close()) })
	return db
}

// cxp entry/resume_check_test.go
func TestEntryResumeCheckedAgainstHistory(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "entry", "ENTRY-RESUMECHECK", harness.Options{
		Guarantees: []string{"F-MIR-4", "catch-up-silent"}, Budget: 120 * time.Second,
		Title: "a pending SQLite resume check finds the posts before the checkpoint and publishes only the suffix",
	})
	control := readyControlChat(s)
	waitMirrorReady(s)
	work, cwd := newWorkChat(s, control, "resume-check")
	path := entryStore(s)
	waitOutboxSettled(s, path)
	s.StopSUT()

	at := s.Opts.Now().Add(-time.Hour)
	prefix := []string{"resume-p1 first local prompt", "resume-a1 first local answer",
		"resume-p2 second local prompt", "resume-a2 " + strings.Repeat("a long answer split into two parts ", 8),
		"resume-p3 third local prompt", "resume-a3 last answer before the checkpoint"}
	local := seedLocalSession(s, 1, cwd, at, prefix...)
	checkpoint, err := os.Stat(local.path)
	testOK(t, err)
	suffix := []string{"resume-p4 written after the checkpoint", "resume-a4 answer after the checkpoint",
		"resume-p5 another prompt after the checkpoint", "resume-a5 another answer after the checkpoint"}
	for i := 0; i < len(suffix); i += 2 {
		appendLocalTurn(s, local.path, at, len(prefix)+i, suffix[i], suffix[i+1])
	}
	historic := s.Graph.SeedChat("19:historic-resume@thread.v2", work.Topic)
	seedResumePosts(s, historic.ID, at.Add(time.Minute), prefix)
	seedResumeCheck(s, path, work.ID, historic.ID, local, checkpoint.Size())
	work = historic
	s.StartSUT()
	awaitMessage(s, work.ID, suffix[3])
	waitOutboxSettled(s, path)
	s.StopSUT()
	s.StartSUT()
	pollAfter(s, work.ID)
	for _, text := range prefix {
		s.Check("not posted again: "+clip(text, 60), countIn(s, work.ID, text) == 0, "0 new copies", strconv.Itoa(countIn(s, work.ID, text)))
	}
	onceEach(s, work.ID, "catch-up", suffix...)
	checkResumeDecision(s, path, local.path, checkpoint.Size())
}

func checkResumeDecision(s *scenario, path, session string, checkpoint int64) {
	s.T.Helper()
	db := openEntryFixture(s, path)
	var done bool
	var resume int64
	var outcome string
	testOK(s.T, db.QueryRowContext(s.Ctx(), "SELECT done,resume,outcome FROM history_checks WHERE path=?", session).Scan(&done, &resume, &outcome))
	s.Check("the durable history decision resumes at the verified checkpoint", done && resume == checkpoint &&
		strings.Contains(outcome, "the records before the old position are in the chat"), fmt.Sprint(checkpoint), fmt.Sprint(resume, ": ", outcome))
}

func seedResumePosts(s *scenario, chat string, at time.Time, texts []string) {
	s.T.Helper()
	seed := func(label, text string) {
		at = at.Add(time.Second)
		body := "<p><strong>" + label + ":</strong></p><p>" + html.EscapeString(text) + "</p>"
		testOK(s.T, s.Graph.SeedMessage(chat, strconv.FormatInt(at.UnixMilli(), 10), at, body))
	}
	for i, text := range texts {
		if i%2 == 0 {
			seed("🧑‍💻 User", text)
		} else if i == 3 {
			half := len(text) / 2
			seed("🤖 ✅ Pi answer [part 1/2]", text[:half])
			seed("🤖 ✅ Pi answer [part 2/2]", text[half:])
		} else {
			seed("🤖 ✅ Pi answer", text)
		}
	}
}

func seedResumeCheck(s *scenario, path, chat, historic string, local localSession, offset int64) {
	s.T.Helper()
	db := openEntryFixture(s, path)
	info, err := os.Stat(local.path)
	testOK(s.T, err)
	var conv int64
	ctx := s.T.Context()
	testOK(s.T, db.QueryRowContext(ctx, "SELECT id FROM conversations WHERE ext_chat_id=?", chat).Scan(&conv))
	_, err = db.ExecContext(ctx, "UPDATE conversations SET ext_chat_id=? WHERE id=?", historic, conv)
	testOK(s.T, err)
	thread := base64.RawURLEncoding.EncodeToString([]byte(local.path + "\x00" + local.id))
	_, err = db.ExecContext(ctx, "UPDATE threads SET thread_id=? WHERE conv_id=?", thread, conv)
	testOK(s.T, err)
	_, err = db.ExecContext(ctx, "INSERT INTO transcript_sources(path,thread_id,conv_id,state,offset,line,size,mtime,updated_at) VALUES(?,?,?,'tracking',0,0,?,?,?)", local.path, thread, conv, info.Size(), info.ModTime().UnixMilli(), s.Opts.Now().UnixMilli())
	testOK(s.T, err)
	_, err = db.ExecContext(ctx, "INSERT INTO history_checks(path,conv_id,from_offset,from_line,to_offset,end_offset,done,resume,outcome) VALUES(?,?,0,0,?,?,0,0,'')", local.path, conv, offset, info.Size())
	testOK(s.T, err)
}

// cxp entry/watchdog_runtime_test.go
func TestEntryWatchdogRuntimeLegacyLauncher(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "entry", "ENTRY-WATCHDOG-LEGACY", harness.Options{
		Guarantees: []string{"entry-point", "F-XM-4"}, Budget: 90 * time.Second, NoStart: true,
		Title: "a watchdog entered by an older launcher without a pinned version follows activation and rollback",
	})
	stop := s.RunCLIAs(commandLimit, harness.CLIAs{Poll: true}, "teams", "stop")
	s.Check("watchdog fixture is stopped", stop.Code == 0, "exit 0", stop.Stdout+stop.Stderr)
	path := entryStore(s)
	work := seedWatchdogWork(s, path)
	before := s.Graph.LastSeq()
	watchdog := watchdogFixture(s)
	watchdog.start(app.Stopped)
	watchdog.checkVersions()
	s.Check("the stopped watchdog stays off Graph", len(s.Graph.Requests(fakegraph.RequestFilter{Since: before})) == 0, "0 Graph requests", fmt.Sprint(s.RequestTail(8)))
	db := openEntryFixture(s, path)
	var actual string
	testOK(t, db.QueryRowContext(t.Context(), "SELECT label FROM conversations WHERE ext_chat_id=?", work.ExtChatID).Scan(&actual))
	s.Check("the stopped watchdog preserves the native chat", actual == work.Label, work.Label, actual)
}

func seedWatchdogWork(s *scenario, path string) store.NewConversation {
	s.T.Helper()
	fixture := filepath.Join(s.T.TempDir(), "core.sqlite")
	st, err := store.OpenWith(fixture, store.Options{Now: s.Opts.Now})
	testOK(s.T, err)
	s.T.Cleanup(func() {
		if st != nil {
			testOK(s.T, st.Close())
		}
	})
	_, err = st.Acquire(store.Ident{Host: harness.MachineLabel, PID: os.Getpid()})
	testOK(s.T, err)
	work := store.NewConversation{Label: "s001", Kind: store.KindWork, Channel: "teams", ExtChatID: "19:watchdog@thread.v2"}
	testOK(s.T, st.Update(func(tx *store.Tx) error {
		_, err := tx.CreateConversation(work)
		return err
	}))
	testOK(s.T, st.Release())
	testOK(s.T, st.Close())
	st = nil
	// The production kill switch prevents writes to the destination store.
	testOK(s.T, os.Rename(fixture, path))
	return work
}

func TestEntryWatchdogRuntimeUpgradeAndRollback(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "entry", "ENTRY-WATCHDOG-RUNTIME", harness.Options{
		Guarantees: []string{"entry-point", "UX:I1"}, Budget: 90 * time.Second, NoStart: true,
		Title: "a running watchdog follows activation and rollback within the same process",
	})
	watchdog := watchdogFixture(s)
	watchdog.start(app.Owner)
	watchdog.checkVersions()
}

type watchdogRun struct {
	scenario *scenario
	runtimes self.Store
	original self.Runtime
	process  *harness.ProcessSUT
	mode     app.Mode
}

func watchdogFixture(s *scenario) *watchdogRun {
	s.T.Helper()
	root := filepath.Join(filepath.Dir(s.Env.Vars["PIH_CONFIG"]), "runtime")
	w := &watchdogRun{scenario: s, runtimes: self.Store{Root: root, GOOS: runtime.GOOS}}
	w.original = w.install("v9.9.0")
	return w
}

func (w *watchdogRun) install(version string) self.Runtime {
	s := w.scenario
	target, err := w.runtimes.Install(s.Ctx(), s.Opts.Binary, version, verifyRuntimeFile)
	testOK(s.T, err)
	return target
}

func (w *watchdogRun) start(mode app.Mode) {
	s := w.scenario
	s.T.Helper()
	w.mode = mode
	state, err := os.MkdirTemp(os.Getenv("TMPDIR"), "watchdog-")
	testOK(s.T, err)
	s.T.Cleanup(func() { testOK(s.T, os.RemoveAll(state)) })
	manager, err := service.New(service.Config{GOOS: runtime.GOOS, Home: s.Env.Home, ConfigDir: s.Env.ConfigDir,
		StateDir: state, Backend: service.LocalSupervisor})
	testOK(s.T, err)
	_, err = manager.Install(s.Ctx(), service.Spec{Executable: s.Opts.Binary, WorkingDir: s.Env.Home}, service.Prompt{})
	testOK(s.T, err)
	cfg := harness.SUTConfig{Env: s.Env, UserEnv: s.Opts.UserEnv, Seam: s.Opts.Seam, Interval: s.Opts.Interval, Graph: s.Graph}
	ready := filepath.Join(state, "ready")
	w.process = harness.NewProcessSUT(cfg, harness.ProcessSpec{Name: "pih-watchdog", Binary: "/bin/sh",
		Args: []string{"-c", "exec \"$1\" teams service supervise --state-dir \"$2\" --ready-fd=3 3>\"$3\"", "sh", w.original.Path, state, ready},
		Env:  cfg.ProcessEnv})
	testOK(s.T, w.process.Start(s.Ctx()))
	s.T.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), commandLimit)
		defer cancel()
		_, err := manager.Run(ctx, service.Stop)
		testOK(s.T, errors.Join(err, w.process.Stop(ctx)))
	})
	s.Require("local supervisor signals readiness", commandLimit, func() (bool, string) {
		b, err := readDocument(ready)
		return b == "R", fmt.Sprint(err, " ", w.process.Output())
	})
}

func (w *watchdogRun) checkVersions() {
	s := w.scenario
	pid := w.process.Pid()
	w.checkVersion(pid, w.original)
	w.checkVersion(pid, w.install("v9.9.1"))
	rolledBack, err := w.runtimes.Rollback(s.Ctx())
	testOK(s.T, err)
	w.checkVersion(pid, rolledBack)
}

func (w *watchdogRun) checkVersion(supervisorPID int, want self.Runtime) {
	s := w.scenario
	s.T.Helper()
	path := app.LocalSnapshotPath(filepath.Join(s.Env.Vars["XDG_RUNTIME_DIR"], "pih"))
	var seen string
	ok := s.Poll(commandLimit, func() bool {
		current, err := app.ReadSnapshot(path)
		if err != nil || current.Mode != w.mode {
			seen = fmt.Sprint(current.Mode, " ", err)
			return false
		}
		seen, err = os.Readlink(fmt.Sprintf("/proc/%d/exe", current.PID))
		return err == nil && seen == want.Path
	})
	s.Check("the same supervisor activates "+want.Version+" with Teams mode "+string(w.mode),
		ok && w.process.Running() && w.process.Pid() == supervisorPID, want.Path, seen)
}
