// Package session reads Pi JSONL sessions and discovers new session paths.
package session

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

const (
	MaxLine          = 64 << 20
	readChunk        = 64 << 10
	defaultReadBytes = 256 << 10
	maxReadBytes     = 4 << 20
	maxReadEntries   = 1024
	proofWindow      = 256
)

// Identity identifies the physical file and its Pi session header.
type Identity struct {
	Device, Inode int64
	HeaderID      string
}

// SessionID identifies a logical session, including when Pi IDs are reused.
type SessionID struct {
	Path, HeaderID string
}

// Checkpoint contains only complete lines. Its fields map to typed storage
// columns. Header, EntryHead and Boundary are verification digests.
type Checkpoint struct {
	Offset, Line                int64
	Identity                    Identity
	Path, EntryID               string
	HeaderBytes, EntryHeadBytes int
	EntryStart                  int64
	Header, EntryHead           [sha256.Size]byte
	Boundary                    [sha256.Size]byte
}

// Entry is a tree entry. Raw excludes the newline and is nil for oversize
// entries. An empty ParentID represents the root. End includes the newline.
type Entry struct {
	Type     string `json:"type"`
	ID       string `json:"id"`
	ParentID string `json:"parentId"`
	Raw      []byte `json:"-"`
	Start    int64  `json:"-"`
	End      int64  `json:"-"`
	Oversize bool   `json:"-"`
	mode     readMode
}

// AllowsInvalidPayload reports whether a mirror decoder can skip invalid JSON.
func (e Entry) AllowsInvalidPayload() bool { return e.mode == mirrorSession }

// Reader tracks a single session. Use it from one goroutine at a time.
type Reader struct {
	mode       readMode
	path       string
	checkpoint Checkpoint
	progress   readProgress
	input      *bufio.Reader
	last       fileState
	recent     entryIDs
	replay     entryIDs
	replayEnd  int64
	revision   uint64
}

// Open starts a reader at the beginning of path.
func Open(path string) (*Reader, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	canonical, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(canonical)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("session: %s is not a regular file", canonical)
	}
	return &Reader{path: canonical}, nil
}

type readMode uint8

const (
	strictSession readMode = iota
	mirrorSession
)

// Resume opens path with a checkpoint previously returned by Next.
func Resume(path string, checkpoint Checkpoint) (*Reader, error) {
	return resume(path, checkpoint, strictSession)
}

// ResumeMirror allows a mirror to advance past complete invalid records after
// the session header. Payload decoders apply the same policy to long entries.
func ResumeMirror(path string, checkpoint Checkpoint) (*Reader, error) {
	return resume(path, checkpoint, mirrorSession)
}

func resume(path string, checkpoint Checkpoint, mode readMode) (*Reader, error) {
	r, err := Open(path)
	if err != nil {
		return nil, err
	}
	r.mode = mode
	if checkpoint == (Checkpoint{}) {
		return r, nil
	}
	if !matchesCheckpointPath(checkpoint.Path, r.path) || checkpoint.Offset <= 0 || checkpoint.Line <= 0 ||
		checkpoint.Identity.HeaderID == "" || checkpoint.HeaderBytes <= 0 ||
		checkpoint.HeaderBytes >= MaxHeaderBytes || int64(checkpoint.HeaderBytes) >= checkpoint.Offset ||
		!validEntryProof(checkpoint, mode) {
		return nil, errors.New("session: invalid checkpoint for path")
	}
	checkpoint.Path = r.path
	r.checkpoint = checkpoint
	r.progress = readProgress{cursor: checkpoint, scan: lineScan{end: checkpoint.Offset}, tail: checkpoint.Boundary}
	r.recent.add(checkpoint.EntryID)
	return r, nil
}

func matchesCheckpointPath(path, canonical string) bool {
	if path == canonical {
		return true
	}
	if !filepath.IsAbs(path) {
		return false
	}
	resolved, err := filepath.EvalSymlinks(path)
	return err == nil && resolved == canonical
}

func validEntryProof(cp Checkpoint, mode readMode) bool {
	if cp.EntryID == "" && (mode == mirrorSession || cp.Line == 1 || int64(cp.HeaderBytes) == cp.Offset-1) {
		return cp.EntryStart == 0 && cp.EntryHeadBytes == 0
	}
	return cp.EntryID != "" && cp.EntryStart > 0 && cp.EntryStart < cp.Offset &&
		cp.EntryHeadBytes > 0 && cp.EntryHeadBytes <= proofWindow &&
		int64(cp.EntryHeadBytes) < cp.Offset-cp.EntryStart
}

// SessionID returns the canonical path and the last complete header ID.
func (r *Reader) SessionID() SessionID {
	return SessionID{Path: r.path, HeaderID: r.checkpoint.Identity.HeaderID}
}

// Scanned includes bytes of the current incomplete line. It is not a checkpoint.
func (r *Reader) Scanned() int64 { return r.progress.scan.end }

