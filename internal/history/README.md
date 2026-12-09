# M17 历史目录

`Catalog` 将 Pi 会话按项目列出，通过 M08 发现文件并读取 JSONL。
列表使用会话头的工作目录、原生名称和 `parentSession`。扩展使用同一父路径字段时，
其会话也会列在父会话下。预览显示最后记录的 Pi 分支和可见消息。

- `NewCatalog(Config)` 接收会话根目录、本机缓存路径、字节预算和诊断回调。
- `Recent(ctx, cwd)` 读取有限的最近会话和当前项目页。
- `Initial(ctx, publish)` 在完整索引构建期间发布最近页。`Refresh(ctx)` 返回完整快照。
- `Preview(ctx, id, limit)` 读取缓存预览或会话文件。`VerifyIdentity` 核对当前会话头。

身份由 M08 的规范化文件路径与 Pi 会话头 ID 组成。调用方将返回的快照视为只读。
目录时间戳用于发现变更。目录变更时重新枚举路径，至少按最近页和轮转批次检查已知文件。
相同的目录时间戳在重启后仍可用，超预算淘汰的冷条目不会触发完整扫描。

SQLite 缓存默认上限 512 MiB。写入事务先淘汰旧预览，再淘汰冷目录条目。
无法读取缓存时从原始会话提供最近页。确认损坏后，后台重建派生索引。
文件头未写完时记录路径，后续刷新会跟踪它，列表等有效会话头出现后才显示。
摘要从前部读取首条提示，从尾部最多 256 KiB 查找最近改名。只读缓存遇锁立即返回。
预览最多处理 100,000 条 entry，超限返回错误。进程内保留有界分支树和检查点，
文件追加时先验证检查点再继续扫描。重写或缓存淘汰后重读。
Pi 会话文件只读。缓存诊断回调可以从不同工作协程调用。

```sh
go test -race -count=1 ./internal/history/...
go test -run '^$' -bench BenchmarkPreviewAfterAppend -benchmem ./internal/history
./scripts/check.sh
```
