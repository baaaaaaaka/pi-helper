package teams

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFontSQLiteReadOnly(t *testing.T) {
	dir := t.TempDir()
	if err := writeFontMarker(dir, fontMarker{Kind: fontMarkerKind, ID: "中文", Version: "1", Filename: "font.otf", Size: 9007199254740993, SHA256: "literal", Installed: "2026-11-10T01:02:03.123456789Z"}); err != nil {
		t.Fatal(err)
	}
	m, err := readFontMarker(dir)
	if err != nil || m.ID != "中文" || m.Size != 9007199254740993 || m.Installed != "2026-11-10T01:02:03.123456789Z" {
		t.Fatalf("font %#v/%v", m, err)
	}
	path := filepath.Join(dir, fontDatabaseName)
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	for range 10 {
		if _, err = readFontMarker(dir); err != nil {
			t.Fatal("native read", err)
		}
	}
	after, err := os.Stat(path)
	if err != nil || !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("font query wrote")
	}
	if err = os.WriteFile(path, []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = readFontMarker(dir); err == nil {
		t.Fatal("corrupt native accepted")
	}
}
