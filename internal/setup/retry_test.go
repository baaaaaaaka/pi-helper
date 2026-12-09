package setup

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestSetupRetriesFailedSteps(t *testing.T) {
	problem := errors.New("fixture failure")
	var trace []string
	calls := make(map[string]int)
	failOnce := func(step string) func(context.Context) error {
		return func(context.Context) error {
			trace = append(trace, step)
			calls[step]++
			if calls[step] == 1 {
				return problem
			}
			return nil
		}
	}
	inspect := failOnce("inspect")
	recommended := failOnce("recommend")
	save := failOnce("save")
	flow := Flow{
		SelectProxy: failOnce("proxy"),
		PreparePi: func(context.Context) error {
			trace = append(trace, "install")
			if len(trace) == 3 {
				return io.ErrUnexpectedEOF
			}
			return nil
		},
		Inspect: func(ctx context.Context) (Inventory, error) {
			return Inventory{Models: []Model{{Provider: "fixture", ID: "chat", Levels: []string{"off"}}}}, inspect(ctx)
		},
		SaveDefault:       func(ctx context.Context, _ Model, _ string) error { return save(ctx) },
		RecommendedConfig: func(ctx context.Context, _ Terminal) error { return recommended(ctx) },
	}
	var out bytes.Buffer
	answers := "y\ny\ny\n1\noff\ny\n1\noff\ny\n"
	if err := flow.Run(t.Context(), Terminal{In: strings.NewReader(answers), Out: &out}); err != nil {
		t.Fatalf("setup failed: %v\n%s", err, &out)
	}
	if got := strings.Join(trace, ","); got != "proxy,proxy,install,install,inspect,inspect,save,save,recommend,recommend" {
		t.Fatalf("step order = %s", got)
	}
	if strings.Count(out.String(), problem.Error()) != 4 || !strings.Contains(out.String(), io.ErrUnexpectedEOF.Error()) {
		t.Fatalf("missing retry diagnostics:\n%s", &out)
	}
}

func TestProviderAddressIsPromptedAgainAfterError(t *testing.T) {
	const bad = "https://"
	const good = "path with spaces/manifest.json"
	var addresses []string
	flow := Flow{AddProvider: func(_ context.Context, address string) error {
		addresses = append(addresses, address)
		if address == bad {
			return errors.New("invalid provider URL")
		}
		return nil
	}}
	var out bytes.Buffer
	err := flow.credentials(t.Context(), Terminal{In: strings.NewReader(bad + "\n" + good + "\n"), Out: &out}, nil)
	if err != nil || strings.Join(addresses, ",") != bad+","+good {
		t.Fatalf("addresses = %v, error = %v\n%s", addresses, err, &out)
	}
	if strings.Count(out.String(), "Provider package address: ") != 2 || !strings.Contains(out.String(), "invalid provider URL") {
		t.Fatalf("missing retry diagnostics:\n%s", &out)
	}
}
