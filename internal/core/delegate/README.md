# M22 跨机器委派

本模块负责 pih 机器身份、机器注册、委派记录和本地 SQLite 状态。
调用方负责账号授权、调度和 Pi 会话执行。

## 接口

- `Configure` 解析机器身份，返回对应的 inbox key、`Protocol` 和 `Registry`。
  调用方提供主机名、用户、可选机器 ID 和 pih 的缓存路径。调用方已有账号 ID 时，
  可通过 `RegistryConfig.OwnerID` 传入，避免配置阶段查询 channel。
- `NewGraph` 接收 meeting channel 及其会议和 HTML 转换函数。
  `Registry.Publish` 维护 registry 和 inbox 的会议窗口，并发布或更新机器卡片。
  `Registry.PaceWrites` 接入账号的写入限速。完成后调用 `Registry.Close`。
- `Protocol` 解码 inbox 消息，并生成 Pi 提示、领取、运行和结果记录。
  `machineregistry.Observe` 读机器卡片，`delegation.OpenWorkerDB` 打开委派状态库。

## 不变量

- registry key 和外部 ID 以 `pih-registry-` 开头，inbox key 以 `pih-inbox-` 开头。
  卡片和委派记录都有独立的 pih marker 和类型。卡片的 inbox 必须属于对应机器。
- 已保存的机器 ID 在主机改名后仍然有效。部署覆盖值只用于当前配置。
- 只有与登记 key 对应的 inbox 才能发布到机器卡片。排空状态拒绝新工作。
- 请求按来源 key 去重；同一条非幂等外发只有一个 SQLite 预留者。
  外部写入结果未知时，保留证据供对账。状态和有序子项使用 SQLite 类型化列。

## 测试

```sh
go test -race -count=1 ./internal/core/delegate/...
./scripts/check.sh
go test -run '^$' -bench . -benchmem ./internal/core/delegate/...
```

测试使用固定时钟、内存 channel 和临时 SQLite。跨进程测试使用 Go 测试二进制。
