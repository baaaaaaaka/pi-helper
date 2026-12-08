package main

import (
	"errors"
	"fmt"
	"os"
	"time"
)

const (
	sampleInterval = 100 * time.Millisecond
	windowDuration = time.Second
	windowPoints   = int(windowDuration/sampleInterval) + 3
	tickDuration   = 10 * time.Millisecond // Linux procfs exports CPU in USER_HZ ticks.
	maxDuration    = 24 * time.Hour
)

type sample struct {
	at time.Time
	reading
}

type cpuPoint struct {
	at    time.Time
	ticks uint64
}

type cpuWindow struct {
	points     [windowPoints]cpuPoint
	next, used int
	maxPercent float64
}

func watchPID(pid int, duration time.Duration) (report, error) {
	sampler := treeSampler{fs: procFS{"/proc", uint64(os.Getpagesize())}, pid: pid}
	take := func() (sample, error) {
		r, err := sampler.read()
		return sample{time.Now(), r}, err
	}
	first, err := take()
	if err != nil {
		return report{}, err
	}
	ticker := time.NewTicker(sampleInterval)
	defer ticker.Stop()
	return observe(first, duration, func() (sample, error) {
		<-ticker.C
		return take()
	})
}

func observe(first sample, duration time.Duration, next func() (sample, error)) (report, error) {
	var window cpuWindow
	window.add(cpuPoint{first.at, 0})
	previous := first
	result := report{PeakRSSBytes: first.rssBytes, Samples: 1}
	for range int(duration/sampleInterval) + 1 {
		cur, err := next()
		if err != nil {
			return report{}, err
		}
		gap := cur.at.Sub(previous.at)
		if gap <= 0 {
			return report{}, errors.New("sample timestamps must increase")
		}
		if gap >= windowDuration {
			return report{}, fmt.Errorf("sampling gap %s leaves a full 1s window unobserved", gap)
		}
		if _, err := cur.counters.delta(previous.counters); err != nil {
			return report{}, err
		}
		result.MaxSampleGapNS = max(result.MaxSampleGapNS, gap.Nanoseconds())
		result.PeakRSSBytes = max(result.PeakRSSBytes, cur.rssBytes)
		result.Samples++
		window.add(cpuPoint{cur.at, cur.ticks - first.ticks})
		previous = cur
		elapsed := cur.at.Sub(first.at)
		if elapsed >= duration {
			delta, err := cur.counters.delta(first.counters)
			if err != nil {
				return report{}, err
			}
			result.finish(elapsed, window.maxPercent, delta)
			return result, nil
		}
	}
	return report{}, fmt.Errorf("completed %d samples before requested duration %s", result.Samples, duration)
}

func (w *cpuWindow) add(cur cpuPoint) {
	target := cur.at.Add(-windowDuration)
	after := cur
	for offset := 1; offset <= w.used; offset++ {
		before := w.points[(w.next+windowPoints-offset)%windowPoints]
		if !before.at.After(target) {
			fraction := float64(target.Sub(before.at)) / float64(after.at.Sub(before.at))
			ticks := float64(cur.ticks-before.ticks) - fraction*float64(after.ticks-before.ticks)
			w.maxPercent = max(w.maxPercent, cpuPercent(ticks, windowDuration))
			break
		}
		after = before
	}
	w.points[w.next] = cur
	w.next = (w.next + 1) % windowPoints
	w.used = min(w.used+1, windowPoints)
}

func cpuPercent(ticks float64, duration time.Duration) float64 {
	return ticks * float64(tickDuration) / float64(duration) * 100
}

func (a counters) delta(b counters) (counters, error) {
	if a.ticks < b.ticks || a.readBytes < b.readBytes || a.writeBytes < b.writeBytes ||
		a.readChars < b.readChars || a.writeChars < b.writeChars || a.writes < b.writes {
		return counters{}, errors.New("process tree counters decreased during the measurement")
	}
	return counters{
		a.ticks - b.ticks, a.readBytes - b.readBytes, a.writeBytes - b.writeBytes,
		a.readChars - b.readChars, a.writeChars - b.writeChars, a.writes - b.writes,
	}, nil
}
