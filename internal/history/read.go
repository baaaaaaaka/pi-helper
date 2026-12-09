package history

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/baaaaaaaka/pi-helper/internal/agent/pitranscript"
	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
)

const (
	headerMaxBytes  = 64 << 10
	summaryBytes    = 256 << 10
	summaryBatches  = 16
	titleBytes      = 1536
	previewBatches  = 4096
	previewChunk    = 4 << 20
	previewEntries  = 100_000
	PreviewMaxBytes = 24 << 20
)

const SessionPreviewFilterVersion = "pi-v1"

type header struct {
	ID            string    `json:"id"`
	Cwd           string    `json:"cwd"`
	Created       time.Time `json:"timestamp"`
	ParentSession string    `json:"parentSession"`
}

func readHeader(path string) (h header, err error) {
	f, err := os.Open(path)
	if err != nil {
		return h, err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	line, err := bufio.NewReaderSize(f, headerMaxBytes).ReadSlice('\n')
	if err != nil {
		return h, err
	}
	err = json.Unmarshal(line, &h)
	return h, err
}

func readSummary(ctx context.Context, path string, st os.FileInfo) (Session, error) {
	h, err := readHeader(path)
	if err != nil {
		return Session{}, err
	}
	r, err := session.Open(path)
	if err != nil {
		return Session{}, err
	}
	s := Session{SessionID: h.ID, ProjectPath: h.Cwd, CreatedAt: h.Created,
		ModifiedAt: st.ModTime(), FileSize: st.Size(), ParentPath: parentPath(path, h.ParentSession)}
	var offset int64
	for n := 0; n < summaryBatches; n++ {
		entries, cp, err := r.Next(ctx, summaryBytes)
		if err != nil {
			return Session{}, err
		}
		if err := summarize(&s, entries); err != nil {
			return Session{}, err
		}
		offset = cp.Offset
		if offset >= min(st.Size(), summaryBytes) || len(entries) == 0 {
			break
		}
	}
	id := r.SessionID()
	if id.HeaderID == "" || id.HeaderID != h.ID {
		return Session{}, fmt.Errorf("session header changed: %s", path)
	}
	s.FilePath = id.Path
	if offset < st.Size() {
		s.MessageCount = -1
		name, found, err := latestTitle(ctx, path, offset, st.Size())
		if err != nil {
			return Session{}, err
		}
		if found {
			s.ThreadName = name
		}
	}
	return s, nil
}

func summarize(s *Session, entries []session.Entry) error {
	for _, e := range entries {
		switch e.Type {
		case "session_info":
			if e.Oversize {
				continue
			}
			var info struct{ Name string }
			if err := json.Unmarshal(e.Raw, &info); err != nil {
				return err
			}
			s.ThreadName = clipText(info.Name, titleBytes)
		case "message":
			s.MessageCount++
			if s.FirstPrompt != "" || e.Oversize {
				continue
			}
			visible, err := visibleMessage(e)
			if err != nil {
				return err
			}
			if visible.Role == "user" {
				s.FirstPrompt = clipText(visible.Content, titleBytes)
			}
		}
	}
	return nil
}

func parentPath(path, parent string) string {
	if parent == "" {
		return ""
	}
	if !filepath.IsAbs(parent) {
		parent = filepath.Join(filepath.Dir(path), parent)
	}
	if canonical, err := filepath.EvalSymlinks(parent); err == nil {
		return canonical
	}
	return filepath.Clean(parent)
}

type Message struct {
	Role, Content string
}

func visibleMessage(e session.Entry) (Message, error) {
	if e.Type != "message" || e.Oversize {
		return Message{}, nil
	}
	out, err := pitranscript.Decode(e)
	for _, o := range out {
		switch o.Kind {
		case pitranscript.OutputPrompt:
			return Message{"user", o.Text}, err
		case pitranscript.OutputFinal:
			return Message{"assistant", o.Text}, err
		case pitranscript.OutputStatus:
			return Message{"assistant_commentary", o.Text}, err
		}
	}
	return Message{}, err
}

func clipText(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	for !utf8.RuneStart(text[limit]) {
		limit--
	}
	return strings.Clone(text[:limit])
}

func VerifyIdentity(ctx context.Context, id session.SessionID) error {
	r, err := session.Open(id.Path)
	if err != nil {
		return err
	}
	if _, _, err := r.Next(ctx, headerMaxBytes); err != nil {
		return err
	}
	if r.SessionID() != id {
		return fmt.Errorf("session identity changed: %s", id.Path)
	}
	return nil
}
