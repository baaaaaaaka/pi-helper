package fakemodel_test

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
)

func TestScriptOverHTTP(t *testing.T) {
	for _, route := range []string{"chat/completions", "responses"} {
		t.Run(route, func(t *testing.T) {
			gate := fakemodel.NewBarrier()
			s := fakemodel.New(
				fakemodel.Reply{Steps: []fakemodel.Step{fakemodel.Text("first"), gate, fakemodel.Text("second"), fakemodel.ToolCall{Name: "read", Arguments: `{"path":"probe.txt"}`}}},
				fakemodel.Reply{Status: 429, RetryAfter: 7, Error: "retry me"},
				fakemodel.Reply{Status: 503, Error: "try later"},
			)
			defer s.Close()
			defer gate.Release()
			resp := request(t, t.Context(), s, route)
			defer resp.Body.Close()
			var wire strings.Builder
			sc := bufio.NewScanner(resp.Body)
			for sc.Scan() {
				wire.WriteString(sc.Text() + "\n")
				if strings.Contains(sc.Text(), "first") {
					break
				}
			}
			if !sc.Scan() || sc.Text() != "" || !gate.Wait(t.Context()) {
				t.Fatal("first SSE event did not reach the barrier")
			}
			if s.InFlight() != 1 || strings.Contains(wire.String(), "second") {
				t.Fatalf("before release: %s", wire.String())
			}
			gate.Release()
			for sc.Scan() {
				wire.WriteString(sc.Text() + "\n")
			}
			if err := sc.Err(); err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{"first", "second", "probe.txt", "read"} {
				if !strings.Contains(wire.String(), want) {
					t.Errorf("missing %q in %s", want, wire.String())
				}
			}
			if route == "responses" && !strings.Contains(wire.String(), "response.completed") {
				t.Fatal(wire.String())
			}
			if route == "chat/completions" && (!strings.Contains(wire.String(), `"finish_reason":"tool_calls"`) || !strings.Contains(wire.String(), "data: [DONE]")) {
				t.Fatal(wire.String())
			}
			for _, want := range []struct {
				status         int
				retry, message string
			}{{429, "7", "retry me"}, {503, "", "try later"}} {
				failure := request(t, t.Context(), s, route)
				body, err := io.ReadAll(failure.Body)
				failure.Body.Close()
				if err != nil || failure.StatusCode != want.status || failure.Header.Get("Retry-After") != want.retry || !strings.Contains(string(body), want.message) {
					t.Fatalf("HTTP %d, header %v, body %s: %v", failure.StatusCode, failure.Header, body, err)
				}
			}
			got, ok := s.WaitRequest(t.Context(), 3)
			if !ok || got.Path != "/v1/"+route || !strings.Contains(got.Body, `"model":"probe"`) {
				t.Fatalf("request: %+v", got)
			}
		})
	}
}

func TestCancellationAndStreamError(t *testing.T) {
	gate := fakemodel.NewBarrier()
	s := fakemodel.New(
		fakemodel.Reply{Steps: []fakemodel.Step{gate, fakemodel.Text("never released")}},
		fakemodel.Reply{Steps: []fakemodel.Step{fakemodel.Text("partial"), fakemodel.StreamError("stream broke")}},
	)
	defer s.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	resp := request(t, ctx, s, "responses")
	if !gate.Wait(t.Context()) {
		t.Fatal("missing barrier")
	}
	cancel()
	if err := resp.Body.Close(); err != nil {
		t.Fatal(err)
	}
	failure := request(t, t.Context(), s, "responses")
	defer failure.Body.Close()
	wire, err := io.ReadAll(failure.Body)
	if err != nil || !strings.Contains(string(wire), "response.failed") || !strings.Contains(string(wire), "stream broke") || strings.Contains(string(wire), "response.completed") {
		t.Fatalf("wire = %s, error = %v", wire, err)
	}
}

func TestScriptMatchesConcurrentPromptTokens(t *testing.T) {
	s := fakemodel.New(
		fakemodel.Reply{PromptToken: "first-token", Steps: []fakemodel.Step{fakemodel.Text("first answer")}},
		fakemodel.Reply{PromptToken: "second-token", Steps: []fakemodel.Step{fakemodel.Text("second answer")}},
		fakemodel.Reply{Steps: []fakemodel.Step{fakemodel.Text("unmatched answer")}},
	)
	defer s.Close()
	for _, tc := range [...]struct{ prompt, answer string }{
		{"second-token", "second answer"},
		{"first-token", "first answer"},
		{"other", "unmatched answer"},
	} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, s.URL()+"/chat/completions",
			strings.NewReader(`{"model":"probe","stream":true,"messages":[{"role":"user","content":"`+tc.prompt+`"}]}`))
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil || resp.StatusCode != http.StatusOK || !strings.Contains(string(body), tc.answer) {
			t.Fatalf("prompt %s: HTTP %d, %s: %v", tc.prompt, resp.StatusCode, body, err)
		}
	}
}

func request(t *testing.T, ctx context.Context, s *fakemodel.Server, route string) *http.Response {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.URL()+"/"+route, strings.NewReader(`{"model":"probe","stream":true}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}
