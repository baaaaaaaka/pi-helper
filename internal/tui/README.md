# M17 历史 TUI

`RunHistory` 从 history 缓存画首帧，在后台索引、筛选、加载预览及检查更新。
`SelectSession` 提供可注入 tcell 屏幕的选择器。Ctrl+N 新建会话，
Ctrl+O 展开 Pi fork，Enter 通过 M11 `attach.RunTTY` 接入选中的会话。
调用方用 `AttachOptions.Open` 接入本机宿主，可转交给 M11 hostctl。
`f`、更新、代理和 skills 请求返回给调用方。

`Options.LoadStatus` 接收以规范会话身份为键的本机和 Teams 快照。
两份快照最多每秒读取一次。等待回答优先，其次是 Teams 运行、本机运行及 Teams 空闲。
无色终端使用 ASCII 标记。底行显示图例，按 ? 查看完整说明。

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
