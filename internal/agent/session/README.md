# Pi 会话读取

`session` 读取 Pi 的 JSONL 会话，发现会话文件，并按 entry ID 对账。
它返回原始树记录，包括分支和元数据 entry。会话头用于建立身份。

## 接口

- `Open(path)` 从文件开头读取。`Resume(path, checkpoint)` 从已保存的检查点恢复。
- `Reader.Next(ctx, budget)` 返回 entry、检查点和错误。`budget` 以字节计，
  默认 256 KiB，上限 4 MiB，每次最多扫描 1,024 条完整记录。
  空批次可能表示本次预算用尽，或者最后一行暂时缺少换行。
- `Reader.SessionID()` 返回解析符号链接后的绝对路径与会话头 ID。
- `NewDiscovery(root)` 建立目录发现器。`Discovery.Next(ctx, budget)` 返回
  新发现的路径和本轮结束标记。预算按目录检查与目录条目计数。
  提前结束巡检时调用 `Close()` 释放目录句柄。

## 不变量

- 在 64 KiB 内跳过首个会话头前的空行和损坏行。第一个有效条目必须为会话头。
  找到完整会话头后才提交检查点。
- 检查点只在换行后提交，包含字节偏移、行号、设备号、inode 或 Windows file ID、
  会话头 ID、最近的 entry ID 和定长校验摘要。检查点可写入类型化列。
- 未完成的行只在进程内留存。增长时扫描新增字节，并用定长窗口验证文件连续性。
  一行最多保留 64 MiB。长记录的原始字节交给调用方在解码时检查。
  超过上限时只返回树字段，从 Pi 普通记录的前缀或扩展记录的后缀读取。
- 文件替换、缩短或校验不匹配会触发分批重扫。最近 4,096 个 entry ID
  用于对账；恢复后可直接核对检查点中的 ID。更早的记录可能重放，
  镜像调用方按（内部会话标识、entry ID、binding）进行持久去重。
- `ParentID` 表示分支关系。Pi 在分支切换后写入下一条 entry 时，文件才反映切换。
- 目录发现比较目录身份和 mtime，只重枚举发生变更的目录。已知文件的内容变化
  由读取方跟踪。目录布局支持 Pi 项目目录和根目录下的 JSONL。

## 测试

```sh
go test -race -count=1 ./internal/agent/session/...
go test -run '^$' -bench '^Benchmark(Discovery100K|Read64MiBLine)$' -benchmem -benchtime=1x ./internal/agent/session
./scripts/check.sh
```
