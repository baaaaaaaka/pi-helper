package service

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"strings"
	"unicode/utf16"
)

func encodeTaskXML(text string) []byte {
	text = "<?xml version=\"1.0\" encoding=\"UTF-16\"?>\r\n" + text
	data := []byte{0xff, 0xfe}
	for _, unit := range utf16.Encode([]rune(text)) {
		data = binary.LittleEndian.AppendUint16(data, unit)
	}
	return data
}

func decodeTaskXML(data []byte) []byte {
	if len(data) < 2 || (!bytes.HasPrefix(data, []byte{0xff, 0xfe}) && (data[0] != '<' || data[1] != 0)) {
		return data
	}
	if data[0] == 0xff {
		data = data[2:]
	}
	words := make([]uint16, 0, len(data)/2)
	for i := 0; i+1 < len(data); i += 2 {
		words = append(words, binary.LittleEndian.Uint16(data[i:i+2]))
	}
	return []byte(string(utf16.Decode(words)))
}

func taskXMLCharset(charset string, input io.Reader) (io.Reader, error) {
	if strings.EqualFold(charset, "UTF-16") || strings.EqualFold(charset, "UTF-16LE") {
		return input, nil
	}
	return nil, fmt.Errorf("unsupported pih task XML charset %q", charset)
}
