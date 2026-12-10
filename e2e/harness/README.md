# E2E harness

`NewScenario` 隔离 pih 进程、状态和 fake 服务，并在场景退出时检查不变量。
`Options.Seam` 将 fake Graph 和测试时序送入单一测试接缝。
`SILENCE` 等待 fake model 阻塞和 helper 收到初始 Pi 输入回执后才推进时钟。
每一步等 Graph 收到提示。同一个时钟的第 27 秒释放模型屏障。
`scripts/e2e-container.sh` 在场景启动前校准一次，把系数通过
`PIH_SCENARIO_CPU_SCALE` 注入场景的 `harness.Options.CPUScale`。
独立使用 harness 时，选项的零值等同于系数 1。

`cpu-budget` 累加该场景全部受管 SUT 实例的 user + system CPU 时间。
默认场景上限是 5 个参考 CPU 秒，`CPUBudget` 可指定其他上限。
`GenerationCPUBudgets` 按启动顺序声明每一代的上限。代数或单代超限均会失败。
容器允许的原始 CPU 时间为 `预算 × k`，其中
`k = max(1, 本次探针总 CPU / 参考探针总 CPU)`。
verdict 的 `cpu_seconds` 是原始秒数，`cpu_scale` 是 k，
`reference_cpu_seconds` 是原始秒数除以 k。
`instance_cpu` 给出各代未经校准的秒数。校准和预热都在场景计量之外。

## 参考测量

参考机为 AMD Ryzen 9 7950X，Linux x86-64，Node 22.21.1，Pi 1.8.0。
在离线 `pih-e2e:tmux` 容器中，使用默认 CPU 亲和性（0–31）独立运行
7 次 `node ./e2e/harness/calibrate.mjs`，选取总 CPU 居中的完整样本。

| 负载 | 固定操作 | 参考 CPU（µs） |
|---|---|---:|
| SHA-256 | 用同一个 256 KiB 缓冲区更新摘要 1,024 次，再求摘要 | 100,332 |
| JSON | 32 条固定记录反复编码和解码 20,000 次 | 172,558 |
| Pi SDK | 新 Node 进程首次导入 Pi，禁用字节码缓存 | 556,902 |
| 合计 | | 829,792 |

前两项用 `process.cpuUsage` 的差值，第三项在子进程中读取从启动到
导入完成的累计 CPU。探针通过 stderr 输出 `E2E-CPU-CALIBRATION`，
记录三项读数、参考值和 k，stdout 只输出 k。参考样本的 k 为 1。

重启场景三代分别启动 1、2、1 个 Pi host。四核负载复测的各代最高参考 CPU
为 1.714、2.861、1.558 秒。各代上限 3、4.25、3 秒分别保留 42.9%、32.7%、48.1%。
第 2 代的一次采样中，两个 Pi host 共用 1.90 原始 CPU 秒，helper 用 0.10 秒。
`PARK` 在同一代启动三个工作聊天的 Pi host。最高参考 CPU 为 4.155 秒，
原上限余量为 16.9%，单代上限 7 秒保留 40.6%。
余量按 `(上限 - 实测峰值) / 上限` 计算。

## 测试

```sh
go test -race -count=1 ./e2e/harness/... ./e2e/scenarios/...
go test -run '^$' -bench '^BenchmarkCheckCPU$' -benchmem ./e2e/harness
PIH_E2E_COLD_CONTROL=1 ./scripts/e2e-container.sh "$scratch" -timeout=30m -parallel=4
PIH_E2E_CPUSET=0-3 PIH_E2E_COLD_CONTROL=1 \
  ./scripts/e2e-container.sh "$scratch" -timeout=30m -parallel=4
```

离线脚本用 P4 的编译缓存 API 预热 Pi SDK。每个热场景复制一份
`node-compile` 种子。Node 只裁剪自己的缓存。
CI 也运行 `R-1-2-3` 冷对照。它从独立的空缓存启动，
并使用同一次校准。每次运行将 verdict 写进 scratch 中的
`scenario-run.*/warm-verdicts` 和 `cold-verdicts`。

P5 的参考校准读数和历史测试结果见 [验收报告](REPORT.md)。
