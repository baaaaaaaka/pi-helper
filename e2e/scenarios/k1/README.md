# K1 离线场景修复

## 职责

维护 run3 的熔断积压、容量重连、启动追平、goal 产物、
Node 启动故障与统计重置场景。

## 接口与不变量

- 启动夹具使用 pih 原生 SQLite。熔断测试保留已送达的历史帖、
  首次读取时的积压，以及随后缺少 marker 的实时回声。
- 并发 fake model 调用按唯一请求 token 取应答。每个积压请求
  都要按本聊天的发送顺序运行，并且只完成一次。
- 追平期间检查 control 和在线工作聊天的读取间隔、历史去重、
  完整性和摘要链接。片段的相对顺序和消息引用由冻结转录校验。
- 排程扩展可在 Pi 用户记录后写入 `pih.input`，令 `source` 为
  `scheduled`，并使该记录的父项和 `entryId` 指向同一个用户记录。
  镜像沿用排程标题，随后答复仍走原生转录、产物上传和去重路径。
- 转录对比校验冻结 SHA-256 后应用逐行登记。

## 测试

```sh
./scripts/e2e-container.sh /tmp/pih-research/K1 -run '^(TestBreakerIgnoresBacklogAfterGap|TestCapacityRetryWithinFiveMinutes|TestCatchUpOwnerStaysLive|TestGoalArtifactsUnavailable|TestSetupErrorNoticeAndRetry|TestStatsResetEpochsAndForkChild)$' -v
PIH_CXP_BASELINE_REPO=/home/baka/project/codex-helper \
  go test -race -count=1 ./e2e/scenarios/... ./e2e/fakemodel/... ./e2e/diff/... ./internal/core/engine/...
./scripts/check.sh
```
