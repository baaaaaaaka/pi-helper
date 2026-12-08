package skills

import (
	"fmt"
	"path/filepath"
	"sync"
	"testing"
)

func TestStoreConcurrentUpdateKeepsAllSources(t *testing.T) {
	store, err := NewStore(filepath.Join(t.TempDir(), "config"))
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	const n = 16
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			source := Source{
				ID:         fmt.Sprintf("source-%02d", i),
				Name:       fmt.Sprintf("source-%02d", i),
				RemoteURL:  fmt.Sprintf("repo-%02d", i),
				TargetKind: TargetAgents,
			}
			if err := store.Update(func(cfg *Config, st *State) error {
				cfg.Sources = append(cfg.Sources, source)
				st.Sources = append(st.Sources, SourceState{ID: source.ID, Status: StatusReady})
				return nil
			}); err != nil {
				t.Errorf("update %d: %v", i, err)
			}
		}()
	}
	wg.Wait()
	cfg, err := store.LoadConfig()
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if len(cfg.Sources) != n {
		t.Fatalf("sources len = %d, want %d", len(cfg.Sources), n)
	}
	st, err := store.LoadState()
	if err != nil {
		t.Fatalf("load state: %v", err)
	}
	if len(st.Sources) != n {
		t.Fatalf("states len = %d, want %d", len(st.Sources), n)
	}
}
