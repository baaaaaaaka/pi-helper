package assets

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
)

const downloadTries = 3

var (
	errPermanent = errors.New("permanent download failure")
	errBadPin    = errors.New("size or SHA-256 mismatch")
)

func (m *Manager) downloadTo(ctx context.Context, a Asset, sources []string, part string) error {
	disabled := make([]bool, len(sources))
	var last, transient *Error
	for round := 0; round < downloadTries; round++ {
		for i, source := range sources {
			if disabled[i] {
				continue
			}
			if err := ctx.Err(); err != nil {
				return &Error{Network, "download", err}
			}
			last = m.downloadAttempt(ctx, a, source, part)
			if last == nil {
				return nil
			}
			switch {
			case last.Kind == Disk || ctx.Err() != nil:
				return last
			case last.Kind == Checksum || errors.Is(last, errPermanent):
				disabled[i] = true
			default:
				transient = last
			}
		}
	}
	if last.Kind == Network && transient != nil {
		return transient
	}
	return last
}

func (m *Manager) downloadAttempt(ctx context.Context, a Asset, source, part string) *Error {
	offset, err := partialSize(part, a.Size)
	if err != nil {
		return &Error{Disk, "inspect partial", err}
	}
	if offset == a.Size {
		return verifyPartial(part, a, offset)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, source, nil)
	if err != nil {
		return &Error{Network, "create request", errors.Join(errPermanent, err)}
	}
	req.Header.Set("Accept-Encoding", "identity")
	if offset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}
	if err := m.report("Downloading %s from %s...", req.URL.Hostname()); err != nil {
		return err
	}
	resp, err := m.client.Do(req)
	if err != nil {
		return &Error{Network, "request asset", err}
	}
	offset, failure := responseOffset(resp, offset, a.Size)
	if failure != nil {
		failure.Err = errors.Join(failure.Err, resp.Body.Close())
		return failure
	}
	body := m.progressReader(resp.Body, offset, a.Size)
	failure = saveResponse(body, part, offset, a.Size)
	closeErr := resp.Body.Close()
	if failure != nil {
		failure.Err = errors.Join(failure.Err, closeErr)
		return failure
	}
	if closeErr != nil {
		return &Error{Network, "close response", closeErr}
	}
	return verifyPartial(part, a, offset)
}

func responseOffset(resp *http.Response, offset, size int64) (int64, *Error) {
	switch resp.StatusCode {
	case http.StatusPartialContent:
		want := fmt.Sprintf("bytes %d-%d/%d", offset, size-1, size)
		if resp.Header.Get("Content-Range") != want {
			return 0, &Error{Network, "resume", fmt.Errorf("%w: invalid Content-Range", errPermanent)}
		}
	case http.StatusOK:
		offset = 0 // A server can ignore Range and return the whole asset.
	default:
		cause := fmt.Errorf("HTTP %d", resp.StatusCode)
		if resp.StatusCode >= 400 && resp.StatusCode < 500 && resp.StatusCode != 408 && resp.StatusCode != 429 {
			cause = errors.Join(errPermanent, cause)
		}
		return 0, &Error{Network, "request asset", cause}
	}
	if enc := resp.Header.Get("Content-Encoding"); enc != "" && enc != "identity" {
		return 0, &Error{Network, "download", fmt.Errorf("%w: unexpected Content-Encoding", errPermanent)}
	}
	if resp.ContentLength >= 0 && resp.ContentLength != size-offset {
		return 0, &Error{Checksum, "download", errors.New("unexpected Content-Length")}
	}
	return offset, nil
}

func partialSize(part string, maxSize int64) (int64, error) {
	st, err := os.Lstat(part)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return 0, nil
	case err != nil:
		return 0, err
	case !st.Mode().IsRegular():
		return 0, errors.New("partial is not a regular file")
	case st.Size() > maxSize:
		return 0, os.Remove(part)
	default:
		return st.Size(), nil
	}
}

type diskWriter struct{ file *os.File }

func (w diskWriter) Write(p []byte) (int, error) {
	n, err := w.file.Write(p)
	if err != nil {
		return n, &Error{Disk, "write partial", err}
	}
	return n, nil
}

func saveResponse(body io.Reader, part string, offset, size int64) *Error {
	flags := os.O_CREATE | os.O_WRONLY | os.O_APPEND
	if offset == 0 {
		flags = os.O_CREATE | os.O_WRONLY | os.O_TRUNC
	}
	f, err := os.OpenFile(part, flags, 0600)
	if err != nil {
		return &Error{Disk, "open partial", err}
	}
	n, readErr := io.Copy(diskWriter{f}, io.LimitReader(body, size-offset+1))
	closeErr := f.Close()
	if closeErr != nil || KindOf(readErr) == Disk {
		return &Error{Disk, "save partial", errors.Join(readErr, closeErr)}
	}
	if n > size-offset {
		if err := os.Remove(part); err != nil {
			return &Error{Disk, "discard oversize partial", err}
		}
		return &Error{Checksum, "download", errBadPin}
	}
	if readErr != nil {
		return &Error{Network, "read response", readErr}
	}
	if n != size-offset {
		return &Error{Network, "read response", io.ErrUnexpectedEOF}
	}
	return nil
}

func verifyPartial(part string, a Asset, offset int64) *Error {
	err := verifyFile(part, a)
	if err == nil {
		return nil
	}
	if KindOf(err) != Checksum {
		return &Error{Disk, "verify partial", err}
	}
	if removeErr := os.Remove(part); removeErr != nil {
		return &Error{Disk, "discard corrupt partial", errors.Join(err, removeErr)}
	}
	if offset > 0 {
		// Retry a corrupt saved prefix from zero before rejecting the source.
		return &Error{Network, "restart corrupt partial", errBadPin}
	}
	return &Error{Checksum, "verify download", errBadPin}
}

func verifyFile(file string, a Asset) error {
	st, err := os.Lstat(file)
	if err != nil {
		return &Error{Disk, "inspect asset", err}
	}
	if !st.Mode().IsRegular() || st.Size() != a.Size {
		return &Error{Checksum, "verify asset", errBadPin}
	}
	n, sum, err := hashFile(file, a.Size+1)
	if err != nil {
		return &Error{Disk, "hash asset", err}
	}
	if n != a.Size || !strings.EqualFold(sum, a.SHA256) {
		return &Error{Checksum, "verify asset", errBadPin}
	}
	return nil
}

func hashFile(file string, limit int64) (int64, string, error) {
	f, err := os.Open(file)
	if err != nil {
		return 0, "", err
	}
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, limit))
	return n, hex.EncodeToString(h.Sum(nil)), errors.Join(err, f.Close())
}
