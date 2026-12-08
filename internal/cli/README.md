# M19 CLI

`cmd/pih` 为 `pih` 和 `pi-helper` 提供相同的 Cobra 入口。
`Execute` 接受 context、参数和终端流，返回 Cobra 或子进程的退出码。
命令名、帮助和 Teams 检查清单取自 cxp 91d1f011，按 UX-DIFF 更新。

- `pih setup` 先选代理，再准备托管 Pi，随后借助 Pi SDK 配置凭据和默认模型。
- `pih run --` 默认启动 Pi。代理配置保存在 config.sqlite。显式命令继承代理环境。
- `pih provider add <source>` 接受 HTTP(S) 清单或 HTTPS Git 仓库的
  `manifest.json`。Git 地址用 `git+https://` 或 `.git` 后缀。
  用户批准 origin 后才导入或读取密钥。探针通过 stdin 接收密钥。
  `provider sync/status` 和 `secret get` 调用 M16。
- `pih doctor` 和隐藏的 `selftest` 只读。外部进程失败时保留退出码。
- `pih teams setup` 显示 cxp 的配置步骤，并在终端中执行 R6 的默认模型选择。
  Teams 登录、诊断、资源读取和服务状态调用已合入的模块接口。
- `pih upgrade` 通过 M18 校验并发布手动更新。稳定入口转发至有效版本。
  `--upgrade-pi [version]` 使用 M13。显式外部路径当前支持 Unix npm 全局安装。

托管 Pi 默认位于 config.sqlite 同目录的 `pi/`。已有 Pi SDK 可用
`PIH_PI_ENTRY` 指定其 `dist/index.js`，并将对应 Node 加入 PATH。
SSH 模式和 provider 出站验证使用 `PIH_EGRESS_DIR` 中的 M16 脚本。
仓库内默认使用 `node/pih-control/src`。子进程继承 `PIH_CONFIG`，
使 Pi 调用 `pih secret get` 时使用相同的状态域。

## F2 Teams CLI

- `teams service park <session> <on|off|status>` 通过 SQLite mailbox 交给
  owner。CLI 在收到结果后确认，owner 可以在另一个主机上运行。
- `teams workflow enable|disable|status|test` 管理通知设置。启用引用私有
  Webhook URL 文件。owner 必须能读取该文件，状态输出只显示文件校验结果。
- `teams path mode|explicit|shell|status` 管理与当前配置相邻的 PATH 策略库。
  策略在启动 Teams 会话宿主时解析，状态默认只显示条目数和指纹。
- `teams stop` 与控制聊天的 `shutdown` 共享停用记录。`teams start`
  清除记录。重复执行时保留第一条停用记录并报告现状。
- 读取、搜索、下载、设备码登录和实时诊断使用与 daemon 相同的
  `PIH_TEST_ONLY_SEAM`。常规请求继续使用已配置的代理。

```sh
go test -race -count=1 ./internal/cli/... ./internal/app/... ./internal/service/...
go test -race -count=1 ./internal/core/{commands,engine,piagent}/... ./internal/agent/pitranscript/...
./scripts/check.sh
```

真实终端脚本见 [setup](../setup/README.md)。离线 Teams 场景见
[e2e/scenarios](../../e2e/scenarios/README.md)。
