# M11 本机服务

## 职责和接口

- `hostctl.New(Config)` 接收时钟、启动函数、崩溃回调和槽位预算。
  `Attach`、`Deliver` 和 `Reap` 按规范会话键协调。调用方负责调度 `Reap`
  和处理 `ErrCapacity`。`Used` 包含启动中及尚未确认退出的进程。
- `attach.Open` 通过 Unix socket 和能力 token 握手。`Session.Relay`
  收发 UTF-8 终端字节和窗口尺寸。`attach.RunTTY` 连接 Linux/macOS
  的控制终端，恢复终端后只挂起客户端，续行后重新接入。
  调用方可根据 `Reason` 显示接管或断开提示。

## 不变量

- 同一会话的接入、送达和回收共享会话锁。启动前预留
  `min(MaxHosts, MemoryBudget / PeakRSS)` 中的一个槽位。
- 槽位满时先回收最久未用的可恢复会话。定时回收要求连续空闲至少五分钟。
  客户端、运行中任务、待送输入、未答问题和 `!` 命令都会阻止回收。
- `Host.Activity` 提供缓存状态和最后活动时间。`StopIfIdle` 必须在宿主内
  原子复核活动和客户端状态，保存草稿与叶节点，并确认退出。
  `ErrInUse` 表示宿主否决回收。非预期退出通过 `ReportCrash` 上报。
- 回放和首帧有大小上限，收到 `frame_ready` 后才显示首帧。缓冲耗尽时
  断开该客户端。客户端在正常断开、取消和 I/O 错误时尝试复位终端。
  第二个客户端接入时由宿主撤销旧客户端输入并发出 `replaced`。

当前 M09 socket 提供接入协议。生产回收接线需要 M09 暴露原子空闲复核、
恢复状态持久化和受控退出。控制器测试用事件屏障和注入宿主验证此合同。
cxp `91d1f011:internal/core/codex/codex_test.go` 的暖重用、到期回收
和重启后继续投递断言已适配到 `TestPoolWarmReap`。

## 测试

```sh
go test -race -count=1 ./internal/local/... ./e2e/vtclient/...
go test -run '^$' -bench . -benchmem ./internal/local/hostctl
./scripts/check.sh
```

真实 pih-host 夹具和运行条件见 [vtclient README](../../e2e/vtclient/README.md)。
