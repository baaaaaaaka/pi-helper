package engine

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode"

	"github.com/baaaaaaaka/pi-helper/internal/channel"
	"github.com/baaaaaaaka/pi-helper/internal/core/store"
)

const historyCheckPages = 2000

var errHistoryTooLong = errors.New("history too long")

func (e *Engine) historyAnswerText(ctx context.Context, body string) (string, error) {
	parts, err := e.ch.Render(ctx, channel.RichDoc{Markdown: body, Math: true})
	if err != nil {
		return "", err
	}
	var text strings.Builder
	for _, p := range parts {
		if t, ok := e.cfg.Channel.(channel.PartTexter); ok {
			text.WriteString(t.PartText(p.Body))
		} else {
			text.WriteString(p.Body)
		}
	}
	return letters(text.String()), nil
}

// readHistory pages through the messages of chat modified after since,
// paced, until match returns a message id or the history ends. The
// channel's ReadBack is the single-request fallback when it cannot page.
func (e *Engine) readHistory(ctx context.Context, chat string, since time.Time,
	match func(*store.Tx, []channel.InboundMsg) (string, error)) (string, error) {
	pager, paged := e.cfg.Channel.(channel.HistoryPager)
	pos := ""
	for pages := 0; ; {
		if pages >= historyCheckPages {
			return "", errHistoryTooLong
		}
		if until := e.gate(e.gRead); e.now().Before(until) {
			if !sleepCtx(ctx, until.Sub(e.now())) {
				return "", ctx.Err()
			}
			continue
		}
		if e.readWaiters.Load() > 0 {
			// A chat edit waits for a read token: this background read
			// leaves it the next one (edits.go waitRead).
			if !sleepCtx(ctx, e.t.Tick) {
				return "", ctx.Err()
			}
			continue
		}
		if ok, wait := e.readTokens.take(); !ok {
			if !sleepCtx(ctx, max(wait, e.t.Tick)) {
				return "", ctx.Err()
			}
			continue
		}
		start := e.now()
		var (
			msgs []channel.InboundMsg
			next string
			err  error
		)
		rctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		if paged {
			msgs, next, err = pager.HistoryPage(rctx, chat, since, pos)
		} else {
			msgs, err = e.ch.ReadBack(rctx, chat, since)
		}
		cancel()
		e.count(func(s *engineStats) { s.reads++ })
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if th, ok := channel.AsThrottled(err); ok {
			until := e.now().Add(e.retryAfter(th))
			if th.Scope != channel.ScopeChat {
				e.readThrottled(start, until, "history check throttled")
			}
			if !sleepCtx(ctx, until.Sub(e.now())) {
				return "", ctx.Err()
			}
			continue
		}
		if err != nil {
			return "", err
		}
		pages++
		var found string
		if err := e.update(func(tx *store.Tx) error {
			var err error
			found, err = match(tx, msgs)
			return err
		}); err != nil || found != "" {
			return found, err
		}
		if !paged || next == "" {
			return "", nil
		}
		pos = next
		if !sleepCtx(ctx, e.t.Hot) {
			return "", ctx.Err()
		}
	}
}

// letters keeps the lower-cased letters and digits of s: the visible text
// of an answer compares the same whatever renderer posted it.
func letters(s string) string {
	var b strings.Builder
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(unicode.ToLower(r))
		}
	}
	return b.String()
}

// sleepCtx waits d; false when ctx ended first.
func sleepCtx(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
