# pih-host

M09 在一个 Node 22 进程中托管一个 Pi 会话。它用 Pi SDK 构造运行时，
收到保存的项目信任决定后加载资源，再启动 fullscreen InteractiveMode。
固定全屏能力缺失时允许 regular，并上报 `fullscreen-pin unavailable`。
关掉终端或在终端里退出后，宿主仍可接收 Teams 输入。

## 接口

```sh
node node/pih-host/src/main.ts SOCKET CWD SESSION_ROOT [SESSION_FILE]
```

`PIH_PI_ENTRY` 指向 Pi 包公开根入口。另设 `PI_CODING_AGENT_DIR` 和
`PIH_HOST_TOKEN`。所有路径使用绝对路径。可设 `PIH_HOST_ID` 指定稳定主机名。
socket 的父目录由调用方创建，权限为 0700。

每帧为四字节大端长度和 UTF-8 JSON。先发 `hello` 和 token，之后
按 [protocol.ts](src/protocol.ts) 发送命令。每项有请求 ID。会话目标
同时带规范文件路径和 Pi ID。`deliver` 的 queued 仅确认宿主接纳。
已持久化的 input 事件含原生 entry ID，`run_end` 含最终 assistant entry ID。
`fork_point` 返回分支截止 entry，供 pihd 按祖先链读快照。

客户端在 `frame_ready` 后显示首帧。查询通过 `terminal_query` 携带 ID，
由当前终端使用 `terminal_reply` 返回。客户端发送每个按键一个输入帧。
终端收到 `terminal_closed` 后恢复本地模式。

## 不变量

只有当前终端能提交按键。断开后只保留终端模式，输出丢弃。
Teams 输入在交出前核对路径与 ID。正在运行时按回合边界注入。
续跑能力缺失时上报 `continuation unavailable`，原生队列留到下一次输入。
新会话完成首批写入才发布 JSONL。路径锁与 ID 锁交接见 pih-control。
Pi 1.8 的整屏重绘、固定 fullscreen 和退出分流依赖导出类的内部方法。
原始公开接口探针单独运行，保留 P1-2 与 P1-16 的反例。

## 测试

在关闭外网的一次性容器中运行。需要 Go 和 Node 22.19 或更新版本。

```sh
./node/pih-host/test/run.sh
./scripts/check.sh
```

`PIH_PI_ENTRY` 与 `PIH_PI_CLI` 默认使用
`~/.local/share/pih-dev/pi-1.8.0/lib/node_modules/@earendil-works/pi-coding-agent/dist/`
中的 `index.js` 与 `cli.js`。未设 `PIH_FAKE_MODEL` 时用 Go 构建。
临时目录以 Node 的 `os.tmpdir()` 为根，遵循 `TMPDIR`。
一键脚本运行原生探针和基准。Pi 1.8 的两项已知探针失败标为 TODO。

夜间检查仅运行 `PIH_PI_ENTRY=/path/to/dist/index.js node --test node/pih-host/test/compat.test.ts`。
兼容性检查只构造空会话，检查适配层所用成员，无需构建假模型。

取消测试的 cxp 基准来自 `/home/baka/project/codex-helper` 的
`internal/e2e/scenarios/turns/turn_commands_test.go`，commit
`91d1f01125cd5c866c6cf96c075c16825c2dc90e`。可用 `git show origin/main:<path>` 查看。
