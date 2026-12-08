package teams

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/channel"
)

// A stalled Graph connection must time out even while the caller is live.
func TestStalledRequestTimesOut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const timeout = 100 * time.Millisecond
		calls := 0
		client := &http.Client{Transport: routeErrorTransport(func(r *http.Request) (*http.Response, error) {
			calls++
			if deadline, ok := r.Context().Deadline(); !ok || time.Until(deadline) != timeout {
				t.Fatalf("request deadline = %v (present: %v)", deadline, ok)
			}
			<-r.Context().Done()
			return nil, r.Context().Err()
		})}
		a, err := New(Config{HTTP: client, Tokens: &staticTokens{tok: "t"}, Sleep: noSleep, RequestTimeout: timeout})
		if err != nil {
			t.Fatal(err)
		}
		_, err = a.Receive(context.Background(), "19:chat@thread.v2", "")
		var rej *channel.Rejected
		if !errors.As(err, &rej) || rej.Permanent || !errors.Is(err, context.DeadlineExceeded) || calls == 0 {
			t.Fatalf("stalled read: err=%v calls=%d", err, calls)
		}
	})
}
