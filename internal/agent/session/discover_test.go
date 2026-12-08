package session

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

const fixtureUnix = 1700000000

func TestDiscoveryFindsNewFilesInExistingAndNewProjects(t *testing.T) {
	root := t.TempDir()
	fixtureTime := time.Unix(fixtureUnix, 0)
	project := filepath.Join(root, "--one--")
	checkError(t, os.Mkdir(project, 0o700))
	first := filepath.Join(project, "first.jsonl")
	checkError(t, os.WriteFile(first, []byte(testHeader), 0o600))
	checkError(t, os.WriteFile(filepath.Join(project, "ignore.txt"), nil, 0o600))
	checkError(t, os.Chtimes(project, fixtureTime, fixtureTime))
	checkError(t, os.Chtimes(root, fixtureTime, fixtureTime))
	d, err := NewDiscovery(root)
	checkError(t, err)
	t.Cleanup(func() { checkError(t, d.Close()) })
	got := sweepTest(t, d, 1, 20)
	if !slices.Equal(got, []string{first}) {
		t.Fatalf("first sweep: %v", got)
	}

	newProject := filepath.Join(root, "--two--")
	checkError(t, os.Mkdir(newProject, 0o700))
	second, third := filepath.Join(project, "second.jsonl"), filepath.Join(newProject, "third.jsonl")
	checkError(t, os.WriteFile(second, []byte(testHeader), 0o600))
	checkError(t, os.WriteFile(third, []byte(testHeader), 0o600))
	checkError(t, os.WriteFile(first, []byte(testHeader+treeEntry("known", "")), 0o600))
	later := fixtureTime.Add(time.Second)
	checkError(t, os.Chtimes(root, later, later))
	checkError(t, os.Chtimes(project, later, later))
	got = sweepTest(t, d, 1, 20)
	slices.Sort(got)
	if !slices.Equal(got, []string{second, third}) {
		t.Fatalf("incremental sweep: %v", got)
	}
	if got := sweepTest(t, d, 1, 20); len(got) != 0 {
		t.Fatalf("unchanged sweep: %v", got)
	}
}

func sweepTest(t testing.TB, d *Discovery, budget, rounds int) []string {
	t.Helper()
	var got []string
	for i := 0; i < rounds; i++ {
		page, done, err := d.Next(context.Background(), budget)
		checkError(t, err)
		got = append(got, page...)
		if done {
			return got
		}
	}
	t.Fatal("discovery did not finish within work bound")
	return nil
}

const (
	discoveryProjects     = 100
	sessionsPerProject    = 1000
	discoveryFixtureFiles = discoveryProjects * sessionsPerProject
	discoveryBenchRounds  = 2 * discoveryFixtureFiles / defaultDiscoveryWork
)

func BenchmarkDiscovery100K(b *testing.B) {
	root := b.TempDir()
	for project := 0; project < discoveryProjects; project++ {
		dir := filepath.Join(root, fmt.Sprintf("--%03d--", project))
		checkError(b, os.Mkdir(dir, 0o700))
		for i := 0; i < sessionsPerProject; i++ {
			path := filepath.Join(dir, fmt.Sprintf("%04d.jsonl", i))
			checkError(b, os.WriteFile(path, []byte(testHeader+treeEntry("root", "")), 0o600))
		}
	}
	b.Run("first", func(b *testing.B) {
		b.ReportAllocs()
		var longest time.Duration
		for b.Loop() {
			d, err := NewDiscovery(root)
			checkError(b, err)
			if n := len(benchmarkSweep(b, d, &longest)); n != discoveryFixtureFiles {
				b.Fatalf("discovered %d files", n)
			}
			checkError(b, d.Close())
		}
		b.ReportMetric(float64(longest.Nanoseconds()), "ns/max-tick")
	})
	b.Run("incremental", func(b *testing.B) {
		benchmarkIncremental(b, root)
	})
	b.Run("idle", func(b *testing.B) {
		d, err := NewDiscovery(root)
		checkError(b, err)
		defer func() { checkError(b, d.Close()) }()
		sweepTest(b, d, defaultDiscoveryWork, discoveryBenchRounds)
		b.ReportAllocs()
		var longest time.Duration
		for b.Loop() {
			if n := len(benchmarkSweep(b, d, &longest)); n != 0 {
				b.Fatalf("discovered %d files", n)
			}
		}
		b.ReportMetric(float64(longest.Nanoseconds()), "ns/max-tick")
	})
}

func benchmarkIncremental(b *testing.B, root string) {
	d, err := NewDiscovery(root)
	checkError(b, err)
	defer func() { checkError(b, d.Close()) }()
	sweepTest(b, d, defaultDiscoveryWork, discoveryBenchRounds)
	dir := filepath.Join(root, "--000--")
	b.ReportAllocs()
	var longest time.Duration
	for i := 0; b.Loop(); i++ {
		b.StopTimer()
		path := filepath.Join(dir, fmt.Sprintf("incremental-%06d.jsonl", i))
		checkError(b, os.WriteFile(path, []byte(testHeader+treeEntry("root", "")), 0o600))
		at := time.Unix(fixtureUnix+int64(i), 0)
		checkError(b, os.Chtimes(dir, at, at))
		b.StartTimer()
		if got := benchmarkSweep(b, d, &longest); !slices.Equal(got, []string{path}) {
			b.Fatalf("incremental discovery: %v", got)
		}
	}
	b.ReportMetric(float64(longest.Nanoseconds()), "ns/max-tick")
}

func benchmarkSweep(b *testing.B, d *Discovery, longest *time.Duration) []string {
	b.Helper()
	var got []string
	for i := 0; i < discoveryBenchRounds; i++ {
		start := time.Now()
		page, done, err := d.Next(context.Background(), defaultDiscoveryWork)
		*longest = max(*longest, time.Since(start))
		checkError(b, err)
		got = append(got, page...)
		if done {
			return got
		}
	}
	b.Fatal("discovery did not finish within work bound")
	return nil
}
