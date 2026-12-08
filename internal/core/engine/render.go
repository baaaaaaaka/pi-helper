package engine

import (
	"context"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/baaaaaaaka/pi-helper/internal/channel"
	"github.com/baaaaaaaka/pi-helper/internal/core/store"
)

// render turns doc into outbox messages keyed base:<part>. Rendering is
// CPU work in the adapter (formula images may load fonts once); it is never
// done while a store transaction is open, except for helper notices
// (no mention, no math), which are pure.
func (e *Engine) render(ctx context.Context, doc channel.RichDoc, kind, base string) ([]store.OutMsg, error) {
	parts, err := e.ch.Render(ctx, doc)
	if err != nil {
		return nil, fmt.Errorf("render %s: %w", base, err)
	}
	out := make([]store.OutMsg, 0, len(parts))
	for _, p := range parts {
		h, _ := hex.DecodeString(p.Hash)
		out = append(out, store.OutMsg{
			DeliveryKey: fmt.Sprintf("%s:%d", base, p.Index),
			Kind:        kind, Part: p.Index, Parts: p.Count,
			Body: p.Body, BodyHash: h, Mention: p.Mention, ReplyTo: p.ReplyTo,
		})
	}
	return out, nil
}

// answerDoc is a Pi answer: the answer label and, after the last part,
// v0.1.20's completion footer "🔧 Helper: ✅ Pi finished responding."
// (without an @mention: v0.1.20 notified the owner by the Workflow card or
// the control chat, never in a work chat that has a control chat).
func answerDoc(text string) channel.RichDoc {
	return channel.RichDoc{Label: labelAnswer, Markdown: text, Math: true, FooterLabel: labelHelper, Footer: textFinished}
}

// statusDoc is a Pi status post (progress, commentary, compaction).
func statusDoc(text string) channel.RichDoc {
	return channel.RichDoc{Label: labelStatus, Markdown: text, Math: true}
}

// userDoc is a local prompt mirrored into its work chat.
func userDoc(text string) channel.RichDoc {
	return channel.RichDoc{Label: labelUser, Markdown: text}
}

// statusNotice renders a turn outcome that v0.1.20 posted as Pi status
// (interrupted, failed, not run, artifact problems).
func (e *Engine) statusNotice(base, text string) ([]store.OutMsg, error) {
	return e.render(context.Background(), channel.RichDoc{Label: labelStatus, Markdown: text}, store.OutNotice, base)
}

// notice renders a helper notice ("🔧 Helper: text").
func (e *Engine) notice(base, text string) ([]store.OutMsg, error) {
	return e.render(context.Background(), channel.RichDoc{Label: labelHelper, Markdown: text}, store.OutNotice, base)
}

// noticeReply is notice quoting the message it answers (group chats).
func (e *Engine) noticeReply(kind, base, text, replyTo string) ([]store.OutMsg, error) {
	return e.render(context.Background(), channel.RichDoc{Label: labelHelper, Markdown: text, ReplyTo: replyTo}, kind, base)
}

// promptConfirmation marks only the owner's initial prompt response for append.
// Multi-part confirmations keep the ordinary delivery path as one complete reply.
func (e *Engine) promptConfirmation(c *classified, kind, base, text, replyTo string) ([]store.OutMsg, error) {
	if c.receivedAt != 0 {
		text += catalogText("render.prompt-confirmation.received-at", fromMS(c.receivedAt).Local().Format("2006-01-02 15:04:05 UTC-07:00"))
	}
	msgs, err := e.noticeReply(kind, base, text, replyTo)
	if err == nil && len(msgs) == 1 && c.in.Sender == store.SenderOwner && c.delegation == "" {
		msgs[0].AppendTo = c.in.ExtMsgID
		c.confirmed = true
	}
	return msgs, err
}

// enqueueNotice renders and enqueues a notice in tx.
// enqueueStatus enqueues a turn-progress notice that v0.1.20 posted as
// Pi status (its codex-status kind: still working, may be stuck,
// capacity retry).
func (e *Engine) enqueueStatus(tx *store.Tx, conv int64, base, text string) error {
	msgs, err := e.statusNotice(base, text)
	if err != nil {
		return err
	}
	_, err = tx.Enqueue(conv, msgs)
	return err
}

func (e *Engine) enqueueNotice(tx *store.Tx, conv int64, base, text string) error {
	msgs, err := e.notice(base, text)
	if err != nil {
		return err
	}
	_, err = tx.Enqueue(conv, msgs)
	return err
}

// User-visible texts. They never carry internal ids or paths.
var (
	// textAccepted is the v0.1.20 ACK, word for word (fidelity run).
	textAccepted = catalogText("render.text-accepted")
	textFinished = catalogText("footer.finished")
	// textCompacted is v0.1.20's status post for a context compaction.
	textCompacted     = catalogText("status.compacted")
	textTryingToSteer = catalogText("render.text-trying-to-steer")
	textSteerQueued   = catalogText("render.text-steer-queued")
	textInterrupted   = catalogText("render.text-interrupted")
	textNotStarted    = catalogText("render.text-not-started")
	// textRestarted is v0.1.20's post-restart confirmation (F-CTL-11).
	textRestarted   = catalogText("render.text-restarted")
	textHeld        = catalogText("render.text-held")
	textDuplicate   = catalogText("render.text-duplicate")
	textActive      = catalogText("render.text-active")
	textUnconfirmed = catalogText("render.text-unconfirmed")
	// textUnconfirmedRetried: an answer was sent a second time and that copy
	// could not be confirmed either.
	textUnconfirmedRetried = catalogText("render.text-unconfirmed-retried")
)

func textReconnecting(message, code string) string {
	return engineCatalog.Reconnecting(message, code).Markdown
}

// tierName is the service tier as the owner knows it: Pi sends
// "priority" for fast (older Pi "fast"), "flex", and nothing or
// "default" for the standard tier.
func tierName(tier string) string {
	switch t := strings.ToLower(strings.TrimSpace(tier)); t {
	case "", "default", "standard", "auto":
		return "standard"
	case "priority", "fast":
		return "fast"
	default:
		return t
	}
}

// turnInfo is what the agent knows now of the thread of conv (zero
// without a ModelInfoAgent).
func (e *Engine) turnInfo(conv int64) TurnInfo {
	ga, ok := e.ag.(ModelInfoAgent)
	if !ok {
		return TurnInfo{}
	}
	th := e.threadOf(conv)
	if th == "" {
		return TurnInfo{}
	}
	return ga.Info(conv, th)
}

func (e *Engine) finalModelNotes(conv int64, actual string) []channel.Note {
	if actual != "" {
		return modelNotes(TurnInfo{Model: actual})
	}
	return modelNotes(e.turnInfo(conv))
}

// Goal footer space is reserved by UX-DIFF R9 (H5).
func modelNotes(info TurnInfo) []channel.Note {
	if model := strings.TrimSpace(info.Model); model != "" {
		return []channel.Note{{Label: labelHelper, Text: "model - " + model, SeparatorBefore: true}}
	}
	return nil
}
