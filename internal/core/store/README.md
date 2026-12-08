# M01 业务库

每个 Teams 状态域有一个 SQLite 业务库。M01 保存类型化业务记录和调度状态。
会话正文与会话树由 Pi 的 JSONL 文件保存。内部会话标识由调用方规范化的文件路径
和会话头 ID 组成。设备号和文件 ID 用于识别物理文件变化。

## 接口

- 用 `OpenWith` 打开库，用 `Acquire` 取得数据库 generation。在共享文件系统上，
  先持有 M02 的外部 lease，传入 lease 和该 generation 的数据库路径。用 `Fence`
  在外部写操作前复核所有权。
- `Read` 提供事务快照，`Update` 提供带 fence 的单写事务。回调使用 `Tx` 方法，
  直接返回操作错误，保持事务原子性。网络、子进程和会话文件操作在回调外进行。
- 接纳窗口和游标、镜像检查点和 outbox 发布均可在同一事务提交。
  输入交接使用 `RequestInput`、`MoveInput`、`RetryInput`。
- 发送前用 `BeginSend` 持久化尝试。出站批次可以先用 `FreezeProgressBatch`
  冻结，再用 `MarkSent`、`MarkUnknown`、`Requeue` 或 `Drop` 记录结果。
  未知尝试用 `ReconcileOutbox`、`OutboxByToken` 对账。
- 调度列表按 ID、绑定、序号或 `DueCursor` 分页。`Changes` 合并提交唤醒事件，
  由单个订阅者消费。队列状态以数据库为准。
- `SetGate` 保存单调延长的限流截止时间。调用方按调用、账号或聊天作用域
  选择对应的 gate，再决定发送时机。

## 不变量

- 单一写连接，`BEGIN IMMEDIATE` 后检查 owner generation。迁移版本只递增。
- 业务行保留。状态有 SQL CHECK 与显式转换规则。相同值保存不产生数据库写入。
- 每个绑定同时只有一个发送尝试。未知结果保留 token 和原始内容，且让后续
  投递继续。只有得到明确拒绝或确证未投递才能将该尝试重新排队。
- 通知依赖已确认的 final。敏感问题由 TUI 认领，答案不落库。

## 验证

在仓库根目录运行以下命令。

```sh
go test -race -count=1 ./internal/core/store/...
go test -run '^$' -bench . -benchmem ./internal/core/store/...
./scripts/check.sh
```

测试覆盖 cxp 批次、发送顺序、版本拒绝、双连接 fence、确定性投递模型、
状态出口、同值写入次数，以及 100,000 条出站历史下的查询计划。
