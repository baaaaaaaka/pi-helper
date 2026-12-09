package self

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"

	"github.com/gofrs/flock"
)

const maxBinaryBytes = 256 << 20

var ErrBusy = errors.New("pih runtime update busy")
var ErrStale = errors.New("pih runtime selection changed during download")

type Store struct {
	Root string
	GOOS string
}

type Runtime struct {
	Version string
	Path    string
}

type Verify func(ctx context.Context, target Runtime) error

func VersionPath(root, version, goos string) string {
	normalized, ok := NormalizeVersion(version)
	if !ok {
		return ""
	}
	return filepath.Join(root, "versions", normalized, BinaryName(goos))
}

func (s Store) Current(ctx context.Context) (Runtime, error) {
	state, err := s.Snapshot(ctx)
	if err != nil {
		return Runtime{}, err
	}
	return s.checkedRuntime(state.Good)
}

type installMode uint8

const (
	explicitInstall installMode = iota
	newerInstall
	recoverInstall
)

func (s Store) Install(ctx context.Context, source, version string, verify Verify) (Runtime, error) {
	return s.install(ctx, source, version, verify, explicitInstall)
}

// InstallNewer applies a background release without replacing a newer active version.
func (s Store) InstallNewer(ctx context.Context, source, version string, verify Verify) (Runtime, error) {
	return s.install(ctx, source, version, verify, newerInstall)
}

// RepairBoot replaces a corrupt boot record after verifying the installer binary.
func (s Store) RepairBoot(ctx context.Context, source, version string, verify Verify) (Runtime, error) {
	return s.install(ctx, source, version, verify, recoverInstall)
}

func (s Store) install(ctx context.Context, source, version string, verify Verify, mode installMode) (target Runtime, err error) {
	if verify == nil {
		return target, errors.New("pih runtime verifier is required")
	}
	err = s.withLock(func() error {
		state, err := s.installBaseline(ctx, mode)
		if err != nil {
			return err
		}
		normalized, ok := NormalizeVersion(version)
		if !ok {
			return fmt.Errorf("invalid pih runtime version %q", version)
		}
		if mode == newerInstall && state.Good != "" && compareVersion(normalized, state.Good) < 0 {
			return fmt.Errorf("%w: %s is active, skipping %s", ErrStale, state.Good, normalized)
		}
		unchanged := state.Good == normalized && state.Candidate == ""
		check := func(target Runtime) error { return verify(ctx, target) }
		if unchanged {
			check = nil
		}
		target, err = s.publish(source, normalized, check)
		if err != nil || unchanged {
			return err
		}
		return s.writeState(ctx, state.activate(target.Version))
	})
	return target, err
}

func (s Store) installBaseline(ctx context.Context, mode installMode) (State, error) {
	state, err := s.Snapshot(ctx)
	if errors.Is(err, os.ErrNotExist) {
		return State{}, nil
	}
	if mode != recoverInstall {
		return state, err
	}
	if errors.Is(err, ErrCorruptBoot) {
		return State{}, nil
	}
	if err == nil {
		err = ErrStale
	}
	return State{}, err
}

// Stage verifies the download baseline before publishing an automatic candidate.
func (s Store) Stage(ctx context.Context, baseline State, source, version, digest string) error {
	return s.withLock(func() error {
		state, err := s.Snapshot(ctx)
		if err != nil {
			return err
		}
		if state.Good != baseline.Good || state.Generation != baseline.Generation {
			return ErrStale
		}
		normalized, ok := NormalizeVersion(version)
		if !ok {
			return errors.New("invalid pih candidate version")
		}
		if compareVersion(normalized, state.Good) <= 0 || (state.Candidate != "" && compareVersion(normalized, state.Candidate) <= 0) {
			return nil
		}
		if _, err := s.checkedRuntime(state.Good); err != nil {
			return err
		}
		target, err := s.publish(source, normalized, func(r Runtime) error { return verifyDigest(r.Path, digest) })
		if err != nil {
			return err
		}
		state.Generation++
		state.Candidate, state.Digest, state.Trial = target.Version, digest, TrialPending
		return s.writeState(ctx, state)
	})
}

// ActivateStaged claims a candidate before probing it. An interrupted trial
// leaves Good in place and cannot cause a failing candidate to run on every boot.
func (s Store) ActivateStaged(ctx context.Context, verify Verify) (Runtime, error) {
	if verify == nil {
		return Runtime{}, errors.New("pih runtime verifier is required")
	}
	var active Runtime
	err := s.withLock(func() error {
		state, err := s.Snapshot(ctx)
		if err != nil {
			return err
		}
		active, err = s.checkedRuntime(state.Good)
		if err != nil || state.Trial != TrialPending {
			return err
		}
		version, digest := state.Candidate, state.Digest
		state.Generation++
		state.Trial = TrialAttempted
		if err := s.writeState(ctx, state); err != nil {
			return err
		}
		target, err := s.checkedRuntime(version)
		if err != nil {
			return err
		}
		if err := verifyDigest(target.Path, digest); err != nil {
			return err
		}
		if err := verify(ctx, target); err != nil {
			return err
		}
		if err := s.writeState(ctx, state.activate(target.Version)); err != nil {
			return err
		}
		active = target
		return nil
	})
	return active, err
}

