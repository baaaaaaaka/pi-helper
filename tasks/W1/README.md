# W1 原生平台回归

W1 负责修复 CI run 48339755863 在 Windows 和 macOS 上发现的回归。
涉及安装器、宿主、CLI、Pi 会话读取、provider 发布、设置文件和 ASR 测试。

- PowerShell 安装器使用系统的 tar 解包缺失的运行时文件。
- fork 首次发布和重放返回同一个规范会话 ID。读取完整会话和尾部时都核对路径与头 ID。
- provider 持有配置锁和目标锁。恢复同一目标时复用已持有的锁。
- Pi 设置先核对锁目录的身份，关闭目录句柄后删除锁目录。pih 写入互斥锁覆盖整个操作。
- 宿主切换测试使用各平台的正常宿主传输。ASR 测试用队列事件和注入的时钟验证准备流程。

将 CI 使用的 Node 22.21.1 放入 PATH，然后在仓库根目录运行以下命令。

```sh
./scripts/check.sh
go test -race -count=1 ./e2e/install ./internal/app ./internal/asr ./internal/cli ./internal/core/piagent ./internal/provider ./internal/setup
go test -race ./...
```

Windows 可用 `GOOS=windows GOARCH=amd64 go test -c` 编译后在各包目录运行原生测试程序。
macOS 在 Linux 上用 `GOOS=darwin GOARCH=amd64 go vet ./...` 和 `go build ./...` 交叉检查。
将 Linux 的 `TMPDIR` 指向目录符号链接，再运行 app、CLI、piagent 和 provider 测试以覆盖路径别名。
