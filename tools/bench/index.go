package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"path/filepath"
)

const (
	indexSessions   = 100_000
	indexWorkChats  = 10_000
	indexShards     = 100
	indexMaxEntries = 50
)

type workChat struct {
	ChatID      string `json:"chatId"`
	SessionID   string `json:"sessionId"`
	SessionPath string `json:"sessionPath"`
}

func indexSession(i int) session {
	return session{
		id:  fmt.Sprintf("00000001-0000-4000-8000-%012x", i),
		cwd: fmt.Sprintf("/bench/index/%02d", i%indexShards),
	}
}

func generateIndex(root string, rng *rand.Rand, sessions, chats int) error {
	for i := range sessions {
		count := 1 + rng.IntN(indexMaxEntries)
		err := writeSession(root, indexSession(i), func(w *bufio.Writer) error {
			encoder := json.NewEncoder(w)
			for n := range count {
				text := fmt.Sprintf("Fixture %05d message %02d %016x", i, n, rng.Uint64())
				if err := encoder.Encode(entryAt(n, contentBlock{Type: "text", Text: text})); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	return writeNew(filepath.Join(root, "work-chats.jsonl"), func(w *bufio.Writer) error {
		encoder := json.NewEncoder(w)
		for i := range chats {
			s := indexSession(i)
			binding := workChat{fmt.Sprintf("work-%05d", i), s.id, filepath.ToSlash(s.path())}
			if err := encoder.Encode(binding); err != nil {
				return err
			}
		}
		return nil
	})
}
