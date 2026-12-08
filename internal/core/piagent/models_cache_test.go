package piagent

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/engine"
)

func TestModelInventoryRefresh(t *testing.T) {
	var cache modelInventory
	dir := t.TempDir()
	now := time.Unix(100, 0)
	pi := PiModels{Cwd: dir, AgentDir: dir, Now: func() time.Time { return now }}
	calls := 0
	discover := func(context.Context) ([]engine.Model, error) {
		calls++
		return []engine.Model{{ID: "fixture/model", Efforts: []string{"low"}}}, nil
	}
	read := func(expected int) {
		t.Helper()
		models, err := cache.models(t.Context(), pi, discover)
		if err != nil || calls != expected || len(models) != 1 || models[0].Efforts[0] != "low" {
			t.Fatalf("models=%v calls=%d err=%v; want calls=%d", models, calls, err, expected)
		}
		models[0].Efforts[0] = "modified by caller"
	}
	read(1)
	read(1)
	write := func(file, body string) {
		t.Helper()
		path := filepath.Join(dir, file)
		if err := os.WriteFile(path+".new", []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(path+".new", path); err != nil {
			t.Fatal(err)
		}
	}
	write("auth.json", "{}")
	read(1)
	write("settings.json", `{"defaultModel":"selected"}`)
	read(2)
	write("settings.json", "{\n  \"defaultModel\": \"selected\",\n  \"lastChangelogVersion\": \"1.8.0\"\n}")
	read(2)
	write("auth.json", `{"example":{"type":"api_key","key":"fixture"}}`)
	read(3)
	now = now.Add(modelInventoryLifetime)
	read(4)
}

func BenchmarkModelInventoryHit(b *testing.B) {
	dir := b.TempDir()
	pi := PiModels{Cwd: dir, AgentDir: dir, Now: func() time.Time { return time.Unix(100, 0) }}
	var cache modelInventory
	discover := func(context.Context) ([]engine.Model, error) {
		return []engine.Model{{ID: "fixture/model", Efforts: []string{"low"}}}, nil
	}
	if _, err := cache.models(b.Context(), pi, discover); err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		if _, err := cache.models(b.Context(), pi, discover); err != nil {
			b.Fatal(err)
		}
	}
}
