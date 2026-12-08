package teams

import (
	"fmt"
	"strings"
	"testing"
)

func TestReceiveCacheUsesExactJSONAndScope(t *testing.T) {
	a := &Adapter{}
	original := []byte(`{"id":"1","createdDateTime":"2026-12-08T01:02:03Z","body":{"contentType":"html","content":"<p>first <a href='https://example.com/one'>link</a></p>"},"from":{"user":{"id":"owner"}}}`)
	first, err := a.decodeReceived("chat", "owner", original)
	if err != nil || !first.ByOwner || len(first.Links) != 1 {
		t.Fatalf("first conversion: %+v %v", first, err)
	}
	first.Links[0].Text = "mutated"
	repeat, err := a.decodeReceived("chat", "owner", original)
	if err != nil || len(repeat.Links) != 1 || repeat.Links[0].Text != "link" {
		t.Fatalf("cached conversion shared caller storage: %+v %v", repeat, err)
	}
	changed := []byte(strings.Replace(string(original), "first", "edited", 1))
	edited, err := a.decodeReceived("chat", "owner", changed)
	if err != nil || edited.Hash == repeat.Hash || !strings.Contains(edited.Text, "edited") {
		t.Fatalf("same-timestamp edit: %+v %v", edited, err)
	}
	other, err := a.decodeReceived("other", "different", original)
	if err != nil || other.Chat != "other" || other.ByOwner {
		t.Fatalf("cache crossed scope: %+v %v", other, err)
	}
	if _, err := a.decodeReceived("chat", "owner", []byte(`{"id":123}`)); err == nil {
		t.Fatal("invalid graph record accepted")
	}
}

func TestReceiveCacheBoundsEntriesAndBytes(t *testing.T) {
	a := &Adapter{}
	for i := range receiveCacheEntries + 1 {
		raw := fmt.Appendf(nil, `{"id":"test-%d"}`, i)
		if _, err := a.decodeReceived("chat", "owner", raw); err != nil {
			t.Fatal(err)
		}
	}
	if a.receiveCache.order.Len() != receiveCacheEntries {
		t.Fatal("entry bound", a.receiveCache.order.Len())
	}
	text := strings.Repeat("x", receiveCacheMessageBytes-80)
	for i := range receiveCacheBytes / receiveCacheMessageBytes * 2 {
		raw := fmt.Appendf(nil, `{"id":"large-%d","body":{"content":%q}}`, i, text)
		if _, err := a.decodeReceived("chat", "owner", raw); err != nil {
			t.Fatal(err)
		}
	}
	if a.receiveCache.bytes > receiveCacheBytes || a.receiveCache.order.Len() >= receiveCacheEntries {
		t.Fatalf("byte bound: %d bytes in %d entries", a.receiveCache.bytes, a.receiveCache.order.Len())
	}
}

func BenchmarkReceiveOverlapConversion(b *testing.B) {
	a := &Adapter{}
	raw := []byte(`{"id":"1","body":{"contentType":"html","content":"<p>` + strings.Repeat("fixture ", 512) + `</p>"}}`)
	b.Run("decode", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			if _, err := a.convertReceived("chat", "owner", raw); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("reuse", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			if _, err := a.decodeReceived("chat", "owner", raw); err != nil {
				b.Fatal(err)
			}
		}
	})
}
