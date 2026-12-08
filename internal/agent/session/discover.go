package session

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const (
	defaultDiscoveryWork    = 256
	maxDiscoveryWork        = 1024
	directoryReadBatch      = 128
	maxDiscoveryDirectories = 128 << 10
	maxDiscoveryFiles       = 1 << 20
)

// Discovery finds paths in the sessions root and Pi's project directories.
// It owns at most one open directory. Use it from one goroutine at a time.
type Discovery struct {
	root     *directory
	children map[string]*directory
	order    []*directory
	index    int
	files    int
	active   *directoryScan
}

type directory struct {
	path  string
	info  fs.FileInfo
	files map[string]struct{}
}

type directoryScan struct {
	target   *directory
	file     *os.File
	info     fs.FileInfo
	files    map[string]struct{}
	children map[string]*directory
	order    []*directory
	retained int
}

// NewDiscovery starts an incremental discovery for root.
func NewDiscovery(root string) (*Discovery, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	return &Discovery{root: &directory{path: abs}}, nil
}

// Next returns newly observed paths and whether the sweep reached its end.
// A work unit covers a directory check or one visited directory entry.
func (d *Discovery) Next(ctx context.Context, budget int) ([]string, bool, error) {
	if budget <= 0 {
		budget = defaultDiscoveryWork
	}
	left := min(budget, maxDiscoveryWork)
	var paths []string
	for i := 0; i < maxDiscoveryWork && left > 0 && d.index <= len(d.order); i++ {
		if err := ctx.Err(); err != nil {
			return paths, false, err
		}
		if d.active == nil {
			err := d.openDirectory()
			if err != nil {
				return paths, false, err
			}
			left--
			continue
		}
		var used int
		var err error
		paths, used, err = d.readDirectory(paths, min(left, directoryReadBatch))
		if err != nil {
			return paths, false, err
		}
		left -= used
	}
	done := d.index > len(d.order)
	if done {
		d.index = 0
	}
	return paths, done, nil
}

func (d *Discovery) openDirectory() error {
	dir := d.root
	if d.index > 0 {
		dir = d.order[d.index-1]
	}
	info, err := os.Stat(dir.path)
	if errors.Is(err, fs.ErrNotExist) {
		d.closeMissing(dir)
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		if dir == d.root {
			return &fs.PathError{Op: "discover", Path: dir.path, Err: errors.New("not a directory")}
		}
		d.closeMissing(dir)
		return nil
	}
	if dir.info != nil && os.SameFile(dir.info, info) && dir.info.ModTime().Equal(info.ModTime()) {
		d.index++
		return nil
	}
	f, err := os.Open(dir.path)
	if errors.Is(err, fs.ErrNotExist) {
		d.closeMissing(dir)
		return nil
	}
	if err != nil {
		return err
	}
	info, err = f.Stat()
	if err != nil {
		return errors.Join(err, f.Close())
	}
	d.active = &directoryScan{target: dir, file: f, info: info}
	return nil
}

func (d *Discovery) closeMissing(dir *directory) {
	d.files -= len(dir.files)
	dir.info, dir.files = nil, nil
	if dir == d.root {
		d.children, d.order, d.files = nil, nil, 0
	}
	d.index++
}

func (d *Discovery) readDirectory(paths []string, limit int) ([]string, int, error) {
	scan := d.active
	entries, err := scan.file.ReadDir(limit)
	if e := ignoreEOF(err); e != nil {
		return paths, 0, errors.Join(e, d.Close())
	}
	for _, entry := range entries {
		dir := scan.target
		if entry.IsDir() && dir == d.root {
			if err := d.addDirectory(entry.Name()); err != nil {
				return paths, 0, errors.Join(err, d.Close())
			}
		}
		if !entry.Type().IsRegular() || !strings.HasSuffix(entry.Name(), ".jsonl") {
			continue
		}
		limit := maxDiscoveryFiles - (d.files - len(dir.files))
		if dir == d.root {
			limit = maxDiscoveryFiles - scan.retained
		}
		if len(scan.files) >= limit {
			return paths, 0, errors.Join(errors.New("session: discovery file limit reached"), d.Close())
		}
		if scan.files == nil {
			scan.files = make(map[string]struct{})
		}
		scan.files[entry.Name()] = struct{}{}
		if _, seen := dir.files[entry.Name()]; !seen {
			paths = append(paths, filepath.Join(dir.path, entry.Name()))
		}
	}
	if errors.Is(err, io.EOF) {
		err = d.finishDirectory()
	}
	return paths, max(1, len(entries)), err
}

func (d *Discovery) addDirectory(name string) error {
	scan := d.active
	if len(scan.order) >= maxDiscoveryDirectories {
		return errors.New("session: discovery directory limit reached")
	}
	child := d.children[name]
	if child == nil {
		child = &directory{path: filepath.Join(d.root.path, name)}
	}
	if scan.retained+len(child.files)+len(scan.files) > maxDiscoveryFiles {
		return errors.New("session: discovery file limit reached")
	}
	if scan.children == nil {
		scan.children = make(map[string]*directory)
	}
	scan.children[name] = child
	scan.order = append(scan.order, child)
	scan.retained += len(child.files)
	return nil
}

func (d *Discovery) finishDirectory() error {
	scan := d.active
	if err := d.Close(); err != nil {
		return err
	}
	dir := scan.target
	d.files += len(scan.files) - len(dir.files)
	dir.info, dir.files = scan.info, scan.files
	if dir == d.root {
		d.children, d.order, d.files = scan.children, scan.order, scan.retained+len(scan.files)
	}
	d.index++
	return nil
}

// Close releases the directory for a sweep that was stopped partway.
func (d *Discovery) Close() error {
	if d.active == nil {
		return nil
	}
	f := d.active.file
	d.active = nil
	return f.Close()
}
