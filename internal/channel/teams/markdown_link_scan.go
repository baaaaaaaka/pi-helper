package teams

import "strings"

// Link and image starts advance through one inline string. Keep the next
// unescaped bracket even when the destination is missing or invalid.
type linkScan struct {
	text    string
	bracket int
	parens  map[int]int
	dest    string
	destEnd int
}

func (s *linkScan) destination(labelStart int) (int, int, string) {
	if s.bracket < labelStart {
		s.bracket = findClosingBracket(s.text, labelStart)
		if s.bracket < 0 {
			s.bracket = len(s.text)
		}
		s.dest, s.destEnd = s.readDestination(s.bracket + 1)
	}
	return s.bracket, s.destEnd, s.dest
}

func (s *linkScan) readDestination(open int) (string, int) {
	if open >= len(s.text) || s.text[open] != '(' {
		return "", 0
	}
	if s.parens == nil {
		s.parens = matchLinkParens(s.text, open)
	}
	end, ok := s.parens[open]
	if !ok {
		return "", 0
	}
	return linkDest(s.text[open+1 : end]), end
}

// Match all later pairs in one pass. An unmatched outer opening parenthesis
// must not hide a valid destination nested inside it.
func matchLinkParens(text string, start int) map[int]int {
	matches := make(map[int]int)
	var openings []int
	for i := start; i < len(text); i++ {
		switch text[i] {
		case '\\':
			_, size := runeAt(text, i+1)
			i += size
		case '(':
			openings = append(openings, i)
		case ')':
			if n := len(openings); n > 0 {
				matches[openings[n-1]] = i
				openings = openings[:n-1]
			}
		}
	}
	return matches
}

func findClosingBracket(text string, start int) int {
	if start > len(text) || strings.IndexByte(text[start:], ']') < 0 {
		return -1 // fast path: the scan below could only fail
	}
	for i := start; i < len(text); i++ {
		if text[i] == '\\' {
			if _, size := runeAt(text, i+1); size > 0 {
				i += size
			}
			continue
		}
		if text[i] == ']' {
			return i
		}
	}
	return -1
}
