# 资产管理器

- `New(root, client)` 接收缓存根目录和已经完成代理配置的 HTTP 客户端。
- `Asset` 固定主 URL、镜像、SHA-256、字节数和格式。`ID()` 返回完整哈希和格式。
- `Acquire(ctx, pin)` 返回已校验的文件或解包目录及其引用。使用者结束后调用 `Close`。
- `Collect(keep)` 保留指定 ID 和被引用的资产。回滚时重新获取保留的旧 pin。
- `KindOf` 返回 `network`、`checksum`、`disk` 或 `unsupported`。

每个下载写者使用独立目录。断线留下的前缀经 rename 交给一个新写者，
再用 Range 续传。完整的体积和哈希都匹配后才解包和发布。两个写者可以同时
准备同一资产，由目录 rename 决定发布者。回收先原子移出发布目录，
再删除文件。缓存内容用完前须持有引用，共享文件系统需要可靠的文件锁和 rename。
再次获取归档资产时，校对解包内容和 Unix 所有者的执行位。损坏的解包目录
在最后一个引用释放后可用保留的归档重建。完整归档优先于下载残片。写者锁使回收可以跳过进行中的下载，
并清理已退出写者留下的工作目录。

支持单文件、tar.gz、tar.xz 和 ZIP。tar.xz 使用主机已有的 `xz`。
归档会剥去一层发布目录，跳过链接，限制条目数和解包大小。需要连接或读取
超时时，由注入的客户端或上下文提供。

测试命令

```sh
GOPROXY=off GOSUMDB=off go test -race -count=1 ./internal/assets/...
GOPROXY=off GOSUMDB=off go test -run '^$' -bench BenchmarkVerifyDownload -benchmem ./internal/assets
```
