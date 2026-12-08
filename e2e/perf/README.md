# M26 性能与资源验收

本包从仓库源码构建 M21 fixture 生成器和 Linux 测量工具。测试使用独立目录、回环 fake Graph、
伪终端和一次性挂载命名空间。真实 daemon 探测需要离线的一次性 Docker 或 Podman 容器。
结果、测量边界和分析见 [REPORT.md](REPORT.md)。

## 运行

在仓库根目录运行。TMPDIR 可指向可写的独立目录。L-INDEX 需要约 1 GiB，L-GRAPH 约 600 MB，
L-BIG 约 10 GB。Go 依赖必须已在本地缓存中。

```sh
GOPROXY=off GOTOOLCHAIN=local go test -race -short -count=1 ./e2e/perf/...
GOPROXY=off GOTOOLCHAIN=local go test -race -v -count=1 -timeout=20m ./e2e/perf/...
GOPROXY=off GOTOOLCHAIN=local go test -run '^$' -bench '^BenchmarkTeamsLongLine$' -benchmem ./e2e/perf
```

- 历史性能测量使用无竞态插桩的子进程。历史与 TUI 模块本身另跑竞态测试。
- 历史组件需要 Python 3、PTY 和 xterm-256color 的 terminfo。存储层调用追踪需要 strace。
- 提供 PIH_PERF_NODE 为支持直接运行 TypeScript 的 Node 22 路径，启用内核 ENOSPC 测试。
  运行环境须支持非特权用户命名空间内的 tmpfs。
- PIH_PERF_GRAPH_DRAIN=smoke 发送前 5 个输入。PIH_PERF_GRAPH_DRAIN=full
  发送全部 10,000 个输入，请专门运行并设置 `-timeout=3h`。超时会报告剩余 outbox。
- 有 M24 daemon 入口后，在一次性离线容器内设置 PIH_PERF_CONTAINER=1，
  用 `-run '^TestDaemonCPU$' -timeout=30m` 测量 10 分钟空闲和 10 分钟追加。
  该入口目前只装载会话文件。完整 L-INDEX 的 chat 绑定需要 M24 的状态导入接缝。

## 断言

- L-LINE 每轮只读取新增字节和有上限的校验数据。换行前 cursor 保持原值，换行后只交付一次。
- 缓存重建保留原始会话文件。缩减到 64 KiB 后连续启动两次，缓存预算和目录发现次数均受检查。
- B-ORD-1 分别验证本地序号、POST 尝试次序和未知结果跨重启的尝试次数。
- L-GRAPH 的门槛来自同种子的 M21 配额计划。短测跳过大规模 fixture 和环境相关测量。
