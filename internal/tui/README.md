# M17 历史 TUI

`RunHistory` 从 history 缓存画首帧，在后台索引、筛选、加载预览及检查更新。
`SelectSession` 提供可注入 tcell 屏幕的选择器。Ctrl+N 新建会话，
Ctrl+O 展开 Pi fork，Enter 通过 M11 `attach.RunTTY` 接入选中的会话。
调用方用 `AttachOptions.Open` 和 `AttachOptions.Fork` 接入本机宿主。
`f` 从所选主会话创建托管分支。Ctrl+K 离开屏幕模式，运行 `Options.OpenSkills`，
结束后回到选择器。更新和代理请求返回给调用方。

`Options.LoadStatus` 接收以规范会话身份为键的本机和 Teams 快照。
CLI 通过 `app.HistoryStatusReader` 查询本机宿主活动和当前 Teams profile 的绑定。
缓存加载与状态查询并行。首帧使用已返回的状态。后台最多每秒查询一次。
等待回答优先，其次是 Teams 发起的运行、本机运行及 Teams 空闲。
宿主探测暂时失败时保留上一次活动标记，直到下一次有效快照。
无色终端使用 `T`、`R`、`?`、`I`。底行显示图例，按 `?` 查看完整说明。

刷新按项目与会话身份恢复选择。预览和筛选工作可撤销，旧结果无法覆盖新的选择。
按键回放、窄屏和无色屏幕断言用 tcell 模拟屏幕运行。接入测试用受控回调核对身份。

```sh
go test -race -count=1 ./internal/tui/...
go test -run '^$' -bench 'Benchmark(ReplayKeyP95|TUIKeyAndFrame)$' -benchmem -benchtime=4096x ./internal/tui
./scripts/check.sh
```

Linux 上的 B-LAT-1 使用新目录生成 fixture 并在真实 PTY 中等待首个缓存帧。
以下命令中的 `scratch` 指调用方准备的绝对路径。

```sh
go run ./tools/bench generate -kind L-INDEX -out "$scratch/index"
go test -c -o "$scratch/tui.test" ./internal/tui
PIH_TEST_L_INDEX="$scratch/index" PIH_TEST_INDEX_BUILD=1 "$scratch/tui.test" -test.run '^TestPTYFirstFrame$' -test.v
python3 internal/tui/measure-first-frame.py "$scratch/tui.test" "$scratch/index"
```

发布二进制测试在一次性离线容器内运行。最后一个参数指定 L-INDEX fixture。

```sh
python3 internal/cli/history_pty_test.py /scratch/pih /scratch/pty
python3 internal/cli/history_pty_test.py /scratch/pih /scratch/pty /scratch/index
```
