# M19 首次运行

`Flow.Run` 按顺序执行代理选择、Pi 凭据检查、登录或 provider 包配置、
模型选择和推荐配置。CLI 注入 Pi SDK、代理和 provider 包操作。
`TeamsDefault` 只执行终端模型选择。选择 0 时保留未设状态。

- Pi 已有可用模型时跳过登录。登录成功后重新检查可用模型。
- 只在 Pi 缺少全局默认模型时提示。模型和思考级别来自 Pi。
  provider 包可标记推荐模型，并指定菜单默认项。
- R10 的推荐配置回调留空时没有提示。
- 终端输入按行读取，避免提前消耗交给 Pi 登录的终端输入。

```sh
go test -race -count=1 ./internal/setup/...
```

Linux 单测用真实 PTY 驱动对话，并注入登录、provider 拒绝、超时和导入失败。
`testdata/expect.py` 提供离线集成测试。在有 Pi 1.8.0、Node 22.19+ 和 Python 3
的一次性 Linux 容器内，设置 `PIH_PI_ENTRY` 和 `PIH_EGRESS_DIR`，
将预先构建的测试二进制及 pi-helper 链接所在目录加入 PATH，运行：

```sh
python testdata/expect.py /smoke/pih /smoke/pi-helper
```

脚本使用临时 home，模型端点使用容器内的回环地址。
