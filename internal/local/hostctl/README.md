# M09b 宿主回收

`New(Config)` 使用 `ProcessConfig` 启动真实 pih-host。生产调用方传入
Node、pih-host、Pi、agent、会话、状态和 socket 根目录，以及将会话键
映射到工作目录和规范会话文件的 `Resolve`。测试可用 `Config.Start`
注入宿主。pih-host 启动后确认 socket 就绪，进程寿命独立于启动请求。

## 接口和不变量

- `Attach` 和 `Deliver` 复用现有终端和投递协议。
- 原生退出先撤下接入端点。`Acquire` 等待旧宿主结束，再启动替代宿主。
- 调用方定时调用 `Reap`。定时回收等待连续空闲五分钟。槽位满时，
  控制器从最近活动时间最早的会话开始尝试回收。
- 空闲检查、保存请求和重新接入受会话锁协调。宿主签发令牌，并在保存前
  再次核对活动和当前状态。附着客户端、运行中任务、队列、未答问题和
  `!` 命令都会阻止回收。令牌被拒绝时保留槽位。
- 收到保存确认后，等待宿主完成 dispose 并退出，再释放槽位。若退出超时，
  Unix 上终止该宿主的进程组。下一次启动传入 `--restore`。

## 测试

```sh
go test -race -count=1 ./internal/local/hostctl/...
go test -run '^$' -bench . -benchmem ./internal/local/hostctl
./scripts/check.sh
```

真实 Pi 和 fake 模型测试只在禁网的一次性 Linux 容器中运行。使用 Node
22.19 或更新版本及 Pi 1.8.0。设置 `PIH_PI_ENTRY` 为 Pi 的绝对入口路径。

```sh
PI_OFFLINE=1 go test -race -count=1 -tags pih_host_integration ./internal/local/hostctl/...
```
