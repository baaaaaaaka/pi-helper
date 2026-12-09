package assets

import (
	"archive/zip"
	"bytes"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestUpgradeRC3UsesPublishedAssetOffline(t *testing.T) {
	var raw bytes.Buffer
	zipper := zip.NewWriter(&raw)
	entry, err := zipper.Create("release/program")
	checkUpgradeAsset(t, err)
	const payload = "rc.3 installed program"
	_, err = entry.Write([]byte(payload))
	checkUpgradeAsset(t, err)
	checkUpgradeAsset(t, zipper.Close())
	asset := downloadAsset("https://unused.invalid/program.zip", raw.Bytes())
	asset.Format = FormatZip
	root := t.TempDir()
	published := filepath.Join(root, "objects", asset.ID())
	extracted := filepath.Join(published, "files")
	checkUpgradeAsset(t, os.MkdirAll(extracted, 0700))
	checkUpgradeAsset(t, os.WriteFile(filepath.Join(published, "payload"), raw.Bytes(), 0600))
	checkUpgradeAsset(t, os.WriteFile(filepath.Join(extracted, "program"), []byte(payload), 0600))

	ref, err := New(root, offlineUpgradeClient{}).Acquire(t.Context(), asset)
	checkUpgradeAsset(t, err)
	defer func() { checkUpgradeAsset(t, ref.Close()) }()
	got, err := os.ReadFile(filepath.Join(ref.Path, "program"))
	checkUpgradeAsset(t, err)
	if ref.Path != extracted || string(got) != payload {
		t.Fatalf("did not reuse the rc.3 extraction: %s", ref.Path)
	}
}

func checkUpgradeAsset(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

type offlineUpgradeClient struct{}

func (offlineUpgradeClient) Do(*http.Request) (*http.Response, error) {
	return nil, errors.New("published asset should not download")
}
