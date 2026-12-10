package engine

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/engine/internal/rollout"
	"github.com/baaaaaaaka/pi-helper/internal/core/engine/transcript"
	"github.com/baaaaaaaka/pi-helper/internal/core/store"
)

// appendCompaction appends a context compaction as Pi writes it: the
// compacted record (replacement history) and its context_compacted event.
func appendCompaction(t *testing.T, path string) {
	t.Helper()
	ts := `{"timestamp":"` + time.Now().UTC().Format("2006-01-02T15:04:05.000Z") + `",`
	appendFile(t, path, []byte(ts+`"type":"compacted","payload":{"message":"","replacement_history":[{"type":"message","role":"user","content":[{"type":"input_text","text":"earlier"}]}]}}`+"\n"+
		ts+`"type":"event_msg","payload":{"type":"context_compacted"}}`+"\n"))
}

// mentionsCovered counts the control-chat @mentions of finals.
func (r *rig) mentionsCovered(ctl string) int {
	n := 0
	for _, m := range r.own(ctl, "Pi finished") {
		if !m.MentionsOwner {
			r.t.Fatalf("notification without mention: %q", m.Text)
		}
		n++ // one final each (owner ruling 2026-11-05, Q3)
	}
	return n
}

func (r *rig) requireMirrorNoticeCount(want int) {
	r.t.Helper()
	var pending bool
	if err := r.st.Read(func(tx *store.Tx) error {
		var err error
		pending, err = tx.HasNotifications()
		return err
	}); err != nil {
		r.t.Fatal(err)
	}
	if pending {
		r.t.Fatal("unexpected pending owner notification")
	}
	// A notice moves from the pending table to the outbox in one commit.
	rows, err := r.st.OutboxByKeyPrefix("notify:")
	if err != nil {
		r.t.Fatal(err)
	}
	if len(rows) != want {
		r.t.Fatalf("owner notification outbox has %d rows, want %d", len(rows), want)
	}
}

