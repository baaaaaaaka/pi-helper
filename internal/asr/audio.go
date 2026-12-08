package asr

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	maxDecodedSeconds = 3600
	maxSegments       = maxDecodedSeconds + decodeOverrun + 1
	maxSegmentBytes   = 4 << 20
	minSegmentBytes   = 44 + 3200
	decodeOverrun     = 30
	pcmBytesPerSecond = 32000
	maxWAVHeaderBytes = 128
)

func (m *Managed) transcribeLocked(ctx context.Context, p *paths, req Request) (Result, error) {
	if err := os.MkdirAll(m.tmp(), 0o700); err != nil {
		return Result{}, newError(KindCache, "create temp dir", err, "")
	}
	dir, err := os.MkdirTemp(m.tmp(), "req-")
	if err != nil {
		return Result{}, newError(KindCache, "create temp dir", err, "")
	}
	defer func() { m.logCleanup(os.RemoveAll(dir)) }()
	segments, err := m.decode(ctx, p.ffmpeg, req.Path, dir)
	if err != nil {
		return Result{}, err
	}
	var texts []string
	language := ""
	for _, seg := range segments {
		wav, err := readSegment(seg)
		if err != nil {
			return Result{}, newError(KindCache, "read decoded audio", err, "")
		}
		text, lang, err := m.recognize(ctx, p, wav)
		if err != nil {
			return Result{}, err
		}
		if text != "" {
			texts = append(texts, text)
		}
		language = firstNonEmpty(language, lang)
	}
	res := Result{Text: strings.Join(texts, " "), Language: firstNonEmpty(language, req.language()),
		Model: firstNonEmpty(p.modelID, "Qwen/Qwen3-ASR-0.6B"), Backend: "llama.cpp/" + m.device()}
	if res.Text == "" {
		return Result{}, newError(KindNoSpeech, "transcribe", nil, "")
	}
	return res, nil
}

// recognize sends one segment, restarting a crashed server once.
func (m *Managed) recognize(ctx context.Context, p *paths, wav []byte) (string, string, error) {
	const maxServerRestarts = 1
	for attempt := 0; ; attempt++ {
		if err := m.startServerLocked(ctx, p); err != nil {
			return "", "", err
		}
		text, lang, err := m.srv.transcribe(ctx, wav)
		if err == nil || ctx.Err() != nil {
			return text, lang, err
		}
		if !m.srv.exitedWithin(2*time.Second) || attempt == maxServerRestarts {
			stderr := m.srv.stderr.String()
			m.logCleanup(m.stopServerLocked())
			return "", "", newError(KindBackend, "transcribe with llama-server", err, tailLines(stderr, 8))
		}
		m.logCleanup(m.stopServerLocked()) // crashed mid-request: start a fresh one and retry once
	}
}

// decode converts any Teams audio/video into 16 kHz mono WAV segments,
// sped up by cfg.Speed (owner request: shorter audio, lower latency).
func (m *Managed) decode(ctx context.Context, ffmpeg, input, dir string) ([]string, error) {
	filter := "aresample=16000"
	if m.cfg.Speed != 1 {
		filter = "atempo=" + strconv.FormatFloat(m.cfg.Speed, 'f', -1, 64) + "," + filter
	}
	cmd := exec.Command(ffmpeg, "-hide_banner", "-loglevel", "error", "-nostdin", "-y",
		"-protocol_whitelist", "file,pipe", "-threads", strconv.Itoa(MaxThreads), "-i", input, "-vn", "-map", "0:a:0", "-af", filter, "-ac", "1", "-ar", "16000", "-c:a", "pcm_s16le",
		"-t", strconv.Itoa(maxDecodedSeconds+decodeOverrun), "-filter_threads", strconv.Itoa(MaxThreads), "-f", "segment", "-segment_time", strconv.Itoa(m.cfg.SegmentSeconds), "-reset_timestamps", "1",
		filepath.Join(dir, "seg-%03d.wav"))
	cmd.Env = childEnv()
	_, stderr, err := run(ctx, cmd)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctxError(ctx, "decode audio")
		}
		e := classifyRun("decode audio with ffmpeg", err, stderr, KindCache)
		if e.Kind == KindBackend {
			e.Kind = KindMedia
		}
		return nil, e
	}
	out, err := decodedSegments(dir)
	if err != nil {
		if KindOf(err) == KindMedia {
			return nil, err
		}
		return nil, newError(KindCache, "list decoded audio", err, "")
	}
	if len(out) == 0 {
		return nil, newError(KindMedia, "decode audio", nil, "the recording contains no audible audio")
	}
	return out, nil
}

func decodedSegments(dir string) (_ []string, err error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	entries, err := f.ReadDir(maxSegments + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if len(entries) > maxSegments {
		return nil, fmt.Errorf("more than %d decoded segments", maxSegments)
	}
	out := make([]string, 0, len(entries))
	var pcmBytes int64
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			return nil, err
		}
		if info.Mode().IsRegular() && info.Size() >= 44 {
			pcmBytes += info.Size() - 44
			if info.Size() > minSegmentBytes {
				out = append(out, e.Name())
			}
		}
	}
	if pcmBytes > (maxDecodedSeconds*pcmBytesPerSecond)+(int64(len(entries))*maxWAVHeaderBytes) {
		return nil, newError(KindMedia, "decode audio", nil, "the recording exceeds the maximum decoded duration")
	}
	sort.Slice(out, func(i, j int) bool {
		if len(out[i]) != len(out[j]) {
			return len(out[i]) < len(out[j])
		}
		return out[i] < out[j]
	})
	for i, name := range out {
		out[i] = filepath.Join(dir, name)
	}
	return out, nil
}

func readSegment(path string) (_ []byte, err error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	data, err := io.ReadAll(io.LimitReader(f, maxSegmentBytes+1))
	if err == nil && len(data) > maxSegmentBytes {
		err = fmt.Errorf("decoded segment exceeds %d bytes", maxSegmentBytes)
	}
	return data, err
}
