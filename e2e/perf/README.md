# F6 性能验收

本包用 M21 fixture 和 Linux 进程树采样器验证性能预算。结果见 [REPORT.md](REPORT.md)。

## 接口

```sh
export GOPROXY=off GOTOOLCHAIN=local
go test -race -short -count=1 ./e2e/perf/...
go test -race -count=1 ./e2e/perf/...
go test -count=1 -p=1 -parallel=1 -v ./e2e/perf \
  -run '^(TestHistoryAtScale|TestTUIReplay)$' -args -history-budgets
go test -run '^$' -bench '^BenchmarkTeamsLongLine$' -benchmem ./e2e/perf
go test -run '^$' -bench '^BenchmarkQuietBindingsDispatch$' -benchmem ./internal/core/engine
go test -run '^$' -bench '^BenchmarkReceiveOverlapConversion$' -benchmem ./internal/channel/teams
go test -run '^$' -bench '^(BenchmarkHotSenderQueue|BenchmarkSendableLargeHeads)$' -benchmem ./internal/core/store
```

- 在一次性离线容器内设置 `PIH_PERF_CONTAINER=1`。PATH 包含本地 Node 22，并用
  `PIH_PI_ENTRY` 和 `PIH_HOST_ENTRY` 指定 Pi 入口及 pih-host 的 `src/main.ts`。
- 执行 `go test -v -count=1 -timeout=15m -run '^TestDaemonCPU$/^idle$' ./e2e/perf`。
  `^append$` 和 `^io$` 分别选择追加和写入计数。一起运行三项需 `-timeout=40m`。
- CPU 测量器需要读取 daemon 进程树的 `/proc/<pid>/io`。
  `io` 需要 strace 和容器内附加到测试 daemon 的 ptrace 权限，单独运行。
- `PIH_PERF_PROFILE_DIR` 用已有可写目录开始 60 秒诊断。daemon 在测试接缝开启时写 CPU profile。
  用 `go tool pprof -top -alloc_space <profile>.alloc` 查看累计分配。
  正式采样不设该变量。L-INDEX 需约 1 GiB，L-BIG 另需 10 GB。
- `PIH_PERF_GRAPH_DRAIN=full` 使用原始配额运行完整发送验收，设置 `-timeout=3h`。
  `smoke` 运行前 5 项。`scaled` 配合
  `PIH_TEST_ONLY_SEAM='endpoint=http://127.0.0.1:1;timing=fast:100ms'` 以 10× 速度执行，
  设置 `-timeout=20m`。endpoint 字段由解析器验证，实际端点由 fake Graph 提供。
- `PIH_PERF_TRACE_DIR` 用已有可写目录开始 60 秒逐 loop trace 诊断。
  用 `go tool trace` 检查 Go 调度和系统调用区间。正式采样不设该变量。
- L-GRAPH fixture 需约 600 MB，发送数据库另占磁盘空间。
- 历史组件需要 Python 3、PTY 和 xterm-256color terminfo。历史性能测量的子进程无竞态插桩。
  存储组件的写入追踪需要 strace。
- `PIH_PERF_NODE` 指定可运行 TypeScript 的 Node 22，以启用 ENOSPC 测试。
  运行环境需支持非特权用户命名空间内的 tmpfs。

## F8 历史与镜像测试

CI 在 Linux 上专门串行运行 `-history-budgets`。该入口检查冷、热首帧均 ≤100 ms、
按键 P95 ≤5 ms，以及最近页恢复 ≤1 s。常规测试仍检查索引重建、缓存和原始文件。

镜像替换场景在 fake Graph 的未读标记请求处暂停发送，待 SQLite 确认第二次替换后恢复，
再按 Graph POST 完成事件核对通知标题。Dashboard 场景用导入通知和后续回答验证会话可用。

用可写的专用 `$scratch` 连续运行三次 `./scripts/e2e-container.sh "$scratch" -timeout=30m -parallel=8 -json`。

## 不变量

- 每次启动用独立 HOME、回环 fake Graph 和 fake 模型。只有兼容性探针向真实 Pi 提交提示词。
- 测量开始时预置的 work chat、已读位置和镜像 checkpoint 已经存在。
  L-BIG 的 20 个文件另有绑定，其中 5 个文件每秒各追加一项。
- 空闲及追加各使用 10 分钟和 100 ms 的进程树采样。逐 loop 数据记录墙钟、线程 CPU 和线程 ID。
  空闲和追加窗口另按 Graph 路由统计请求。写入追踪按实际 fd 路径和返回字节归因，业务库、lease、状态快照分别计数。
- L-GRAPH 以同种子 M21 配额计划为门槛，核对成功数、尝试数及剩余 outbox。
- 只读及同值保存验证零修改调用。长行只按新增字节读取，换行后才推进 cursor。
  冷历史重建保留原始会话，B-ORD-1 核对本地顺序、POST 顺序及未知结果跨重启。