// CompactPending retains the scan position and a proof of an unfinished record.
// The full payload is read once, when its terminating newline arrives.
func (r *Reader) CompactPending() {
	const maxRetainedLine = 256 << 10
	pending := &r.progress.scan
	if cap(pending.data) <= maxRetainedLine {
		return
	}
	pending.data = bytes.Clone(pending.data[:min(len(pending.data), entryHead)])
	pending.deferred, pending.deferredFrom = true, r.progress.cursor.Offset
}

// Revision increases when a read restarts from the header after a rewrite.
func (r *Reader) Revision() uint64 { return r.revision }

// Next scans up to budget new bytes and returns completed tree entries.
// A non-positive budget selects the default. An empty result may have more
// bytes to scan, including when the budget ended in an incomplete line.
func (r *Reader) Next(ctx context.Context, budget int64) (entries []Entry, checkpoint Checkpoint, err error) {
	if err := ctx.Err(); err != nil {
		return nil, r.checkpoint, err
	}
	f, err := os.Open(r.path)
	if err != nil {
		return nil, r.checkpoint, err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	before, err := statOpen(f)
	if err != nil {
		return nil, r.checkpoint, err
	}
	return r.next(ctx, f, before, budget, func() (fileState, error) { return statOpen(f) })
}

type fileState struct {
	physical Identity
	size     int64
	mtime    time.Time
}

// FileIdentity reports the physical identity of an open session file.
func FileIdentity(f *os.File) (Identity, error) {
	state, err := statOpen(f)
	return state.physical, err
}

func statOpen(f *os.File) (fileState, error) {
	st, err := f.Stat()
	if err != nil {
		return fileState{}, err
	}
	if !st.Mode().IsRegular() {
		return fileState{}, fmt.Errorf("session: %s is not a regular file", f.Name())
	}
	device, inode, err := fileIdentity(f, st)
	return fileState{physical: Identity{Device: device, Inode: inode}, size: st.Size(), mtime: st.ModTime()}, err
}

func (s fileState) invalidates(previous fileState) bool {
	return s.physical != previous.physical || s.size < previous.size ||
		(s.size == previous.size && !s.mtime.Equal(previous.mtime))
}

func (r *Reader) next(ctx context.Context, f io.ReaderAt, before fileState, budget int64, stat func() (fileState, error)) ([]Entry, Checkpoint, error) {
	if budget <= 0 {
		budget = defaultReadBytes
	}
	p := r.progress
	reset, err := r.needsReset(f, before)
	if err != nil {
		return nil, r.checkpoint, err
	}
	if reset {
		p = readProgress{}
	}
	scanBytes := min(budget, maxReadBytes, before.size-p.scan.end)
	if scanBytes == 0 && !reset {
		r.last = before
		return nil, r.checkpoint, nil
	}
	entries, err := p.read(ctx, f, r.path, before.physical, scanBytes, r.mode, r.readBuffer())
	if err != nil {
		return nil, r.checkpoint, err
	}
	after, err := stat()
	if err != nil {
		return nil, r.checkpoint, err
	}
	if after.invalidates(before) {
		return nil, r.checkpoint, errors.New("session: file changed during read")
	}
	if reset {
		r.revision++
		r.startReplay(before.size)
	} else if r.replay.set != nil && r.replayEnd == 0 {
		r.replayEnd = before.size
	}
	r.progress, r.last = p, before
	return r.publish(entries), r.checkpoint, nil
}

func (r *Reader) needsReset(f io.ReaderAt, before fileState) (bool, error) {
	if before == r.last {
		return false, nil
	}
	if r.last != (fileState{}) && before.invalidates(r.last) {
		return true, nil
	}
	return r.progress.changed(f, before)
}

type readProgress struct {
	cursor Checkpoint
	scan   lineScan
	tail   [sha256.Size]byte
}

func (p *readProgress) changed(f io.ReaderAt, before fileState) (bool, error) {
	cp := p.cursor
	if before.size < p.scan.end || (cp.Identity.HeaderID != "" &&
		(cp.Identity.Device != before.physical.Device || cp.Identity.Inode != before.physical.Inode)) {
		return true, nil
	}
	if changed, err := p.prefixChanged(f); changed || err != nil {
		return changed, err
	}
	if cp.Offset > 0 && cp.Offset != p.scan.end {
		sum, err := digestBefore(f, cp.Offset)
		if err != nil || sum != cp.Boundary {
			return sum != cp.Boundary, err
		}
	}
	if p.scan.end == 0 {
		return false, nil
	}
	sum, err := digestBefore(f, p.scan.end)
	return sum != p.tail, err
}

func (p *readProgress) prefixChanged(f io.ReaderAt) (bool, error) {
	cp := p.cursor
	if cp.HeaderBytes != 0 {
		got, err := digestHeader(f, cp.HeaderBytes)
		if err != nil || got != cp.Header {
			return got != cp.Header, err
		}
	}
	pending := proofPrefix(p.scan.data)
	for _, proof := range [...]struct {
		off  int64
		n    int
		want [sha256.Size]byte
	}{
		{cp.EntryStart, cp.EntryHeadBytes, cp.EntryHead},
		{cp.Offset, len(pending), sha256.Sum256(pending)},
	} {
		if proof.n == 0 {
			continue
		}
		got, err := digestAt(f, proof.off, proof.n)
		if err != nil || got != proof.want {
			return got != proof.want, err
		}
	}
	return false, nil
}

func (r *Reader) readBuffer() *bufio.Reader {
	if r.input == nil {
		r.input = bufio.NewReaderSize(nil, readChunk)
	}
	return r.input
}

func (p *readProgress) read(ctx context.Context, f io.ReaderAt, path string, physical Identity, budget int64, mode readMode, input *bufio.Reader) ([]Entry, error) {
	if budget <= 0 {
		return nil, nil
	}
	input.Reset(io.NewSectionReader(f, p.scan.end, budget))
	var entries []Entry
	startOffset := p.cursor.Offset
	// Each step consumes a full buffer or a complete record, except at EOF.
	const maxReadSteps = maxReadBytes/readChunk + maxReadEntries + 2
	for step, startLine := 0, p.cursor.Line; step < maxReadSteps && p.cursor.Line-startLine < maxReadEntries; step++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		chunk, err := input.ReadSlice('\n')
		if p.cursor.Identity.HeaderID == "" && p.scan.end+int64(len(chunk)) > MaxHeaderBytes {
			return nil, errors.New("session: header scan limit exceeded")
		}
		p.scan.append(chunk)
		switch {
		case err == nil:
			entry, err := p.finishLine(f, path, physical, mode)
			if err != nil {
				return nil, fmt.Errorf("session: line %d: %w", p.cursor.Line+1, err)
			}
			if entry.ID != "" {
				entries = append(entries, entry)
			}
		case errors.Is(err, bufio.ErrBufferFull):
			continue
		default:
			if err := ignoreEOF(err); err != nil {
				return nil, err
			}
			return entries, p.prove(f, startOffset)
		}
	}
	return entries, p.prove(f, startOffset)
}

