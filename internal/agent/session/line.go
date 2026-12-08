package session

import (
	"bytes"
	"encoding/json"
	"errors"
)

const (
	entryHead  = 8 << 10
	maxIDBytes = 4 << 10
)

type lineScan struct {
	end      int64
	data     []byte
	oversize bool
}

func (s *lineScan) append(chunk []byte) {
	s.end += int64(len(chunk))
	if s.oversize || len(chunk) == 0 {
		return
	}
	chunk = bytes.TrimSuffix(chunk, []byte{'\n'})
	size := len(s.data) + len(chunk)
	if size > MaxLine {
		head := make([]byte, 0, entryHead)
		head = append(head, s.data[:min(len(s.data), entryHead)]...)
		head = append(head, chunk[:min(len(chunk), entryHead-len(head))]...)
		s.data, s.oversize = head, true
		return
	}
	if size > cap(s.data) {
		grown := make([]byte, len(s.data), min(MaxLine, max(size, 2*cap(s.data))))
		copy(grown, s.data)
		s.data = grown
	}
	s.data = append(s.data, chunk...)
}

func (s *lineScan) entry() (Entry, error) {
	record := Entry{End: s.end, Oversize: s.oversize}
	var err error
	if s.oversize {
		err = decodeHead(s.data, &record)
	} else {
		record.Raw = bytes.TrimSuffix(s.data, []byte{'\r'})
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
