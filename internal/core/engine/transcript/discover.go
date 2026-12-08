package transcript

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/agent/pitranscript"
	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
)

const (
	DiscoveryBatch      = 256
	maxDiscoveryBatches = 16 << 10
	maxSessionHeader    = 32 << 10
	maxThreadID         = 64 << 10
)

// Found is one session file seen by Walk.
type Found struct {
	Path string
	Info FileInfo
}

// Walk takes an on-demand inventory in Pi's project directories.
func Walk(root string) ([]Found, error) {
	if root == "" {
		return nil, nil
	}
	d, err := NewDiscovery(root)
	if err != nil {
		return nil, err
	}
	defer d.Close()
	var found []Found
	for batch := 0; batch < maxDiscoveryBatches; batch++ {
		paths, done, err := d.Next(context.Background(), DiscoveryBatch)
		if err != nil {
			return nil, err
		}
		for _, path := range paths {
			info, err := Stat(path)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return nil, err
			}
			found = append(found, Found{Path: path, Info: info})
		}
		if done {
			sort.Slice(found, func(i, j int) bool {
				if found[i].Info.MTime.Equal(found[j].Info.MTime) {
					return found[i].Path < found[j].Path
				}
				return found[i].Info.MTime.Before(found[j].Info.MTime)
			})
			return found, nil
		}
	}
	return nil, errors.New("Pi session discovery exceeded its work limit")
}

// NewDiscovery keeps the discovery paths aligned with the stored binding paths.
func NewDiscovery(root string) (*session.Discovery, error) {
	path, err := filepath.EvalSymlinks(root)
	switch {
	case errors.Is(err, os.ErrNotExist):
		path = root
	case err != nil:
		return nil, err
	}
	return session.NewDiscovery(path)
}

// threadKey uses the same logical identity as the Pi agent adapter.
func threadKey(id session.SessionID) string {
	return base64.RawURLEncoding.EncodeToString([]byte(id.Path + "\x00" + id.HeaderID))
}

func ParsePiThreadID(id string) (session.SessionID, bool) {
	if len(id) > maxThreadID {
		return session.SessionID{}, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(id)
	path, header, ok := strings.Cut(string(raw), "\x00")
	if err != nil || !ok || !filepath.IsAbs(path) || header == "" || strings.ContainsRune(header, '\x00') {
		return session.SessionID{}, false
	}
	return session.SessionID{Path: path, HeaderID: header}, true
}

func ReadMeta(path string) (_ SessionMeta, err error) {
	reader, err := session.Open(path)
	if err != nil {
		return SessionMeta{}, err
	}
	canonical := reader.SessionID().Path
	f, err := os.Open(canonical)
	if err != nil {
		return SessionMeta{}, err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	line, err := bufio.NewReaderSize(f, maxSessionHeader).ReadSlice('\n')
	if err != nil {
		return SessionMeta{}, err
	}
	var header struct {
		Type          string
		ID            string
		Cwd           string
		Timestamp     time.Time
		ParentSession string
	}
	if err := json.Unmarshal(line, &header); err != nil {
		return SessionMeta{}, err
	}
	if header.Type != "session" || header.ID == "" || strings.ContainsRune(header.ID, '\x00') {
		return SessionMeta{}, errors.New("expected a complete Pi session header")
	}
	id := session.SessionID{Path: canonical, HeaderID: header.ID}
	return SessionMeta{ID: threadKey(id), HeaderID: header.ID, Path: canonical, Cwd: header.Cwd,
		Time: header.Timestamp, ForkedFrom: header.ParentSession, Source: "cli"}, nil
}

// PiSummary reads the first prompt and the latest name in a bounded preview.
func PiSummary(path string, limit int64) (name, prompt string) {
	r, err := session.Open(path)
	if err != nil {
		return "", ""
	}
	entries, _, err := r.Next(context.Background(), limit)
	if err != nil {
		return "", ""
	}
	for _, entry := range entries {
		if entry.Type == "session_info" {
			var info struct{ Name string }
			if json.Unmarshal(entry.Raw, &info) == nil {
				name = info.Name
			}
		}
		if prompt == "" && entry.Type == "message" {
			outputs, err := pitranscript.Decode(entry)
			if err == nil && len(outputs) > 0 && outputs[0].Kind == pitranscript.OutputPrompt {
				prompt = strings.TrimSpace(outputs[0].Text)
			}
		}
	}
	return name, prompt
}

func FirstPrompt(path string, limit int64) string {
	_, prompt := PiSummary(path, limit)
	return prompt
}
