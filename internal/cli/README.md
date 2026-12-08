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

当前分支的历史 TUI、skills、delegate、daemon、Teams mailbox 与 detached
proxy 生命周期入口返回不可用。服务安装等待 daemon 入口。
SSH profile 走已有 SSH 认证。OAuth 代理模式打印链接供代理浏览器打开。

```sh
go test -race -count=1 ./internal/cli/... ./internal/setup/... ./cmd/pih/...
./scripts/check.sh
```

真实终端脚本见 [setup](../setup/README.md)。
