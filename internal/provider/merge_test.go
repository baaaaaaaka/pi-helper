package provider

import (
	"encoding/json"
	"testing"
)

func object(t *testing.T, raw string) fields {
	t.Helper()
	var v fields
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestThreeWayFieldOwnership(t *testing.T) {
	initial := object(t, `{"baseUrl":"https://old.example", "models":[{"id":"a","name":"A","maxTokens":4},{"id":"b","name":"B"}]}`)
	user := object(t, `{"baseUrl":"https://user.example", "models":[{"id":"a","name":"My A","maxTokens":4},{"id":"b","name":"My B"},{"id":"user","name":"User"}]}`)
	next := object(t, `{"baseUrl":"https://new.example", "models":[{"id":"a","name":"New A","maxTokens":8},{"id":"c","name":"C"}]}`)
	want := object(t, `{"baseUrl":"https://user.example","models":[{"id":"a","name":"My A","maxTokens":8},{"id":"b","name":"My B"},{"id":"user","name":"User"},{"id":"c","name":"C"}]}`)
	_, baseline, err := mergeProvider(nil, nil, initial)
	if err != nil {
		t.Fatal(err)
	}
	got, baseline, err := mergeProvider(user, baseline, next)
	if err != nil {
		t.Fatal(err)
	}
	if !sameFields(got, want) {
		t.Fatalf("got %s; want %s", got["models"], want["models"])
	}
	delete(got, "baseUrl")
	got, _, err = mergeProvider(got, baseline, next)
	if err != nil || got["baseUrl"] != nil {
		t.Fatalf("user's deletion changed: %s %v", got["baseUrl"], err)
	}
}

func TestModelDeletionAndUserFieldDeletion(t *testing.T) {
	initial := object(t, `{"models":[{"id":"a","name":"A"},{"id":"b","name":"B","headers":{"X-Keep":"x"}}]}`)
	user := object(t, `{"models":[{"id":"b","name":"B","headers":{"X-Keep":"x"}}]}`)
	update := object(t, `{"models":[{"id":"a","name":"New A","maxTokens":4},{"id":"b","name":"B","headers":{"X-Keep":"x","X-New":"y"}}]}`)
	_, base, err := mergeProvider(nil, nil, initial)
	if err != nil {
		t.Fatal(err)
	}
	got, _, err := mergeProvider(user, base, update)
	if err != nil {
		t.Fatal(err)
	}
	want := object(t, `{"models":[{"id":"b","name":"B","headers":{"X-Keep":"x","X-New":"y"}}]}`)
	if !sameFields(got, want) {
		t.Fatalf("deleted model restored: %s", got["models"])
	}
}
