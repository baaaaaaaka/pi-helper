# J1 离线场景修复

J1 覆盖 Pi 写权排队、重启恢复、进度批次、诊断、会话文件替换、统计和 Teams 委派。

## 接口与不变量

- `helper stats` 从 Pi 记录取得最后一轮用量，从模型目录取得上下文窗口。
- `pih delegate resolve` 返回 Pi worker 与候选令牌。`start` 向 worker
  的 inbox 提交请求，`status` 按请求 ID 读取结果。worker 通过
  `pih teams run --machine-registry` 启用。
- 请求先在类型化 SQLite 记录发出意图，再发 Graph POST。响应丢失时查询
  是否可见。已有提交证据的请求不会由客户端自动重发。
- 外部 Pi 持有写权时，Teams 发一次排队通知。外部进程退出后，同一会话
  执行该请求一次。
- 场景对比校验冻结源的 SHA-256。逐行批准记录见
  [APPROVED-DIFFS.md](../../baseline/APPROVED-DIFFS.md)。

## 测试

```sh
PIH_CXP_BASELINE_REPO=/home/baka/project/codex-helper \
  go test -race -count=1 ./e2e/harness/... ./e2e/scenarios/... ./e2e/diff/... \
    ./internal/cli/... ./internal/core/engine/... ./internal/core/piagent/... \
    ./internal/core/delegate/... ./internal/app/...
./scripts/check.sh
./scripts/e2e-container.sh /tmp/pih-research/J1/run -parallel 1 -run \
  '^(TestActiveWriter(OnResume|OneNoticeNoRetry)|TestPiLostCompletionAndCrash|TestDelegation(RoundTrip|RestartMidTask|NamespaceAndReplay)|TestAcceptedProgressBatchCrashRecovery|TestDiagnosticsAreReadOnly|TestMirrorFollowsReplacedPiSession|TestR05b_UnconfirmedFinalRetained|TestStats|TestFrozenApprovalLines)$' -v
```
