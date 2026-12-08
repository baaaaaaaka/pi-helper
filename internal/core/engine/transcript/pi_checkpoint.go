package transcript

import (
	"encoding/binary"
	"errors"

	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
)

const piProofVersion = 1

type piProof struct {
	Version                     uint16
	HeaderBytes, EntryHeadBytes uint16
	EntryStart                  int64
	Header, EntryHead, Boundary [32]byte
}

func (t *Tracker) PiProof() []byte {
	if t.pi == nil || t.pi.safe.Offset == 0 || t.pi.safe.Offset < t.pi.floor {
		return nil
	}
	return EncodePiProof(t.pi.safe)
}

// EncodePiProof stores the reader proof alongside the mirror cursor.
func EncodePiProof(cp session.Checkpoint) []byte {
	encoded, err := binary.Append(nil, binary.LittleEndian, piProof{
		Version: piProofVersion, HeaderBytes: uint16(cp.HeaderBytes), EntryHeadBytes: uint16(cp.EntryHeadBytes),
		EntryStart: cp.EntryStart, Header: cp.Header, EntryHead: cp.EntryHead, Boundary: cp.Boundary,
	})
	if err != nil {
		return nil
	}
	return append(encoded, cp.EntryID...)
}

func (t *Tracker) SetPiProof(path string, device, inode int64, encoded []byte) error {
	id, ok := ParsePiThreadID(t.threadID)
	if !ok || len(encoded) == 0 {
		return nil
	}
	var proof piProof
	n, err := binary.Decode(encoded, binary.LittleEndian, &proof)
	if err != nil || proof.Version != piProofVersion {
		return errors.New("invalid Pi mirror checkpoint")
	}
	if t.off <= 0 || t.line <= 0 {
		return errors.New("Pi mirror checkpoint has no cursor")
	}
	cp := session.Checkpoint{Path: path, Offset: t.off, Line: t.line, Identity: session.Identity{Device: device, Inode: inode, HeaderID: id.HeaderID},
		EntryID: string(encoded[n:]), EntryStart: proof.EntryStart, HeaderBytes: int(proof.HeaderBytes), EntryHeadBytes: int(proof.EntryHeadBytes),
		Header: proof.Header, EntryHead: proof.EntryHead, Boundary: proof.Boundary}
	t.pi = &piTracker{safe: cp, read: cp, floor: t.off, floorLine: t.line}
	return nil
}

func PiAnchorID(encoded []byte) string {
	var proof piProof
	n, err := binary.Decode(encoded, binary.LittleEndian, &proof)
	if err != nil || proof.Version != piProofVersion {
		return ""
	}
	return string(encoded[n:])
}
