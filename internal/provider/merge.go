package provider

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
)

type fields map[string]json.RawMessage

type fieldPath struct{ model, field string }

const userField = "user"

type ownership map[fieldPath]string

func valueDigest(value json.RawMessage) string {
	var generic any
	decoder := json.NewDecoder(bytes.NewReader(value))
	decoder.UseNumber()
	if decoder.Decode(&generic) == nil {
		if canonical, err := json.Marshal(generic); err == nil {
			return digest(canonical)
		}
	}
	return digest(value)
}

func digest(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func sameFields(a, b fields) bool {
	return maps.EqualFunc(a, b, func(x, y json.RawMessage) bool { return bytes.Equal(x, y) || valueDigest(x) == valueDigest(y) })
}

func mergeProvider(current fields, previous ownership, proposed fields) (fields, ownership, error) {
	if current == nil && len(previous) != 0 {
		next := make(ownership, len(previous))
		for path := range previous {
			next[path] = userField
		}
		return nil, next, nil
	}
	oldModels, err := parseModels(current["models"])
	if err != nil {
		return nil, nil, err
	}
	newModels, err := parseModels(proposed["models"])
	if err != nil {
		return nil, nil, err
	}
	next := make(ownership)
	out := mergeFields("", current, previous, proposed, next)
	models := mergeModels(oldModels, newModels, previous, next)
	if len(models) > maxModels {
		return nil, nil, errors.New("merged model count exceeds limit")
	}
	out["models"], err = json.Marshal(models)
	return out, next, err
}

func mergeFields(id string, current fields, previous ownership, proposed fields, next ownership) fields {
	out := make(fields, len(current)+len(proposed))
	maps.Copy(out, current)
	for name, incoming := range proposed {
		if id == "" && name == "models" {
			continue
		}
		path := fieldPath{id, name}
		existing, exists := current[name]
		if owns(previous[path], existing, exists) {
			out[name] = incoming
			next[path] = valueDigest(incoming)
		} else {
			next[path] = userField
		}
	}
	for name, existing := range current {
		path := fieldPath{id, name}
		if _, offered := proposed[name]; !offered && previous[path] == valueDigest(existing) {
			delete(out, name)
		}
	}
	return out
}

func owns(previous string, existing json.RawMessage, exists bool) bool {
	if !exists {
		return previous == ""
	}
	return previous != "" && previous == valueDigest(existing)
}

type modelEntry struct {
	id     string
	fields fields
}

func parseModels(raw json.RawMessage) ([]modelEntry, error) {
	if raw == nil {
		return nil, nil
	}
	var list []fields
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, err
	}
	if list == nil || len(list) > maxModels {
		return nil, errors.New("invalid models array")
	}
	entries := make([]modelEntry, 0, len(list))
	seen := make(map[string]bool, len(list))
	for _, model := range list {
		var id string
		if err := json.Unmarshal(model["id"], &id); err != nil || id == "" || seen[id] || len(model) > maxFields {
			return nil, fmt.Errorf("invalid or duplicate local model id %q", id)
		}
		seen[id] = true
		entries = append(entries, modelEntry{id, model})
	}
	return entries, nil
}

func mergeModels(current, proposed []modelEntry, previous, next ownership) []fields {
	out := make([]fields, 0, len(current)+len(proposed))
	incoming := make(map[string]fields, len(proposed))
	for _, m := range proposed {
		incoming[m.id] = m.fields
	}
	for _, m := range current {
		fresh, exists := incoming[m.id]
		delete(incoming, m.id)
		if exists {
			out = append(out, mergeFields(m.id, m.fields, previous, fresh, next))
		} else if !unchangedModel(previous, m) {
			out = append(out, m.fields)
		}
	}
	for _, m := range proposed {
		if _, exists := incoming[m.id]; !exists {
			continue
		}
		// The id field records model-level deletion by the user.
		if previous[fieldPath{m.id, "id"}] != "" {
			next[fieldPath{m.id, "id"}] = userField
		} else {
			out = append(out, mergeFields(m.id, nil, previous, m.fields, next))
		}
	}
	return out
}

func unchangedModel(previous ownership, m modelEntry) bool {
	for name, value := range m.fields {
		if previous[fieldPath{m.id, name}] != valueDigest(value) {
			return false
		}
	}
	// A field the user removed is also an edit.
	for _, name := range piModelFields() {
		if _, present := m.fields[name]; !present && previous[fieldPath{m.id, name}] != "" {
			return false
		}
	}
	return true
}

func piModelFields() []string {
	return []string{"id", "name", "baseUrl", "api", "reasoning", "thinkingLevelMap", "contextWindow", "maxTokens", "input", "cost", "headers", "compat"}
}

func (m Manifest) piFields() (fields, error) {
	raw, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	var all fields
	if err := json.Unmarshal(raw, &all); err != nil {
		return nil, err
	}
	out := make(fields)
	for _, name := range []string{"name", "api", "baseUrl", "authHeader", "headers", "compat", "models"} {
		if value, ok := all[name]; ok {
			out[name] = value
		}
	}
	out["apiKey"], err = json.Marshal("!pih secret get " + m.Secret.Name)
	if err != nil {
		return nil, err
	}
	entries, err := parseModels(out["models"])
	if err != nil {
		return nil, err
	}
	models := make([]fields, 0, len(entries))
	keys := piModelFields()
	for _, entry := range entries {
		maps.DeleteFunc(entry.fields, func(key string, _ json.RawMessage) bool { return !slices.Contains(keys, key) })
		models = append(models, entry.fields)
	}
	out["models"], err = json.Marshal(models)
	return out, err
}
