// Package hostframe reads and writes JSON frames on a pih-host connection.
package hostframe

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
)

const (
	maxFrame    = 16 << 20
	frameHeader = 4
)

func Encode(value any) ([]byte, error) {
	body, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	if len(body) == 0 || len(body) > maxFrame {
		return nil, errors.New("invalid Pi host frame size")
	}
	frame := make([]byte, frameHeader, frameHeader+len(body))
	binary.BigEndian.PutUint32(frame, uint32(len(body)))
	return append(frame, body...), nil
}

func Write(w io.Writer, value any) error {
	frame, err := Encode(value)
	if err != nil {
		return err
	}
	n, err := w.Write(frame)
	if err == nil && n != len(frame) {
		return io.ErrShortWrite
	}
	return err
}

func Read[T any](r io.Reader) (T, error) {
	var value T
	var header [frameHeader]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return value, err
	}
	size := binary.BigEndian.Uint32(header[:])
	if size == 0 || size > maxFrame {
		return value, errors.New("invalid host frame size")
	}
	body := make([]byte, size)
	if _, err := io.ReadFull(r, body); err != nil {
		return value, err
	}
	err := json.Unmarshal(body, &value)
	return value, err
}
