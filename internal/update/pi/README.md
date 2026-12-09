# 托管 Pi 和 Node

- `NodeResolver.Acquire` 检测系统 Node。最低版本为 22.19.0。
  系统运行时不可用时，通过资产管理器获取固定的私有发行包。
  内置 pin 是 Linux amd64 的 22.21.1，来自本地 pih 开发用发行包。
  其他平台可注入经验证的 `PrivatePin`。
- `Manager.Upgrade(ctx, version)` 是四个升级入口共用的动作。
  空版本由注入的 `NPM.Latest` 解析。已有版本也可作为回滚目标。
  `SelfUpdateCommand()` 提供 Pi 全局设置的 argv，沿用 Pi 自身的更新检查。
- `AcquireCurrent` 返回固定版本的 Node 和 Pi 入口。
  启动器或宿主在进程退出后调用 `Launch.Close`。
- `Collect` 回收未被引用的旧版本。升级前清理更旧的版本，旧进程关闭最后一个引用时也会尝试清理。

npm 使用独立的暂存目录作为 `--prefix`，并使用 `--ignore-scripts`。
验证 CLI 和 SDK 入口后，安装器在版本锁内写完成标记，并将目录发布为 `versions/<version>`。
每次尝试使用独立目录。旧 npm 进程无法写入重试的目录。
托管入口传入 `Gate`，暂停新输入并等任务完成，再原子替换 `current`。
`current` 保存版本号。已经打开的进程继续使用启动时获取的固定路径。
启动器、CLI、桥接命令和 Teams 在各自模块接入此接口。

测试命令

```sh
GOPROXY=off GOSUMDB=off go test -race -count=1 ./internal/update/pi/...
```
