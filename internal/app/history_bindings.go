package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
	"github.com/baaaaaaaka/pi-helper/internal/core/piagent"
	"github.com/baaaaaaaka/pi-helper/internal/core/store"
)

const (
	historyBindingsName     = "history-bindings.json"
	maxHistoryBindings      = 32 << 10
	maxHistoryBindingsBytes = 8 << 20
	historyBindingsMetadata = 1024
)

type historyBindingsSnapshot struct {
	Generation int64
	WrittenAt  time.Time
	Threads    []string
}

func (c TeamsConfig) historyBindingsPath() string {
	return filepath.Join(filepath.Dir(c.Anchor), historyBindingsName)
}

type historyBindingsPublisher struct {
	last  historyBindingsSnapshot
	dirty bool
}

func (p *historyBindingsPublisher) publish(ctx context.Context, st *store.Store, gen int64, now time.Time, write func(historyBindingsSnapshot) error) error {
	if !p.dirty && p.last.Generation == gen {
		return nil
	}
	threads, err := readBoundThreads(ctx, st)
	if err != nil {
		return err
	}
	if p.last.Generation != gen || !slices.Equal(threads, p.last.Threads) {
		next := historyBindingsSnapshot{Generation: gen, WrittenAt: now, Threads: threads}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := write(next); err != nil {
			return err
		}
		p.last = next
	}
	p.dirty = false
	return nil
}

func readBoundThreads(ctx context.Context, st *store.Store) (threads []string, err error) {
	err = st.View(func(q store.Querier) (err error) {
		rows, err := q.QueryContext(ctx, `SELECT DISTINCT t.thread_id FROM threads t
JOIN conversations c ON c.id=t.conv_id
WHERE c.channel='teams' AND c.kind='work' AND c.ext_chat_id<>'' AND c.state<>'closed' AND t.thread_id<>''
ORDER BY t.thread_id LIMIT ?`, maxHistoryBindings+1)
		if err != nil {
			return err
		}
		defer func() { err = errors.Join(err, rows.Close()) }()
		bytes := 0
		for rows.Next() {
			var thread string
			if err := rows.Scan(&thread); err != nil {
				return err
			}
			bytes += len(thread) + len(`"",`)
			if len(threads) >= maxHistoryBindings || bytes > maxHistoryBindingsBytes-historyBindingsMetadata {
				return errors.New("Teams history bindings exceed snapshot limit")
			}
			threads = append(threads, thread)
		}
		return rows.Err()
	})
	return threads, err
}

func writeHistoryBindings(path string, snapshot historyBindingsSnapshot) error {
	body, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}
	if len(body) > maxHistoryBindingsBytes {
		return errors.New("Teams history bindings exceed snapshot limit")
	}
	return atomicFile(path, body)
}

type historyBindingsReader struct {
	info os.FileInfo
	ids  []session.SessionID
	err  error
}

func (r *historyBindingsReader) read(path string) ([]session.SessionID, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		*r = historyBindingsReader{}
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxHistoryBindingsBytes {
		return nil, errors.New("invalid Teams history bindings file")
	}
	if r.info != nil && os.SameFile(r.info, info) && r.info.ModTime() == info.ModTime() && r.info.Size() == info.Size() {
		return r.ids, r.err
	}
	ids, err := loadHistoryBindings(path)
	if ids != nil {
		r.info, r.ids, r.err = info, ids, err
	}
	return ids, err
}

func loadHistoryBindings(path string) (_ []session.SessionID, err error) {
	f, err := openSnapshot(path)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	body, err := io.ReadAll(io.LimitReader(f, maxHistoryBindingsBytes+1))
	if err != nil {
		return nil, err
	}
	var snapshot historyBindingsSnapshot
	if len(body) > maxHistoryBindingsBytes {
		return nil, errors.New("Teams history bindings exceed snapshot limit")
	}
	if err := json.Unmarshal(body, &snapshot); err != nil {
		return nil, err
	}
	if snapshot.Generation <= 0 || snapshot.WrittenAt.IsZero() || len(snapshot.Threads) > maxHistoryBindings {
		return nil, errors.New("invalid Teams history bindings snapshot")
	}
	ids := make([]session.SessionID, 0, len(snapshot.Threads))
	invalid := false
	for _, thread := range snapshot.Threads {
		id, err := piagent.ParseThreadID(thread)
		if err != nil || id == (session.SessionID{}) {
			invalid = true
			continue
		}
		ids = append(ids, id)
	}
	if invalid {
		return ids, errors.New("Teams history snapshot contains invalid session identities")
	}
	return ids, nil
}
