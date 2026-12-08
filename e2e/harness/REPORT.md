# P5 本机验收报告

2026-12-09，AMD Ryzen 9 7950X，Linux x86-64。两轮均使用同一离线
`pih-e2e:tmux` 镜像、Go 1.26.3、Node 22.21.1、Pi 1.8.0 和
`-parallel=4`。两轮串行执行，各在新的目录中预热共享字节码缓存，再运行
全量场景。最后以独立的空缓存重跑 `R-1-2-3`，沿用本轮的 k。

| CPU 亲和性 | SHA-256（µs） | JSON（µs） | 冷导入（µs） | 总计（µs） | k |
|---|---:|---:|---:|---:|---:|
| README 参考样本 | 100,332 | 172,558 | 556,902 | 829,792 | 1.00000000 |
| 不限核（0–31） | 99,903 | 176,207 | 565,939 | 842,049 | 1.01477117 |
| 四核（0–3） | 99,960 | 172,504 | 564,432 | 836,896 | 1.00856118 |

| CPU 亲和性 | Go 测试通过数 | 热场景通过数 | CPU 峰值场景 | 峰值原始 / 参考（秒） | 对照热 / 冷原始 CPU（秒） |
|---|---:|---:|---|---:|---:|
| 不限核（0–31） | 177 | 170 | RESTART-DRAIN | 4.083335 / 4.023897 | 1.124339 / 1.281686 |
| 四核（0–3） | 177 | 170 | RESTART-DRAIN | 3.965733 / 3.932070 | 1.068451 / 1.246587 |

两个冷对照均通过，所有场景的 `cpu-budget` 均为 `ok`。
同一机器的单次 CPU 样本存在波动。本次两轮场景的原始峰值都低于 5 秒。

```sh
./scripts/check.sh
go test -race -count=1 ./e2e/harness/... ./e2e/scenarios/...
go test -run '^$' -bench '^BenchmarkCheckCPU$' -benchmem ./e2e/harness
PIH_E2E_COLD_CONTROL=1 ./scripts/e2e-container.sh "$scratch" -timeout=30m -parallel=4 -json
PIH_E2E_CPUSET=0-3 PIH_E2E_COLD_CONTROL=1 \
  ./scripts/e2e-container.sh "$scratch" -timeout=30m -parallel=4 -json
gocyclo e2e/harness e2e/scenarios
```

静态检查和模块 race 测试通过。预算检查为 4.433 ns/op、0 B/op、0 allocs/op。
不限核全量启动后，系数校验改为等价的范围检查以满足圈复杂度上限。四核
全量和模块 race 测试覆盖最终代码。本次验收在本机离线完成，GitHub runner
上的实测 k 和场景结果待 CI 运行确认。

本地完整日志位于 `/tmp/pih-research/P5.OuDDFv`，包括
`check.log`、`module-race.log`、`benchmark.log`、两份 `e2e-*.jsonl`、
参考测量 `reference-*.log` 及每轮的 JSON verdict。
