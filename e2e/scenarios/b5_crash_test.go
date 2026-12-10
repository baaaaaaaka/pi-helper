package scenarios

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

type crashWork struct{ chat, token string }

const b5Interrupted = "Pi request interrupted before the helper could confirm a final answer."
const b5NotStarted = "The previous request did not run: the helper stopped before Pi accepted it."

// cxp crash/b5_kill_running_turn_test.go
func TestB5KillDuringRunningTurn(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "crash", "B-5", harness.Options{
		Guarantees: []string{"B-5", "R-5b", "R-32", "R-33", "R-1", "R-2"},
		Title:      "kill -9 with turns running (with and without progress) / not started; restart reports each once and keeps the thread",
		Budget:     150 * time.Second, NoStart: true,
		Golden: harness.GoldenOptions{FinishedNotices: "the chats finish together after the restart"},
	})
	modelCount(s, 6)
	flag, ready := blockPiBootstrap(s, "b5-z")
	s.StartSUT()
	control := readyControlChat(s)
	work := make([]crashWork, 0, 3)
	for i, name := range [...]string{"b5-x", "b5-y", "b5-z"} {
		chat, _ := newWorkChat(s, control, name)
		work = append(work, crashWork{chat.ID, s.Token([...]string{"streaming", "lost", "notstarted"}[i])})
	}
	progress := "Looking at the files now."
	playPiCrashProgress(s, work[0], progress)
	holdPiCrashTurn(s, work[1])
	post(s, work[2].chat, "Long task "+work[2].token)
	s.Require("third Pi host enters its launch barrier", commandLimit, func() (bool, string) {
		_, err := os.Stat(ready)
		return err == nil, fmt.Sprint(err)
	})
	s.Check("the third launch has no recorded model request", countPrompts(s, work[2].token) == 0, "0", s.OutputTail(15))
	paths := []string{nativeWorkPath(s, work[0].chat), nativeWorkPath(s, work[1].chat)}
	for i, path := range paths {
		checkPiTurnKey(s, work[i].chat, path)
	}
	s.CrashSUT()
	testOK(t, os.Remove(flag))
	s.StartSUT()
	verifyB5Recovery(s, control.ID, work, paths)
}

func blockPiBootstrap(s *scenario, name string) (string, string) {
	s.T.Helper()
	flag := filepath.Join(s.Env.Root, "hold-pi-launch")
	ready := filepath.Join(s.Env.Root, "pi-launch-held")
	module := filepath.Join(s.Env.Root, "launch-barrier.mjs")
	// Gate the launcher so every real Pi import keeps the pinned SDK cache key.
	entry := s.Opts.UserEnv["PIH_HOST_ENTRY"]
	program := fmt.Sprintf("import {existsSync, writeFileSync} from 'node:fs';\n"+
		"if (process.cwd().endsWith(%q) && existsSync(%q)) {\n"+
		"  writeFileSync(%q, 'held');\n  const socket = new (await import('node:net')).Server();\n  socket.listen(0, '127.0.0.1');\n  await new Promise(() => {});\n}\nawait import(%q);\n",
		"/"+name, flag, ready, entry)
	testOK(s.T, os.WriteFile(module, []byte(program), 0o600))
	testOK(s.T, os.WriteFile(flag, nil, 0o600))
	s.Opts.UserEnv["PIH_HOST_ENTRY"] = module
	return flag, ready
}

func playPiCrashProgress(s *scenario, work crashWork, progress string) {
	gate := fakemodel.NewBarrier()
	s.T.Cleanup(gate.Release)
	enqueue(s, fakemodel.Text(progress), fakemodel.ToolCall{Name: "bash", Arguments: "{\"command\":\"true\"}"})
	enqueue(s, gate)
	post(s, work.chat, "Long task "+work.token)
	awaitBarrier(s, gate)
	_, seen := s.WaitSUTMessage(work.chat, progress, commandLimit)
	s.Check("X streams progress before the daemon is killed", seen, progress, lastSUT(s, work.chat))
}

func holdPiCrashTurn(s *scenario, work crashWork) {
	gate := fakemodel.NewBarrier()
	s.T.Cleanup(gate.Release)
	enqueue(s, gate)
	post(s, work.chat, "Long task "+work.token)
	awaitBarrier(s, gate)
}

func checkPiTurnKey(s *scenario, chat, path string) {
	s.T.Helper()
	db, err := openMirrorStore(s)
	testOK(s.T, err)
	defer func() { testOK(s.T, db.Close()) }()
	var key string
	testOK(s.T, db.QueryRowContext(s.Ctx(), "SELECT turn_key FROM turns JOIN conversations ON conversations.id=turns.conv_id WHERE ext_chat_id=? ORDER BY turns.id DESC LIMIT 1", chat).Scan(&key))
	body, err := readDocument(path)
	testOK(s.T, err)
	s.Check("the Teams turn key is on a native Pi input", key != "" && strings.Contains(body, "\"customType\":\"pih.input\"") &&
		strings.Contains(body, "\"inputId\":\""+key+"\""), "pih.input with durable Teams turn key", clip(body, 400))
}

func verifyB5Recovery(s *scenario, control string, work []crashWork, paths []string) {
	s.T.Helper()
	for i, c := range work {
		want, requests := b5NotStarted, 0
		if i < len(paths) {
			want, requests = b5Interrupted, 1
			if i == 0 {
				requests++ // the second provider call includes progress's tool result
			}
		}
		_, _ = s.WaitSUTMessage(c.chat, want, commandLimit)
		token := s.Token([...]string{"nextx", "nexty", "nextz"}[i])
		answerPrompt(s, c.chat, "Next request "+token, token)
		awaitMessage(s, control, token)
		assertSingleFinal(s, c.chat, token)
		s.Check("one terminal notice before the new request's answer", countIn(s, c.chat, b5Interrupted)+countIn(s, c.chat, b5NotStarted) == 1 &&
			inOrder(scenarioChatText(s, c.chat), want, answerFor(token)), want, scenarioChatText(s, c.chat))
		s.Check("recovery does not replay the killed request", countPrompts(s, c.token) == requests, fmt.Sprint(requests), fmt.Sprint(countPrompts(s, c.token)))
		path := nativeWorkPath(s, c.chat)
		if i < len(paths) {
			s.Check("the new request continues the same native session", path == paths[i], paths[i], path)
		}
		checkPiTurnKey(s, c.chat, path)
	}
}
