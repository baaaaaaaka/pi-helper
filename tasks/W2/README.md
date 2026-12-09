# W2 跨平台回归

W2 修复 Windows 安装器的运行时修复路径，并验证 macOS 使用的 Unix
SSH 隧道停机逻辑。入口是 `install.ps1` 和 `(*Tunnel).Stop(grace)`。

## 不变量

- 安装器按发布归档的哈希定位运行时。修复时从哈希目录向下检查已知条目的
  父目录，在创建下一级目录前拒绝重解析点。目录检查不依赖路径的拼写。
- Windows 回归测试使用含父目录别名的安装路径。PowerShell 有 15 秒执行上限，
  继承输出管道至多额外等待 2 秒。超时报告包含已捕获的输出。
- SSH 测试子进程先注册 SIGINT 处理，再通过管道报告就绪。请求停机后子进程
  必须以 255 退出，`Stop` 返回成功。进程自行以 255 退出时，`Stop` 返回原错误。

## 测试

在仓库根目录运行以下命令。

```sh
./scripts/check.sh
go test -race -count=1 ./e2e/install/... ./internal/proxy/ssh/...
```

Windows 从 `e2e/install` 目录运行交叉编译的 `install.test.exe -test.v -test.count=1`。
macOS 在原生环境运行 SSH 包的 race 测试。Linux 上可用 `GOOS=darwin GOARCH=amd64`
对该包运行 `go vet` 和 `go test -c`。
