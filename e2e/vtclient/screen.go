package vtclient

import (
	"strings"
	"unicode"

	"github.com/baaaaaaaka/pi-helper/internal/local/attach"
	"github.com/mattn/go-runewidth"
)

const maxCellBytes = 128

type cell struct {
	text  string
	width int
}

type screen struct {
	lines          [][]cell
	x, y           int
	savedX, savedY int
}

func newScreen(size attach.Size) screen {
	s := screen{lines: make([][]cell, size.Rows)}
	for i := range s.lines {
		s.lines[i] = make([]cell, size.Columns)
	}
	return s
}

func (s *screen) resize(size attach.Size) {
	resized := newScreen(size)
	for r := 0; r < min(len(s.lines), size.Rows); r++ {
		copy(resized.lines[r], s.lines[r])
		row := resized.lines[r]
		if row[len(row)-1].width == 2 {
			row[len(row)-1] = cell{}
		}
	}
	resized.move(s.x, s.y)
	resized.savedX, resized.savedY = s.savedX, s.savedY
	*s = resized
}

func (s *screen) move(x, y int) {
	s.y = clamp(y, len(s.lines)-1)
	s.x = clamp(x, len(s.lines[s.y])-1)
}

func clamp(n, last int) int { return min(max(0, n), last) }

func (s *screen) lineFeed() {
	if s.y < len(s.lines)-1 {
		s.y++
		return
	}
	s.scroll(1)
}

func (s *screen) scroll(n int) {
	n = min(n, len(s.lines))
	cols := len(s.lines[0])
	copy(s.lines, s.lines[n:])
	for i := len(s.lines) - n; i < len(s.lines); i++ {
		s.lines[i] = make([]cell, cols)
	}
}

func (s *screen) control(ch byte) {
	switch ch {
	case '\r':
		s.x = 0
	case '\n', '\v', '\f':
		s.lineFeed()
	case '\b':
		s.move(s.x-1, s.y)
	case '\t':
		s.move((s.x/8+1)*8, s.y)
	}
}

func (s *screen) escape(value string) {
	switch value {
	case "\x1b7":
		s.savedX, s.savedY = s.x, s.y
	case "\x1b8":
		s.move(s.savedX, s.savedY)
	case "\x1bD":
		s.lineFeed()
	case "\x1bE":
		s.x = 0
		s.lineFeed()
	}
}

func (s *screen) print(text string, wrap bool) {
	for _, r := range text {
		if s.extend(r) {
			continue
		}
		width := runewidth.RuneWidth(r)
		if width == 0 || width > len(s.lines[s.y]) {
			continue
		}
		s.put(r, width, wrap)
	}
}

func (s *screen) extend(r rune) bool {
	row := s.lines[s.y]
	if s.x == 0 {
		return false
	}
	x := s.x - 1
	if row[x].width < 0 {
		x--
	}
	c := &row[x]
	const joiner = "\u200d"
	if c.text == "" || (!unicode.IsMark(r) && r != '\u200d' && !strings.HasSuffix(c.text, joiner) && (r < 0x1f3fb || r > 0x1f3ff)) {
		return false
	}
	if len(c.text) < maxCellBytes {
		c.text += string(r)
	}
	return true
}

func (s *screen) put(r rune, width int, wrap bool) {
	cols := len(s.lines[s.y])
	if s.x+width > cols {
		if wrap {
			s.x = 0
			s.lineFeed()
		} else {
			s.x = cols - width
		}
	}
	row := s.lines[s.y]
	clearRange(row, s.x, s.x+width)
	row[s.x] = cell{text: string(r), width: width}
	if width == 2 {
		row[s.x+1] = cell{width: -1}
	}
	s.x += width
}

func clearRange(row []cell, left, right int) {
	if left == right {
		return
	}
	if row[left].width < 0 {
		left--
	}
	if right < len(row) && row[right].width < 0 {
		right++
	}
	clear(row[left:right])
}

func (s *screen) eraseLine(mode int) {
	row := s.lines[s.y]
	x := min(s.x, len(row)-1)
	switch mode {
	case 0:
		clearRange(row, x, len(row))
	case 1:
		clearRange(row, 0, x+1)
	case 2:
		clear(row)
	}
}

func (s *screen) eraseDisplay(mode int) {
	switch mode {
	case 0:
		s.eraseLine(0)
		for _, row := range s.lines[s.y+1:] {
			clear(row)
		}
	case 1:
		s.eraseLine(1)
		for _, row := range s.lines[:s.y] {
			clear(row)
		}
	case 2, 3:
		for _, row := range s.lines {
			clear(row)
		}
	}
}
