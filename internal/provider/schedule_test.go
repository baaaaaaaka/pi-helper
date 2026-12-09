package provider

import (
	"bytes"
	"context"
	"testing"
	"time"
)

func TestSubscriptionsSyncOncePerDayAcrossRestart(t *testing.T) {
	h := newHarness(t)
	h.add(t)
	const id = "fake"
	at := time.Unix(3600, 0)
	if err := h.p.SyncDue(t.Context(), at); err != nil {
		t.Fatal(err)
	}
	h.manifest.Version = "2"
	h.manifest.Models[0].Name = "Daily model"
	resumed := *h.p
	if err := resumed.SyncDue(t.Context(), at.Add(subscriptionInterval-time.Second)); err != nil {
		t.Fatal(err)
	}
	if status, err := resumed.Status(t.Context(), id); err != nil || status.Version != "1" {
		t.Fatalf("subscription ran before it was due: %+v, %v", status, err)
	}
	if err := resumed.SyncDue(t.Context(), at.Add(subscriptionInterval)); err != nil {
		t.Fatal(err)
	}
	if status, err := resumed.Status(t.Context(), id); err != nil || status.Version != "2" ||
		!bytes.Contains(modelsFile(t, &resumed), []byte("Daily model")) {
		t.Fatalf("subscription did not sync when due: %+v, %v", status, err)
	}
}

func TestSubscriptionClaimSurvivesConcurrentScheduler(t *testing.T) {
	h := newHarness(t)
	h.add(t)
	at := time.Unix(3600, 0)
	entered, release := make(chan struct{}), make(chan struct{})
	defer func() {
		if release != nil {
			close(release)
		}
	}()
	fetch := h.p.fetch
	start := release
	h.p.fetch = func(ctx context.Context, url string) ([]byte, error) {
		close(entered)
		<-start
		return fetch(ctx, url)
	}
	done := make(chan error, 1)
	go func() { done <- h.p.SyncDue(t.Context(), at) }()
	<-entered
	another := *h.p
	if err := another.SyncDue(t.Context(), at); err != nil {
		t.Fatal(err)
	}
	close(release)
	release = nil
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
