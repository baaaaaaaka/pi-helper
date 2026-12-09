package engine

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/channel"
	"github.com/baaaaaaaka/pi-helper/internal/core/engine/transcript"
	"github.com/baaaaaaaka/pi-helper/internal/core/store"
)

// mirrorRead reads and commits a single bounded batch.
func (e *Engine) mirrorRead(ctx context.Context, f *mirrorFile, info transcript.FileInfo) {
	if !e.convOpen(f.src.ConvID) {
		e.removeMirrorFile(f)
		return
	}
	if f.legacyRealign {
		return
	}
	if mirrorIdentityChanged(f.proof, f.src, info, f.readOffset()) ||
		(!f.openVerified && f.proof.ReadEnd > f.src.Offset) {
		e.queueMirrorRebind(f, info)
		return
	}
	fh, err := os.Open(f.src.Path)
	if err != nil {
		e.mirrorBlocked(f, true)
		return
	}
	defer fh.Close()
	actual, err := transcript.StatOpen(fh)
	if err != nil || !sameMirrorIdentity(actual, info) || actual.Size < info.Size {
		return
	}
	if !e.matchMirrorWindow(f, fh, actual) {
		return
	}
	if f.tracker == nil {
		f.tracker = e.mirrorTracker(f)
	}
	err = e.advanceMirrorBatch(ctx, f, fh, actual)
	if errors.Is(err, transcript.ErrPiCursorChanged) {
		e.queueMirrorRebind(f, actual)
		return
	}
	if err != nil {
		e.logf("mirror %s: %v", filepath.Base(f.src.Path), err)
		e.resetMirrorReader(f)
	}
}

func (e *Engine) matchMirrorWindow(f *mirrorFile, fh *os.File, info transcript.FileInfo) bool {
	if len(f.proof.Window) != 0 {
		window, err := mirrorWindow(fh, f.src.Offset)
		if err != nil || !bytes.Equal(window, f.proof.Window) {
			e.queueMirrorRebind(f, info)
			return false
		}
	}
	e.mirrorBlocked(f, false)
	return true
}

func (e *Engine) advanceMirrorBatch(ctx context.Context, f *mirrorFile, fh *os.File, info transcript.FileInfo) error {
	outs, err := e.readMirrorBatch(ctx, f, fh, info)
	if err != nil {
		return err
	}
	if f.ownershipErr != nil {
		err := f.ownershipErr
		f.ownershipErr = nil
		return fmt.Errorf("check Pi turn ownership: %w", err)
	}
	thread := f.mirrorThread()
	records, err := e.renderMirrorBatch(ctx, f, thread, outs)
	if err != nil {
		return err
	}
	if !f.retryAt.IsZero() {
		e.resetMirrorReader(f)
		return nil
	}
	cursor, err := e.prepareMirrorCursor(f, fh, info)
	if err != nil {
		return fmt.Errorf("prepare checkpoint: %w", err)
	}
	after, err := transcript.StatOpen(fh)
	if err != nil || !sameMirrorIdentity(after, info) || after.Size < info.Size ||
		(after.Size == info.Size && !after.MTime.Equal(info.MTime)) {
		e.resetMirrorReader(f)
		return nil
	}
	effects, err := e.commitMirrorBatch(f, thread, records, info, cursor)
	if err != nil {
		return fmt.Errorf("commit checkpoint: %w", err)
	}
	e.finishMirrorBatch(f, records, info, cursor, effects)
	return nil
}

func (f *mirrorFile) mirrorThread() string {
	if f.ns != "" {
		return f.ns
	}
	if thread := f.tracker.ThreadID(); thread != "" {
		return thread
	}
	return f.src.ThreadID
}

type mirrorDelivery struct {
	o    transcript.Output
	msgs []store.OutMsg
}

func (e *Engine) renderMirrorBatch(ctx context.Context, f *mirrorFile, thread string, outs []transcript.Output) ([]mirrorDelivery, error) {
	var records []mirrorDelivery
	for _, o := range outs {
		if o.Kind == transcript.OutputDialog && f.catchingUp(o) {
			continue
		}
		if o.Kind == transcript.OutputEnd {
			records = append(records, mirrorDelivery{o: o})
			continue
		}
		if o.End <= f.proven && (o.Kind == transcript.OutputPrompt || o.Kind == transcript.OutputFinal) {
			continue // The Teams history check already found this record.
		}
		complete, err := e.st.RepresentedRecord(transcript.MirrorKeyPrefix(thread, o.RecordID))
		if err != nil {
			return nil, err
		}
		if complete {
			continue // Do not stage the attachments of an already posted answer.
		}
		msgs, err := e.renderMirrorMode(ctx, f.src.ConvID, thread, o, !f.catchingUp(o), o.End <= f.historyEnd)
		if err != nil {
			e.backoffMirrorRender(f, err)
			return nil, nil
		}
		records = append(records, mirrorDelivery{o: o, msgs: msgs})
	}
	f.fails, f.retryAt = 0, time.Time{}
	return records, nil
}

