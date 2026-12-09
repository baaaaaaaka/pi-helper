package history

import (
	"encoding/json"
	"errors"
	"os"

	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
)

const maxPreviewRecoveryBytes = 2 * session.MaxLine

type previewRecovery struct {
	file  *os.File
	bytes int64
}

func (r *previewRecovery) close() error {
	if r.file == nil {
		return nil
	}
	return r.file.Close()
}

func (r *previewRecovery) read(path, id string, node previewEntry) (Message, error) {
	size := node.end - node.start
	if size <= 1 || size > session.MaxLine+1 {
		return Message{}, errors.New("invalid preview record size")
	}
	if r.bytes+size > maxPreviewRecoveryBytes {
		return Message{}, nil
	}
	if r.file == nil {
		file, err := os.Open(path)
		if err != nil {
			return Message{}, err
		}
		r.file = file
	}
	raw := make([]byte, size)
	if _, err := r.file.ReadAt(raw, node.start); err != nil {
		return Message{}, err
	}
	r.bytes += size
	entry := session.Entry{Raw: raw}
	if err := json.Unmarshal(raw, &entry); err != nil {
		return Message{}, err
	}
	if entry.ID != id || entry.ParentID != node.parent {
		return Message{}, errors.New("session changed during preview")
	}
	return visibleMessage(entry)
}
