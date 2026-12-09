# 故障排查

| 现象 | 检查和处理 |
| --- | --- |
| 找不到 `pih`，或 `pi` 指向旧安装 | 打开新终端，检查安装目录在 PATH 中的位置。参见 [安装](install.md) |
| 初次启动找不到可用模型 | 在交互终端运行 `pih setup`，完成凭据配置。用 `pih doctor` 查看配置路径、代理模式、Pi 目录和托管版本 |
| SSH 代理失败 | 用 `pih proxy doctor` 检查 `ssh`。核对 SSH 主机、用户及端口，检查是否用错 profile。详情见 [代理](proxy.md) |
| 历史面板提示本机 daemon 不可用 | 在另一终端运行 `pih daemon run`，或检查已配置的本机 Teams 服务。重新接入已有会话 |
| Teams 找不到控制聊天 | 用 `pih teams status` 检查是否已配置、哪个主机在运行。用 `pih teams control` 找到链接。新配置参见 [Teams 设置](teams-setup.md) |
| Teams 登录失效 | 用 `pih teams auth status` 查看缓存状态。需重新登录时运行 `pih teams auth --force`，再用 `pih teams doctor --live` 验证。单独配置读取客户端时也检查 `pih teams auth read-status` |
| Teams 很久没有回复 | 在工作聊天发 `helper status`，并在终端运行 `pih teams status` 和 `pih teams service status`。任务失败或中断时，先检查最近回复和文件改动，再决定是否发 `helper retry last` |
| Teams 能运行 Pi，但找不到项目工具 | 用 `pih teams path status --show-path` 查看服务解析的 PATH，按 [Teams 设置](teams-setup.md) 调整 |
| 语音未送给 Pi，或公式只显示代码 | 按回复检查失败原因。参见 [语音转写](asr.md) 和 [公式](formulas.md) |

在尚未配置 Teams 的环境中，`pih teams status` 输出：

```text
Teams is not configured.
```

`pih teams doctor`、`pih teams status` 和普通 `pih teams control` 可用于本地检查。需检查远端权限时使用 `pih teams doctor --live`，它会访问 Microsoft Graph。

如果帮助中列出的命令返回 `unavailable in this build`，请使用当前可用的入口。例如，使用 `pih run` 为命令建立代理，使用 `pih` 预览会话历史。

## 日志

- 前台运行时，pih 将诊断输出到终端的标准错误。
- systemd 用户服务可用 `journalctl --user -u pih-teams.service` 查看。
- Linux 本地 supervisor 将日志写入系统用户缓存目录下的 `pih/service/local-supervisor.log`。Linux 默认路径是 `~/.cache/pih/service/local-supervisor.log`。
- macOS 用 `pih teams service status` 检查 LaunchAgent `com.pih.teams`。Windows 和使用计划任务的 WSL 配置可在任务计划程序中查看名称以 `Pi Helper Teams Bridge` 开头的任务。
