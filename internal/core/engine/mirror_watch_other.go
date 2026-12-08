//go:build !linux

package engine

import (
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/engine/transcript"
)

type mirrorWatch struct{}

func openMirrorWatch() *mirrorWatch                          { return nil }
func (*mirrorWatch) close()                                  {}
func (*mirrorWatch) stat(string) (transcript.FileInfo, bool) { return transcript.FileInfo{}, false }
func (*mirrorWatch) poll(*mirrorState, time.Time) bool       { return false }

func (*mirrorWatch) coversBaseline(string, time.Time, *mirrorState) bool { return false }
