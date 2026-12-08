M09 修正（owner 验收意见）。
1. pi 1.8 适配层（`node/pih-host/src/pi-tui.ts`、`node/pih-control/src/pi-input.ts`）缺少成员时**降级，不要抛错**：固定全屏失效时允许 regular，并通过宿主状态上报"fullscreen-pin unavailable"；续跑失效时保留队列，等待下一次输入，并上报"continuation unavailable"。为两种降级各写一个测试（用缺少成员的假对象）。
2. 测试默认值：`PIH_PI_ENTRY`、`PIH_PI_CLI` 未设置时，默认使用 `~/.local/share/pih-dev/pi-1.8.0/lib/node_modules/@earendil-works/pi-coding-agent/dist/{index,cli}.js`；`PIH_FAKE_MODEL` 未设置时自动 `go build`；没有 TMPDIR 时用 `mkdtemp(os.tmpdir())`。加一个 `node/pih-host/test/run.sh` 一键跑全部测试。
3. 新增 `node/pih-host/test/compat.test.ts`：只检查 pi 适配层依赖的每个成员是否存在、签名是否兼容，供每晚用最新 pi 运行。
4. 删除 `node/pih-host/testdata/cxp/turn_commands_test.go`（它依赖 cxp 的包，会让 `go test` 在显式路径下失败）；改为在 README 里注明 cxp 源路径和 commit。
