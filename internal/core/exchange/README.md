# M03 CLI mailbox 与跨主机收件箱

`exchange.sqlite` 位于 Teams 状态域目录，独立于 owner 的业务库。
SQLite 使用 DELETE 回滚日志和 FULL 同步。共享文件系统必须提供 SQLite 文件锁。

## 接口

- `Open`、`OpenReadOnly` 接受业务库路径，以定位同目录的邮箱。
- CLI 使用 `Submit`、`Result`、`Ack`。owner 用 `IDs` 分页，用 `RunCLI`
  处理请求。持有 lease 的 owner 串行调用 `RunCLI`。业务实现按请求 ID
  保存进度和最终结果，新 owner 先查最终结果，再决定是否继续业务。
- owner 用 `EnsureHost` 幂等提交输入或定向取消。会话标识由共享根目录
  下的相对路径和会话头 ID 组成。目标主机用 `HostIDs` 分页，通过
  `DeliverHost` 调用宿主。owner 用 `HostResult` 读取回执，
  用 `HostPending` 随 owner 重启恢复待领取请求。
  宿主后续确认的输入结果由 `RecordHostDisposition` 记在接单回执上。
  `WithdrawHost` 只撤回尚未领取的请求。
- 宿主调用结束后才能用 `RecoverHost` 恢复该请求。对账回调按请求 ID
  查持久回执或 `pih.input` 证据。
- `Workflow`、`SetWorkflow`、`ClearWorkflow` 保留按 revision 确认的
  单槽 Workflow 交接。

## 不变量

| 交接状态 | 事件 | 后续状态 |
| --- | --- | --- |
| `pending` | 原子领取提交 | `started` |
| `started` | 收到回执或对账找到证据 | `acknowledged` |
| `started` | 恢复对账无证据 | `unknown` |
| `started` | 调用或对账出错 | 保留 `started`，等待再次对账 |
| `acknowledged` 或 `unknown` | 确认或过期 | 回收回执 |

- 只有成功提交领取的执行方可以调用宿主。宿主调用在事务外执行。
- 写结果与删请求在同一事务。重复完成不会再次发布。
- 暂存附件按请求 ID 和文件名定位。邮箱读者使用自己的状态域挂载路径，
  兼容提交端已写入的绝对路径。
- 请求 ID 在同一邮箱内唯一。确认和过期会删除回执，调用方须永久避免重用 ID。
- 扫描和回收每批最多 128 条。结果最多 4096 行，保留行顺序和空切片语义。
- 空闲检查只读。发布标记可检测已初始化邮箱丢失。

## 测试

- `go test -race -count=1 ./internal/core/exchange/...`
- `go test -run '^$' -bench '^BenchmarkMailbox' -benchmem ./internal/core/exchange/...`
- `./scripts/check.sh`
