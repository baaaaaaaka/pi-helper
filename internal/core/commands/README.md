# M06 命令语法

`ParseControl` 和 `ParseWork` 从聊天文本解析 `Parsed`。
`Form` 区分普通文本、已知命令和未知或已删除的命令。
`Name` 为规范命令名，`Arg` 保留参数原有大小写，`Prefix` 标识前缀。
调用方持有原始文本，遇到普通文本时可直接传给 Pi。
群聊调用方可以先用 `StripPiMention` 去除 `@pi`。

`ControlHelp` 和 `WorkHelp` 从 catalog 选择简版或完整版。
命令处理、权限检查和回复发送由接入本包的引擎负责。
R9 保留 `Goal` 语法供引擎使用统一的未开放回复。

`pi` 接受已知短名，无法识别的文本按旧 `codex` 前缀规则交给 Pi。
Control chat 中裸 `p` 选择工作区，`pi p` 和 `!p` 继续会话。
`pi update now` 返回 `PiUpdate`。旧管理专用命令沿用 `helper` 或裸命令。
`pi-helper`、`assistant` 和 `helper` 使用同一套前缀规则。
`thinking` 是 `effort` 的别名。已删除的命令沿用 cxp 的拒绝规则。

离线测试

```sh
go test -race -count=1 ./internal/core/commands/...
go test -run '^$' -bench . -benchmem ./internal/core/commands/...
```