func ignoreEOF(err error) error {
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

func (p *readProgress) finishLine(f io.ReaderAt, path string, identity Identity, mode readMode) (Entry, error) {
	if p.cursor.Identity.HeaderID == "" {
		return Entry{}, p.finishHeader(f, path, identity)
	}
	record, err := p.scan.entry(f, p.cursor.Offset)
	var readErr *tailReadError
	if err != nil && (mode == strictSession || errors.As(err, &readErr)) {
		return Entry{}, err
	}
	if record.Type == "session" {
		return Entry{}, errors.New("unexpected session header")
	}
	if err == nil {
		head := proofPrefix(p.scan.data)
		p.cursor.EntryID = record.ID
		p.cursor.EntryStart, p.cursor.EntryHeadBytes = p.cursor.Offset, len(head)
		p.cursor.EntryHead = sha256.Sum256(head)
	}
	p.advanceLine()
	record.mode = mode
	return record, nil
}

func (p *readProgress) finishHeader(f io.ReaderAt, path string, identity Identity) error {
	record, err := headerCandidate(p.scan.data)
	if err != nil {
		return err
	}
	if record.ID != "" {
		identity.HeaderID = record.ID
		n := min(len(p.scan.data), proofWindow)
		sum := sha256.Sum256(p.scan.data[:n])
		if p.cursor.Line != 0 {
			// Cover the actual header even when the damaged prefix exceeds the normal proof window.
			n = int(p.scan.end) - 1
			sum, err = digestHeader(f, n)
			if err != nil {
				return err
			}
		}
		p.cursor.Identity, p.cursor.Path = identity, path
		p.cursor.HeaderBytes, p.cursor.Header = n, sum
	}
	p.advanceLine()
	return nil
}

func (p *readProgress) advanceLine() {
	p.cursor.Offset = p.scan.end
	p.cursor.Line++
	p.scan = lineScan{end: p.scan.end}
}

func (p *readProgress) prove(f io.ReaderAt, startOffset int64) error {
	sum, err := digestBefore(f, p.scan.end)
	if err != nil {
		return err
	}
	p.tail = sum
	if p.cursor.Offset == startOffset {
		return nil
	}
	if p.scan.end != p.cursor.Offset {
		sum, err = digestBefore(f, p.cursor.Offset)
	}
	p.cursor.Boundary = sum
	return err
}

func proofPrefix(data []byte) []byte {
	return data[:min(len(data), proofWindow)]
}

func digestBefore(f io.ReaderAt, off int64) ([sha256.Size]byte, error) {
	n := min(off, proofWindow)
	return digestAt(f, off-n, int(n))
}

func digestHeader(f io.ReaderAt, n int) ([sha256.Size]byte, error) {
	if n <= proofWindow {
		return digestAt(f, 0, n)
	}
	proof := make([]byte, n)
	if _, err := f.ReadAt(proof, 0); err != nil {
		return [sha256.Size]byte{}, err
	}
	return sha256.Sum256(proof), nil
}

func digestAt(f io.ReaderAt, off int64, n int) ([sha256.Size]byte, error) {
	var proof [proofWindow]byte
	if n != 0 {
		if _, err := f.ReadAt(proof[:n], off); err != nil {
			return [sha256.Size]byte{}, err
		}
	}
	return sha256.Sum256(proof[:n]), nil
}
