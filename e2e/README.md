# M20 E2E 框架

`harness.NewScenario` 创建隔离的 HOME、Pi 目录、Teams 凭据和 fake Graph。传入
`Options.Binary` 可运行容器中已构建的 pih，也可通过 `Options.Factory` 注入 SUT。
`Options.Model` 接收由场景管理的 fake 模型服务。用 `RunCLI` 执行用户命令，
用 `TrackHistory` 登记 JSONL 前缀，用 `ExpectOrder` 登记有序的场景标记。

`fakegraph.New` 提供 Teams chat、消息、分页、登录刷新、附件、上传和 Workflow。
`AddFault` 可注入 429、延迟、接受后失联和接受前断开。
`RevokeAccessToken` 可触发刷新。`Options.Now` 控制模型时间戳与预览滞后。

`fakemodel.New` 在 loopback 上按 FIFO 消费 `Reply`。把 `Server.URL()`
用作模型的 `baseUrl`，API 类型可选 `openai-completions` 或 `openai-responses`。
`Text`、`ToolCall`、`Delay`、`StreamError` 是有序的流步骤。
用 `Reply.Status` 返回 HTTP 错误，可通过 `RetryAfter` 指定 429 的等待秒数。
把 `NewBarrier()` 加入步骤，探针用 `Wait(ctx)` 等待到达，从另一侧调用
`Release()`。客户端取消会结束暂停。用 `WaitRequest(ctx, n)` 检查第 n 次请求。

`testseam.Load(os.LookupEnv)` 读取 `PIH_TEST_ONLY_SEAM`。启动端须返回解析错误。
`endpoint` 必须是带端口的明文 loopback URL。`Client` 保留请求内容并附带原始
主机、协议和实例标签。`FastInterval`、`Override` 和 `Hostname` 供启动端映射到
现有的轮询配置、等待时间和主机身份。

每个场景在清理时检查重复投递、顺序、空闲 Graph 写入、速率、重试、追平提醒、
进程、CPU 和本地历史，并对照场景 golden。每项豁免需要理由。真实进程场景在
一次性容器内运行。fake 服务只在 loopback 监听，请求日志与 fixture 有容量上限。

```sh
go test -race -count=1 ./e2e/... ./internal/testseam/...
PIH_CXP_BASELINE_REPO=/home/baka/project/codex-helper go test -race -count=1 -v ./e2e/diff -run '^TestFrozenBaseline$'
./scripts/check.sh
```

```sh
go run ./e2e/diff/cmd/goldendiff \
  -baseline internal/e2e/scenarios/turns/testdata/R-6.golden path/to/pih.golden
```

`goldendiff` 从本地 cxp 的 `origin/main` 读取基准，先验证 `baseline/MANIFEST`
中的 SHA-256，再比较字节内容。允许替换取自 `baseline/REPLACEMENTS.md`，
易变值沿用 cxp 归一化。CLI 退出码为 0（匹配）、1（差异）或 2（输入错误）。

提供行为目录和场景源码后，可运行 strict 覆盖检查。

```sh
PIH_CATALOG_FILE=path/to/catalog.md PIH_CATALOG_SCENARIOS=path/to/scenarios \
  go test -race -count=1 ./e2e/catalog -args -strict
```
