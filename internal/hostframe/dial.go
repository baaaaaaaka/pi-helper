package hostframe

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"os"
	"runtime"
	"strconv"
	"strings"
)

const (
	maxPortDigits = 5
	maxDescriptor = maxPortDigits + 1 + 2*sha256.Size
)

// Dial connects to the Node host with the platform's local transport.
func Dial(ctx context.Context, path, token string) (net.Conn, error) {
	if runtime.GOOS == "windows" {
		return dialHostPort(ctx, path, token)
	}
	return (&net.Dialer{}).DialContext(ctx, "unix", path)
}

func dialHostPort(ctx context.Context, path, token string) (net.Conn, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(f, maxDescriptor+1))
	if err = errors.Join(err, f.Close()); err != nil {
		return nil, err
	}
	port, err := verifyHostPort(string(data), token)
	if err != nil {
		return nil, err
	}
	return (&net.Dialer{}).DialContext(ctx, "tcp4", net.JoinHostPort("127.0.0.1", port))
}

func verifyHostPort(data, token string) (string, error) {
	value, signature, _ := strings.Cut(data, "\n")
	port, err := strconv.ParseUint(value, 10, 16)
	if err != nil || port == 0 || len(value) > maxPortDigits || len(data) > maxDescriptor {
		return "", errors.New("invalid Pi host port descriptor")
	}
	mac := hmac.New(sha256.New, []byte(token))
	_, _ = io.WriteString(mac, value)
	tag, err := hex.DecodeString(signature)
	if err != nil || !hmac.Equal(mac.Sum(nil), tag) {
		return "", errors.New("Pi host port descriptor authentication failed")
	}
	return value, nil
}
