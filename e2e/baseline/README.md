# G5 差分登记

职责是审阅 M25c 的 46 个候选场景，按冻结行登记 UX-DIFF 明确批准的变化。
M25c 的离线容器原始差分来自 /tmp/pih-research/M25c.yND8QrmU 中
的 container-full.jsonl 及 container-rerun*.jsonl。每个场景使用最后一次完整的运行。
未获批准的差分及其定位见 [PORT-STATUS.md](../scenarios/PORT-STATUS.md)。

## 接口与不变量

- [APPROVED-DIFFS.md](APPROVED-DIFFS.md) 的 TSV 依次存 UX 编号、冻结路径、
  从 1 开始的冻结行号、完整原行和完整期望行。正文引用对应 UX-DIFF 条目。
- 比较器读取 MANIFEST 的 SHA-256，验证冻结原文，然后应用该路径的非重叠编辑。
  测试继续对比相邻内容、顺序、消息引用及 fixture 值。
- 有独立来源的一次字段变更要能对应具体 UX 原文。附行登记只覆盖附行，goal
  和迁移报告的删除只覆盖这些功能的专用消息。纯新增的测试输入留在差分中。

## 测试

```sh
PIH_CXP_BASELINE_REPO=/home/baka/project/codex-helper \
  go test -race -count=1 ./e2e/scenarios/... ./e2e/diff/...
./scripts/check.sh
```

冻结行与场景登记可在宿主机校验。真实流程按 [场景说明](../scenarios/README.md)
在一次性离线容器中运行。

## R5 核对

- 模型和 effort 继续使用 cxp 的生效范围与帮助文案。按 R3 从模型摘要、
  忙碌状态和模型或 effort 的帮助及回复中删去中断并继续的承诺。
- 按 C1、C2、C5 和 R1 使用 Pi 默认模型、实际 provider 和
  `provider/model` 选择器。未知模型及已删除模型命令引用 Pi 的配置。
- 默认命令的状态、设置、重置和帮助恢复 cxp 的 Teams 范围文案；
  C5 仍由配置场景检查 Pi 设置写入。模型列表恢复原行格式和 `verified`
  描述，未解析默认模型时保留 `exact slug unavailable`。
- 离线场景使用缺少公式依赖的 npm 夹具。公式场景使用独立夹具检查安装和渲染；
  重启场景仍计量三代进程的累计 CPU，默认门槛为 5 参考秒。

```sh
go test -race -count=1 ./internal/core/catalog/... ./internal/core/engine/...
PIH_E2E_COLD_CONTROL=1 ./scripts/e2e-container.sh "$scratch" -timeout=30m -parallel=4
```
