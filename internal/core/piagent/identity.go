package piagent

import (
	"encoding/base64"
	"errors"
	"path/filepath"
	"strings"

	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
)

const maxThreadBytes = 64 << 10

// ThreadID embeds the full identity because Pi header IDs can repeat.
func ThreadID(target session.SessionID) string {
	return base64.RawURLEncoding.EncodeToString([]byte(target.Path + "\x00" + target.HeaderID))
}

func ParseThreadID(id string) (session.SessionID, error) {
	if id == "" {
		return session.SessionID{}, nil
	}
	if len(id) > maxThreadBytes {
		return session.SessionID{}, errors.New("Pi thread identity is too large")
	}
	raw, err := base64.RawURLEncoding.DecodeString(id)
	path, header, ok := strings.Cut(string(raw), "\x00")
	if err != nil || !ok || !filepath.IsAbs(path) || header == "" || strings.ContainsRune(header, '\x00') {
		return session.SessionID{}, errors.New("invalid Pi thread identity")
	}
	return session.SessionID{Path: path, HeaderID: header}, nil
}
