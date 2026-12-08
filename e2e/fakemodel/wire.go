package fakemodel

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

func sse(w http.ResponseWriter, event string, data fields) error {
	if event != "" {
		if _, err := fmt.Fprintf(w, "event: %s\n", event); err != nil {
			return err
		}
	}
	payload, err := json.Marshal(data)
	if err != nil {
		return err
	}
	return sseData(w, string(payload))
}

func sseData(w http.ResponseWriter, data string) error {
	if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil {
		return err
	}
	return http.NewResponseController(w).Flush()
}

type chatWire struct {
	w         http.ResponseWriter
	id, model string
	tools     int
	usage     ChatUsage
}

func (c *chatWire) chunk(delta fields, finish any) error {
	return sse(c.w, "", fields{
		"id": c.id, "object": "chat.completion.chunk", "created": 0, "model": c.model,
		"choices": []fields{{"index": 0, "delta": delta, "finish_reason": finish}},
	})
}

func (c *chatWire) begin() error      { return c.chunk(fields{"role": "assistant"}, nil) }
func (c *chatWire) text(t Text) error { return c.chunk(fields{"content": t}, nil) }

func (c *chatWire) tool(t ToolCall) error {
	index := c.tools
	c.tools++
	return c.chunk(fields{"tool_calls": []fields{{
		"index": index, "id": fmt.Sprintf("call_%s_%d", c.id, index), "type": "function",
		"function": fields{"name": t.Name, "arguments": t.Arguments},
	}}}, nil)
}

func (c *chatWire) fail(message StreamError) error {
	return sse(c.w, "", fields{"error": fields{"type": "server_error", "code": "server_error", "message": message}})
}

func (c *chatWire) end() error {
	finish := "stop"
	if c.tools > 0 {
		finish = "tool_calls"
	}
	if err := c.chunk(fields{}, finish); err != nil {
		return err
	}
	if c.usage != (ChatUsage{}) {
		if err := sse(c.w, "", fields{
			"id": c.id, "object": "chat.completion.chunk", "created": 0, "model": c.model,
			"choices": []fields{},
			"usage": fields{"prompt_tokens": c.usage.Input, "completion_tokens": c.usage.Output,
				"total_tokens": c.usage.Input + c.usage.Output},
		}); err != nil {
			return err
		}
	}
	return sseData(c.w, "[DONE]")
}

type responsesWire struct {
	w         http.ResponseWriter
	id, model string
	items     []fields
	sequence  int
	pending   *strings.Builder
}

func (s *responsesWire) event(kind string, f fields) error {
	f["type"] = kind
	f["sequence_number"] = s.sequence
	s.sequence++
	return sse(s.w, kind, f)
}

func (s *responsesWire) response(status string) fields {
	return fields{"id": s.id, "object": "response", "created_at": 0, "status": status, "model": s.model, "output": s.items}
}

func (s *responsesWire) begin() error {
	return s.event("response.created", fields{"response": s.response("in_progress")})
}

func (s *responsesWire) itemID(prefix string) string {
	return fmt.Sprintf("%s%s_%d", prefix, s.id, len(s.items))
}

func (s *responsesWire) output(kind string, item fields) error {
	return s.event("response.output_item."+kind, fields{"output_index": len(s.items), "item": item})
}

func (s *responsesWire) text(t Text) error {
	if s.pending == nil {
		s.pending = new(strings.Builder)
		if err := s.output("added", s.message("in_progress", []fields{})); err != nil {
			return err
		}
		if err := s.textEvent("response.content_part.added", fields{"part": outputText("")}); err != nil {
			return err
		}
	}
	s.pending.WriteString(string(t))
	return s.textEvent("response.output_text.delta", fields{"delta": t, "logprobs": []any{}})
}

func (s *responsesWire) textEvent(kind string, payload fields) error {
	payload["output_index"], payload["content_index"], payload["item_id"] = len(s.items), 0, s.itemID("msg_")
	return s.event(kind, payload)
}

func outputText(text string) fields {
	return fields{"type": "output_text", "text": text, "annotations": []any{}, "logprobs": []any{}}
}

func (s *responsesWire) message(status string, content []fields) fields {
	return fields{"id": s.itemID("msg_"), "role": "assistant", "type": "message", "status": status, "content": content}
}

func (s *responsesWire) finishText() error {
	if s.pending == nil {
		return nil
	}
	text := s.pending.String()
	part := outputText(text)
	if err := s.textEvent("response.output_text.done", fields{"text": text, "logprobs": []any{}}); err != nil {
		return err
	}
	if err := s.textEvent("response.content_part.done", fields{"part": part}); err != nil {
		return err
	}
	item := s.message("completed", []fields{part})
	s.pending = nil
	return s.finishItem(item)
}

func (s *responsesWire) finishItem(item fields) error {
	if err := s.output("done", item); err != nil {
		return err
	}
	s.items = append(s.items, item)
	return nil
}

func (s *responsesWire) tool(t ToolCall) error {
	if err := s.finishText(); err != nil {
		return err
	}
	id := s.itemID("fc_")
	item := fields{"id": id, "call_id": s.itemID("call_"), "type": "function_call", "status": "in_progress", "name": t.Name, "arguments": ""}
	if err := s.output("added", item); err != nil {
		return err
	}
	arg := fields{"item_id": id, "output_index": len(s.items), "delta": t.Arguments}
	if err := s.event("response.function_call_arguments.delta", arg); err != nil {
		return err
	}
	if err := s.event("response.function_call_arguments.done", fields{
		"item_id": id, "output_index": len(s.items), "arguments": t.Arguments, "name": t.Name,
	}); err != nil {
		return err
	}
	item["status"], item["arguments"] = "completed", t.Arguments
	return s.finishItem(item)
}

func (s *responsesWire) fail(message StreamError) error {
	response := s.response("failed")
	response["error"] = fields{"code": "server_error", "message": message}
	return s.event("response.failed", fields{"response": response})
}

func (s *responsesWire) end() error {
	if err := s.finishText(); err != nil {
		return err
	}
	response := s.response("completed")
	response["usage"] = fields{"input_tokens": 1, "output_tokens": 1, "total_tokens": 2}
	return s.event("response.completed", fields{"response": response})
}
