# H5 场景回归

H5 覆盖 Teams 的语音问答、skills 推送、CLI 轮询与状态、停止与启动、
进度恢复、历史追平、取消、引用、标题及用量统计。

## 接口

- `pih teams run --interval <duration>` 调整控制聊天、活动扫描和活跃聊天的轮询。
- `PIH_TEAMS_ASR_COMMAND` 指定本地转录程序，程序从文件路径读取音频，
  分别支持纯文本和 JSON 标准输出。
- Teams 的 `helper skills` 使用现有订阅和聊天内推送审查接口。

## 不变量

- 省略 `--interval` 时保留引擎自己的轮询档位。显式间隔必须为正值。
- 推送审查绑定到创建审查的聊天。Teams owner 退出时关闭订阅存储。
- 冻结 transcript 校验 SHA-256。每条批准变更指向一整行及 UX 条目。
- 夹具使用独立的 Teams 状态、Pi 会话、fake Graph 和 fake model。

## 测试

从仓库根目录运行：

```sh
./scripts/e2e-container.sh /tmp/pih-research/H5 -run '<H5 测试名正则>' -v
./scripts/check.sh
```

完整 H5 场景名见 `/tmp/pih-research/e2e-run1-group5.txt`。
在离线容器内用 `go test -race -count=1` 检查相关 Go 包。
