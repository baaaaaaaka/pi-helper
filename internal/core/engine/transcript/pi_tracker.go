package transcript

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/baaaaaaaka/pi-helper/internal/agent/pitranscript"
	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
)

var ErrPiCursorChanged = errors.New("Pi session identity or cursor changed during read")

type piOrigin string

const (
	piNative  piOrigin = "native"
	piTUI     piOrigin = "tui"
	piTeams   piOrigin = "teams"
	piUnknown piOrigin = "unknown"
)

type piTracker struct {
	reader            *session.Reader
	read, safe        session.Checkpoint
	prompt, candidate *Output
	origin            piOrigin
	input             string
	floor, floorLine  int64
}

// PiReadOffset reports the last complete Pi line, including during replay
// below the delivery cursor. A Pi reader starts at zero without a proof.
func (t *Tracker) PiReadOffset() (int64, bool) {
	if t.pi != nil {
		return t.pi.read.Offset, true
	}
	_, pi := ParsePiThreadID(t.threadID)
	return 0, pi
}

func (t *Tracker) ReadPi(ctx context.Context, path string, budget int64) ([]Output, error) {
	id, ok := ParsePiThreadID(t.threadID)
	if !ok {
		return nil, errors.New("invalid logical Pi thread identity")
	}
	if t.pi == nil {
		t.pi = &piTracker{floor: t.off, floorLine: t.line}
	}
	p := t.pi
	if err := p.open(path); err != nil {
		return nil, err
	}
	entries, cp, err := p.reader.Next(ctx, budget)
	if err != nil {
		return nil, err
	}
	if cp.Identity.HeaderID != id.HeaderID || (p.read.Offset != 0 && cp.Offset < p.read.Offset) {
		return nil, ErrPiCursorChanged
	}
	selected, err := t.consumePi(entries)
	if err != nil {
		return nil, err
	}
	p.read = cp
	t.off, t.line = max(t.off, cp.Offset), max(t.line, cp.Line)
	p.commitReady(cp)
	return selected, nil
}

func (p *piTracker) open(path string) error {
	if p.reader != nil {
		return nil
	}
	r, err := session.ResumeMirror(path, p.safe)
	p.reader = r
	return err
}

func (p *piTracker) commitReady(cp session.Checkpoint) {
	if p.prompt == nil && p.candidate == nil && (p.origin == "" || p.origin == piNative) && cp.Offset >= p.floor {
		p.safe = cp
	}
}

func (t *Tracker) consumePi(entries []session.Entry) ([]Output, error) {
	var selected []Output
	for _, entry := range entries {
		out, err := t.selectPiEntry(entry)
		if err != nil {
			return nil, fmt.Errorf("Pi entry %s: %w", entry.ID, err)
		}
		for _, o := range out {
			if o.End > t.pi.floor {
				selected = append(selected, o)
			}
		}
	}
	return selected, nil
}

func (t *Tracker) selectPiEntry(entry session.Entry) ([]Output, error) {
	raw, err := pitranscript.Decode(entry)
	if err != nil {
		return nil, err
	}
	var out []Output
	for _, r := range raw {
		switch r.Kind {
		case pitranscript.OutputInput:
			out = t.piInput(out, r)
		case pitranscript.OutputEnd:
			out = t.piRun(out, r)
		case pitranscript.OutputDialog:
			out = append(out, Output{RecordID: r.RecordID, Kind: OutputDialog, End: r.End, Time: r.Time})
		case pitranscript.OutputTool:
			// As in cxp, tool calls are not Teams messages.
		default:
			out = t.piMessage(out, r, entry)
		}
	}
	return out, nil
}

func (t *Tracker) piInput(out []Output, r pitranscript.Output) []Output {
	p := t.pi
	if p.prompt == nil || r.Input.EntryID != p.prompt.RecordID || r.ParentID != p.prompt.RecordID {
		return out
	}
	// A scheduled Pi input is still native during final selection.
	if r.Input.Source == "scheduled" && (p.origin == "" || p.origin == piNative) {
		p.prompt.Schedule = &Schedule{}
		out = append(out, *p.prompt)
		p.prompt = nil
		return out
	}
	origin := piOrigin(r.Input.Source)
	switch origin {
	case piTUI, piTeams:
	default:
		origin = piUnknown
	}
	if p.origin == "" || p.origin == piNative {
		p.origin, p.input = origin, r.Input.InputID
	}
	if origin == piTUI || (origin == piTeams && p.prompt.End <= t.keep) {
		if text := StripHelperPrompt(p.prompt.Text); text != "" {
			p.prompt.Text = text
			out = append(out, *p.prompt)
		}
	}
	p.prompt = nil
	return out
}

