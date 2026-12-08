package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	sessionTime     = "2024-12-03T14:00:00.000Z"
	sessionFileTime = "2024-12-03T14-00-00-000Z"
	messageTime     = 1733234400000
	sessionBuffer   = 64 << 10
)

type sessionHeader struct {
	Type      string `json:"type"`
	Version   int    `json:"version"`
	ID        string `json:"id"`
	Timestamp string `json:"timestamp"`
	CWD       string `json:"cwd"`
}

type sessionEntry struct {
	Type      string      `json:"type"`
	ID        string      `json:"id"`
	ParentID  *string     `json:"parentId"`
	Timestamp string      `json:"timestamp"`
	Message   userMessage `json:"message"`
}

type userMessage struct {
	Role      string         `json:"role"`
	Content   []contentBlock `json:"content"`
	Timestamp int64          `json:"timestamp"`
}

type contentBlock struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	MIMEType string `json:"mimeType,omitempty"`
	Data     string `json:"data,omitempty"`
}

type session struct {
	id  string
	cwd string
}

func (s session) path() string {
	folder := "--" + strings.ReplaceAll(strings.TrimPrefix(s.cwd, "/"), "/", "-") + "--"
	return filepath.Join("sessions", folder, sessionFileTime+"_"+s.id+".jsonl")
}

func (s session) headerLine() []byte {
	// These IDs and paths contain only fixture-controlled ASCII characters.
	return fmt.Appendf(nil, "{\"type\":\"session\",\"version\":3,\"id\":\"%s\",\"timestamp\":\"%s\",\"cwd\":\"%s\"}\n", s.id, sessionTime, s.cwd)
}

func entryAt(n int, content contentBlock) sessionEntry {
	var parent *string
	if n > 0 {
		id := fmt.Sprintf("%08x", n)
		parent = &id
	}
	return sessionEntry{
		Type: "message", ID: fmt.Sprintf("%08x", n+1), ParentID: parent, Timestamp: sessionTime,
		Message: userMessage{Role: "user", Content: []contentBlock{content}, Timestamp: messageTime},
	}
}

func writeSession(root string, s session, writeEntries func(*bufio.Writer) error) error {
	path := filepath.Join(root, s.path())
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	return writeNew(path, func(w *bufio.Writer) error {
		if _, err := w.Write(s.headerLine()); err != nil {
			return err
		}
		return writeEntries(w)
	})
}

func writeNew(path string, write func(*bufio.Writer) error) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return err
	}
	w := bufio.NewWriterSize(f, sessionBuffer)
	err = write(w)
	if err == nil {
		err = w.Flush()
	}
	return errors.Join(err, f.Close())
}

func editSession(root string, s session, appendAt func(*os.File, int64) error) error {
	path := filepath.Join(root, s.path())
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	return errors.Join(checkSession(f, s, appendAt), f.Close())
}

func checkSession(f *os.File, s session, appendAt func(*os.File, int64) error) error {
	info, err := f.Stat()
	if err != nil {
		return err
	}
	header := s.headerLine()
	if !info.Mode().IsRegular() || info.Size() < int64(len(header)) || info.Size() > maxFixtureFileBytes {
		return fmt.Errorf("%s: unexpected fixture size %d", f.Name(), info.Size())
	}
	if err := matchAt(f, header, 0); err != nil {
		return err
	}
	return appendAt(f, info.Size())
}

func matchAt(f *os.File, want []byte, offset int64) error {
	data := make([]byte, len(want))
	if _, err := f.ReadAt(data, offset); err != nil {
		return err
	}
	if string(data) != string(want) {
		return fmt.Errorf("%s: unexpected data at byte %d", f.Name(), offset)
	}
	return nil
}
