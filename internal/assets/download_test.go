package assets

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func downloadAsset(raw string, data []byte) Asset {
	sum := sha256.Sum256(data)
	return Asset{URL: raw, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(data)), Format: FormatFile}
}

func TestDownloadResumeAndRangeValidation(t *testing.T) {
	data := []byte(strings.Repeat("GGUF bytes", 1000))
	for _, mode := range []string{"resume", "ignore", "bad-range", "wrong-length", "corrupt"} {
		t.Run(mode, func(t *testing.T) {
			s, hits := rangeFixture(t, data, mode)
			defer s.Close()
			in := New(t.TempDir(), s.Client())
			part := filepath.Join(in.root, "saved.part")
			prefix := append([]byte(nil), data[:100]...)
			if mode == "corrupt" {
				prefix[0] ^= 1
			}
			if err := os.WriteFile(part, prefix, 0600); err != nil {
				t.Fatal(err)
			}
			a := downloadAsset(s.URL, data)
			err := in.downloadTo(context.Background(), a, []string{a.URL}, part)
			switch mode {
			case "resume", "ignore", "corrupt":
				if err != nil {
					t.Fatal(err)
				}
				got, _ := os.ReadFile(part)
				if string(got) != string(data) {
					t.Fatal("wrong bytes")
				}
			case "bad-range":
				if KindOf(err) != Network {
					t.Fatalf("%v", err)
				}
				st, _ := os.Stat(part)
				if st.Size() != 100 {
					t.Fatal("appended invalid range")
				}
			default:
				if KindOf(err) != Checksum {
					t.Fatalf("%v", err)
				}
			}
			wantHits := int32(1)
			if mode == "corrupt" {
				wantHits = 2
			}
			if hits.Load() != wantHits {
				t.Fatalf("hits=%d", hits.Load())
			}
		})
	}
}

func rangeFixture(t *testing.T, data []byte, mode string) (*httptest.Server, *atomic.Int32) {
	var hits atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Header.Get("Accept-Encoding") != "identity" {
			t.Error("compressed range requested")
		}
		if mode == "corrupt" && hits.Load() > 1 {
			if r.Header.Get("Range") != "" {
				t.Error("corrupt prefix was not discarded")
			}
			w.Write(data)
			return
		}
		if r.Header.Get("Range") != "bytes=100-" {
			t.Errorf("range=%q", r.Header.Get("Range"))
		}
		body := data[100:]
		if mode == "ignore" {
			w.Write(data)
			return
		}
		if mode == "bad-range" {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes 0-%d/%d", len(data)-1, len(data)))
		} else {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes 100-%d/%d", len(data)-1, len(data)))
		}
		if mode == "wrong-length" {
			body = body[:10]
		}
		w.Header().Set("Content-Length", fmt.Sprint(len(body)))
		w.WriteHeader(206)
		w.Write(body)
	}))
	return s, &hits
}

func TestDownloadInterruptedTransferKeepsPrefix(t *testing.T) {
	for _, chunked := range []bool{false, true} {
		t.Run(fmt.Sprintf("chunked=%v", chunked), func(t *testing.T) {
			data := []byte(strings.Repeat("voice", 10000))
			var hits atomic.Int32
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if hits.Add(1) == 1 {
					if !chunked {
						w.Header().Set("Content-Length", fmt.Sprint(len(data)))
					}
					w.Write(data[:100])
					if chunked {
						w.(http.Flusher).Flush()
					}
					return
				}
				if r.Header.Get("Range") != "bytes=100-" {
					t.Errorf("not resumed: %q", r.Header.Get("Range"))
				}
				w.Header().Set("Content-Range", fmt.Sprintf("bytes 100-%d/%d", len(data)-1, len(data)))
				w.Header().Set("Content-Length", fmt.Sprint(len(data)-100))
				w.WriteHeader(206)
				w.Write(data[100:])
			}))
			defer s.Close()
			in := New(t.TempDir(), s.Client())
			ref, err := in.Acquire(context.Background(), downloadAsset(s.URL, data))
			if err != nil {
				t.Fatal(err)
			}
			defer ref.Close()
			got, _ := os.ReadFile(ref.Path)
			if string(got) != string(data) || hits.Load() != 2 {
				t.Fatalf("bad resume; hits=%d", hits.Load())
			}
		})
	}
}

func TestDownloadCompletePartialIsVerifiedBeforeReuse(t *testing.T) {
	for _, corrupt := range []bool{false, true} {
		t.Run(fmt.Sprintf("corrupt=%v", corrupt), func(t *testing.T) {
			data := []byte("complete pinned model")
			var hits atomic.Int32
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				if r.Header.Get("Range") != "" {
					t.Error("complete corrupt partial must restart")
				}
				w.Write(data)
			}))
			defer s.Close()
			in := New(t.TempDir(), s.Client())
			part := filepath.Join(in.root, "complete.part")
			prefix := append([]byte(nil), data...)
			if corrupt {
				prefix[0] ^= 1
			}
			if err := os.WriteFile(part, prefix, 0600); err != nil {
				t.Fatal(err)
			}
			if err := in.downloadTo(context.Background(), downloadAsset(s.URL, data), []string{s.URL}, part); err != nil {
				t.Fatal(err)
			}
			wantHits := int32(0)
			if corrupt {
				wantHits = 1
			}
			if hits.Load() != wantHits {
				t.Fatalf("requests=%d, want %d", hits.Load(), wantHits)
			}
		})
	}
}

func BenchmarkVerifyDownload(b *testing.B) {
	root := b.TempDir()
	part := filepath.Join(root, "model.part")
	f, err := os.Create(part)
	if err != nil {
		b.Fatal(err)
	}
	chunk := []byte(strings.Repeat("v", 64<<10))
	for i := 0; i < 1024; i++ {
		if _, err := f.Write(chunk); err != nil {
			b.Fatal(err)
		}
	}
	if err := f.Close(); err != nil {
		b.Fatal(err)
	}
	_, sum, err := hashFile(part, 64<<20)
	if err != nil {
		b.Fatal(err)
	}
	a := Asset{SHA256: sum, Size: 64 << 20}
	b.SetBytes(a.Size)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := verifyFile(part, a); err != nil {
			b.Fatal(err)
		}
	}
}
