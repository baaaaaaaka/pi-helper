# M25c 端到端场景

本模块用生产 CLI 启动 pihd，连接真实 Pi、fake model 和 fake Graph。
每个场景使用独立的 HOME、SQLite、Pi 设置和运行时目录。测试等待
消息、Graph 请求和模型流事件。M20 检查进程、消息和预算不变量。

`newScenario` 接入 M20。参数指定冻结 cxp 的场景目录和 ID。
`Guarantees` 中的 `UX:<条目>` 关联 UX-DIFF。strict 模式检查 UX
编号、附录 A 和适用的冻结场景，拒绝未知 ID 和重复登记。其他模块
已经覆盖的 UX 行为在 `ux_integration_test.go` 关联到源场景。

差分先校验冻结 SHA-256，再应用批准的完整行修改和既有字面替换。
差分排除 cxp app-server 调用诊断段。测试单独核对 fake model
的请求次数、API 路径和关键参数。批准项及撤销的场景登记见
[APPROVED-DIFFS.md](../baseline/APPROVED-DIFFS.md)。

## 测试

在宿主机运行差分与登记检查。设置本地 cxp 路径以校验冻结样本。

```sh
export PIH_CXP_BASELINE_REPO=/home/baka/project/codex-helper
go test -race -count=1 ./e2e/scenarios/... ./e2e/diff/...
PIH_CATALOG_STRICT=1 go test -race -count=1 -v ./e2e/scenarios/... \
  -run '^(TestUXCatalog|TestFrozenScenarioInventory)$'
```

真实进程场景使用一次性 Docker 或 Podman 容器。用 `--network none`
并只读挂载 pih 和 cxp 仓库、Go 依赖和已安装的 Node/Pi。设置
`GOPROXY=off`、`GOSUMDB=off`，将 `GOCACHE` 指向容器内可写目录。

```sh
go build -buildvcs=false -o /scratch/bin/pih ./cmd/pih
export PIH_SCENARIO_CONTAINER=1
export PIH_SCENARIO_BINARY=/scratch/bin/pih
export PIH_CXP_BASELINE_REPO=/cxp
export PIH_HOST_ENTRY=/repo/node/pih-host/src/main.ts
export PIH_PI_ENTRY=/absolute/path/to/pi-coding-agent/dist/index.js
PIH_SCENARIO_CPU_SCALE=$(node ./e2e/harness/calibrate.mjs)
export PIH_SCENARIO_CPU_SCALE
go test -race -count=1 -timeout=30m -parallel=4 -v ./e2e/scenarios/...
```

使用 `./scripts/e2e-container.sh` 可自动校准并预热共享的 Node 编译缓存。
校准和冷热场景的运行方法见 [harness README](../harness/README.md)。

每个场景有独立预算。接管夹具使用共享 SQLite 和 Teams lease，并按
Graph 调用来源判断接管。入口恢复夹具在 daemon 停止时写入原生 SQLite，
重启后核对历史消息 ID、检查点和监督器版本。

场景结果和失败定位见 [PORT-STATUS.md](PORT-STATUS.md)。

## H1 回归

H1 验证接管与停用、Graph 权限、默认模型、Skills、崩溃恢复、Pi 镜像、
第三方对话、文件上传和外部 ASR。Teams 所有权和 Pi 写权分别验证。
第三方对话只发送通用提醒。语音测试核对原消息、转写、回执和模型调用。

使用 `./scripts/e2e-container.sh /tmp/pih-research/H1/run -run '<测试名正则>' -v`
运行 H1 场景。Go 包测试仍用 `go test -race -count=1`。

## H3 场景验收

分组清单为 `/tmp/pih-research/e2e-run1-group3.txt`。使用场景名限制运行范围，工作目录放在 `/tmp/pih-research/H3/`。

```sh
tests=$(awk '/^Test/{print}' /tmp/pih-research/e2e-run1-group3.txt | paste -sd '|')
./scripts/e2e-container.sh /tmp/pih-research/H3 -run "^($tests)$" -v
```

断言分别核对模型请求、Graph 消息和冻结 transcript。历史发布按记录计数，导入标题单独核对。
启动扫描按批优先处理近期会话，用 `go test -run '^$' -bench PrioritizeRecentPiSessions -benchmem ./internal/core/engine` 测量排序开销。

## H4

场景检查 fork 历史、容量恢复、聊天重建、附件、统计、标签和接管。
容量恢复按 Pi 是否已写入原请求断言。崩溃用例等待 Graph 接受事件或
SQLite 提交。恢复后仍检查投递次数和原消息引用。
H4 清单在 /tmp/pih-research/e2e-run1-group4.txt。离线复跑命令如下。

```sh
cases=$(awk '/^Test/ {print}' /tmp/pih-research/e2e-run1-group4.txt | paste -sd'|')
./scripts/e2e-container.sh /tmp/pih-research/H4/run -run "^($cases)$" -v -parallel 3 -timeout 8m
```
