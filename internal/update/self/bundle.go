package self

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	maxBundleBytes   = 8 << 20
	maxBundleEntries = 512
	bundleDigestFile = ".archive-sha256"
)

func (s Store) InstallBundle(ctx context.Context, version, archive string) error {
	target := VersionPath(s.Root, version, s.GOOS)
	if target == "" {
		return fmt.Errorf("invalid pih runtime version %q", version)
	}
	return s.withLock(func() error {
		dir := filepath.Dir(target)
		if err := makeBundleVersionDir(s.Root, dir); err != nil {
			return err
		}
		return installBundle(ctx, dir, archive)
	})
}

func makeBundleVersionDir(base, versionDir string) (err error) {
	root, err := os.OpenRoot(base)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	parent := filepath.Base(filepath.Dir(versionDir))
	version := filepath.Join(parent, filepath.Base(versionDir))
	for _, name := range [...]string{parent, version} {
		if err := root.Mkdir(name, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
		info, err := root.Lstat(name)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("invalid pih runtime directory %q", name)
		}
	}
	return nil
}

func installBundle(ctx context.Context, versionDir, archive string) (err error) {
	digest, err := fileHash(archive)
	if err != nil {
		return err
	}
	target := filepath.Join(versionDir, "node")
	if info, err := os.Lstat(target); err == nil {
		if !info.IsDir() {
			return fmt.Errorf("invalid pih runtime bundle directory %q", target)
		}
		return checkInstalledBundle(target, digest)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	stage, err := os.MkdirTemp(versionDir, ".bundle-")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(stage)) }()
	if err := unpackBundle(ctx, archive, stage); err != nil {
		return err
	}
	node := filepath.Join(stage, "node")
	if err := checkBundle(node); err != nil {
		return err
	}
	if err := writeBundleDigest(node, digest); err != nil {
		return err
	}
	if err := os.Rename(node, target); err != nil {
		return err
	}
	if err := syncDir(versionDir); err != nil {
		return err
	}
	return syncDir(filepath.Dir(versionDir))
}

func checkInstalledBundle(node, digest string) error {
	path := filepath.Join(node, bundleDigestFile)
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	data, err := io.ReadAll(io.LimitReader(file, int64(len(digest))+1))
	if err := errors.Join(err, file.Close()); err != nil {
		return err
	}
	if string(data) != digest {
		return fmt.Errorf("immutable pih runtime bundle %s: checksum mismatch", node)
	}
	return checkBundle(node)
}

func writeBundleDigest(node, digest string) error {
	file, err := os.OpenFile(filepath.Join(node, bundleDigestFile), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, writeErr := file.WriteString(digest)
	if err := errors.Join(writeErr, file.Sync(), file.Close()); err != nil {
		return err
	}
	return syncDir(node)
}

func unpackBundle(ctx context.Context, archive, stage string) (err error) {
	file, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	gz, err := gzip.NewReader(file)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, gz.Close()) }()
	limited := &io.LimitedReader{R: gz, N: maxBundleBytes + 1}
	reader := tar.NewReader(limited)
	for range maxBundleEntries {
		if err := ctx.Err(); err != nil {
			return err
		}
		header, err := reader.Next()
		if err == io.EOF && limited.N > 0 {
			return nil
		}
		if err != nil {
			return err
		}
		// Git archives carry the commit ID in a PAX global metadata header.
		if header.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		if err := extractBundleEntry(stage, reader, header); err != nil {
			return err
		}
	}
	return errors.New("pih runtime archive exceeds limits")
}

func extractBundleEntry(stage string, reader io.Reader, header *tar.Header) error {
	name := strings.TrimSuffix(header.Name, "/")
	relative, err := filepath.Localize(name)
	if err != nil || (name != "node" && !strings.HasPrefix(name, "node/")) {
		return fmt.Errorf("invalid pih runtime archive path %q", header.Name)
	}
	if header.Typeflag == tar.TypeDir {
		return nil
	}
	if header.Typeflag != tar.TypeReg {
		return fmt.Errorf("unexpected pih runtime archive entry %q", header.Name)
	}
	path := filepath.Join(stage, relative)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	out, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, reader)
	return errors.Join(copyErr, out.Sync(), out.Close())
}

func checkBundle(node string) error {
	for _, name := range [...]string{"pi-launcher/src/main.ts", "pih-control/src/egress-preload.ts",
		"pih-host/src/main.ts", "pih-bridge/package.json", "pih-bridge/src/identity.ts", "pih-bridge/src/index.ts"} {
		path := filepath.Join(node, filepath.FromSlash(name))
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("pih runtime entry %q is not a regular file", path)
		}
	}
	return nil
}

// PublishBridgeIndex preserves the path registered with Pi across upgrades.
func PublishBridgeIndex(bridge, source string) (err error) {
	path, err := json.Marshal(source)
	if err != nil {
		return err
	}
	dir := filepath.Join(bridge, "src")
	file, err := os.CreateTemp(dir, ".index-*")
	if err != nil {
		return err
	}
	defer func() {
		if cleanupErr := os.Remove(file.Name()); !errors.Is(cleanupErr, os.ErrNotExist) {
			err = errors.Join(err, cleanupErr)
		}
	}()
	// A static import lets Pi's extension loader apply its normal SDK aliases.
	_, writeErr := fmt.Fprintf(file, "export { default } from %s;\n", path)
	if err := errors.Join(writeErr, file.Sync(), file.Close()); err != nil {
		return err
	}
	if err := replaceActiveFile(file.Name(), filepath.Join(dir, "index.ts")); err != nil {
		return err
	}
	return syncDir(dir)
}
