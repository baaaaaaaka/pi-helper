# M25 端到端场景

本包用生产 CLI `pih daemon run` 启动 pihd，连接真实 Pi、fake model 和
fake Graph。每个场景使用独立的 HOME、SQLite、Pi 设置和运行时目录。
测试用 harness 的消息、Graph 请求和模型流屏障等待可见事件。

`newScenario` 接入 M20 地基，场景登记使用 cxp 的目录和 ID。
`Guarantees` 中的 `UX:<条目>` 关联 UX-DIFF。strict 模式检查全部 UX
编号、附录 A 项目和场景 golden 的登记，也拒绝未知 ID 和重复登记。
场景 teardown 检查 M20 全局不变量。最终通过状态以 Go 测试结果为准。

差分从本地 cxp 的 `origin/main` 读 frozen golden，核对 MANIFEST 的
SHA-256，再用 M20 进行字面差分。行为调整取自
`../baseline/APPROVED-DIFFS.md` 中带 UX 审批 ID 的完整行规则。
每条规则只作用于其 golden 的一个唯一文本块，内存中的预期文本用于比较。

## 测试

宿主机运行差分和登记检查。

```sh
go test -race -count=1 ./e2e/scenarios/...
PIH_CATALOG_STRICT=1 go test -race -count=1 -v ./e2e/scenarios/... \
  -run '^(TestUXCatalog|TestFrozenScenarioInventory)$'
```

真实进程场景须在一次性 Docker 或 Podman 容器中运行。用 `--network none`
并只读挂载 pih 和 cxp 仓库、Go 依赖和已安装的 Node/Pi。设置
`GOPROXY=off`、`GOSUMDB=off`，并将 `GOCACHE` 设为容器内可写目录。

```sh
go build -buildvcs=false -o /scratch/bin/pih ./cmd/pih
export PIH_SCENARIO_CONTAINER=1
export PIH_SCENARIO_BINARY=/scratch/bin/pih
export PIH_CXP_BASELINE_REPO=/cxp
export PIH_HOST_ENTRY=/repo/node/pih-host/src/main.ts
export PIH_PI_ENTRY=/absolute/path/to/pi-coding-agent/dist/index.js
go test -race -count=1 -parallel=4 -v ./e2e/scenarios/...
```

未移植项目、当前失败和已知原因见 [PORT-STATUS.md](PORT-STATUS.md)。
