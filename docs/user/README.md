# pih 用户文档

本目录说明 pi-helper 的安装、日常操作和故障排查。终端命令用 `pih <子命令> --help` 查看参数。Teams 控制聊天用 `help`，工作聊天用 `helper help` 查看命令。

| 主题 | 文档 |
| --- | --- |
| 安装 pih 和托管 Pi | [安装](install.md) |
| 选择连接方式、模型凭据和默认模型 | [首次运行](first-run.md) |
| 设置 SSH 代理，按配置运行命令 | [代理](proxy.md) |
| 浏览、预览和继续 Pi 会话 | [历史 TUI](history.md) |
| 登录 Teams，启动后台服务 | [Teams 设置](teams-setup.md) |
| 创建会话、提交任务、调整模型和发送文件 | [Teams 命令](teams-commands.md) |
| 将语音和视频片段转成文字 | [语音转写](asr.md) |
| 在 Teams 答案中显示 TeX 和公式图片 | [公式](formulas.md) |
| 更新 pih 或托管 Pi | [升级](upgrade.md) |
| 共享主目录和跨主机接管 | [共享主目录](shared-home.md) |
| 查找配置、代理、接入和 Teams 问题 | [故障排查](troubleshooting.md) |

## 文档维护

以当前发行源码为准。在一次性离线容器运行 `pih --help` 和文档所用子命令的 `--help`，并检查实际退出状态和输出。Teams 聊天命令用测试场景的消息核对。示例中的占位值须替换为用户自己的值。文件路径、模型名和聊天标识会随环境变化。

本模块只有 Markdown。用 `./scripts/check.sh` 检查仓库，用 [安装旅程](../../e2e/install/README.md) 和 [端到端场景](../../e2e/scenarios/README.md) 在离线容器中验证文档描述的行为。
