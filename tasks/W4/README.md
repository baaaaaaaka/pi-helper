# W4 Windows 升级与安装回归

## 职责与接口

- provider 的 `Manager.SecretGet` 首次读取 rc.1–rc.3 密钥时检查旧批准归属。
- `install.ps1` 的 `Publish-Runtime` 修复归档哈希对应的运行时，并发布
  固定路径的 bridge 与 `current` 指针。用 `-Verbose` 查看发布阶段。

## 不变量

- 发布锁文件为空。升级扫描只对足以包含 SQLite 头的文件读取内容。
  旧配置可以使用任意文件名。同一旧密钥有多处批准时拒绝自动迁移。
- Windows 安装器直接启动系统 tar。原生进程收到相对归档名与封闭的标准输入，
  解包上限为 30 秒，终止等待上限为 5 秒。
- 安装器验证归档中的必需条目后才修复版本目录。从哈希目录开始按相对层级
  检查父目录，遇到重解析点就终止。bridge 发布成功后才更新 `current`。

## 测试

在仓库根目录运行以下命令。

```sh
./scripts/check.sh
go test -race -count=1 ./internal/provider/... ./e2e/install/...
```

在 Windows 原生环境运行相同的 Go 包测试。通过 WSL 验证时，可交叉编译
两个测试二进制，在对应包目录启动，并给安装测试提供原生 PowerShell。
安装测试使用带空格的归档、带别名的路径，并验证无效归档无法发布指针。
