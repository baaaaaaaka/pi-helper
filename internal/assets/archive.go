package assets

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	maxExtract    = 4 << 30
	maxEntries    = 100_000
	xzMemoryLimit = "96MiB" // Node 22.21.1 uses 65 MiB for decoding.
)

func unpack(ctx context.Context, format Format, file, dir string) error {
	if format == FormatFile {
		return nil
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		return &Error{Disk, "create extraction directory", err}
	}
	return archiveEntries(ctx, format, file, func(rel string, r io.Reader, mode os.FileMode, size int64) error {
		return writeEntry(filepath.Join(dir, rel), r, mode, size)
	})
}

type archiveEntry func(string, io.Reader, os.FileMode, int64) error

func archiveEntries(ctx context.Context, format Format, file string, entry archiveEntry) error {
	var err error
	switch format {
	case FormatTarGz:
		err = unpackGzip(file, entry)
	case FormatTarXZ:
		err = unpackXZ(ctx, file, entry)
	case FormatZip:
		err = unpackZip(file, entry)
	default:
		return &Error{Unsupported, "extract archive", fmt.Errorf("unknown format %q", format)}
	}
	if err != nil && KindOf(err) == "" {
		return &Error{Checksum, "extract archive", err}
	}
	return err
}

func unpackGzip(file string, entry archiveEntry) (err error) {
	f, err := os.Open(file)
	if err != nil {
		return &Error{Disk, "open verified archive", err}
	}
	defer func() {
		if e := f.Close(); e != nil {
			err = errors.Join(err, &Error{Disk, "close archive", e})
		}
	}()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	return errors.Join(unpackTar(gz, entry), gz.Close())
}

func unpackXZ(ctx context.Context, file string, entry archiveEntry) error {
	cmd := exec.CommandContext(ctx, "xz", "-dc", "--memlimit-decompress="+xzMemoryLimit, "--", file)
	cmd.Env = append(cmd.Environ(), "XZ_DEFAULTS=", "XZ_OPT=")
	stream, err := cmd.StdoutPipe()
	if err != nil {
		return &Error{Disk, "open xz pipe", err}
	}
	if err := cmd.Start(); err != nil {
		return &Error{Unsupported, "start xz", err}
	}
	r := &io.LimitedReader{R: stream, N: maxExtract + 1}
	if err := unpackTar(r, entry); err != nil {
		return errors.Join(err, stream.Close(), cmd.Wait())
	}
	_, readErr := io.Copy(io.Discard, r)
	closeErr := stream.Close()
	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return &Error{Network, "extract archive", errors.Join(ctx.Err(), readErr, closeErr, waitErr)}
	}
	if r.N == 0 {
		return errors.Join(errors.New("archive too large"), closeErr, waitErr)
	}
	return errors.Join(readErr, closeErr, waitErr)
}

// stripTop follows the release archive layout and rejects paths outside the stage.
func stripTop(name string) (string, error) {
	name = path.Clean(strings.ReplaceAll(name, "\\", "/"))
	if strings.HasPrefix(name, "/") || name == ".." || strings.HasPrefix(name, "../") {
		return "", fmt.Errorf("unsafe archive path %q", name)
	}
	_, rest, ok := strings.Cut(name, "/")
	if !ok {
		return "", nil
	}
	return filepath.Localize(rest)
}

func unpackTar(r io.Reader, entry archiveEntry) error {
	limited := &io.LimitedReader{R: r, N: maxExtract + 1}
	tr := tar.NewReader(limited)
	for i := 0; i <= maxEntries; i++ {
		h, err := tr.Next()
		if err == io.EOF && limited.N > 0 {
			return nil
		}
		if err != nil {
			return err
		}
		if i == maxEntries || h.Size >= limited.N {
			break
		}
		rel, err := stripTop(h.Name)
		if err != nil {
			return err
		}
		if rel == "" || h.Typeflag != tar.TypeReg {
			continue
		}
		if err := entry(rel, tr, os.FileMode(h.Mode), h.Size); err != nil {
			return err
		}
	}
	return errors.New("archive exceeds extraction limits")
}

func unpackZip(file string, consume archiveEntry) (err error) {
	z, err := zip.OpenReader(file)
	if err != nil {
		return err
	}
	defer func() {
		if e := z.Close(); e != nil {
			err = errors.Join(err, &Error{Disk, "close archive", e})
		}
	}()
	if len(z.File) > maxEntries {
		return errors.New("archive has too many entries")
	}
	remaining := uint64(maxExtract)
	for _, entry := range z.File {
		rel, err := stripTop(entry.Name)
		if err != nil {
			return err
		}
		if rel == "" || !entry.Mode().IsRegular() {
			continue
		}
		if entry.UncompressedSize64 > remaining {
			return errors.New("archive too large")
		}
		if err := readZipEntry(rel, entry, consume); err != nil {
			return err
		}
		remaining -= entry.UncompressedSize64
	}
	return nil
}

func readZipEntry(rel string, entry *zip.File, consume archiveEntry) error {
	r, err := entry.Open()
	if err != nil {
		return err
	}
	return errors.Join(consume(rel, r, entry.Mode(), int64(entry.UncompressedSize64)), r.Close())
}

func verifyExtraction(ctx context.Context, format Format, payload, dir string) (err error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return &Error{Disk, "open published files", err}
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	return archiveEntries(ctx, format, payload, func(rel string, src io.Reader, mode os.FileMode, size int64) error {
		if err := ctx.Err(); err != nil {
			return &Error{Network, "verify published files", err}
		}
		return verifyEntry(root, rel, src, mode, size)
	})
}

func verifyEntry(root *os.Root, rel string, src io.Reader, mode os.FileMode, size int64) (err error) {
	info, err := root.Lstat(rel)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() != size {
		return fmt.Errorf("invalid extracted file %q", rel)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0100 != mode&0100 {
		return fmt.Errorf("extracted file execute permission differs: %q", rel)
	}
	file, err := root.Open(rel)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	want, got := sha256.New(), sha256.New()
	if _, err := io.Copy(want, io.LimitReader(src, size+1)); err != nil {
		return err
	}
	if _, err := io.Copy(got, io.LimitReader(file, size+1)); err != nil {
		return err
	}
	if string(got.Sum(nil)) != string(want.Sum(nil)) {
		return fmt.Errorf("extracted file checksum differs: %q", rel)
	}
	return nil
}

func writeEntry(file string, r io.Reader, mode os.FileMode, size int64) error {
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		return &Error{Disk, "create extracted directory", err}
	}
	f, err := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode&0700|0600)
	if err != nil {
		return &Error{Disk, "create extracted file", err}
	}
	n, copyErr := io.Copy(diskWriter{f}, io.LimitReader(r, size+1))
	fileErr := errors.Join(f.Sync(), f.Close())
	if fileErr != nil {
		return &Error{Disk, "save extracted file", errors.Join(copyErr, fileErr)}
	}
	if copyErr != nil {
		return copyErr
	}
	if n != size {
		return errors.New("archive entry size mismatch")
	}
	return nil
}
