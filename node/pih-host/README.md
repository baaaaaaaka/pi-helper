# pih-host

用 Pi SDK 构造会话，按保存的项目信任决定加载资源，再启动 fullscreen
InteractiveMode。全屏能力缺失时上报 `fullscreen-pin unavailable`。

## 接口

```sh
node node/pih-host/src/main.ts SOCKET CWD SESSION_ROOT [SESSION_FILE] [--restore]
```

`PIH_PI_ENTRY` 指向 Pi 包公开根入口。另设 `PI_CODING_AGENT_DIR` 和
`PIH_HOST_TOKEN`。所有路径使用绝对路径。可设 `PIH_HOST_ID` 指定稳定主机名。
调用方创建 0700 的 socket 父目录。Windows 使用带 HMAC 的端口文件，
宿主只监听回环地址。设置 `PIH_PROVIDER_POLICIES` 时加载使用 `PIH_CONNECT_PROXY` 的出站检查。
`PIH_STATE_DIR` 指定状态目录，默认使用 `$XDG_STATE_HOME/pih` 或
`~/.local/state/pih`。`--restore` 需要会话文件路径。

每帧为四字节大端长度和 UTF-8 JSON。先发 `hello` 和 token，之后
按 [protocol.ts](src/protocol.ts) 发送命令。每项有请求 ID。会话目标
同时带规范文件路径和 Pi ID。`deliver` 的 queued 仅确认宿主接纳。
已持久化的 input 事件含原生 entry ID，`run_end` 含最终 assistant entry ID。
`fork_point` 返回分支截止 entry，供 pihd 按祖先链读快照。
`idle_check` 原子检查 Pi 和客户端状态。只有可回收时才返回令牌。
`save_and_stop` 接收该令牌。新活动、待处理输入、未答问题或正在执行
的 `!` 命令会使保存请求返回 `in_use`。成功保存后返回 `stopping`，
接着完成 dispose 并退出。

客户端逐键发帧。收到 `frame_ready` 后显示首帧，收到 `terminal_closed`
后恢复本地模式。`terminal_reply` 带上原 `terminal_query` 的 ID。
`attach` 支持终端能力提示。宿主在安全空闲点刷新 Pi 渲染器并重发查询。

## 不变量

只有当前终端能提交按键。接入时核对握手目标。断开后丢弃输出。
`/quit` 执行 Pi 的原生退出。启动对话框可以在 socket 就绪后作答。
草稿检查点按规范路径和 Pi ID 定位。关停前为有草稿的新会话发布 JSONL，
使历史目录能发现它。恢复时选定叶节点并填入草稿，启动成功后移除检查点。
Teams 输入在交出前核对路径与 ID。正在运行时按回合边界注入。
续跑能力缺失时上报 `continuation unavailable`，原生队列留到下一次输入。
扩展排给下一回合的消息保留在当前宿主。路径锁与 ID 锁交接见 pih-control。
Pi 1.8 的整屏重绘、固定 fullscreen 和退出分流依赖导出类的内部方法。
原始公开接口探针单独运行，保留 P1-2 与 P1-16 的反例。

## 测试

在关闭外网的一次性容器中运行。需要 Go 和 Node 22.19 或更新版本。

```sh
./node/pih-host/test/run.sh
./scripts/check.sh
```

把 `PIH_PI_ENTRY` 设为已安装 Pi 包的 `dist/index.js`。`PIH_PI_CLI` 默认指向同目录的
`cli.js`。测试从 `PIH_TEST_NODE` 或 `PATH` 选择 Node。未设 `PIH_FAKE_MODEL` 时用 Go 构建。
临时目录以 Node 的 `os.tmpdir()` 为根，遵循 `TMPDIR`。
一键脚本运行原生探针和基准。Pi 1.8 的两项已知探针失败标为 TODO。

夜间检查运行 `PIH_PI_ENTRY=/path/to/dist/index.js node --test node/pih-host/test/compat.test.ts`。
取消测试的 cxp 基准为 `91d1f011:internal/e2e/scenarios/turns/turn_commands_test.go`。
