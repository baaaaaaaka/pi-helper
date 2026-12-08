package provider

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

func fixture(t testing.TB) Manifest {
	t.Helper()
	data, err := os.ReadFile("testdata/package.json")
	if err != nil {
		t.Fatal(err)
	}
	m, err := Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestManifestRejectsInvalidInput(t *testing.T) {
	data, err := os.ReadFile("testdata/package.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, pair := range [][2]string{
		{`"version": "1"`, `"version": "1", "unexpected": 1`},
		{`"name": "fake-key"`, `"name": "fake-key;bad"`},
		{"https://model.example/api", "https://model.example@other.example/api"},
		{`"reasoning": true`, `"reasoning": false`},
		{`"X-Test": "fake"`, `"Host": "!anything"`},
	} {
		bad := strings.Replace(string(data), pair[0], pair[1], 1)
		if bad == string(data) {
			t.Fatal(pair)
		}
		if _, err := Decode(strings.NewReader(bad)); err == nil {
			t.Fatalf("accepted %s", pair[1])
		}
	}
}
