# L1 终端矩阵

用 M11 的 `vtclient` 验证生产 `pih daemon run`、`pih open`、
`pih-host` 和 Pi 1.8.0。Pi 请求发到容器内的 fake model。测试只创建
临时会话和 socket。tmux 用真实 pane，Ctrl+Z 用 Linux PTY 和 shell 作业控制。

## 运行

在仓库根目录指定一个专用的可写目录，供容器存放构建缓存和临时文件。

```sh
bash e2e/terminal/run.sh /absolute/path/to/scratch
```

默认用本地 `pih-e2e:tmux`。可用 `PIH_E2E_IMAGE` 指定本地镜像。
脚本使用 `--network none`、`--pull=never` 和只读源码挂载，使用本地
Go 缓存、Node 和 Pi 资产。镜像缺少 tmux 时直接退出。额外参数传给
`go test -race -count=1 -v ./e2e/terminal/...`，例如 `-run TestTmuxPane`。

## 接口与不变量

- 通过 daemon 的接入代理连接一次性 Pi 会话。`pih open` 用于原生 PTY 和 tmux。
- 检查四种 TERM 与三种颜色的组合。对比首帧、会话内容和终端模式。
  tmux 用 `capture-pane` 核对实际显示。退出时检查所有跟踪的模式及原生 termios。
  PTY 夹具应答能力查询，tmux 自行应答。键盘模式在协商完成后比较，
  画面、光标和延迟取自首帧。
- 检查 20×5 和 300×100 的重绘、中文和 emoji 的光标位置，以及 1 MiB
  粘贴的逐字节送达。SSH 延迟用分片输入和 `PI_TUI_ESC_TIMEOUT` 模拟。
- 接管后只有新客户端可输入。Ctrl+Z 时运行中的 Pi 会话继续执行。
  慢客户端按 10,000 字节/秒限流。Pi 完成回合后可重新接入并读到结果。
- 每次接入只切入和切出备用屏幕各一次，每条退出命令都必须带终端复位。
  Pi 设置中的模式切换不得退出 fullscreen。
- B-LAT-3 从发起冷接入到首帧完整（≤2 秒）。B-LAT-4 用模型流屏障固定
  运行中的会话，到接入首帧完整（≤300 毫秒）。

## F11 稳定性回归

- Ctrl+Z 后等待 shell 报告终端已恢复。旁观客户端确认 Pi 继续运行，
  并在模型屏障释放后收齐结果。原客户端收到前台恢复信号后才重新接入。
- 恢复后比较屏幕和已协商的键盘模式。退出时检查 shell 的 termios、
  退出状态和备用屏幕切换次数。
- 单项可在矩阵脚本后加 `-run '^TestSuspendOnlyStopsClient$' -count=50`。
  压测在同一四核上运行 32 个忙循环，测试进程使用 `GOMAXPROCS=2`。
