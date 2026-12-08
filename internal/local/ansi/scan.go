// Package ansi splits terminal streams into text and control sequences.
package ansi

import (
	"bytes"
	"unicode/utf8"
)

const MaxSequence = 512

type Kind uint8

const (
	Text Kind = iota
	Control
	Escape
	CSI
	String
)

// Scan returns a complete token, or a zero length when more bytes are needed.
func Scan(data []byte) (Kind, int) {
	if len(data) == 0 {
		return Text, 0
	}
	switch {
	case data[0] == 0x1b:
		return escape(data)
	case data[0] < 0x20 || data[0] == 0x7f:
		return Control, 1
	}
	n := 0
	for n < len(data) && data[n] >= 0x20 && data[n] != 0x7f {
		if !utf8.FullRune(data[n:]) {
			break
		}
		_, width := utf8.DecodeRune(data[n:])
		n += width
	}
	return Text, n
}

func escape(data []byte) (Kind, int) {
	if len(data) == 1 {
		return Escape, 0
	}
	switch data[1] {
	case '[':
		return CSI, csi(data)
	case ']', 'P', '_', '^', 'X':
		return String, controlString(data)
	case 'O', '(', ')', '#':
		if len(data) < 3 {
			return Escape, 0
		}
		return Escape, 3
	case 0x1b:
		return Escape, 1
	default:
		if !utf8.FullRune(data[1:]) {
			return Escape, 0
		}
		_, width := utf8.DecodeRune(data[1:])
		return Escape, width + 1
	}
}

func csi(data []byte) int {
	for i := 2; i < min(len(data), MaxSequence); i++ {
		switch b := data[i]; {
		case b >= 0x40 && b <= 0x7e:
			return i + 1
		case b < 0x20 || b > 0x3f:
			return i
		}
	}
	if len(data) >= MaxSequence {
		return MaxSequence
	}
	return 0
}

func controlString(data []byte) int {
	tail := data[2:min(len(data), MaxSequence)]
	if i := bytes.IndexAny(tail, "\x1b\x07\x18\x1a"); i >= 0 {
		end := i + 2
		if data[end] != 0x1b {
			return end + 1
		}
		if end+1 == len(data) {
			return 0
		}
		if data[end+1] == '\\' {
			return end + 2
		}
		return end
	}
	if len(data) >= MaxSequence {
		return MaxSequence
	}
	return 0
}
