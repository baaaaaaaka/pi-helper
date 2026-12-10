# ASR

M14 converts local voice and video attachments into text. It never changes
the source file. It uses ffmpeg to decode audio and llama-server to transcribe
16 kHz mono WAV segments with the Qwen3-ASR model.

- `New` selects the configured command or the managed backend.
- `NewManaged` takes the ASR cache root, an optional pinned manifest or local
  binary and model paths, and the HTTP client selected by pih's proxy stack.
- `Transcriber.Transcribe` returns a transcript or a stable `Kind`. Call
  `Close` to cancel setup, shut down llama-server and release the assets.
- `PromptWithTranscripts` and `StripTranscripts` preserve the cxp prompt format.

Managed setup shares one run per backend. The first network fetch reports
`EventPreparing` at most once per input path per setup. Its byte count is an
estimate. A caller can receive `KindPreparing` while setup continues.
M13 checks pinned bytes, resumes downloads and atomically publishes assets.
The backend holds the asset references while it can use their paths.
The pinned llama-server and ffmpeg are probed before downloading the models.
On Windows, the process launcher uses extended executable paths so the
loader can find app-local DLLs in the content-addressed cache.
It starts each process suspended and resumes it after it joins its Job Object.
External commands that exceed the transcript output limit return an error.
The stderr capture consumes every write and retains the last 16 KiB.
After an external command exits, inherited pipes have a bounded drain time.

The server uses a private key and binds to IPv4 loopback. The managed
backend serializes requests, caps inference at four threads, uses CPU on
Linux and unloads after 30 idle minutes. Typed SQLite records identify
local servers by process identity so cleanup can leave other hosts alone.
A stop timeout retains the server handle for the next cleanup attempt.

Run the offline checks with fake executables and loopback asset servers.

```sh
GOPROXY=off GOSUMDB=off go test -race -count=1 ./internal/asr/...
GOPROXY=off GOSUMDB=off go test -race -count=1 ./internal/assets/...
```

For a native Windows speech test, set ASR_REAL_DIR to the directory with
the runtime and ffmpeg archives, the two pinned GGUF files and the voice
samples. Set ASR_REAL_PUBLISHED=0 and run
`go test ./internal/asr -run '^TestRealModel$' -count=1 -v`.

The `llama-asr-assets` workflow builds, verifies and can publish six platform
archives. Nightly jobs use the published pins and real speech in five media
formats. The initial `llama-asr-b9437-r1` pins refer to the exact cxp bytes.
Publish those bytes in pi-helper, or publish a new revision from the
workflow and apply its generated pins before switching the default release.

The offline tests build small native fixture binaries with the Go toolchain.
Setup deadline and idle-unload tests use a manual clock. Event barriers
hold downloads and synchronize process exit.
