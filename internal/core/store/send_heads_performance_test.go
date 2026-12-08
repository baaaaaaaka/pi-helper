package store

import (
	"fmt"
	"strings"
	"testing"
)

func BenchmarkSendableLargeHeads(b *testing.B) {
	const chats = 100
	const bodyBytes = 23 << 10
	s := benchmarkEngineStore(b)
	body := strings.Repeat("x", bodyBytes)
	if err := s.Update(func(tx *Tx) error {
		for i := range chats {
			name := fmt.Sprintf("large-%d", i)
			id, err := tx.CreateConversation(NewConversation{Kind: KindWork, Label: name, Channel: "teams", ExtChatID: name})
			if err != nil {
				return err
			}
			if _, err := tx.Enqueue(id, []OutMsg{{DeliveryKey: name, Kind: OutNotice, Body: body}}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if err := s.Read(func(tx *Tx) error {
			rows, err := tx.NextSendable(tx.Now())
			if err == nil && len(rows) != chats {
				return fmt.Errorf("%d heads, want %d", len(rows), chats)
			}
			return err
		}); err != nil {
			b.Fatal(err)
		}
	}
}
