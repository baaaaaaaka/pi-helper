# L3 安装和首次运行

`install.sh` 和 `install.ps1` 校验发布文件的 SHA-256，安装 pih 与
`pi` 命令，并更新用户 PATH。POSIX 安装使用独立的默认目录，保留
用户另外安装的 Pi。交互安装调用 `pih setup`。管道安装从控制终端
读取输入。无终端时先部署文件，用户可在终端重跑安装器以完成配置。

## 发布接口

同一发布包含平台二进制 `pih_<版本>_<系统>_<架构>[.exe]`、
`pih_runtime_<版本>.tar.gz` 及包含两项校验值的 `checksums.txt`。
从同一个版本的源码打包以下路径。

```sh
tar -czf "pih_runtime_${version}.tar.gz" \
  node/pi-launcher/src node/pih-control/src node/pih-host/src \
  node/pih-bridge/package.json node/pih-bridge/src
```

`PIH_RELEASE_BASE` 和 `PIH_API_BASE` 可指向测试文件服务器。
私有 Node 下载仍用固定哈希。容器通过本地 CONNECT 提供该资产和
Pi 的版本检查结果，通过 `NPM_CONFIG_REGISTRY` 提供 npm 包。

## 不变量

- 校验两项发布资产后才替换安装文件。同内容发布保留现有文件。
- `pih setup` 先选择代理，再准备 Node、托管 Pi 和模型配置。
- `pih-bridge` 的本地全局包路径保持稳定。安装器在 setup 完成后
  用 Pi 的包命令登记该路径。
- `pi` 通过 `pih run -- pi` 使用托管版本。原生更新命令读取
  `selfUpdateCommand` 并切换同一个托管版本指针。

## 测试

```sh
go test -race -count=1 ./e2e/install/...
./scripts/check.sh
e2e/install/container.sh <已存在的可写暂存目录>
```

容器入口使用本地 `golang:1.25.11-bookworm`、Go 模块缓存、
`xz` 和 `~/.local/share/pih-dev` 中的 Node 与 Pi 1.8.0 资产。
`PIH_DEV_ASSETS` 可覆盖资产目录。测试容器只挂载安装归档，
启动时的 PATH 无 Node、Pi 或 pih。PTY 测试按提示和响应同步。

当前分支的 `pih history tui` 是 M17 占位命令。容器验收在该步骤
失败，之前验证对话记录、升级及重复安装。M10 启动器仍需要 CLI
接线。M13 的私有 Node 固定资产当前覆盖 Linux x64。
