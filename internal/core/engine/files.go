package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/channel"
	"github.com/baaaaaaaka/pi-helper/internal/core/store"
)

// Inbound attachments: admission records them as pending inbound_files
// rows; the turn does not start until every one is ready or failed
// (NextRunnable). asrLoop downloads them (and transcribes voice) outside
// any transaction, then records the outcome.

func fileReference(r channel.FileRef) store.FileReference {
	return store.FileReference{Kind: int(r.Kind), Name: r.Name, Size: r.Size, ContentType: r.ContentType, Ref: r.Ref, AttachmentID: r.AttachmentID, URL: r.URL}
}

// inboundFiles turns a message's attachments into inbound_files rows.
// Unsupported attachments are recorded as failed with the adapter's note.
func inboundFiles(refs []channel.FileRef) []store.InboundFile {
	var out []store.InboundFile
	for i, r := range refs {
		f := store.InboundFile{Idx: i, Name: r.Name, Ref: fileReference(r), Kind: "file", State: "pending"}
		if f.Name == "" {
			f.Name = catalogText("files.inbound-files.attachment", i+1)
		}
		switch r.Kind {
		case channel.FileImage:
			f.Kind = "image"
		case channel.FileVoice:
			f.Kind = "voice"
		case channel.FileUnsupported:
			f.State, f.Error = "failed", firstNonEmpty(r.Note, catalogText("files.inbound-files.this-attachment-type-is-not-supported"))
		}
		out = append(out, f)
	}
	return out
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

// asrLoop downloads pending attachments and transcribes voice messages.
func (e *Engine) asrLoop(ctx context.Context) {
	tick := time.NewTicker(e.t.Maintenance) // retries transient failures
	defer tick.Stop()
	for {
		started := e.tickStart("media")
		ids, err := e.st.PendingInboundFiles()
		if err != nil {
			e.logf("pending attachments: %v", err)
		}
		for _, id := range ids {
			if ctx.Err() != nil {
				return
			}
			e.fetchInbound(ctx, id)
		}
		e.tickEnd("media", &started)
		select {
		case <-ctx.Done():
			return
		case <-e.asrWake:
		case <-tick.C:
		}
	}
}

// fetchInbound handles every pending attachment of one inbound row.
func (e *Engine) fetchInbound(ctx context.Context, inboundID int64) {
	in, files, err := e.inboundAttachments(inboundID)
	if err != nil {
		e.logf("attachments of %d: %v", inboundID, err)
		return
	}
	// F-RND-11: the transcripts go under the voice message once every
	// attachment of it is done (annotations.go labelVoice).
	var clips []voiceClip
	left := 0
	for _, f := range files {
		switch {
		case f.State == "pending":
			left++
		case f.Kind == "voice" && f.State == "ready":
			clips = append(clips, voiceClip{name: f.Name, path: f.LocalPath})
		}
	}
	for _, f := range files {
		if f.State != "pending" || ctx.Err() != nil {
			continue
		}
		f, resolved := e.fetchAttachment(ctx, in, f)
		if ctx.Err() != nil {
			return
		}
		switch f.State {
		case stateLater:
			// A transcriber can ask for a retry without reporting progress.
			e.queueVoiceNotice(in, textVoiceWait)
			continue
		case "":
			continue
		}
		left--
		if f.Kind == "voice" && f.State == "ready" {
			clips = append(clips, voiceClip{name: f.Name, path: f.LocalPath})
		}
		var completedClips []voiceClip
		if left == 0 {
			completedClips = clips
		}
		e.recordAttachment(in, f, resolved, completedClips)
	}
	e.wakeRunner(in.ConvID)
}

func (e *Engine) inboundAttachments(inboundID int64) (in store.Inbound, files []store.InboundFile, err error) {
	err = e.st.Read(func(tx *store.Tx) error {
		var err error
		in, _, err = tx.Inbound(inboundID)
		if err != nil {
			return err
		}
		files, err = tx.InboundFiles(inboundID)
		return err
	})
	return in, files, err
}

func (e *Engine) fetchAttachment(ctx context.Context, in store.Inbound, f store.InboundFile) (store.InboundFile, *store.QuoteText) {
	var resolved *store.QuoteText
	if q, ok := quoteOf(f); ok {
		f.State, resolved, f.Error = e.fetchQuote(ctx, in.ID, f, q)
		f.LocalPath = ""
	} else {
		f.State, f.LocalPath, f.Error = e.fetchOne(ctx, in, f)
	}
	if ctx.Err() != nil || f.State == stateLater {
		return f, resolved
	}

	key := fmt.Sprintf("%d/%d", in.ID, f.Idx)
	e.mu.Lock()
	defer e.mu.Unlock()
	if f.State == "" {
		e.fileTries[key]++
		if e.fileTries[key] < maxFileTries {
			return f, resolved
		}
		f.State, f.Error = "failed", catalogText("files.fetch-inbound.the-attachment-could-not-be-downloaded")
	}
	delete(e.fileTries, key)
	return f, resolved
}

func (e *Engine) recordAttachment(in store.Inbound, f store.InboundFile, resolved *store.QuoteText, clips []voiceClip) {
	if err := e.update(func(tx *store.Tx) error {
		e.labelVoice(in.ConvID, in, clips)
		if err := tx.SetInboundFile(in.ID, f.Idx, f.State, f.LocalPath, f.Error); err != nil {
			return err
		}
		if resolved != nil {
			return tx.SetResolvedQuote(in.ID, f.Idx, *resolved)
		}
		return nil
	}); err != nil {
		e.logf("record attachment %d/%d: %v", in.ID, f.Idx, err)
	}
}

// maxFileTries bounds transient download failures of one attachment; the
// turn waits for it, so it must end in ready or failed.
const maxFileTries = 5

// stateLater is fetchOne's "transcriber not ready yet" outcome: the row
// stays pending without counting as a failed try (the transcriber bounds
// its own setup time and then fails for good).
const stateLater = "later"

var textVoiceWait = catalogText("files.text-voice-wait")

func (e *Engine) queueVoiceNotice(in store.Inbound, text string) {
	// Progress and the retry fallback share a key so a message with
	// multiple clips or attempts still gets one notice.
	if err := e.update(func(tx *store.Tx) error {
		return e.enqueueNotice(tx, in.ConvID, fmt.Sprintf("voice-wait:%d", in.ID), text)
	}); err != nil {
		e.logf("voice wait notice %d: %v", in.ID, err)
		return
	}
	e.wakeSender()
}

// fetchOne downloads (and for voice transcribes) one attachment. It returns
// the new state ("" = retry later), the local path and an error text.
func (e *Engine) fetchOne(ctx context.Context, in store.Inbound, f store.InboundFile) (string, string, string) {
	ref := f.Ref
	if e.cfg.FilesDir == "" {
		return "failed", "", catalogText("files.fetch-one.attachments-are-not-enabled")
	}
	dir := filepath.Join(e.cfg.FilesDir, fmt.Sprint(in.ID))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		e.logf("attachment dir: %v", err)
		return "", "", ""
	}
	dst := filepath.Join(dir, fmt.Sprintf("%d-%s", f.Idx, safeName(f.Name)))
	_, err := e.ch.FetchFile(ctx, channel.FileRef{Kind: channel.FileKind(ref.Kind), Name: ref.Name, Size: ref.Size, ContentType: ref.ContentType, Ref: ref.Ref, AttachmentID: ref.AttachmentID, URL: ref.URL}, dst)
	if err != nil {
		var rej *channel.Rejected
		if errors.As(err, &rej) && rej.Permanent || errors.Is(err, channel.ErrNotFound) {
			e.logf("attachment %d/%d: %v", in.ID, f.Idx, err)
			return "failed", "", catalogText("files.fetch-inbound.the-attachment-could-not-be-downloaded")
		}
		e.logf("attachment %d/%d (will retry): %v", in.ID, f.Idx, err)
		return "", "", ""
	}
	if f.Kind != "voice" {
		return "ready", dst, ""
	}
	return e.transcribeVoice(ctx, in, f.Idx, dst)
}

