package tui

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// The cxp tests keep their original conversation inputs and assertions.
// Encode those inputs as a Pi session at the filesystem boundary.
func piFixture(lines ...string) []byte {
	var buf bytes.Buffer
	buf.WriteString("{\"type\":\"session\",\"id\":\"fixture\"}\n")
	enc := json.NewEncoder(&buf)
	var parent any
	for i, line := range lines {
		var record struct {
			Payload struct {
				Role, Message string
				Content       []struct{ Text string }
			}
		}
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			panic(err)
		}
		role, content := record.Payload.Role, record.Payload.Message
		if len(record.Payload.Content) > 0 {
			content = record.Payload.Content[0].Text
		}
		switch {
		case role != "":
		case record.Payload.Message != "":
			role = "assistant"
		default:
			role = "toolResult"
		}
		id := fmt.Sprintf("%08x", i+1)
		err := enc.Encode(map[string]any{"type": "message", "id": id, "parentId": parent, "message": map[string]any{
			"role": role, "content": content, "stopReason": "stop",
		}})
		if err != nil {
			panic(err)
		}
		parent = id
	}
	return buf.Bytes()
}
