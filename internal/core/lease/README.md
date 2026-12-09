# Teams owner lease

`Acquire(ctx, Config)` 取得指定 Teams 状态域的 owner 写权。
`Read(anchor)` 只读查询当前代。调用方应在打开业务库前完成
`WaitQuiet()` 和接管准备，并调用 `Activate()`。写事务前调用
`Check()`，Graph 写请求前调用 `Verify()`，关闭库后调用 `Release()`。

每代由同目录的硬链接仲裁。接管方使用本机单调时钟观察心跳。
跨主机接管使用独立的库和 WAL。状态域目录中的 `DISABLED`
文件阻止新 owner，当前 owner 在停机时完成收尾并释放写权。
主机名相同但 boot ID 不同的 contender 按远端租约等待并复制数据库。
最后一次激活之后的可识别损坏槽会阻止接管，保留业务库和 WAL。

Windows 使用原生进程句柄核对 PID 和 FILETIME。探测权限不足时保留锁。

```sh
go test -race -count=1 ./internal/core/lease/...
```

双客户端 NFS 用例使用 `LEASE_MULTIHOST_DIR`。两个客户端在同一个
共享测试目录运行 `TestMultiHostContention`，分别设置不同的
`LEASE_MULTIHOST_HOST`。两端退出后，在同一目录设置
`LEASE_MULTIHOST_VERIFY=1`，再次运行该用例验证两端的事件日志。
