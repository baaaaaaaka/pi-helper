# M06 消息目录

`New` 加载内嵌的文案表。初始化一次后可在多个 goroutine 中共享。
`Format` 通过 ID 和位置参数返回文案。`Render` 将文案放入
`RichDoc` 的正文、标题、附注或页脚。适配器负责分片和实际渲染。
`Answer`、`Status`、`User`、`Reconnecting`、`WorkChatCreated`、
`WorkChatReady` 和 `Queued` 提供常见文档的拼接规则。

文案 ID、正文和参数顺序见 `messages/*.jsonl`。`args` 记录 Go
格式化指令的类型和顺序。例如 `ds` 接受整数和字符串。
调用方提供的数据原样插入。品牌替换只应用于冻结的模板。

`testdata/cxp-*.jsonl` 保留 cxp `origin/main` 的
`91d1f01125cd5c866c6cf96c075c16825c2dc90e` 文案和文件、行、字节列。
快照以 Go 字符串解码后的文本保存，多行拼接中的动态字段为参数。
测试验证 ID 与快照一一对应，并逐字比较每条模板和格式化文档。
更新文案时保持现有 ID 稳定，并核对源文件和替换表。

帮助保留源快照。生效文案按 G5、R9、H2 删除技能迁移行、原生
goal 用法和 Codex 专属统计说明。R9 预留命令使用 `Unavailable` 文案。
统计表和模型附注中保留的基准模板可供下游核对 H2、H5。

离线测试

```sh
go test -race -count=1 ./internal/core/catalog/...
go test -run '^$' -bench . -benchmem ./internal/core/catalog/...
```
