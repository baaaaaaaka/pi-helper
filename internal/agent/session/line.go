package session

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
)

const (
	entryHead       = 8 << 10
	maxIDBytes      = 4 << 10
	largeLineBuffer = 4 << 20
)

type lineScan struct {
	end          int64
	data         []byte
	oversize     bool
	deferred     bool
	deferredFrom int64
}

func (s *lineScan) append(chunk []byte) {
	s.end += int64(len(chunk))
	if s.oversize || len(chunk) == 0 {
		return
	}
	payload := bytes.TrimSuffix(chunk, []byte{'\n'})
	if s.deferred {
		s.oversize = s.end-s.deferredFrom-int64(len(chunk)-len(payload)) > MaxLine
		return
	}
	chunk = payload
	size := len(s.data) + len(chunk)
	if size > MaxLine {
		head := make([]byte, 0, entryHead)
		head = append(head, s.data[:min(len(s.data), entryHead)]...)
		head = append(head, chunk[:min(len(chunk), entryHead-len(head))]...)
		s.data, s.oversize = head, true
		return
	}
	if size > cap(s.data) {
		capacity := max(size, 2*cap(s.data))
		// Reserve the remaining capacity before the accumulated prefix is
		// large enough to make a single growth copy exceed the tick budget.
		if capacity > largeLineBuffer {
			capacity = MaxLine
		}
		grown := make([]byte, capacity)
		copy(grown, s.data)
		s.data = grown[:len(s.data)]
	}
	s.data = append(s.data, chunk...)
}

func (s *lineScan) entry(f io.ReaderAt, start int64) (Entry, error) {
	record := Entry{Start: start, End: s.end, Oversize: s.oversize}
	var err error
	if s.oversize {
		err = decodeHead(s.data, &record)
		if err != nil && isPiCustomHead(s.data) {
			err = decodePiCustomTail(f, s.end, &record, s.data)
		}
	} else {
		data := s.data
		if s.deferred {
			data = make([]byte, s.end-start-1)
			if _, err := f.ReadAt(data, start); err != nil {
				return Entry{}, &tailReadError{err}
			}
		}
		record.Raw = bytes.TrimSuffix(data, []byte{'\r'})
		err = decodeEntry(record.Raw, &record)
	}
	if err != nil {
		return Entry{}, err
	}
	if record.Type == "" || record.ID == "" {
		return Entry{}, errors.New("entry has no type or ID")
	}
	if len(record.ID) > maxIDBytes || len(record.ParentID) > maxIDBytes {
		return Entry{}, errors.New("entry ID exceeds limit")
	}
	return record, nil
}

func decodeEntry(raw []byte, record *Entry) error {
	// Pi writes the tree fields before the payload. Avoid parsing image
	// data during the tick that completes a large record.
	if len(raw) > entryHead {
		if err := decodeHead(raw[:entryHead], record); err == nil && record.Type != "session" {
			return nil
		}
	}
	return json.Unmarshal(raw, record)
}

func isPiCustomHead(head []byte) bool {
	return bytes.HasPrefix(head, []byte(`{"type":"custom",`)) ||
		bytes.HasPrefix(head, []byte(`{"type":"custom_message",`))
}

// Pi serializes the custom payload before the three tree fields. Parse that
// fixed suffix without decoding the payload or inferring keys from its contents.
func decodePiCustomTail(f io.ReaderAt, end int64, record *Entry, head []byte) error {
	const metadataBytes = 3*maxIDBytes + entryHead
	tail := make([]byte, metadataBytes)
	if _, err := f.ReadAt(tail, end-int64(len(tail))); err != nil {
		return &tailReadError{err}
	}
	i := bytes.LastIndex(tail, []byte(`,"id":`))
	if i < 0 {
		return errors.New("missing Pi custom entry suffix")
	}
	tail[i] = '{'
	var fields struct {
		ID        string
		ParentID  json.RawMessage
		Timestamp string
	}
	if err := json.Unmarshal(tail[i:], &fields); err != nil {
		return err
	}
	if fields.ParentID == nil || fields.Timestamp == "" {
		return errors.New("incomplete Pi custom entry suffix")
	}
	if err := json.Unmarshal(fields.ParentID, &record.ParentID); err != nil {
		return err
	}
	record.Type, _, _ = strings.Cut(string(head[len(`{"type":"`):]), `"`)
	record.ID = fields.ID
	return nil
}

type tailReadError struct{ error }

func (e *tailReadError) Unwrap() error { return e.error }

func decodeHead(raw []byte, record *Entry) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	start, err := decoder.Token()
	if err != nil {
		return err
	}
	if start != json.Delim('{') {
		return errors.New("entry is not a JSON object")
	}
	var id, parent, kind string
	var hasParent bool
	for i := 0; i < entryHead && decoder.More(); i++ {
		key, err := decoder.Token()
		if err != nil {
			return err
		}
		var dest any
		switch key {
		case "type":
			dest = &kind
		case "id":
			dest = &id
		case "parentId":
			dest, hasParent = &parent, true
		default:
			dest = new(json.RawMessage)
		}
		if err := decoder.Decode(dest); err != nil {
			return err
		}
		if kind != "" && id != "" && hasParent {
			record.Type, record.ID, record.ParentID = kind, id, parent
			return nil
		}
	}
	return errors.New("entry metadata missing from record head")
}
