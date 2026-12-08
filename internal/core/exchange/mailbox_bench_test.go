package exchange_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/exchange"
)

func BenchmarkMailboxIdle(b *testing.B) {
	mail, _ := openTestMailbox(b)
	before := time.Unix(1, 0)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := mail.IDs(""); err != nil {
			b.Fatal(err)
		}
		if _, err := mail.HostIDs("remote", ""); err != nil {
			b.Fatal(err)
		}
		if _, err := mail.Expire(before); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkMailboxPage(b *testing.B) {
	mail, _ := openTestMailbox(b)
	for i := range testPageSize {
		if err := mail.SubmitHost(exchange.HostRequest{
			ID: fmt.Sprintf("input-%03d", i), Host: "remote", SessionPath: "/sessions/work.jsonl", SessionID: "work",
		}); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := mail.HostIDs("remote", ""); err != nil {
			b.Fatal(err)
		}
	}
}