func (s Store) Rollback(ctx context.Context) (Runtime, error) {
	var target Runtime
	err := s.withLock(func() error {
		state, err := s.Snapshot(ctx)
		if err != nil {
			return err
		}
		if state.Previous == "" {
			return os.ErrNotExist
		}
		target, err = s.checkedRuntime(state.Previous)
		if err != nil {
			return err
		}
		return s.writeState(ctx, state.activate(target.Version))
	})
	return target, err
}

func (s Store) checkedRuntime(version string) (Runtime, error) {
	path := VersionPath(s.Root, version, s.GOOS)
	if path == "" {
		return Runtime{}, fmt.Errorf("invalid pih runtime version %q", version)
	}
	root, err := os.OpenRoot(s.Root)
	if err != nil {
		return Runtime{}, err
	}
	defer root.Close()
	rel, err := filepath.Rel(s.Root, path)
	if err != nil {
		return Runtime{}, err
	}
	info, err := root.Lstat(rel)
	if err != nil {
		return Runtime{}, err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > maxBinaryBytes || (s.GOOS != "windows" && info.Mode()&0111 == 0) {
		return Runtime{}, fmt.Errorf("invalid executable %s", path)
	}
	return Runtime{Version: version, Path: path}, nil
}

func (s Store) withLock(fn func() error) (err error) {
	if !filepath.IsAbs(s.Root) {
		return errors.New("pih runtime root must be absolute")
	}
	if err := os.MkdirAll(s.Root, 0700); err != nil {
		return err
	}
	lock := flock.New(filepath.Join(s.Root, "runtime.lock"))
	locked, err := lock.TryLock()
	if err != nil {
		return err
	}
	if !locked {
		return ErrBusy
	}
	defer func() { err = errors.Join(err, lock.Unlock()) }()
	return fn()
}

func (s Store) publish(source, version string, check func(Runtime) error) (Runtime, error) {
	target := VersionPath(s.Root, version, s.GOOS)
	if installed, err := s.checkedRuntime(version); err == nil {
		hash, err := fileHash(source)
		if err == nil {
			err = verifyDigest(installed.Path, hash)
		}
		if err != nil {
			return Runtime{}, fmt.Errorf("immutable pih runtime %s: %w", target, err)
		}
		if check == nil {
			return installed, nil
		}
		if err := check(installed); err != nil {
			return Runtime{}, err
		}
		return installed, syncVersionDirs(s.Root, target)
	} else if !errors.Is(err, os.ErrNotExist) {
		return Runtime{}, err
	}
	root, err := os.OpenRoot(s.Root)
	if err != nil {
		return Runtime{}, err
	}
	defer root.Close()
	rel, err := filepath.Rel(s.Root, target)
	if err != nil {
		return Runtime{}, err
	}
	if err := root.MkdirAll(filepath.Dir(rel), 0700); err != nil {
		return Runtime{}, err
	}
	if err := copyExecutable(root, source, rel, version, check); err != nil {
		return Runtime{}, err
	}
	if err := syncVersionDirs(s.Root, target); err != nil {
		return Runtime{}, err
	}
	return s.checkedRuntime(version)
}

func copyExecutable(root *os.Root, source, target, version string, check func(Runtime) error) (err error) {
	in, err := openSource(source)
	if err != nil {
		return err
	}
	defer in.Close()
	size, err := sourceSize(in)
	if err != nil {
		return err
	}
	// The runtime lock makes the staging name exclusive for this version.
	tmp := filepath.Join(filepath.Dir(target), ".pih-install-"+filepath.Base(target))
	if err := root.Remove(tmp); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	out, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, root.Remove(tmp))
		}
	}()
	n, copyErr := io.Copy(out, io.LimitReader(in, maxBinaryBytes+1))
	if copyErr == nil && n != size {
		copyErr = errors.New("pih runtime source size changed during copy")
	}
	if copyErr == nil {
		copyErr = out.Sync()
	}
	if err := errors.Join(copyErr, out.Close()); err != nil {
		return err
	}
	if check != nil {
		if err := check(Runtime{Version: version, Path: filepath.Join(root.Name(), tmp)}); err != nil {
			return err
		}
	}
	return root.Rename(tmp, target)
}

func sourceSize(in *os.File) (int64, error) {
	info, err := in.Stat()
	if err != nil {
		return 0, err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > maxBinaryBytes {
		return 0, fmt.Errorf("invalid pih runtime source %s", in.Name())
	}
	return info.Size(), nil
}

func openSource(path string) (*os.File, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("invalid pih runtime source %s", path)
	}
	return os.Open(path)
}

func fileHash(path string) (string, error) {
	f, err := openSource(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, maxBinaryBytes+1))
	if err != nil {
		return "", err
	}
	if n > maxBinaryBytes {
		return "", errors.New("pih runtime is too large")
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func verifyDigest(path, digest string) error {
	actual, err := fileHash(path)
	if err != nil {
		return err
	}
	if actual != digest {
		return fmt.Errorf("checksum mismatch for %s", path)
	}
	return nil
}
func syncVersionDirs(root, target string) error {
	if err := syncDir(filepath.Dir(target)); err != nil {
		return err
	}
	// A synced executable and leaf directory are insufficient when the
	// version directory was just created. Publish all directory entries before
	// any boot record can refer to them.
	if err := syncDir(filepath.Join(root, "versions")); err != nil {
		return err
	}
	return syncDir(root)
}

func syncDir(path string) error {
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	if err := dir.Sync(); err != nil && runtime.GOOS != "windows" {
		return err
	}
	return nil
}
