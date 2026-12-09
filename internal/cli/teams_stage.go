package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/engine"
	"github.com/baaaaaaaka/pi-helper/internal/core/exchange"
	"github.com/gofrs/flock"
)

func openTeamsSendFile(path, outbound string, allowLocalPath bool) (file *os.File, err error) {
	resolved, err := resolveTeamsSendFilePath(path, outbound, allowLocalPath)
	if err != nil {
		return nil, err
	}
	base, name, err := teamsUploadLocation(outbound, resolved, allowLocalPath)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		return nil, err
	}
	file, err = openTeamsUpload(root, name)
	if closeErr := root.Close(); closeErr != nil {
		err = errors.Join(err, closeErr)
		if file != nil {
			err = errors.Join(err, file.Close())
			file = nil
		}
	}
	return file, err
}

func teamsUploadLocation(outbound, resolved string, allowLocalPath bool) (string, string, error) {
	if allowLocalPath {
		return filepath.Dir(resolved), filepath.Base(resolved), nil
	}
	realRoot, err := filepath.EvalSymlinks(outbound)
	if err != nil {
		return "", "", err
	}
	realParent, err := filepath.EvalSymlinks(filepath.Dir(resolved))
	if err != nil {
		return "", "", err
	}
	relative, err := filepath.Rel(realRoot, filepath.Join(realParent, filepath.Base(resolved)))
	if err != nil || !filepath.IsLocal(relative) {
		return "", "", errors.New("path must stay under Teams outbound root")
	}
	return realRoot, relative, nil
}

func openTeamsUpload(root *os.Root, name string) (*os.File, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	base := filepath.Base(name)
	if err := checkTeamsFileType(info, base); err != nil {
		return nil, err
	}
	in, err := root.OpenFile(name, os.O_RDONLY|teamsOpenNonblock, 0)
	if err != nil {
		return nil, fmt.Errorf("read Teams upload file: %w", err)
	}
	opened, err := in.Stat()
	if err == nil && (!opened.Mode().IsRegular() || !os.SameFile(info, opened)) {
		err = fmt.Errorf("Teams upload file changed before opening: %s", base)
	}
	if err != nil {
		return nil, errors.Join(err, in.Close())
	}
	return in, nil
}

const (
	teamsPendingAttachments = 16
	teamsMaxStageEntries    = 1024
	teamsStageGrace         = 24 * time.Hour
)

func submitMailboxAttachment(mail *exchange.Store, anchor string, req engine.CLIRequest, in *os.File, now time.Time) (err error) {
	stage := teamsStageDir(anchor, req.ID)
	parent := filepath.Dir(stage)
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return err
	}
	lock := flock.New(filepath.Join(parent, ".stage.lock"))
	held, err := lock.TryLock()
	if err != nil {
		return err
	}
	if !held {
		return errors.New("another Teams attachment is being staged")
	}
	defer func() { err = errors.Join(err, lock.Close()) }()
	if err := reclaimTeamsStages(mail, parent, now.Add(-teamsStageGrace)); err != nil {
		return err
	}
	if err := os.Mkdir(stage, 0o700); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.RemoveAll(stage))
		}
	}()
	req.File = filepath.Join(stage, filepath.Base(in.Name()))
	if err := copyTeamsSendFile(in, req.File); err != nil {
		return err
	}
	return mail.Submit(exchange.CLIRequest(req))
}

func reclaimTeamsStages(mail *exchange.Store, parent string, cutoff time.Time) error {
	dir, err := os.Open(parent)
	if err != nil {
		return err
	}
	entries, readErr := dir.ReadDir(teamsMaxStageEntries + 1)
	if errors.Is(readErr, io.EOF) {
		readErr = nil
	}
	if err := errors.Join(readErr, dir.Close()); err != nil {
		return err
	}
	if len(entries) > teamsMaxStageEntries {
		return fmt.Errorf("Teams attachment staging exceeds %d directory entries", teamsMaxStageEntries)
	}
	pending := 0
	for _, entry := range entries {
		id, ok := strings.CutSuffix(entry.Name(), ".d")
		if !ok || !entry.IsDir() {
			continue
		}
		keep, err := keepTeamsStage(mail, id, entry, cutoff)
		if err != nil {
			return err
		}
		if keep {
			pending++
		} else if err := os.RemoveAll(filepath.Join(parent, entry.Name())); err != nil {
			return err
		}
	}
	if pending >= teamsPendingAttachments {
		return fmt.Errorf("Teams attachment staging has %d pending files", pending)
	}
	return nil
}

func keepTeamsStage(mail *exchange.Store, id string, entry os.DirEntry, cutoff time.Time) (bool, error) {
	if _, pending, err := mail.Request(id); err != nil || pending {
		return pending, err
	}
	if _, done, err := mail.Result(id); err != nil || done {
		return false, err
	}
	info, err := entry.Info()
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return !info.ModTime().Before(cutoff), nil
}
