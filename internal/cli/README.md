# M19 CLI

`cmd/pih` 为 `pih` 和 `pi-helper` 提供相同的 Cobra 入口。
`Execute` 接受 context、参数和终端流，返回 Cobra 或子进程的退出码。
命令名、帮助和 Teams 检查清单取自 cxp 91d1f011，按 UX-DIFF 更新。

- `pih setup` 先选代理，再逐行报告托管 Pi 安装进度，随后配置凭据和默认模型。
  失败的步骤可重试。首次配置时可从只读配置源沿用现有 cxp SSH profile。
- `pih`、`pih tui`、`pih history tui` 共用历史 TUI；`history list` 输出同源 JSON。
  根命令先做首次配置。缓存首帧可在配置库锁定时显示，代理状态在后台读取。
  Ctrl+Alt+Q 返回列表，Ctrl+P 保存代理选择，Ctrl+U 调用 pih 升级。
- `pih run --` 和 `pih run -- pi` 通过同一持锁启动器启动 Pi。其他命令继承代理环境。
- 安装后的 `pi` 通过内部命令 `pih pi-launch` 保留版本引用和代理，交由 M10 处理会话和原生子命令。
- `pih provider add <source>` 接受本地路径、file: URL、HTTP(S) 清单或 HTTPS Git 仓库的
  `manifest.json`。Git 地址用 `git+https://` 或 `.git` 后缀。
  用户批准 origin 后才导入或读取密钥。探针通过 stdin 接收密钥。
  `provider sync/status` 和 `secret get` 调用 M16。daemon 每日检查已订阅的包。
- `pih doctor` 和隐藏的 `selftest` 只读。外部进程失败时保留退出码。
- `pih teams setup` 显示配置步骤和后台服务的安装与启动命令，并在终端中执行 R6 的默认模型选择。
  写入权限登录使用 `pih teams auth`。读写客户端不同时另外运行 `pih teams auth read`。
- `pih upgrade` 校验 pih 二进制和 Node 配套包。稳定入口按配置目录、系统和架构选择版本。
  `--upgrade-pi [version]` 使用 M13。显式外部路径支持 Unix 和 Windows npm 全局安装。

托管 Pi 默认位于 config.sqlite 同目录的 `pi/`。已有 Pi SDK 可用
`PIH_PI_ENTRY` 指定其 `dist/index.js`，并将对应 Node 加入 PATH。
SSH 模式和 provider 出站验证使用 `PIH_EGRESS_DIR` 中的 M16 脚本。
仓库内默认使用 `node/pih-control/src`。子进程继承 `PIH_CONFIG`，
使 Pi 调用 `pih secret get` 时使用相同的状态域。托管宿主在加载 SDK 前执行出站策略。

## Teams CLI

- `teams control --recreate`、`teams chat` 和 `teams send-file` 经 SQLite
  mailbox 提交。CLI 从已验证的文件句柄暂存附件，每个邮箱最多暂存 16 份，owner 执行 Teams 写入。
- `teams doctor --live` 验证账户和本机可读的控制聊天。`teams status`
  读取 lease、运行版本和轮询快照。owner 停止后读取本机 SQLite 计数。
- `teams service park <session> <on|off|status>` 通过 SQLite mailbox 交给
  owner。CLI 在收到结果后确认，owner 可以在另一个主机上运行。
- `teams workflow enable|disable|status|test` 管理通知设置。启用引用私有
  Webhook URL 文件。owner 必须能读取该文件，状态输出只显示文件校验结果。
- `teams path mode|explicit|shell|status` 管理与当前配置相邻的 PATH 策略库。
  策略在启动 Teams 会话宿主时解析，状态默认只显示条目数和指纹。
- `teams stop` 与控制聊天的 `shutdown` 共享停用记录。`teams start`
  清除记录。重复执行时保留第一条停用记录并报告现状。前台 Teams 入口拒绝在停用时启动。
- 读取、搜索、下载、设备码登录和实时诊断使用与 daemon 相同的
  `PIH_TEST_ONLY_SEAM`。常规请求继续使用已配置的代理。

```sh
go test -race -count=1 ./internal/cli/... ./internal/setup/... ./internal/service/... ./internal/update/... ./e2e/install/...
./scripts/check.sh
```

离线容器使用与 [容器脚本](../../scripts/e2e-container.sh) 相同的环境和可写的 `/bench`（例如 `--tmpfs /bench:rw,mode=1777`）。

```sh
go build -buildvcs=false -o "$TMPDIR/pih" ./cmd/pih
go build -o "$TMPDIR/pty" ./node/pi-launcher/test/pty
python3 internal/cli/history_pty_test.py "$TMPDIR/pih" "$TMPDIR/pty"
go run ./tools/bench generate -kind L-INDEX -out "$TMPDIR/index"
python3 internal/cli/history_pty_test.py "$TMPDIR/pih" "$TMPDIR/pty" "$TMPDIR/index"
```
