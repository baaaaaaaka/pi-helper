# H2 端到端回归

H2 检查安装入口、Teams 语音编辑、Workflow 控制命令、搬家和会话镜像。
场景使用生产 CLI 和 Pi，通过一次性离线容器连接 fake Graph 和 fake model。

搬家时，新 owner 根据原有 Pi 会话头校验复制后的路径。SQLite 保留
镜像来源 ID 和去重键。镜像越过已结束的坏记录，等到半行补齐再发布。
Workflow 按顺序处理邮箱和控制聊天的变更，CLI 从当前 owner 库读取设置。

场景等待 Graph 消息、模型事件或 SQLite 检查点。差分校验冻结样本的
SHA-256，只接受 [已批准差异](../../baseline/APPROVED-DIFFS.md)。

```sh
pattern=$(awk '/^Test/{printf "%s%s", sep, $1; sep="|"}' /tmp/pih-research/e2e-run1-group2.txt)
./scripts/e2e-container.sh /tmp/pih-research/H2/run -run "^($pattern)$" -v -parallel 3 -timeout 6m
go test -race -count=1 ./e2e/scenarios/... ./e2e/diff/...
./scripts/check.sh
```
