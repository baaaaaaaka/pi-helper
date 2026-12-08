package engine

import (
	"bytes"
	"encoding/binary"
	"errors"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"

	"github.com/baaaaaaaka/pi-helper/internal/core/engine/transcript"
	"github.com/baaaaaaaka/pi-helper/internal/core/store"
)

const (
	mirrorWatchDirs  = 4096
	mirrorEventBytes = 16 << 10
	mirrorWatchMask  = unix.IN_MODIFY | unix.IN_ATTRIB | unix.IN_CLOSE_WRITE |
		unix.IN_CREATE | unix.IN_MOVED_TO | unix.IN_MOVED_FROM | unix.IN_DELETE |
		unix.IN_DELETE_SELF | unix.IN_MOVE_SELF
)

type mirrorWatch struct {
	fd    int
	dirs  map[string]int
	paths map[int]string
	buf   [mirrorEventBytes]byte
}

func openMirrorWatch() *mirrorWatch {
	fd, err := unix.InotifyInit1(unix.IN_NONBLOCK | unix.IN_CLOEXEC)
	if err != nil {
		return nil // timed stat is the fallback if the watcher is unavailable
	}
	return &mirrorWatch{fd: fd, dirs: make(map[string]int), paths: make(map[int]string)}
}

func (w *mirrorWatch) close() {
	if w != nil && w.fd >= 0 {
		unix.Close(w.fd)
		w.fd = -1
	}
}

func (w *mirrorWatch) stat(path string) (transcript.FileInfo, bool) {
	if w == nil || w.fd < 0 || !w.watchDir(filepath.Dir(path)) {
		return transcript.FileInfo{}, false
	}
	var st unix.Stat_t
	// A watch on the parent cannot see changes to a symlink's target.
	if err := unix.Lstat(path, &st); err != nil || st.Mode&unix.S_IFMT != unix.S_IFREG {
		return transcript.FileInfo{}, false
	}
	return transcript.FileInfo{Size: st.Size, MTime: time.Unix(int64(st.Mtim.Sec), int64(st.Mtim.Nsec)),
		Device: int64(st.Dev), Inode: int64(st.Ino)}, true
}

// Changed baselines can take the fast path only on a local watched directory.
func (w *mirrorWatch) coversBaseline(path string, olderThan time.Time, m *mirrorState) bool {
	if w == nil || w.fd < 0 {
		return false
	}
	m.mu.Lock()
	last, checked := m.checked[path]
	baseline := m.known[path] == store.SrcBaseline
	m.mu.Unlock()
	return checked && baseline && last.mtime < ms(olderThan) && w.watchDir(filepath.Dir(path))
}

func (w *mirrorWatch) watchDir(dir string) bool {
	if wd, ok := w.dirs[dir]; ok {
		return wd >= 0
	}
	if len(w.dirs) >= mirrorWatchDirs {
		return false
	}
	w.dirs[dir] = -1
	if !localMirrorFilesystem(dir) {
		return false
	}
	wd, err := unix.InotifyAddWatch(w.fd, dir, mirrorWatchMask|unix.IN_ONLYDIR)
	if err != nil || w.paths[wd] != "" {
		return false
	}
	w.dirs[dir], w.paths[wd] = wd, dir
	return true
}

// Remote changes do not reach inotify on the local client.
func localMirrorFilesystem(dir string) bool {
	var info unix.Statfs_t
	if unix.Statfs(dir, &info) != nil {
		return false
	}
	switch info.Type {
	case unix.EXT4_SUPER_MAGIC, unix.TMPFS_MAGIC, unix.XFS_SUPER_MAGIC,
		unix.BTRFS_SUPER_MAGIC, unix.OVERLAYFS_SUPER_MAGIC:
		return true
	}
	return false
}

func (w *mirrorWatch) poll(m *mirrorState, now time.Time) bool {
	if w == nil || w.fd < 0 {
		return false
	}
	n, err := unix.Read(w.fd, w.buf[:])
	if errors.Is(err, unix.EINTR) {
		return true
	}
	if errors.Is(err, unix.EAGAIN) {
		return false
	}
	if err != nil {
		w.close()
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for pos := 0; pos+unix.SizeofInotifyEvent <= n; {
		event := w.buf[pos:n]
		wd := int(int32(binary.NativeEndian.Uint32(event)))
		mask := binary.NativeEndian.Uint32(event[4:])
		size := unix.SizeofInotifyEvent + int(binary.NativeEndian.Uint32(event[12:]))
		if size > len(event) {
			break
		}
		w.changed(m, now, wd, mask, event[unix.SizeofInotifyEvent:size])
		pos += size
	}
	return n > 0
}

func (w *mirrorWatch) changed(m *mirrorState, now time.Time, wd int, mask uint32, name []byte) {
	dir := w.paths[wd]
	switch {
	case mask&unix.IN_Q_OVERFLOW != 0:
		// The staggered safety checks will recover changes dropped here.
	case dir == "":
	case mask&(unix.IN_IGNORED|unix.IN_UNMOUNT|unix.IN_MOVE_SELF|unix.IN_DELETE_SELF) != 0:
		delete(w.paths, wd)
		delete(w.dirs, dir)
		if mask&unix.IN_IGNORED == 0 {
			unix.InotifyRmWatch(w.fd, uint32(wd))
		}
	case len(name) > 0:
		path := filepath.Join(dir, string(bytes.TrimRight(name, "\x00")))
		if f := m.files[path]; f != nil {
			m.moveMirrorDeadlineLocked(f, now)
		} else if m.piDiscovery != nil && m.known[path] == store.SrcBaseline {
			m.piDiscovery.checkSoon(path)
		}
	}
}