// v0.1.20 mirrored a live local session's commentary and compactions as
// Pi status and notified the owner of every live mirrored final and of
// a live local session (turn_completed and local_session_started; here without a
// Workflow card, so as control-chat @mentions), never in the work chat.
func TestLiveMirroredFinalsNotifyTheOwner(t *testing.T) {
	t.Parallel()
	r, sessions := mirrorRig(t, func(c *Config) { c.Timing.ChatRate = c.Timing.Tick })
	ctl := r.control()
	r.mirrorInitialised() // a live session, not one found at start
	w, err := rollout.New(sessions, t.TempDir(), rollout.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.AppendTurn(rollout.Turn{Prompt: "live prompt one", Commentary: "live commentary one", Answer: "live answer one"}); err != nil {
		t.Fatal(err)
	}
	local := r.localChat()
	r.wait("first final notified", func() bool { return r.mentionsCovered(ctl) == 1 })
	r.wait("session notified", func() bool { return len(r.own(ctl, "New local Pi chat detected")) == 1 })
	if m := r.own(ctl, "New local Pi chat detected")[0]; !m.MentionsOwner || !strings.Contains(m.Text, "Chat:") {
		t.Fatalf("session notification: %+v", m)
	}
	appendCompaction(t, w.Path)
	if _, err := w.AppendTurn(rollout.Turn{Prompt: "live prompt two", Answer: "live answer two"}); err != nil {
		t.Fatal(err)
	}
	r.wait("second answer", func() bool { return len(r.own(local, "live answer two")) == 1 })
	checkLiveMirrorPosts(t, r, local)
	r.wait("second final notified", func() bool { return r.mentionsCovered(ctl) == 2 })
	r.requireMirrorNoticeCount(3)
	if n := r.mentionsCovered(ctl); n != 2 {
		t.Fatalf("mentions cover %d finals, want 2", n)
	}
	if n := len(r.own(ctl, "New local Pi chat detected")); n != 1 {
		t.Fatalf("%d session notifications", n)
	}
	// The persisted announcement must also suppress the startup summary.
	r.stop()
	r.start()
	r.control()
	r.wait("restart catch-up settled", func() bool { return !r.e.catchUpReading.Load() })
	r.e.announcePass()
	summaries, err := r.st.OutboxByKeyPrefix("announce:")
	if err != nil {
		t.Fatal(err)
	}
	if len(summaries) != 0 || len(r.own(ctl, "New local Pi chats")) != 0 {
		t.Fatal("a live session's chat was announced again after restart")
	}
	for _, m := range r.own(local, "") {
		if m.MentionsOwner {
			t.Fatalf("work-chat post mentions the owner: %q", m.Text)
		}
	}
}

func checkLiveMirrorPosts(t *testing.T, r *rig, local string) {
	t.Helper()
	// v0.1.20's live mirror: commentary and compaction as Pi status,
	// in file order, notifying nobody.
	var got []string
	for _, m := range r.own(local, "") {
		got = append(got, m.Text)
	}
	want := []string{
		"🔧 Helper:\nLocal Pi chat detected: s001.",
		"🧑\u200d💻 User:\nlive prompt one",
		"🤖 ⏳ Pi status:\nlive commentary one",
		// The model line of the turn (2026-11-07; the rollout's
		// turn_context, no tier recorded: standard).
		"🤖 ✅ Pi answer:\nlive answer one\n---\n🔧 Helper: model - gpt-5-codex\n🔧 Helper: ✅ Pi finished responding.",
		"🤖 ⏳ Pi status:\n" + transcript.CompactText,
		"🧑\u200d💻 User:\nlive prompt two",
		"🤖 ✅ Pi answer:\nlive answer two\n---\n🔧 Helper: model - gpt-5-codex\n🔧 Helper: ✅ Pi finished responding.",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("local chat:\n%q\nwant:\n%q", got, want)
	}
}

func writeCatchUpTurns(t *testing.T, r *rig, sessions string) *rollout.Writer {
	t.Helper()
	// A session that began while the helper was down (not its first run,
	// which baselines what exists): found at start, caught up.
	r.mirrorInitialised()
	r.stop()
	w, err := rollout.New(sessions, t.TempDir(), rollout.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"old one", "old two"} {
		if _, err := w.AppendTurn(rollout.Turn{Prompt: "prompt " + p, Commentary: "commentary " + p, Answer: "answer " + p}); err != nil {
			t.Fatal(err)
		}
		appendCompaction(t, w.Path)
	}
	return w
}

// Catch-up mirrors records present when the source starts catching up.
// Only finals appended after it reaches the end notify the owner.
func TestCatchUpFinalsDoNotNotify(t *testing.T) {
	t.Parallel()
	r, sessions := mirrorRig(t, func(c *Config) { c.Timing.ChatRate = c.Timing.Tick })
	ctl := r.control()
	w := writeCatchUpTurns(t, r, sessions)
	r.start()
	local := r.localChat()
	r.wait("catch-up mirrored", func() bool { return len(r.own(local, "answer old two")) == 1 })
	r.requireMirrorNoticeCount(0)
	if n := r.mentionsCovered(ctl); n != 0 {
		t.Fatalf("catch-up finals notified (%d)", n)
	}
	if n := len(r.own(ctl, "New local Pi chat detected")); n != 0 {
		t.Fatalf("session found at start notified (%d)", n)
	}
	for _, text := range []string{"commentary old one", "commentary old two"} {
		if len(r.own(local, text)) != 1 {
			t.Fatalf("missing catch-up status %q", text)
		}
	}
	checkCatchUpAnnouncement(t, r, ctl, local)

	// Live from here on.
	if _, err := w.AppendTurn(rollout.Turn{Prompt: "prompt new", Commentary: "commentary new", Answer: "answer new"}); err != nil {
		t.Fatal(err)
	}
	r.wait("live final notified", func() bool { return r.mentionsCovered(ctl) == 1 })
	if got := r.own(local, "commentary new"); len(got) != 1 {
		t.Fatalf("live status notices: %+v", got)
	}

	// Behind its file across a restart: catch-up again.
	r.stop()
	if _, err := w.AppendTurn(rollout.Turn{Prompt: "prompt while down", Commentary: "commentary while down", Answer: "answer while down"}); err != nil {
		t.Fatal(err)
	}
	r.start()
	r.wait("restart catch-up mirrored", func() bool { return len(r.own(local, "answer while down")) == 1 })
	r.requireMirrorNoticeCount(1)
	if n := r.mentionsCovered(ctl); n != 1 {
		t.Fatalf("mentions cover %d finals after the restart catch-up, want 1", n)
	}
	if n := len(r.own(local, "commentary while down")); n != 1 {
		t.Fatalf("restart catch-up commentary count %d", n)
	}
	if _, err := w.AppendTurn(rollout.Turn{Prompt: "prompt after", Answer: "answer after"}); err != nil {
		t.Fatal(err)
	}
	r.wait("live final after restart notified", func() bool { return r.mentionsCovered(ctl) == 2 })
	r.requireMirrorNoticeCount(2)
	if n := len(r.own(local, "answer")); n != 5 {
		t.Fatalf("%d answers in the chat, want 5", n)
	}
	if n := len(r.own(ctl, "New local Pi chats")); n != 1 {
		t.Fatalf("%d summaries of new chats across the restart, want 1", n)
	}
}

func checkCatchUpAnnouncement(t *testing.T, r *rig, ctl, local string) {
	t.Helper()
	// Teams lists the chat once it is opened, so the summary includes a link.
	r.wait("caught-up chat announced", func() bool { return len(r.own(ctl, "New local Pi chats (1)")) == 1 })
	if m := r.own(ctl, "New local Pi chats")[0]; !m.MentionsOwner || !strings.Contains(m.Text, "s001") || !strings.Contains(m.Text, "fake://chat/"+local) {
		t.Fatalf("summary of new chats: %+v", m)
	}
	if info, _ := r.ch.Chat(local); info.Title != "💬 m - prompt old one" {
		t.Fatalf("caught-up chat titled %q", info.Title)
	}
}
