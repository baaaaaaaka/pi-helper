# 升级

## 更新 pih

在终端运行 `pih upgrade` 获取最新稳定的 pih 发行版。使用 `pih upgrade --include-prerelease` 可包含预发行版，使用 `pih upgrade --version vX.Y.Z` 可指定发行标签。用 `pih --version` 检查随后启动的 CLI 版本。

`pih upgrade` 校验新二进制并在验证启动成功后选择该版本。已运行的服务继续使用此前加载的二进制。需要让后台服务采用已安装版本时，可在控制聊天发 `helper restart now`，等待工作结束后重启。服务起来后用 `pih teams status` 查看运行版本。

在控制聊天发 `helper update now` 可更新到稳定版，发 `helper update prerelease` 可包含预发行版。

如果发行版需要更新启动器或随包提供的桥接扩展，重新运行对应平台的 [安装器](install.md)。

## 更新托管 Pi

可在终端运行 `pih --upgrade-pi`，或用 `pih --upgrade-pi <version>` 指定 Pi 版本。用 `pi --version` 核对下一次启动使用的版本。

安装或升级时，pih 会在 Pi 尚未设置 `selfUpdateCommand` 时将它指向托管升级入口。采用这个设置时，Pi 的 `pi update` 检测到新版本后会调用同一个 `pih --upgrade-pi` 入口。下一次启动的 Pi 进程使用选中的新版本，已运行的 Pi 可以继续使用原版本。

如果 Teams 服务运行托管 Pi，也可以在控制聊天发 `pi update now`。桥接会等活动任务结束再升级，由后台服务接回运行。升级后要重试原任务，可在工作聊天发 `helper retry last`。
