# pi 会话写权

使用 `New(sessionRoot, ident, clock)` 在共享 pi 会话根目录创建锁管理器。
所有主机和 Teams profile 使用同一个绝对根目录。`ident.Host` 是唯一且稳定
的主机标识。会话键是内部会话 ID 或
绝对路径。路径键经 `filepath.Clean`；有符号链接别名时，调用方应在
取锁之前解析成同一路径。

- `Acquire(key)` 取得写权，竞争失败返回 `ErrBusy`。
- `pathHolder.Promote(id)` 返回独立的 ID holder，同时保留路径锁。
  取得 ID 锁后原子发布会话头，发布成功后释放路径锁。打开者取得
  路径锁后须重读会话头，发现 ID 时须先取得 ID 锁才能写入。
- `Holder.Release()` 在调用方停止写入后释放该代。
- `Inspect(key)` 只读返回状态和持有者。确认原写者已停止且无法恢复
  后，可调用结果中的 `Release`。该操作只作用于查询时看到的代。

写权文件位于 `.pih-locks`，以键类型和 SHA-256 命名。硬链接将完整
记录发布到下一代的文件名，每代只有一个成功者。旧代文件保留，
释放仅改变对应代的状态字节，延迟的释放不会影响后续代。
同机进程经 lease 的 PID、启动时间、boot ID 和 PID namespace 判据
确认已退出后，才自动接管。远端记录的年龄和主机心跳不参与仲裁。平台无法确认进程身份时，
沿用 lease 的保守判断。
会话头的发布与崩溃残留清理由持有写权的调用方负责。

```sh
go test -race -count=1 ./internal/core/sessionlease/...
go test -run '^$' -bench . -benchmem ./internal/core/sessionlease/...
```
