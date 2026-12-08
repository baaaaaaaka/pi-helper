package attach

import "github.com/baaaaaaaka/pi-helper/internal/local/ansi"

type sgrFilter struct{ tail []byte }

func (s *sgrFilter) write(chunk []byte) []byte {
	data := chunk
	if len(s.tail) != 0 {
		data = append(s.tail, chunk...)
	}
	output := make([]byte, 0, len(data))
	offset := 0
	for offset < len(data) {
		kind, n := ansi.Scan(data[offset:])
		if n == 0 {
			break
		}
		token := data[offset : offset+n]
		if kind != ansi.CSI || token[n-1] != 'm' || isPrivateCSI(token[2]) {
			output = append(output, token...)
		}
		offset += n
	}
	s.tail = append(s.tail[:0], data[offset:]...)
	return output
}

func isPrivateCSI(first byte) bool {
	return first >= '<' && first <= '?'
}
