# Teams 设置

Teams 桥接让你在 Microsoft Teams 提交任务，由 pih 在主机的项目目录中运行 Pi。先完成 [Pi 首次设置](first-run.md)。准备 Microsoft Entra 租户 ID 和有相应委派权限的 Teams Graph 公共客户端 ID。

## 使用配置脚本

先在交互终端运行 `pih teams setup` 查看清单。如尚无 Pi 默认模型，这一步会提示选择模型和思考级别。接着运行适合本机的 bootstrap 脚本，完成 Teams 登录和服务设置。

从发布页下载脚本后，在下载目录运行对应命令。使用发布版脚本时，从命令中去掉 `scripts/` 或 `scripts\`。有源码时，在项目根目录运行下表中的命令。[发行版](https://github.com/baaaaaaaka/pi-helper/releases)

| 平台 | 命令 |
| --- | --- |
| Linux、macOS、WSL | `bash scripts/teams-auth-bootstrap.sh` |
| Windows PowerShell | `.\scripts\teams-auth-bootstrap.ps1` |

脚本询问租户和客户端 ID，执行设备码登录，检查登录缓存，再安装并启动后台服务。运行下载的 PowerShell 脚本可沿用 [Windows 安装步骤](../../README.zh-CN.md#安装和设置-pi) 中先保存到文件、再用 `RemoteSigned` 执行的方式。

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

用上述 `service` 命令安装和启动后台服务。若只想在当前终端临时运行桥接，使用 `pih teams run`。

## 找到控制聊天

```sh
pih teams status
pih teams control
```

首次启动时 pih 创建名称以 `🏠 Pi Control` 开头的控制聊天。打开 `pih teams control` 显示的链接，在 Teams 中发送 `help`。排查后台服务时可另用 `pih teams service status`。

默认情况下，Teams 启动的 Pi 按账号环境解析 PATH。如果项目工具找不到，运行 `pih teams path status --show-path` 查看实际结果。用 `pih teams path explicit "<PATH>"` 设置明确的值，用 `pih teams path mode account-default` 恢复账号默认值。

## 通知

任务完成后，默认在控制聊天提及 owner。使用 Teams Workflow 卡片时，先将 webhook URL 单独保存到仅当前用户可读的文件，再运行：

```sh
pih teams workflow enable --webhook-url-file "<path>"
pih teams workflow test
pih teams workflow status
```

用 `pih teams workflow disable` 关闭卡片。
