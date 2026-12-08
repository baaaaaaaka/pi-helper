package asr

import (
	"fmt"
)

// Archive formats of an Asset.
const (
	FormatTarGz = "tar.gz" // runtime archive (all platforms); one top-level directory, stripped on extract
	FormatFile  = "file"   // a single file, stored under its Name
)

// Asset is one pinned download. An empty SHA256 means "not published yet".
type Asset struct {
	Name    string
	URL     string
	Mirrors []string // tried in order when URL fails; the same pinned bytes
	SHA256  string
	Size    int64
	Format  string
}

// urls is URL followed by the mirrors.
func (a Asset) urls() []string { return append([]string{a.URL}, a.Mirrors...) }

// Manifest is everything the managed backend installs on one platform.
type Manifest struct {
	ModelID string
	Runtime Asset // llama-server and its libraries
	Model   Asset
	MMProj  Asset
	FFmpeg  Asset // zero: use a system ffmpeg found on PATH
}

const (
	// LlamaTag is the llama.cpp release our runtime assets are built from
	// (internal/asr/ci/build-llama-asr.sh, .github/workflows/llama-asr-assets.yml).
	LlamaTag   = "b9437"
	runtimeRev = "r1"
	// AssetRelease is the GitHub release that holds every voice asset: the
	// runtimes, the audio-only ffmpeg builds and a copy of the model.
	AssetRelease = "llama-asr-" + LlamaTag + "-" + runtimeRev
	runtimeBase  = "https://github.com/baaaaaaaka/pi-helper/releases/download/" + AssetRelease + "/"
	// FFmpegTag is the FFmpeg release of the audio-only LGPL ffmpeg builds
	// (internal/asr/ci/build-ffmpeg-audio.sh).
	FFmpegTag    = "n7.1.5"
	modelRepo    = "ggml-org/Qwen3-ASR-0.6B-GGUF"
	modelRev     = "928ab958557df9aa2ef1c93e0e83c7ad0933fae2"
	modelBaseURL = "https://huggingface.co/" + modelRepo + "/resolve/" + modelRev + "/"
)

// assetPlatforms names each supported GOOS/GOARCH in asset file names.
var assetPlatforms = map[string]string{
	"linux/amd64":   "linux-x64",
	"linux/arm64":   "linux-arm64",
	"darwin/arm64":  "macos-arm64",
	"darwin/amd64":  "macos-x64",
	"windows/amd64": "win-x64",
	"windows/arm64": "win-arm64",
}

// runtimePins are our own llama.cpp builds (one archive per platform with
// every CPU variant and, where available, the GPU backend), as published in
// AssetRelease by the llama-asr-assets workflow. A rebuild is published as a
// new asset_rev (runtimeRev), never over these bytes.
var runtimePins = map[string]Asset{
	"linux/amd64":   runtimeAsset("linux-x64", FormatTarGz, "486f9a80f80ad4fb8108ec1ab39fbe04420cba6d3eea99b4f318c2985cace35f", 9625479),
	"linux/arm64":   runtimeAsset("linux-arm64", FormatTarGz, "6ab6c27c1b3f75f51813dbfd15bbf999be17f909b80beb0401f87377bff2c07c", 4747528),
	"darwin/arm64":  runtimeAsset("macos-arm64", FormatTarGz, "6474b53d0b1ca71cb53aec453596799eac0a7f99876adc057e9322a44e90a671", 11487355),
	"darwin/amd64":  runtimeAsset("macos-x64", FormatTarGz, "2b19e13fefdf3b7fc8bc6d44b518cca9ad8e5501c2b122061a04dbcec76d11f7", 17362097),
	"windows/amd64": runtimeAsset("win-x64", FormatTarGz, "649c9a22f779274777b7aa4854738dbef872c9ad5c2c3c12a5238ee6c4d9189c", 28448955),
	"windows/arm64": runtimeAsset("win-arm64", FormatTarGz, "d8bdaeee4b915ccf0543d30be66504282208faf59056bdf638c6831d19831140", 5165740),
}

// ffmpegPins are our audio-only LGPL ffmpeg builds (one static binary per
// platform), from the same release and workflow as the runtimes.
var ffmpegPins = map[string]Asset{
	"linux/amd64":   ffmpegAsset("linux-x64", "f0c2a4a5f6b36354333c49905063c363c6ff1fc25e27c243b400a293b64d8fa2", 1225068),
	"linux/arm64":   ffmpegAsset("linux-arm64", "6121275cef77046c09b1062f09291effeab2f92a839cdaf086e7e390bb6398d9", 1245425),
	"darwin/arm64":  ffmpegAsset("macos-arm64", "4df7a9bdd41972c3bc9af7acdaccca872f7d2694b15f02b3082f39c68caf7dfa", 1195880),
	"darwin/amd64":  ffmpegAsset("macos-x64", "8ea8e7c57734955a9f88f3ed0c7939eed5444223e0892ecafa757c3fdae382a5", 1224150),
	"windows/amd64": ffmpegAsset("win-x64", "ea072f5d5145c5196115b2215e5a51e7cf8c6f00e8d899045ecfaaded3f04791", 1304051),
	"windows/arm64": ffmpegAsset("win-arm64", "f154f883906058e6eb350381f13d41e1a29d7add6f32f3eadcb1a89a0fa9f3ef", 1178420),
}

// DefaultManifest returns the pinned assets for goos/goarch.
func DefaultManifest(goos, goarch string) (Manifest, error) {
	key := goos + "/" + goarch
	rt, ok := runtimePins[key]
	if !ok {
		return Manifest{}, newError(KindUnsupported, "select runtime", fmt.Errorf("no managed voice runtime for %s", key), "")
	}
	if rt.SHA256 == "" {
		return Manifest{}, newError(KindUnsupported, "select runtime", fmt.Errorf("the managed voice runtime for %s is not published yet", key), "")
	}
	return Manifest{
		ModelID: "Qwen/Qwen3-ASR-0.6B",
		Runtime: rt,
		Model:   modelAsset("Qwen3-ASR-0.6B-Q8_0.gguf", "bca259818b50ca7c4c05e9bdb35a5dc04fa039653a6d6f3f0f331f96f6aa1971", 804749248),
		MMProj:  modelAsset("mmproj-Qwen3-ASR-0.6B-Q8_0.gguf", "41a342b5e4c514e968cb756de6cd1b7be39eff43c44c57a2ef5fc6522e36603d", 214392480),
		FFmpeg:  ffmpegPins[key],
	}, nil
}

// modelAsset is a model file: the copy in our release first, Hugging Face
// (where it was published) as the mirror. Both serve the same pinned bytes.
func modelAsset(name, sha string, size int64) Asset {
	return Asset{Name: name, URL: runtimeBase + name, Mirrors: []string{modelBaseURL + name}, SHA256: sha, Size: size, Format: FormatFile}
}

func ffmpegAsset(platform, sha string, size int64) Asset {
	name := "ffmpeg-audio-" + FFmpegTag + "-" + runtimeRev + "-" + platform + "." + FormatTarGz
	return Asset{Name: name, URL: runtimeBase + name, SHA256: sha, Size: size, Format: FormatTarGz}
}

func runtimeAsset(platform, format, sha string, size int64) Asset {
	name := "llama-asr-" + LlamaTag + "-" + runtimeRev + "-" + platform + "." + format
	return Asset{Name: name, URL: runtimeBase + name, SHA256: sha, Size: size, Format: format}
}
