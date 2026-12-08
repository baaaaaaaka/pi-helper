package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/internal/core/sessionlease"
)

type command struct {
	Op        string
	Seq       int
	Status    int
	Text      string
	Error     string
	Tool      string
	Arguments string
	Pause     string
	Root      string
	Key       string
}

const maxCommands = 1024

func main() {
	s := fakemodel.New()
	defer s.Close()
	in := bufio.NewScanner(os.Stdin)
	out := json.NewEncoder(os.Stdout)
	barriers := make(map[string]*fakemodel.Barrier)
	held := make(map[string]*sessionlease.Holder)
	write(out, map[string]string{"url": s.URL()})
	for i := 0; i < maxCommands && in.Scan(); i++ {
		var q command
		if err := json.Unmarshal(in.Bytes(), &q); err != nil {
			panic(err)
		}
		if q.Op == "lease" || q.Op == "unlease" {
			write(out, lockCommand(q, held))
			continue
		}
		write(out, execute(s, barriers, q))
	}
	if err := in.Err(); err != nil {
		panic(err)
	}
}

func write(out *json.Encoder, value any) {
	if err := out.Encode(value); err != nil {
		panic(err)
	}
}

func execute(s *fakemodel.Server, barriers map[string]*fakemodel.Barrier, q command) any {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	switch q.Op {
	case "reply":
		if err := s.Enqueue(makeReply(barriers, q)); err != nil {
			panic(err)
		}
	case "wait":
		if !barriers[q.Pause].Wait(ctx) {
			panic("stream did not reach barrier")
		}
	case "release":
		barriers[q.Pause].Release()
	case "request":
		req, ok := s.WaitRequest(ctx, q.Seq)
		if !ok {
			panic(fmt.Sprintf("missing request %d", q.Seq))
		}
		return json.RawMessage(req.Body)
	default:
		panic("unknown fixture command")
	}
	return struct{}{}
}

func makeReply(barriers map[string]*fakemodel.Barrier, q command) fakemodel.Reply {
	var steps []fakemodel.Step
	if q.Pause != "" {
		b := fakemodel.NewBarrier()
		barriers[q.Pause] = b
		steps = append(steps, b)
	}
	if q.Text != "" {
		steps = append(steps, fakemodel.Text(q.Text))
	}
	if q.Tool != "" {
		steps = append(steps, fakemodel.ToolCall{Name: q.Tool, Arguments: q.Arguments})
	}
	if q.Error != "" {
		steps = append(steps, fakemodel.StreamError(q.Error))
	}
	return fakemodel.Reply{Status: q.Status, Steps: steps}
}
