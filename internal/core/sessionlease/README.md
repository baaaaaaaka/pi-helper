# pi 会话写权

使用 `New(sessionRoot, ident, clock)` 在共享 pi 会话根目录创建锁管理器。
所有主机和 Teams profile 使用同一共享根目录，各主机可以挂载到不同位置。
`ident.Host` 是唯一且稳定的主机标识。根目录内的路径键和
`SessionKey(root, path, id)` 使用相对路径，Go 和 Node 使用同一格式。
调用方在调用前解析符号链接。 共享同一根目录的写者必须使用相同的锁协议。

- `Acquire(key)` 取得写权，竞争失败返回 `ErrBusy`。
- `pathHolder.Promote(id)` 返回独立的 ID holder，同时保留路径锁。
  取得 ID 锁后原子发布会话头，发布成功后释放路径锁。打开者取得
  路径锁后须重读会话头，发现 ID 时须先取得 ID 锁才能写入。
- `Holder.Release()` 在调用方停止写入后释放该代。
- `Inspect(key)` 只读返回状态和持有者。确认原写者已停止且无法恢复
  后，可调用结果中的 `Release`。该操作只作用于查询时看到的代。

写权文件位于 `.pih-locks`，以键类型和 SHA-256 命名。硬链接将完整
记录发布到下一代的文件名，每代只有一个成功者。单调递增的
`.head` 记录已发布代，发布后重读它以拒绝过时代认领；`.gc` 记录
已回收范围。正常释放后每键最多保留两个代际文件和两个进度文件。
释放仅改变对应代的状态字节，延迟的释放不会影响后续代。
同机进程经 lease 的 PID、启动时间、boot ID 和 PID namespace 判据
确认已退出后，才自动接管。Windows 的 Go 与 Node 记录相同的注册表 BootId
和进程 FILETIME。同名主机的不同启动 ID 无法证明旧执行器已经停止。
远端记录的年龄和主机心跳不参与仲裁。
会话头的发布与崩溃残留清理由持有写权的调用方负责。

```sh
# Windows 原生联测需要 PATH 中的 Node 22.19 或更新版本。
go test -race -count=1 ./internal/core/sessionlease/...
go test -run '^$' -bench . -benchmem ./internal/core/sessionlease/...
```
