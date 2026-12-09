# M19 首次运行与 R1 回归

`Flow.Run` 按顺序执行代理选择、Pi 安装、凭据检查、登录或 provider 包配置、
模型选择和推荐配置。CLI 注入代理、安装、Pi SDK 和 provider 包操作。
`TeamsDefault` 只执行终端模型选择。选择 0 时保留未设状态。

- Pi 已有可用模型时跳过登录。用 API key 登录时，验证模型端点接受凭据后才写入 Agent 目录。
- Agent 目录的设置锁沿用 Pi 的过期时间。pih 写者用进程锁避免误回收，并在发布前核对 Pi 锁的归属。
- API key 登录在下次尝试时清理遗留暂存目录。只有成功完成模型请求后才导入凭据。
- 下载、解压和 npm 安装向 stderr 输出逐行进度。复用已安装版本时跳过这些提示。
- provider 清单支持本地路径、file: URL、HTTP(S) 和 HTTPS Git。输入有误时重新询问地址。
- 失败时显示当前步骤及处理方法，并允许重试。重试安装时复用已经选好的代理。
- 只在 Pi 缺少全局默认模型时提示。模型和思考级别来自 Pi。
  provider 包可标记推荐模型，并指定菜单默认项。
- R10 的推荐配置回调留空时没有提示。
- 终端输入按行读取，避免提前消耗交给 Pi 登录的终端输入。

```sh
go test -race -count=1 ./internal/setup/... ./internal/cli/... ./internal/update/pi/... ./internal/assets/... ./internal/provider/... ./node/pih-control/...
```

Linux 测试用 PTY 驱动对话，并注入登录、provider 拒绝、超时和导入失败。
CI 的 Node 22 测试覆盖完成保存后退出、Pi 原生退出码和定向警告过滤。
`testdata/expect.py` 提供离线集成测试。在有 Pi 1.8.0、Node 22.19+ 和 Python 3
的一次性 Linux 容器内，设置 `PIH_PI_ENTRY` 和 `PIH_EGRESS_DIR`，
将预先构建的测试二进制及 pi-helper 链接所在目录加入 PATH，运行：

```sh
python testdata/expect.py /smoke/pih /smoke/pi-helper
```

脚本使用临时 home，模型端点使用容器内的回环地址。
