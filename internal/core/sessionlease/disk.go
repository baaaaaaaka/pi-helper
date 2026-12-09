package sessionlease

import (
	"encoding/binary"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/lease"
)

const (
	maxGeneration = 1 << 40
	maxRecordSize = 1024
	recordMagic   = "PIH1"
	recordPrefix  = 1 + len(recordMagic) + 16
)

func generationFile(base string, gen uint64) string {
	if gen == 1 {
		return base
	}
	return base + "." + strconv.FormatUint(gen, 10)
}

func generationExists(base string, gen uint64) (bool, error) {
	_, err := os.Stat(generationFile(base, gen))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// Claims above the committed generation are contiguous, even if a writer
// died between linking its record and advancing the watermark.
func latestGeneration(base string) (uint64, error) {
	low, err := watermark(base + ".head")
	if err != nil || low == maxGeneration {
		return low, err
	}
	for step := uint64(1); step <= maxGeneration; step *= 2 {
		high := min(low+step, maxGeneration)
		exists, err := generationExists(base, high)
		if err != nil {
			return 0, err
		}
		if !exists {
			return searchGenerations(base, low, high)
		}
		if high == maxGeneration {
			return high, nil
		}
		low = high
	}
	return low, nil
}

func searchGenerations(base string, low, high uint64) (uint64, error) {
	for low+1 < high {
		mid := low + (high-low)/2
		exists, err := generationExists(base, mid)
		if err != nil {
			return 0, err
		}
		if exists {
			low = mid
		} else {
			high = mid
		}
	}
	return low, nil
}

func currentSnapshot(base string) (Snapshot, uint64, error) {
	gen, err := latestGeneration(base)
	if err != nil || gen == 0 {
		return Snapshot{}, gen, err
	}
	s, err := readSnapshot(generationFile(base, gen))
	if errors.Is(err, os.ErrNotExist) {
		return Snapshot{}, gen, ErrBusy
	}
	return s, gen, err
}

func (m *Manager) publish(file string) error {
	data, err := encodeRecord(m.self, m.clock())
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(m.dir, ".claim-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, err = f.Write(data)
	if err = errors.Join(err, f.Close()); err != nil {
		return errors.Join(err, os.Remove(tmp))
	}
	won, err := lease.LinkClaim(tmp, file)
	cleanErr := os.Remove(tmp)
	switch {
	case err != nil:
		return errors.Join(err, cleanErr)
	case !won:
		return errors.Join(ErrBusy, cleanErr)
	case cleanErr != nil:
		return errors.Join(cleanErr, release(file))
	default:
		return nil
	}
}

func encodeRecord(owner lease.Ident, now time.Time) ([]byte, error) {
	data := append([]byte{byte(Held)}, recordMagic...)
	data = binary.BigEndian.AppendUint64(data, uint64(owner.PID))
	data = binary.BigEndian.AppendUint64(data, uint64(now.UnixMilli()))
	for i, field := range []string{owner.Host, owner.Boot, owner.PIDNS, owner.Start} {
		if len(field) > maxRecordSize-len(data)-1 || strings.ContainsRune(field, 0) {
			return nil, errors.New("sessionlease: invalid owner identity")
		}
		if i != 0 {
			data = append(data, 0)
		}
		data = append(data, field...)
	}
	return data, nil
}

func readSnapshot(file string) (Snapshot, error) {
	f, err := os.Open(file)
	if err != nil {
		return Snapshot{}, err
	}
	data, err := io.ReadAll(io.LimitReader(f, maxRecordSize+1))
	if err := errors.Join(err, f.Close()); err != nil {
		return Snapshot{}, err
	}
	s, err := decodeRecord(data)
	s.file = file
	return s, err
}

func decodeRecord(data []byte) (Snapshot, error) {
	invalid := errors.New("sessionlease: invalid lease record")
	if len(data) < recordPrefix || len(data) > maxRecordSize || string(data[1:1+len(recordMagic)]) != recordMagic {
		return Snapshot{}, invalid
	}
	state := State(data[0])
	if state != Held && state != Released {
		return Snapshot{}, invalid
	}
	pid := binary.BigEndian.Uint64(data[recordPrefix-16:])
	wall := int64(binary.BigEndian.Uint64(data[recordPrefix-8:]))
	fields := strings.Split(string(data[recordPrefix:]), "\x00")
	if len(fields) != 4 || fields[0] == "" || int(pid) <= 0 || uint64(int(pid)) != pid {
		return Snapshot{}, invalid
	}
	return Snapshot{
		State:     state,
		Owner:     lease.Ident{Host: fields[0], Boot: fields[1], PIDNS: fields[2], Start: fields[3], PID: int(pid)},
		ClaimedAt: time.UnixMilli(wall),
	}, nil
}

func release(file string) error {
	s, err := readSnapshot(file)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || s.State == Released {
		return err
	}
	f, err := os.OpenFile(file, os.O_WRONLY, 0)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	// The owner identity stays immutable, even when a delayed release
	// races with another client creating the next generation.
	_, err = f.WriteAt([]byte{byte(Released)}, 0)
	return errors.Join(err, f.Close())
}
