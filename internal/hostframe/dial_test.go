package hostframe

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net"
	"os"
	"path/filepath"
	"testing"
)

func TestDialHostPort(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	file := filepath.Join(t.TempDir(), "s")
	_, port, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	const token = "fixture-token"
	mac := hmac.New(sha256.New, []byte(token))
	_, _ = mac.Write([]byte(port))
	signed := port + "\n" + hex.EncodeToString(mac.Sum(nil))
	if err := os.WriteFile(file, []byte(signed), 0600); err != nil {
		t.Fatal(err)
	}
	conn, err := dialHostPort(t.Context(), file, token)
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.Close()
	if got, err := dialHostPort(t.Context(), file, "wrong-token"); err == nil {
		_ = got.Close()
		t.Fatal("accepted descriptor signed with a different token")
	}
	for _, invalid := range []string{"0", "65536", "123456", "192.0.2.1:10", port} {
		if err := os.WriteFile(file, []byte(invalid), 0600); err != nil {
			t.Fatal(err)
		}
		if got, err := dialHostPort(t.Context(), file, token); err == nil {
			_ = got.Close()
			t.Fatalf("accepted invalid port %q", invalid)
		}
	}
}
