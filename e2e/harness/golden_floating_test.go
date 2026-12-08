package harness

import (
	"encoding/json"
	"regexp"
	"testing"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
)

func TestFloatingMessagesMoveToTheEndOfTheirChat(t *testing.T) {
	msg := func(id string, o fakegraph.Origin, text string) fakegraph.Message {
		return fakegraph.Message{ID: id, Origin: o, ContentType: "text", Content: text}
	}
	o := GoldenOptions{Floating: []Float{{Text: "summary", Reason: "timing"}}}
	if err := o.validate(); err != nil {
		t.Fatal(err)
	}
	in := []fakegraph.Message{
		msg("1", fakegraph.OriginSUT, "migrated"),
		msg("2", fakegraph.OriginSUT, "summary 1"),
		msg("3", fakegraph.OriginUser, "new"),
		msg("4", fakegraph.OriginUser, "a summary the owner wrote"),
		msg("5", fakegraph.OriginSUT, "created"),
		msg("6", fakegraph.OriginSUT, "summary 2"),
	}
	out, notes := o.applyFloating(in)
	var got string
	for _, m := range out {
		got += m.ID
	}
	if got != "134526" || len(notes) != 1 {
		t.Fatalf("order %s, notes %q", got, notes)
	}
	if err := (GoldenOptions{Floating: []Float{{Text: "x"}}}).validate(); err == nil {
		t.Fatal("a floating message without a reason was accepted")
	}
}

func TestOptionalControlNoticeKeepsOtherMessages(t *testing.T) {
	pattern := regexp.MustCompile(`^notice [0-9]+$`)
	o := GoldenOptions{OptionalControl: []OptionalControlNotice{{Pattern: pattern, Reason: "crash timing"}}}
	if err := o.validate(); err != nil {
		t.Fatal(err)
	}
	msgs := []fakegraph.Message{
		{ID: "1", Origin: fakegraph.OriginSUT, Content: "notice 1"},
		{ID: "2", Origin: fakegraph.OriginUser, Content: "notice 2"},
		{ID: "3", Origin: fakegraph.OriginSUT, Content: "notice 3", Mentions: make([]json.RawMessage, 1)},
		{ID: "4", Origin: fakegraph.OriginSUT, Content: "notice malformed"},
	}
	got := o.omitOptionalControl(msgs)
	if len(got) != 3 || got[0].ID != "2" || got[1].ID != "3" || got[2].ID != "4" {
		t.Fatalf("unexpected remaining messages: %+v", got)
	}
	if err := (GoldenOptions{OptionalControl: []OptionalControlNotice{{Pattern: pattern}}}).validate(); err == nil {
		t.Fatal("optional notice without a reason was accepted")
	}
	if err := (GoldenOptions{OptionalControl: []OptionalControlNotice{{Reason: "timing"}}}).validate(); err == nil {
		t.Fatal("optional notice without a pattern was accepted")
	}
}

func TestRaceKeepsTheSecondMessageBeforeItsTail(t *testing.T) {
	o := GoldenOptions{Races: []Race{{
		First: "Work finished", Second: "Local session found",
		SecondTail: "Pi finished Chat: local", Reason: "independent notices",
	}}}
	first := fakegraph.Message{ID: "w", Origin: fakegraph.OriginSUT, Content: "Work finished"}
	second := fakegraph.Message{ID: "l", Origin: fakegraph.OriginSUT, Content: "Local session found"}
	tail := fakegraph.Message{ID: "f", Origin: fakegraph.OriginSUT, ContentType: "html", Content: "<p>Pi finished</p><p>Chat: local</p>"}
	owner := fakegraph.Message{ID: "o", Origin: fakegraph.OriginUser, Content: "Work finished"}
	for _, tc := range []struct {
		name    string
		input   []fakegraph.Message
		order   string
		noteLen int
	}{
		{"already ordered", []fakegraph.Message{first, second, tail}, "wlf", 1},
		{"work in the middle", []fakegraph.Message{second, first, tail}, "wlf", 1},
		{"work at the end", []fakegraph.Message{second, tail, first}, "wlf", 1},
		{"invalid local order", []fakegraph.Message{tail, second, first}, "flw", 0},
		{"owner message interrupts race", []fakegraph.Message{second, owner, first, tail}, "lowf", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			firstID := tc.input[0].ID
			got, notes := o.applyRaces(tc.input)
			order := got[0].ID + got[1].ID + got[2].ID
			if len(got) == 4 {
				order += got[3].ID
			}
			if order != tc.order || len(notes) != tc.noteLen || tc.input[0].ID != firstID {
				t.Fatalf("order %q, reasons %v, first input %q", order, notes, tc.input[0].ID)
			}
		})
	}
}
