package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestMakeReply(t *testing.T) {
	reply := makeReply(nil, command{Text: "ok", Tool: "read", Arguments: "{}"})
	if len(reply.Steps) != 2 || reply.Status != 0 {
		t.Fatalf("unexpected fake reply: %+v", reply)
	}
}

func TestWrite(t *testing.T) {
	var output bytes.Buffer
	write(json.NewEncoder(&output), map[string]string{"url": "fixture"})
	if got := strings.TrimSpace(output.String()); got != `{"url":"fixture"}` {
		t.Fatalf("unexpected response: %s", got)
	}
}
