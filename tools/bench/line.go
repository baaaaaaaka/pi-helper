package main

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"image"
	"image/png"
	"os"
)

const (
	lineBytes       = 64 << 20
	lineChunkBytes  = 1 << 20
	lineOverage     = 4
	lineCases       = 2
	imagePaddingTag = "fiXt"
	imageChecksum   = 64 << 10
	pngChunkHeader  = 8
	pngChunkCRC     = 4
	pngEndChunk     = pngChunkHeader + pngChunkCRC
)

type lineRecord struct {
	prefix       []byte
	suffix       []byte
	imageEnd     []byte
	zeroBytes    int
	zeroChars    int
	trailerZeros int
	recordBytes  int
}

func lineSession(i int, seed uint64) session {
	return session{fmt.Sprintf("00000003-%04x-4%03x-8%03x-%012x", seed>>48, (seed>>36)&0xfff, (seed>>24)&0xfff, (seed&0xffffff)<<8|uint64(i)), "/bench/line"}
}

func initLines(root string, seed uint64) error {
	for i := range lineCases {
		if err := writeSession(root, lineSession(i, seed), func(*bufio.Writer) error { return nil }); err != nil {
			return err
		}
	}
	return nil
}

func fillLines(root string, seed uint64, target, chunkSize int) error {
	records, err := newLineRecords(target)
	if err != nil {
		return err
	}
	buf := make([]byte, chunkSize)
	steps := (target + lineOverage + chunkSize) / chunkSize
	for range steps {
		done, err := writeLineStep(root, seed, records, buf)
		if err != nil || done {
			return err
		}
	}
	return fmt.Errorf("line is incomplete after %d chunks", steps)
}

func appendLines(root string, seed uint64, target, chunkSize int) (bool, error) {
	records, err := newLineRecords(target)
	if err != nil {
		return false, err
	}
	return writeLineStep(root, seed, records, make([]byte, chunkSize))
}

func newLineRecords(target int) ([lineCases]lineRecord, error) {
	var records [lineCases]lineRecord
	for i := range records {
		record, err := newLineRecord(target + i*lineOverage)
		if err != nil {
			return records, err
		}
		records[i] = record
	}
	return records, nil
}

func writeLineStep(root string, seed uint64, records [lineCases]lineRecord, buf []byte) (bool, error) {
	allDone := true
	for i, record := range records {
		s := lineSession(i, seed)
		err := editSession(root, s, func(f *os.File, size int64) error {
			end, err := record.write(f, int64(len(s.headerLine())), size, buf)
			allDone = allDone && end
			return err
		})
		if err != nil {
			return false, err
		}
	}
	return allDone, nil
}

func newLineRecord(size int) (lineRecord, error) {
	const sentinel = "__fixture_image__"
	entry := entryAt(0, contentBlock{Type: "image", MIMEType: "image/png", Data: sentinel})
	b, err := json.Marshal(entry)
	if err != nil {
		return lineRecord{}, err
	}
	head, tail, ok := bytes.Cut(b, []byte(sentinel))
	if !ok {
		return lineRecord{}, fmt.Errorf("image field is missing")
	}
	imageChars := size - len(head) - len(tail)
	if imageChars < 0 {
		return lineRecord{}, fmt.Errorf("line size too small: %d", size)
	}
	var pngData bytes.Buffer
	if err := png.Encode(&pngData, image.NewGray(image.Rect(0, 0, 1, 1))); err != nil {
		return lineRecord{}, err
	}
	start, end := pngData.Bytes()[:pngData.Len()-pngEndChunk], pngData.Bytes()[pngData.Len()-pngEndChunk:]
	// A private ancillary PNG chunk holds the padding. Align the prefix and
	// repeated zero bytes to base64 blocks so resumed writes need no encoder state.
	prefixZeros := (3 - (len(start)+pngChunkHeader)%3) % 3
	zeros := imageChars/4*3 - len(start) - pngChunkHeader - len(end) - pngChunkCRC
	if zeros < prefixZeros {
		return lineRecord{}, fmt.Errorf("line size too small for PNG: %d", size)
	}
	start = append([]byte(nil), start...)
	start = binary.BigEndian.AppendUint32(start, uint32(zeros))
	start = append(start, imagePaddingTag...)
	start = append(start, make([]byte, prefixZeros)...)
	return lineRecord{
		prefix:   base64.StdEncoding.AppendEncode(head, start),
		suffix:   append(append(tail, bytes.Repeat([]byte{' '}, imageChars%4)...), '\n'),
		imageEnd: end, zeroBytes: zeros, zeroChars: (zeros - prefixZeros) / 3 * 4,
		trailerZeros: (zeros - prefixZeros) % 3, recordBytes: size + 1,
	}, nil
}

func (r lineRecord) trailer() []byte {
	var zero [imageChecksum]byte
	sum := crc32.ChecksumIEEE([]byte(imagePaddingTag))
	for remaining := r.zeroBytes; remaining > 0; remaining -= imageChecksum {
		sum = crc32.Update(sum, crc32.IEEETable, zero[:min(remaining, imageChecksum)])
	}
	tail := make([]byte, r.trailerZeros)
	tail = binary.BigEndian.AppendUint32(tail, sum)
	tail = append(tail, r.imageEnd...)
	return append(base64.StdEncoding.AppendEncode(nil, tail), r.suffix...)
}

func (r lineRecord) write(f *os.File, start, size int64, buf []byte) (bool, error) {
	if size-start > int64(r.recordBytes) {
		return false, fmt.Errorf("%s: image entry exceeds %d bytes", f.Name(), r.recordBytes)
	}
	offset := int(size - start)
	n := min(len(buf), r.recordBytes-offset)
	if n == 0 {
		return true, nil
	}
	buf = buf[:n]
	for i := range buf {
		buf[i] = 'A'
	}
	copyLineSpan(buf, offset, 0, r.prefix)
	tailAt := len(r.prefix) + r.zeroChars
	if offset+n > tailAt {
		copyLineSpan(buf, offset, tailAt, r.trailer())
	}
	_, err := f.WriteAt(buf, size)
	return offset+n == r.recordBytes, err
}

func copyLineSpan(dst []byte, offset, start int, data []byte) {
	first := max(offset, start)
	last := min(offset+len(dst), start+len(data))
	if first < last {
		copy(dst[first-offset:last-offset], data[first-start:last-start])
	}
}