func (e *Engine) backoffMirrorRender(f *mirrorFile, err error) {
	f.fails++
	back := min(e.t.MirrorStat<<min(f.fails, 8), 5*time.Minute)
	f.retryAt = e.now().Add(back)
	if f.fails <= 3 || f.fails%20 == 0 {
		e.logf("mirror render %s (%d in a row, retry in %s): %v", filepath.Base(f.src.Path), f.fails, back, err)
	}
}

type mirrorCursor struct {
	off, line int64
	proof     *store.MirrorCheckpoint
	hash      mirrorHash
	saved     store.SourceInfo
}

func (e *Engine) prepareMirrorCursor(f *mirrorFile, fh *os.File, info transcript.FileInfo) (mirrorCursor, error) {
	off, line := f.tracker.Resume()
	if off == 0 && f.src.Offset > 0 {
		off = 1 // The store never moves a source back to zero.
	}
	next := mirrorCursor{off: off, line: line, hash: f.proofHash, saved: sourceInfo(f.tracker.Info())}
	end := f.tracker.Offset()
	changed := len(f.proof.Window) == 0 || off != f.src.Offset || end != f.proof.ReadEnd || f.proof.Device != info.Device
	if end < f.proof.ReadEnd {
		h, err := next.hash.extend(fh, f.src.Offset, end)
		next.off, next.line, next.hash = f.src.Offset, f.src.Line, h
		return next, err
	}
	if changed {
		proof, h, err := f.checkpoint(fh, info.Device, off, line, end)
		next.proof, next.hash = &proof, h
		return next, err
	}
	return next, nil
}

func (e *Engine) finishMirrorBatch(f *mirrorFile, records []mirrorDelivery, info transcript.FileInfo, cursor mirrorCursor, result mirrorEffects) {
	e.settledMirrorProgress(f.src.ConvID, records)
	f.src.Offset, f.src.Line, f.src.Size, f.src.MTime, f.src.Inode = cursor.off, cursor.line, info.Size, ms(info.MTime), info.Inode
	if cursor.off >= f.historyEnd {
		f.historyEnd = 0
	}
	f.infoSaved = cursor.saved
	if cursor.proof != nil {
		f.proof = *cursor.proof
	}
	f.proofHash, f.openVerified, f.info = cursor.hash, true, info
	if result.liveThrough > 0 {
		e.markLive(f.src.ConvID, result.liveThrough)
	}
	if result.created {
		class := sendMirror
		if result.liveThrough > 0 {
			class = sendLive
		}
		e.requestChat(f.src.ConvID, class)
	}
	if result.woke {
		if err := e.update(func(tx *store.Tx) error { _, err := e.refresh(tx, f.src.ConvID); return err }); err != nil {
			e.logf("mirror: refresh woken chat %d: %v", f.src.ConvID, err)
		}
		e.logf("mirror: woke %d (local activity)", f.src.ConvID)
	}
	if result.activity || result.woke || result.released {
		e.heat(f.src.ConvID)
	}
	if result.posted > 0 || result.woke || result.released {
		e.wakeSender()
	}
}

func (e *Engine) settledMirrorProgress(conv int64, records []mirrorDelivery) {
	for _, r := range records {
		if r.o.Kind != transcript.OutputEnd {
			continue
		}
		local, err := e.progressOwner("", r.o.TurnID, e.st.TranscriptProgressTurn)
		if err != nil {
			e.logf("mirror progress ownership: %v", err)
			continue
		}
		done, err := e.st.TranscriptProgressDone(local)
		if err != nil {
			e.logf("mirror progress: %v", err)
			continue
		}
		if done {
			e.mu.Lock()
			if cs := e.convs[conv]; cs != nil && (cs.running == nil || cs.running.turnID == local) {
				cs.transcriptOpen = false
			}
			e.mu.Unlock()
		}
	}
}

