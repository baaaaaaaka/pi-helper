# Teams 设置

Teams 桥接让你在 Microsoft Teams 提交任务，由 pih 在主机的项目目录中运行 Pi。先完成 [Pi 首次设置](first-run.md)。准备 Microsoft Entra 租户 ID 和有相应委派权限的 Teams Graph 公共客户端 ID。

## 使用配置脚本

如果已有项目源码，在仓库根目录运行适合本机的脚本：

| 平台 | 命令 |
| --- | --- |
| Linux、macOS、WSL | `bash scripts/teams-auth-bootstrap.sh` |
| Windows PowerShell | `.\scripts\teams-auth-bootstrap.ps1` |

脚本询问租户和客户端 ID，执行设备码登录，检查登录缓存，再安装并启动后台服务。

## 手动配置

在命令中替换租户和客户端 ID。终端会显示设备码登录地址和代码，按提示用自己的 Teams 账号登录。

```sh
pih teams auth config --tenant-id "<tenant-id>" --client-id "<client-id>"
pih teams auth
pih teams doctor --live
pih teams setup
pih teams service doctor
pih teams service bootstrap
pih teams service start
```

如果使用单独的读取客户端，给 `auth config` 加上 `--read-client-id "<read-client-id>"`，再分别运行 `pih teams auth read` 和 `pih teams auth full`。两个客户端使用同一 Teams 账号。可以分别用 `pih teams auth read-status` 和 `pih teams auth status` 检查登录状态。

`pih teams setup` 在终端打印设置清单，并在需要时提示选择默认模型和思考级别。启动后台服务使用上述 `service` 命令。若只想在当前终端临时运行桥接，使用 `pih teams run`。该命令在前台运行。

## 找到控制聊天

```sh
pih teams status
pih teams control
```

首次启动时 pih 创建名称以 `🏠 Pi Control` 开头的控制聊天。打开 `pih teams control` 显示的链接，在 Teams 中发送 `help`。排查后台服务时可另用 `pih teams service status`。

默认情况下，Teams 启动的 Pi 按账号环境解析 PATH。如果项目工具找不到，运行 `pih teams path status --show-path` 查看实际结果。用 `pih teams path explicit "<PATH>"` 设置明确的值，用 `pih teams path mode account-default` 恢复账号默认值。
