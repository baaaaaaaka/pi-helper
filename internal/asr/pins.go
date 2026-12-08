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
	runtimeRev = "r2"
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
	"linux/amd64":   runtimeAsset("linux-x64", FormatTarGz, "7bd8053fcc6a89982cd36192cf8340658a464b7009b56efb9379bbacc6f03e01", 9625488),
	"linux/arm64":   runtimeAsset("linux-arm64", FormatTarGz, "3975a5304535afe287c73b2078fca054256d4c5b65676bc6966802989477c24d", 4747515),
	"darwin/arm64":  runtimeAsset("macos-arm64", FormatTarGz, "b18fe93902f255c39a7048a2200d8b8667c5069008a3ae0f46ee9b2eaeef3bdd", 11487379),
	"darwin/amd64":  runtimeAsset("macos-x64", FormatTarGz, "ade261381e68d171b0c447f626ce60d108c9c4e103307df2a8cdb37df8ed660b", 17362102),
	"windows/amd64": runtimeAsset("win-x64", FormatTarGz, "e9485fd7cce2229af94e3d7bf8d07e75fdefd6266381eff5cb3a66d2ef55ca24", 28448955),
	"windows/arm64": runtimeAsset("win-arm64", FormatTarGz, "7038a045770136976f2bbe2be33b7adaa5aadf99170c68eaee083b4aba63b500", 5165736),
}

// ffmpegPins are our audio-only LGPL ffmpeg builds (one static binary per
// platform), from the same release and workflow as the runtimes.
var ffmpegPins = map[string]Asset{
	"linux/amd64":   ffmpegAsset("linux-x64", "d51f4b1cb1c88624f4fd512c916c993d8e69323ff53c324c3ecc1058c43ff7e9", 1225073),
	"linux/arm64":   ffmpegAsset("linux-arm64", "6ad6a5b6422810ddd81c3d35a2e32020eb5ca4db1d259d5385a5b82412134277", 1245426),
	"darwin/arm64":  ffmpegAsset("macos-arm64", "86d84cb9fe5e03f9ff5b438f15b02c7a0a94d9899aa090c62157f66a42580ca0", 1195880),
	"darwin/amd64":  ffmpegAsset("macos-x64", "34df39a1afd128875b2e69eedafc99c1c533633b229f0f62165ad403047024ea", 1224151),
	"windows/amd64": ffmpegAsset("win-x64", "845be094615cd1d69ba3d7424177189d1c95057a0d8cb9c29f22b89711f8f441", 1304051),
	"windows/arm64": ffmpegAsset("win-arm64", "2efe013513bdb20ace0c0c5245c5645ed422f0bd742c98f6c0dd397dbd8f877d", 1178415),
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
