// Package limitbuffer captures output with a fixed byte limit.
package limitbuffer

import (
	"bytes"
	"errors"
)

type Buffer struct {
	data     bytes.Buffer
	limit    int
	overflow error
}

func New(limit int, message string) *Buffer {
	return &Buffer{limit: limit, overflow: errors.New(message)}
}

func (b *Buffer) Write(p []byte) (int, error) {
	if len(p) > b.limit-b.data.Len() {
		return 0, b.overflow
	}
	return b.data.Write(p)
}

func (b *Buffer) Bytes() []byte { return b.data.Bytes() }

func (b *Buffer) String() string { return b.data.String() }
