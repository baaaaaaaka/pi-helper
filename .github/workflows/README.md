# CI 与发布

- `ci.yml` 在 Linux、macOS、Windows 各运行四个 Go race job。`engine`、`store` 和
  `asr` 各含其子包。`rest` 包含其余包，并校验四片合计与本平台的 `go list ./...`
  完全一致。静态检查各平台运行一次。macOS 和 Windows 另跑可移植 Node/Pi 合同。
- `linux-offline.yml` 供 CI 的离线 job 共用。场景测试按顶层测试名的 SHA-256
  固定分为 `0`、`1`、`2`。新增测试名会自动入片，片 `2` 额外运行一次冷缓存对照。
  安装旅程、终端矩阵、Node/Pi 合同和短性能套件分别与场景并行。
- `nightly-pi-compat.yml` 用 npm `latest` 运行适配器与核心合同。
  同一版本失败时复用已有的开放 issue，用户可以继续升级 Pi。
- `release.yml` 查询标签指向的提交。该提交在 `ci.yml` 中有已完成且成功的
  `push` 或 `workflow_dispatch` 记录时才打包。稳定标签为 `vX.Y.Z`，
  候选标签为 `vX.Y.Z-rc.N`。在 annotated tag 的独立一行写
  `pih-auto-update-p0` 或 `pih-auto-update-p1` 选择优先级，默认 `p2`。
  发布包含六个平台的二进制、Node 运行时源码、安装器和 `checksums.txt`。
  现有安装器和自更新支持 Linux amd64、macOS amd64/arm64、Windows amd64。
- `llama-asr-assets.yml` 手动构建并验证六平台 ASR 资产。验证通过后可用 `publish` 发布独立的 `llama-asr-*` 标签和 `SHA256SUMS`。

## 本地验证

```sh
actionlint .github/workflows/*.yml
python3 -B .github/workflows/test_ci_shards.py
python3 -B .github/workflows/test_release_ci.py
python3 -B .github/workflows/test_release_update_index.py
./scripts/check.sh
bash scripts/ci-race.sh --check
bash scripts/ci-race.sh engine --plan
for shard in engine store asr rest; do bash scripts/ci-race.sh "$shard"; done
go test -race -short -count=1 ./e2e/perf/...
```

已有 `golang:1.25.11-bookworm` 镜像和 Node 22 时，可在一次性禁网
容器中测试已安装的 Pi。参数分别为测试组、可写目录和 npm 全局前缀。

```sh
bash .github/workflows/run-pi-contracts.sh all "$scratch" "$pi_prefix"
bash .github/workflows/run-pi-contracts.sh compat "$scratch" "$pi_prefix"
./scripts/e2e-container.sh "$scratch" --shard 0 -timeout=30m -parallel=4
./scripts/e2e-container.sh "$scratch" -run '^TestR01_R02_R03_AnswerExactlyOnce$'
```

Linux 端到端入口为 `scripts/e2e-container.sh`、`bash e2e/terminal/run.sh`
和 `e2e/install/container.sh`。每项使用独立的 scratch 目录。
`build-release.sh <tag> <empty-output-dir>` 从标签所在的干净 checkout 打包，
并验证每个二进制内嵌的版本。该脚本适用于无网络的本地打包验证。

原生 CI 的 Node 版本由 `setup-node` 固定。公式测试从 `PIH_TEST_NODE` 或 `PATH`
取得可执行文件。Pi 合同使用 `PIH_PI_ENTRY` 和可选的 `PIH_PI_CLI`。Linux 离线容器通过
`PIH_DEV_ASSETS` 接收资产目录。
macOS Intel 每个分片最多并行两个包，每包并行四个测试。Windows 每包
并行两个测试。Go race 包超时为 20 分钟。

```sh
CGO_ENABLED=0 GOOS=windows go vet ./...
CGO_ENABLED=0 GOOS=darwin go vet ./...
go test -run '^$' -bench '^BenchmarkPendingIndexBuildAndSize$' -benchtime=1x -benchmem ./internal/core/store
```

macOS ARM64 ASR 在 macOS 26 构建和验证。Windows x64 用预装 Clang 20.1.8 和 MSVC 14.44，随包提供 CRT。构建限时为 Linux 15 分钟、macOS 和 Windows 30 分钟，样本生成限 5 分钟。
