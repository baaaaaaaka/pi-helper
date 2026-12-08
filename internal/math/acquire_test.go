package math

import (
	"context"
	"errors"
	"io"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/assets"
	"github.com/baaaaaaaka/pi-helper/internal/channel/teams"
)

func TestAcquisitionTimeoutAndRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var load acquisition[io.Closer]
		now := time.Now
		policy := acquisitionPolicy{ctx: t.Context(), now: now, timeout: time.Second}
		block := func(ctx context.Context) (io.Closer, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		}
		if _, err := load.get(policy, block); !errors.Is(err, errAssetPending) {
			t.Fatalf("initial acquisition: %v", err)
		}
		waitAcquisition(t, &load)
		if _, err := load.get(policy, block); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("download deadline: %v", err)
		}

		retryAt := now().Add(assetRetryDelay)
		policy.now = func() time.Time { return retryAt }
		asset := &trackedAsset{}
		finish := func(context.Context) (io.Closer, error) { return asset, nil }
		if _, err := load.get(policy, finish); !errors.Is(err, errAssetPending) {
			t.Fatalf("retry start: %v", err)
		}
		waitAcquisition(t, &load)
		if got, err := load.get(policy, block); err != nil || got != asset {
			t.Fatalf("retry result: %v, %v", got, err)
		}
		if err := load.close(); err != nil || asset.closes != 1 {
			t.Fatalf("release count: %d, %v", asset.closes, err)
		}
	})
}

func TestFontSourceReportsDownloadDeadline(t *testing.T) {
	dir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		policy := acquisitionPolicy{ctx: t.Context(), now: time.Now, timeout: time.Second}
		manager := assets.New(dir, stalledClient{})
		url := "http://127.0.0.1/font"
		font := teams.FontAsset{URL: url, SHA256: "e8f396decc1f0963a016a989c3d8852e863d1350996f573860a80767c83a1cd3", Size: 1}
		source, err := newFontSource(manager, []teams.FontAsset{font}, policy)
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := source.RoundTrip(req); !errors.Is(err, errAssetPending) {
			t.Fatalf("pending font: %v", err)
		}
		waitAcquisition(t, &source.entries[url].download)
		_, err = source.RoundTrip(req)
		if !errors.Is(err, context.DeadlineExceeded) || assets.KindOf(err) != assets.Network {
			t.Fatalf("font download timeout: %v", err)
		}
		if err := source.close(); err != nil {
			t.Fatal(err)
		}
	})
}

type stalledClient struct{}

func (stalledClient) Do(req *http.Request) (*http.Response, error) {
	<-req.Context().Done()
	return nil, req.Context().Err()
}

type trackedAsset struct{ closes int }

func (a *trackedAsset) Close() error {
	a.closes++
	return nil
}

func BenchmarkAcquisitionPending(b *testing.B) {
	ctx, cancel := context.WithCancel(b.Context())
	var load acquisition[io.Closer]
	defer func() {
		cancel()
		if err := load.close(); err != nil {
			b.Fatal(err)
		}
	}()
	policy := acquisitionPolicy{ctx: ctx, now: time.Now, timeout: defaultAssetTimeout}
	block := func(ctx context.Context) (io.Closer, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if _, err := load.get(policy, block); !errors.Is(err, errAssetPending) {
		b.Fatal(err)
	}
	for b.Loop() {
		if _, err := load.get(policy, block); err != errAssetPending {
			b.Fatal(err)
		}
	}
}