func (t *Tracker) piRun(out []Output, r pitranscript.Output) []Output {
	p := t.pi
	b := r.Run
	owned := p.origin == piTeams || t.skip("", b.RunID)
	if p.candidate != nil && p.candidate.RecordID == b.EntryID && b.Outcome == "completed" {
		o := *p.candidate
		o.Kind, o.End, o.TurnID = OutputFinal, r.End, b.RunID
		if (p.origin != piUnknown || o.End <= t.keep) && (!owned || o.End <= t.keep) {
			out = append(out, o)
		}
	}
	p.candidate, p.prompt, p.origin, p.input = nil, nil, "", ""
	if t.helperProgress != nil && t.helperProgress("", b.RunID) {
		out = append(out, Output{Kind: OutputEnd, TurnID: b.RunID, End: r.End})
	}
	return out
}

func (t *Tracker) piMessage(out []Output, r pitranscript.Output, entry session.Entry) []Output {
	p := t.pi
	if p.prompt != nil {
		if p.origin == "" || p.origin == piNative {
			p.origin = piNative
			out = append(out, *p.prompt)
			// The next message settled the prior native prompt. Its existing
			// proof can advance even when the new prompt still needs provenance.
			if p.read.Offset == p.prompt.End && p.read.Offset >= p.floor {
				p.safe = p.read
			}
		}
		p.prompt = nil
	}
	text := r.Text
	if r.Kind == pitranscript.OutputStatus || r.Kind == pitranscript.OutputFinal {
		text = StripMemCitations(text)
	}
	o := Output{RecordID: r.RecordID, Kind: OutputKind(r.Kind), User: r.User, Text: strings.TrimSpace(text), Time: r.Time, End: r.End}
	if o.Text == "" {
		return out
	}
	switch o.Kind {
	case OutputPrompt:
		p.prompt = &o
	case OutputCompact:
		out = t.piProgress(out, o)
	case OutputStatus, OutputFinal:
		if p.candidate != nil {
			out = t.piProgress(out, *p.candidate)
			p.candidate = nil
		}
		model, stop := piAssistantInfo(entry.Raw)
		o.Info.Model = model
		if p.origin != "" && p.origin != piNative {
			if stop == "stop" || stop == "length" {
				p.candidate = &o
				return out
			}
			return t.piProgress(out, o)
		}
		out = append(out, o)
		if o.Kind == OutputFinal {
			p.origin = ""
		}
	}
	return out
}

func (t *Tracker) piProgress(out []Output, o Output) []Output {
	p := t.pi
	if p.origin == piUnknown {
		return out
	}
	if o.Kind == OutputFinal {
		o.Kind = OutputStatus
	}
	if p.origin != piTeams || o.End <= t.keep || (t.helperProgress != nil && t.helperProgress(p.input, p.input)) {
		o.TurnID = p.input
		return append(out, o)
	}
	return out
}

func piAssistantInfo(raw []byte) (model, stop string) {
	var envelope struct {
		Message struct{ Provider, Model, StopReason string }
	}
	if json.Unmarshal(raw, &envelope) != nil {
		return "", ""
	}
	message := envelope.Message
	if message.Provider != "" && message.Model != "" {
		model = message.Provider + "/" + message.Model
	}
	return model, message.StopReason
}

func (t *Tracker) settlePi() []Output {
	p := t.pi
	if p.prompt == nil || p.origin != piNative {
		return nil
	}
	o := *p.prompt
	p.prompt, p.safe = nil, p.read
	if o.End <= p.floor {
		return nil
	}
	return []Output{o}
}

// FinishPiFork publishes the cutoff that the Pi agent validated before
// writing the child. The run marker follows its assistant in the parent.
func (t *Tracker) FinishPiFork(end int64) []Output {
	p := t.pi
	if p == nil || p.read.Offset != end || p.candidate == nil || p.candidate.RecordID != p.read.EntryID {
		return nil
	}
	o := *p.candidate
	o.Kind = OutputFinal
	p.candidate, p.prompt, p.origin, p.input = nil, nil, "", ""
	p.commitReady(p.read)
	return []Output{o}
}
