package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
)

const (
	bigFiles            = 20
	bigGrowingFiles     = 5
	bigFileBytes        = 500_000_000
	bigEntryBytes       = 4 << 10
	maxBigAppendRounds  = 1_000_000
	maxFixtureFileBytes = bigFileBytes + int64(maxBigAppendRounds)*bigEntryBytes
)

func bigSession(i int) session {
	return session{fmt.Sprintf("00000002-0000-4000-8000-%012x", i), "/bench/big"}
}

func generateBig(root string, rng *rand.Rand, files, size int) error {
	for i := range files {
		s := bigSession(i)
		bytes := size - len(s.headerLine())
		marker := fmt.Sprintf("%016x", rng.Uint64())
		if err := writeSession(root, s, func(w *bufio.Writer) error {
			return writeBigEntries(w, bytes, marker)
		}); err != nil {
			return err
		}
	}
	return nil
}

func bigEntryCount(size int) int {
	return (size + bigEntryBytes - 1) / bigEntryBytes
}

func writeBigEntries(w *bufio.Writer, total int, marker string) error {
	count := bigEntryCount(total)
	if count < 1 {
		return fmt.Errorf("invalid big session entry bytes: %d", total)
	}
	for i := range count {
		size := total / count
		if i < total%count {
			size++
		}
		line, err := bigEntry(i, size, marker)
		if err != nil {
			return err
		}
		if _, err := w.Write(line); err != nil {
			return err
		}
	}
	return nil
}

func bigEntry(n, size int, marker string) ([]byte, error) {
	const sentinel = "__fixture_text__"
	const paragraph = " This session retains a long record of the changes, observations, and test results."
	entry := entryAt(n, contentBlock{Type: "text", Text: marker + sentinel})
	b, err := json.Marshal(entry)
	if err != nil {
		return nil, err
	}
	head, tail, ok := bytes.Cut(b, []byte(sentinel))
	if !ok {
		return nil, fmt.Errorf("text field is missing")
	}
	textBytes := size - len(head) - len(tail) - 1
	if textBytes < 0 || size > bigEntryBytes {
		return nil, fmt.Errorf("invalid big session record size: %d", size)
	}
	// Pi retains message text when it opens a session, so the bulk belongs in the text.
	line := make([]byte, 0, size)
	line = append(line, head...)
	for remaining := textBytes; remaining > 0; remaining -= len(paragraph) {
		line = append(line, paragraph[:min(remaining, len(paragraph))]...)
	}
	return append(append(line, tail...), '\n'), nil
}

func appendBig(root string, files, baseSize, round int) error {
	if round < 1 || round > maxBigAppendRounds {
		return fmt.Errorf("round must be between 1 and %d", maxBigAppendRounds)
	}
	for i := range files {
		s := bigSession(i)
		n := bigEntryCount(baseSize-len(s.headerLine())) + round - 1
		start := int64(baseSize) + int64(round-1)*bigEntryBytes
		line, err := bigEntry(n, bigEntryBytes, fmt.Sprintf("append %d/%d", i, round))
		if err != nil {
			return err
		}
		if err := editSession(root, s, func(f *os.File, size int64) error {
			return appendBigEntry(f, size, start, line)
		}); err != nil {
			return err
		}
	}
	return nil
}

func appendBigEntry(f *os.File, size, start int64, line []byte) error {
	if size < start {
		return fmt.Errorf("%s: preceding rounds are incomplete", f.Name())
	}
	prefix := int(min(size-start, int64(len(line))))
	if err := matchAt(f, line[:prefix], start); err != nil {
		return err
	}
	// Absolute offsets keep a retry from extending a round that already completed.
	if prefix < len(line) {
		_, err := f.WriteAt(line[prefix:], start+int64(prefix))
		return err
	}
	return nil
}
