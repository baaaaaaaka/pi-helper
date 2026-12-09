// Package pitranscript maps Pi session entries to mirror records and run evidence.
package pitranscript

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
)

type OutputKind string

const (
	OutputEnd     OutputKind = "end"
	OutputPrompt  OutputKind = "prompt"
	OutputFinal   OutputKind = "final"
	OutputStatus  OutputKind = "status"
	OutputCompact OutputKind = "compact"
	OutputTool    OutputKind = "tool"
	OutputInput   OutputKind = "input"
	OutputDialog  OutputKind = "dialog"
)

const CompactText = "Context compacted. Earlier turns were summarized so Pi can continue the thread."

// Output uses the cxp mirror record fields with Pi entry IDs. A final candidate
// is publishable on unmanaged history. On managed history, Run selects the final.
type Output struct {
	RecordID, ParentID, TurnID string
	Kind                       OutputKind
	User                       bool
	Text, Tool                 string
	Time                       time.Time
	End                        int64
	Input                      *Input
	Run                        *Boundary
}

type Input struct {
	InputID string `json:"inputId"`
	EntryID string `json:"entryId"`
	Source  string `json:"source"`
}

type Boundary struct {
	RunID   string `json:"runId"`
	EntryID string `json:"entryId"`
	Outcome string `json:"outcome"`
}

type Assistant struct {
	Text, Error, Stop, Model     string
	Input, Cached, Output, Total int64
	Calls                        []ToolCall
}

type ToolCall struct {
	ID, Name string
}

type entryPayload struct {
	Timestamp  time.Time       `json:"timestamp"`
	CustomType string          `json:"customType"`
	Data       json.RawMessage `json:"data"`
	Message    message         `json:"message"`
}

type message struct {
	Role     string          `json:"role"`
	Provider string          `json:"provider"`
	Model    string          `json:"model"`
	Stop     string          `json:"stopReason"`
	Error    string          `json:"errorMessage"`
	Content  json.RawMessage `json:"content"`
	Usage    struct {
		Input       int64
		CacheRead   int64
		CacheWrite  int64
		Output      int64
		TotalTokens int64
	}
}

type contentPart struct {
	Type string
	Text string
	ID   string
	Name string
}

func parts(raw json.RawMessage) (string, []ToolCall, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", nil, nil
	}
	if raw[0] == '"' {
		var text string
		err := json.Unmarshal(raw, &text)
		return text, nil, err
	}
	var content []contentPart
	if err := json.Unmarshal(raw, &content); err != nil {
		return "", nil, err
	}
	var text strings.Builder
	var calls []ToolCall
	for _, part := range content {
		switch part.Type {
		case "text":
			text.WriteString(part.Text)
		case "toolCall":
			calls = append(calls, ToolCall{part.ID, part.Name})
		}
	}
	return text.String(), calls, nil
}

func (p message) assistant() (Assistant, error) {
	text, calls, err := parts(p.Content)
	u := p.Usage
	var model string
	if p.Provider != "" && p.Model != "" {
		model = p.Provider + "/" + p.Model
	}
	return Assistant{Text: text, Calls: calls, Stop: p.Stop, Error: p.Error, Model: model,
		Input: u.Input, Cached: u.CacheRead, Output: u.Output, Total: u.TotalTokens}, err
}

func decodePayload(e session.Entry) (entryPayload, error) {
	var p entryPayload
	if !e.Oversize && (e.Type == "message" || e.Type == "custom") {
		err := json.Unmarshal(e.Raw, &p)
		return p, err
	}
	if !e.Oversize && e.Type == "compaction" {
		var header struct{ Timestamp time.Time }
		err := json.Unmarshal(e.Raw, &header)
		p.Timestamp = header.Timestamp
		return p, err
	}
	return p, nil
}

// Decode preserves the physical ordering and leaves provenance and boundaries
// as separate records, because Pi writes each only after writing its message.
func Decode(e session.Entry) ([]Output, error) {
	out, err := decode(e)
	var syntax *json.SyntaxError
	var kind *json.UnmarshalTypeError
	if e.AllowsInvalidPayload() && (errors.As(err, &syntax) || errors.As(err, &kind)) {
		return nil, nil
	}
	return out, err
}

func decode(e session.Entry) ([]Output, error) {
	p, err := decodePayload(e)
	if err != nil {
		return nil, err
	}
	out := Output{RecordID: e.ID, ParentID: e.ParentID, End: e.End, Time: p.Timestamp}
	switch e.Type {
	case "message":
		return messageOutputs(out, p.Message)
	case "custom":
		return customOutput(out, p)
	case "compaction":
		out.Kind, out.Text = OutputCompact, CompactText
		return []Output{out}, nil
	}
	return nil, nil
}

func customOutput(out Output, p entryPayload) ([]Output, error) {
	switch p.CustomType {
	case "pih.dialog":
		out.Kind = OutputDialog
	case "pih.input":
		out.Kind, out.Input = OutputInput, new(Input)
		if err := json.Unmarshal(p.Data, out.Input); err != nil {
			return nil, err
		}
	case "pih.run":
		out.Kind, out.Run = OutputEnd, new(Boundary)
		if err := json.Unmarshal(p.Data, out.Run); err != nil {
			return nil, err
		}
		out.TurnID = out.Run.RunID
	default:
		return nil, nil
	}
	return []Output{out}, nil
}

func messageOutputs(base Output, msg message) ([]Output, error) {
	switch msg.Role {
	case "user":
		text, _, err := parts(msg.Content)
		base.Kind, base.Text, base.User = OutputPrompt, text, true
		return []Output{base}, err
	case "assistant":
		a, err := msg.assistant()
		if err != nil {
			return nil, err
		}
		return assistantOutputs(base, a), nil
	}
	return nil, nil
}

func assistantOutputs(base Output, a Assistant) []Output {
	var outputs []Output
	if a.Text != "" {
		o := base
		o.Kind, o.Text = OutputStatus, a.Text
		if a.Stop == "stop" && len(a.Calls) == 0 {
			o.Kind = OutputFinal
		}
		outputs = append(outputs, o)
	}
	for _, call := range a.Calls {
		o := base
		o.Kind, o.Tool, o.Text = OutputTool, call.Name, call.Name
		o.RecordID += ":tool:" + call.ID
		outputs = append(outputs, o)
	}
	return outputs
}

// Key returns the delivery key of part (1-based) of o in thread.
func (o Output) Key(threadID string, part int) string { return MirrorKey(threadID, o.RecordID, part) }

// MirrorKeyPrefix is the per-record prefix of a mirror delivery key
// (STORE-DESIGN §3.9): a record counts as delivered when any outbox key with
// this prefix exists.
func MirrorKeyPrefix(threadID, recordID string) string {
	return "mirror:" + threadID + ":" + recordID + ":"
}

// MirrorKey is the delivery key of one part (1-based) of a mirrored record.
func MirrorKey(threadID, recordID string, part int) string {
	return MirrorKeyPrefix(threadID, recordID) + strconv.Itoa(part)
}
