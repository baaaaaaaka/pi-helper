package session

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
)

// MaxHeaderBytes bounds the scan for the first complete Pi session header.
const MaxHeaderBytes = 64 << 10

// ReadHeader returns the first complete session header after blank or malformed lines.
func ReadHeader(in io.Reader) ([]byte, error) {
	r := bufio.NewReaderSize(io.LimitReader(in, MaxHeaderBytes), MaxHeaderBytes)
	for range MaxHeaderBytes {
		line, err := r.ReadSlice('\n')
		if err != nil {
			return nil, err
		}
		rec, err := headerCandidate(line)
		if err != nil || rec.ID != "" {
			return rec.Raw, err
		}
	}
	return nil, errors.New("session: header scan limit exceeded")
}

func headerCandidate(line []byte) (Entry, error) {
	line = bytes.TrimSpace(line)
	if len(line) == 0 || bytes.Equal(line, []byte("null")) {
		return Entry{}, nil
	}
	var record Entry
	if err := json.Unmarshal(line, &record); err != nil {
		var syntax *json.SyntaxError
		if errors.As(err, &syntax) {
			return Entry{}, nil
		}
		return Entry{}, err
	}
	if record.Type != "session" || record.ID == "" || len(record.ID) > maxIDBytes {
		return Entry{}, errors.New("missing complete Pi session header")
	}
	record.Raw = line
	return record, nil
}
