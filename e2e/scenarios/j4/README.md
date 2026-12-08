# J4 场景修复

J4 验证启动追平、发送恢复、共享 home 停用、机器收件箱及 Teams 模型命令。

## 接口与不变量

- `pih teams run --machine-registry` 注册本机的 Pi 收件箱。
  注册及收件箱使用 pih 命名空间和当前账号的 Graph 写入权限。
- 控制聊天的 `default model` 和 `default effort` 与 Pi 原生设置共用文件。
  更新只修改默认项。已有 Work 聊天保留继承的设置。
- 模型列表由 Pi 生成。模型、凭据或设置文件变更后重新读取。
- 追平和发送恢复核对 Graph 已接受的消息，保留顺序并避免重复发送。
- 冻结转录以 cxp 为基准。获批变化按 UX-DIFF 逐行登记。

## 测试

从仓库根目录运行以下命令。scratch 目录须位于 `/tmp/pih-research/J4/`。

```sh
./scripts/e2e-container.sh /tmp/pih-research/J4/recheck -run '^(TestCatchUpOwnerStaysLive|TestCatchUpSurvivesCrashes|TestDelegationInboxReadPressure|TestIdleCost|TestStopOnASharedHomeKeepsTheStandbyIdle|TestStoppedAcrossAHelperRestart|TestGlobalDefaultsFromTheConfig|TestR05a_CrashAfterPostAccepted|TestSetupErrorNoticeAndRetry|TestWorkModelCommands)$' -v
go test -race -count=1 ./internal/app/... ./internal/cli/... ./internal/core/catalog/... ./internal/core/delegate/... ./internal/core/engine/... ./internal/core/piagent/... ./internal/core/store/... ./internal/setup/... ./e2e/scenarios/... ./e2e/diff/...
./scripts/check.sh
```
