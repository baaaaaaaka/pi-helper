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
- ASR 采用独立的 `llama-asr-*` 标签和 `SHA256SUMS`，模型与运行时由 ASR 管理。

## 本地验证

```sh
actionlint .github/workflows/{ci,nightly-pi-compat,release}.yml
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
