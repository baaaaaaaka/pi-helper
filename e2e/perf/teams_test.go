package perf

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/baaaaaaaka/pi-helper/internal/channel"
	"github.com/baaaaaaaka/pi-helper/internal/channel/teams"
)

type token string

func (t token) Token(context.Context) (string, error)           { return string(t), nil }
func (t token) Refresh(context.Context, string) (string, error) { return string(t), nil }

func BenchmarkTeamsLongLine(b *testing.B) {
	adapter, err := teams.New(teams.Config{Tokens: token("offline")})
	if err != nil {
		b.Fatal(err)
	}
	for _, pattern := range []struct{ name, text, tail string }{
		{"bracket", "[a ", ""},
		{"destination", "![a](", ")"},
	} {
		for _, size := range []int{20_000, 200_000, 2_000_000} {
			b.Run(fmt.Sprintf("%s/%d", pattern.name, size), func(b *testing.B) {
				md := strings.Repeat(pattern.text, size/len(pattern.text)) + pattern.tail
				doc := channel.RichDoc{Label: "L", Markdown: md}
				b.SetBytes(int64(len(md)))
				b.ReportAllocs()
				for b.Loop() {
					parts, err := adapter.Render(context.Background(), doc)
					if err != nil || len(parts) == 0 {
						b.Fatalf("render: %d parts, %v", len(parts), err)
					}
				}
			})
		}
	}
}
