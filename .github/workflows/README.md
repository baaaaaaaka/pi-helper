# M27 工作流

- `ci.yml` 在 Linux、macOS、Windows 运行静态检查和 Go race 测试。
  Linux 运行完整 Node/Pi 合同、离线场景、终端矩阵、安装旅程和短性能测试。
  macOS 和 Windows 运行可移植的 Node 测试及 Pi 适配器合同。
- `nightly-pi-compat.yml` 用 npm `latest` 运行适配器与核心合同。
  同一版本失败时复用已有的开放 issue，用户可以继续升级 Pi。
- `release.yml` 在 CI 通过后打包。稳定标签为 `vX.Y.Z`，
  候选标签为 `vX.Y.Z-rc.N`。在 annotated tag 的独立一行写
  `pih-auto-update-p0` 或 `pih-auto-update-p1` 选择优先级，默认 `p2`。
  发布包含六个平台的二进制、Node 运行时源码、安装器和 `checksums.txt`。
  现有安装器和自更新支持 Linux amd64、macOS amd64/arm64、Windows amd64。
- `llama-asr-assets.yml` 手动构建并验证六平台 ASR 资产。验证通过后可用 `publish` 发布独立的 `llama-asr-*` 标签和 `SHA256SUMS`。

## 本地验证

```sh
actionlint .github/workflows/{ci,nightly-pi-compat,release,llama-asr-assets}.yml
python3 -B .github/workflows/test_release_update_index.py
./scripts/check.sh
go test -race -count=1 -p 1 ./...
go test -race -short -count=1 ./e2e/perf/...
```

已有 `golang:1.25.11-bookworm` 镜像和 Node 22 时，可在一次性禁网
容器中测试已安装的 Pi。参数分别为测试组、可写目录和 npm 全局前缀。

```sh
bash .github/workflows/run-pi-contracts.sh all "$scratch" "$pi_prefix"
bash .github/workflows/run-pi-contracts.sh compat "$scratch" "$pi_prefix"
```

Linux 端到端入口为 `scripts/e2e-container.sh`、`bash e2e/terminal/run.sh`
和 `e2e/install/container.sh`。每项使用独立的 scratch 目录。
`build-release.sh <tag> <empty-output-dir>` 从标签所在的干净 checkout 打包，
并验证每个二进制内嵌的版本。该脚本适用于无网络的本地打包验证。

## P1 原生平台验收

P1 负责原生 CI 兼容性。入口是 `ci.yml` 的 `native` 任务。Node 版本由
`setup-node` 固定，公式测试从 `PIH_TEST_NODE` 或 `PATH` 取得可执行文件。
Pi 合同使用 `PIH_PI_ENTRY` 和可选的 `PIH_PI_CLI`，Linux 离线容器通过
`PIH_DEV_ASSETS` 接收资产目录。

会话检查点仍以规范化文件路径和持久化证明校验。快照读者可在发布时
继续读取旧文件。外部 ASR FIFO 和 Unix 权限测试通过构建约束隔离。
真实进程场景使用一次性容器。离线交叉检查和索引构建测量可用以下命令。

```sh
CGO_ENABLED=0 GOOS=windows go vet ./...
CGO_ENABLED=0 GOOS=darwin go vet ./...
go test -run '^$' -bench '^BenchmarkPendingIndexBuildAndSize$' -benchtime=1x -benchmem ./internal/core/store
```

## 原生 CI 回归检查

macOS Intel 的 Go race 测试最多并行两个包，每包并行四个测试，包超时 20 分钟。
macOS ARM64 ASR 在 macOS 26 构建和验证。Windows x64 用预装 Clang 20.1.8 和 MSVC 14.44，随包提供 CRT。构建限时为 Linux 15 分钟、macOS 和 Windows 30 分钟，样本生成限 5 分钟。
POSIX 安装测试按真实安装目录核对提示和 PATH。Node 以文件 URL 导入 Pi 入口，以文件路径启动 CLI。
用离线合同和 `go test -race -count=1 ./internal/proxy/... ./e2e/install/...` 验证。用 `bash -n` 检查 `internal/asr/ci/*.sh`。