func (e *Engine) readMirrorBatch(ctx context.Context, f *mirrorFile, fh *os.File, info transcript.FileInfo) ([]transcript.Output, error) {
	if _, pi := transcript.ParsePiThreadID(f.src.ThreadID); pi {
		return e.readPiMirrorBatch(ctx, f, info)
	}
	off := f.tracker.Offset()
	if info.Size == f.info.Size && !info.MTime.Equal(f.info.MTime) {
		f.scan = transcript.BatchReader{}
	}
	if info != f.info {
		if err := f.scan.Verify(fh, off, info.Size); err != nil {
			return nil, err
		}
	}
	lines, next, err := f.scan.Read(fh, off, info.Size, mirrorPassMax, mirrorPassRecords)
	if err != nil {
		return nil, err
	}
	out := f.tracker.Feed(lines)
	f.tracker.Advance(next)
	if f.tracker.Offset() >= info.Size && info.MTime.Before(e.mirror.startedAt) {
		// The abandoned turn will not get another record to decide it.
		out = append(out, f.tracker.Settle()...)
	}
	return out, nil
}

func (e *Engine) resetMirrorReader(f *mirrorFile) {
	f.ownershipErr = nil
	f.tracker = e.mirrorTracker(f)
	f.scan = transcript.BatchReader{}
	f.piScanEnd = 0
}

// renderMirror renders one mirrored record as v0.1.20 did: a prompt under
// "🧑‍💻 User:", an answer under "🤖 ✅ Pi answer:" with the completion
// footer, a commentary or compaction notice under "🤖 ⏳ Pi status:"; a
// long one carries "[part i/n]" in every part's header. None mentions the
// owner in the work chat.
func (e *Engine) renderMirror(ctx context.Context, conv int64, thread string, o transcript.Output, live bool) ([]store.OutMsg, error) {
	return e.renderMirrorMode(ctx, conv, thread, o, live, false)
}

func (e *Engine) renderMirrorMode(ctx context.Context, conv int64, thread string, o transcript.Output, live, history bool) ([]store.OutMsg, error) {
	mode := mirrorCurrent
	if history {
		mode = mirrorSavedHistory
	}
	o, files := e.mirrorArtifacts(conv, thread, o, mode)
	var doc channel.RichDoc
	switch {
	case o.User || o.Kind == transcript.OutputPrompt:
		doc = userDoc(strings.TrimSpace(o.Text))
	case o.Kind == transcript.OutputDialog:
		doc = statusDoc("Pi is waiting for TUI input.")
	case o.Kind == transcript.OutputStatus || o.Kind == transcript.OutputCompact:
		doc = statusDoc(o.Text) // commentary, compaction: Pi status
	default:
		doc = answerDoc(o.Text)
	}
	doc = scheduledDoc(doc, o)
	if live && o.Kind == transcript.OutputFinal {
		doc.Notes = modelNotes(TurnInfo{Model: o.Info.Model})
	}
	parts, err := e.ch.Render(ctx, doc)
	if err != nil {
		return nil, err
	}
	group := ""
	if o.Kind == transcript.OutputStatus && o.TurnID != "" {
		group = "mirror:" + thread + ":" + o.TurnID
	}
	out := make([]store.OutMsg, 0, len(parts))
	for _, p := range parts {
		alternate := ""
		if o.LegacyRecordID != "" {
			alternate = transcript.MirrorKey(thread, o.LegacyRecordID, p.Index)
		}
		out = append(out, store.OutMsg{AlternateKey: alternate, DeliveryKey: o.Key(thread, p.Index), Kind: store.OutMirror, Part: p.Index, Parts: p.Count,
			Body: p.Body, BodyHash: hashBytes(p.Hash), ProgressGroup: group})
	}
	return append(out, files...), nil
}

type mirrorRenderMode int

const (
	mirrorCurrent mirrorRenderMode = iota
	mirrorSavedHistory
)

// Artifact staging is separate from rendering so the transaction can
// atomically commit the text and the corresponding file deliveries.
func (e *Engine) mirrorArtifacts(conv int64, thread string, o transcript.Output, mode mirrorRenderMode) (transcript.Output, []store.OutMsg) {
	if o.Kind != transcript.OutputFinal || !hasArtifactFence(o.Text) {
		return o, nil
	}
	if mode == mirrorSavedHistory {
		o.Text, _ = manifestBlocks(o.Text)
		return o, nil
	}
	dirs := artifactDirs{chat: e.conversationOutboundDir(conv)}
	if o.TurnID != "" {
		dirs.legacy = e.outboundDir(sharedOutputKey(o.TurnID))
	}
	prefix := o.Key(thread, 0)
	text, files, problems := e.stageArtifactsAt(dirs, fmt.Sprintf("mirror-%x", sha256.Sum256([]byte(prefix))), prefix, o.Text)
	o.Text = withArtifactProblems(text, problems)
	for i := range files {
		files[i].Kind = store.OutMirror
	}
	return o, files
}
