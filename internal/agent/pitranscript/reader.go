package pitranscript

import (
	"context"
	"fmt"

	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
)

// Read converts one incremental batch. On decode failure the caller must
// reopen its reader at the last successfully consumed checkpoint.
func Read(ctx context.Context, reader *session.Reader, budget int64) ([]Output, session.Checkpoint, error) {
	entries, cp, err := reader.Next(ctx, budget)
	if err != nil {
		return nil, session.Checkpoint{}, err
	}
	var outputs []Output
	for _, entry := range entries {
		out, err := Decode(entry)
		if err != nil {
			return nil, session.Checkpoint{}, fmt.Errorf("pi entry %s: %w", entry.ID, err)
		}
		outputs = append(outputs, out...)
	}
	return outputs, cp, nil
}
