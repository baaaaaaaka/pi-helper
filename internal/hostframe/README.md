# Q1 质量修正

## 职责与接口

- hostframe 的 Read、Write 和 Encode 共用宿主 JSON 帧协议。终端、代理和控制器各自处理响应和事件。
- hostctl.Controller.Acquire 接收会话、工作目录和对话 ID，返回宿主租约。
- limitbuffer.New 返回有界输出 writer。sqlitepub 的 Inspect、Exists 和 Seal 管理 SQLite 发布文件。
- E2E harness 在 teardown 中核对模型调用和转录，并输出 verdict。

## 不变量

- 宿主帧使用四字节大端长度和 16 MiB 上限。短写返回错误。
- 有宿主时，fork 截止点取自当前祖先链。指定 run ID 时，完成标记和截止 entry 均须在链上。
- 输入键已接纳时返回 already_admitted。调用者按已有持久证据对账。
- 租约在槽位和会话锁的保护下取得。释放前，同一宿主不能因空闲被回收。
- 限长 writer 的所有输出经过 Write。SQLite 发布标记使用硬链接发布，沿用原有标记格式。
- 写屏障对已保护的描述符回传原始写入数据。E2E 在停止 SUT 后生成一次 teardown 转录。

## 测试

- 运行 ./scripts/check.sh 和 go test -race -count=1 ./...
- 在一次性离线容器中运行 node/pih-host/test/run.sh。
- 在同类容器中使用 scripts/e2e-container.sh 运行真实进程场景。
