S2F 修复 master 上剩余的测试失败（S2E 报告：/tmp/pih-research/work/S2E.out.md 验证一节）：
1. `internal/math` 的 `TestReleaseLayoutWarmsMathWithoutSystemNPM` 失败：测试里的模拟 Node 缺少 `--check-runtime` 响应（日志 /tmp/pih-research/work/S2E-verification/race-all.log 与 baseline-*）。
2. `bash e2e/terminal/run.sh` 有 6 项失败，未改动的基线也复现（/tmp/pih-research/work/S2E-verification/terminal.log、baseline-terminal-all.log）。找出是哪次合并引入的回归（git bisect 或对照 S1/S2 的改动），修复生产代码或测试夹具（不得削弱断言）。
完成后 ./scripts/check.sh、go test -race -count=1 ./...、bash e2e/terminal/run.sh、离线容器全量 E2E 全部通过。提交带身份参数（baaaaaaaka noreply）。