func (e *Engine) transcribeVoice(ctx context.Context, in store.Inbound, idx int, dst string) (string, string, string) {
	if e.cfg.Transcriber == nil {
		return "failed", dst, catalogText("files.fetch-one.voice-messages-cannot-be-transcribed-on")
	}
	text, err := e.recognizeVoice(ctx, in, dst)
	if err != nil {
		if ctx.Err() != nil {
			return "", "", ""
		}
		var ut interface{ UserText() string }
		reason := ""
		if errors.As(err, &ut) {
			reason = ut.UserText()
		}
		if errors.Is(err, ErrTranscribeLater) {
			e.logf("transcribe %d/%d later: %v", in.ID, idx, err)
			return stateLater, "", ""
		}
		e.logf("transcribe %d/%d: %v", in.ID, idx, err)
		return "failed", dst, firstNonEmpty(reason, catalogText("files.fetch-one.the-voice-message-could-not-be"))
	}
	if strings.TrimSpace(text) == "" {
		return "failed", dst, catalogText("files.fetch-one.no-speech-was-recognised-in-the")
	}
	txt := dst + ".txt"
	if err := os.WriteFile(txt, []byte(strings.TrimSpace(text)), 0o600); err != nil {
		e.logf("write transcript %d/%d: %v", in.ID, idx, err)
		return "", "", ""
	}
	return "ready", txt, ""
}

func (e *Engine) recognizeVoice(ctx context.Context, in store.Inbound, path string) (string, error) {
	if tr, ok := e.cfg.Transcriber.(interface {
		TranscribeWithNotice(context.Context, string, func(string)) (string, error)
	}); ok {
		return tr.TranscribeWithNotice(ctx, path, func(text string) { e.queueVoiceNotice(in, text) })
	}
	return e.cfg.Transcriber.Transcribe(ctx, path)
}

// safeName keeps a file name readable but safe as one path element.
func safeName(name string) string {
	name = filepath.Base(strings.ReplaceAll(strings.TrimSpace(name), `\`, "/"))
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || strings.ContainsRune(`/\:*?"<>|`, r) {
			return '_'
		}
		return r
	}, name)
	if name == "" || name == "." || name == ".." {
		return "attachment"
	}
	return name
}
