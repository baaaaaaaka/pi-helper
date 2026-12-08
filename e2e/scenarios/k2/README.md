# K2 空闲 Graph 写入

## 职责

六个 `new` 命令批量创建工作聊天后，验证空闲窗口的 Graph 写入、
聊天读取频率和 daemon CPU。另用 F6 的生产规模夹具复测空闲和追加。

## 接口与不变量

- Sender 经 `labelAdmitted` 和 `runEdit` 为控制聊天的原命令补用户标签。
  Sender 取得读取令牌后调用 `Annotate`，读取原消息并提交 PATCH。
- F6 按片分发热聊天轮询。连续三次实时读取后，若有直接读取在等待，
  receiver 空出一个调度片。共用令牌预算仍生效，提早唤醒不能跨过该截止时间。
- 六条 `new` 命令各保留一次用户标签。空闲 E2E 沿用原观察窗口和零写入检查。

## 测试

仓库根目录执行。用本地缓存及可写的测试临时目录。

```sh
go test -race -count=1 ./internal/core/engine/...
./scripts/e2e-container.sh /tmp/pih-research/K2 -run '^TestIdleCost$' -count=5 -v
./scripts/check.sh
```

按 [F6 性能验收](../../perf/README.md) 配置一次性离线容器，然后运行
`go test -v -count=1 -timeout=30m -run '^TestDaemonCPU$/^(idle|append)$' ./e2e/perf`。
