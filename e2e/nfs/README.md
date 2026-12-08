# L2 双主机 NFS 实验台

`run.sh` 使用三个一次性 Docker 容器。内核 NFS 服务端导出匿名卷，
两个客户端在独立网络、挂载和 PID 命名空间内以 NFSv3 和 NFSv4.2
挂载同一目录。Docker 网络只供实验台内部使用。挂载验证协议版本、
共享文件和硬链接，保留 NFS 锁及默认的 close-to-open 一致性。

## 运行

在仓库根目录运行，参数为已有的可写目录。

```sh
./e2e/nfs/run.sh /tmp/pih-research
go test -race -count=1 ./e2e/nfs/...
```

需要可运行 privileged 容器的 Linux Docker、启用 NFSv3/v4.2 的内核、
本机 Go 和 C 编译器、缓存好的 Go 模块、本机 `strace`，以及本地
`cxp-drill-nfs:20261105` 镜像。镜像需含 Bash 和 Debian NFS 工具
（含 `nfsdcld`），运行库需与本机 `strace` 兼容。Node 和 pi 默认
使用 `~/.local/share/pih-dev/node` 和 `pi-1.8.0`，可通过
`PIH_NFS_IMAGE`、`PIH_NFS_NODE`、`PIH_NFS_PI` 指定已有资产。
脚本不下载资产。退出时清理容器、网络和匿名导出卷。运行日志、
追踪和二进制保留在参数目录下的 `pih-nfs.*` 中。

## 验证内容

- 容器内以 `-race` 运行已移植的 cxp `TestMultiHostContention`。
  两个客户端各运行 120 秒，再合并验证 generation 和 fencing 事件。
- CLI mailbox 在业务 WAL 提交后、结果发布前退出。另一台机器取得
  owner lease，复制业务快照，回写已保存结果。回执确认后队列为空。
- 远端收件箱在副作用同步后、回执写入前退出。恢复将无接纳证据的
  请求标为 `unknown`，且没有重投。两台机器分别验证崩溃前后的状态。
- 会话写者由 `SIGSTOP` 冻结。另一台机器接管独立的心跳 lease 后仍
  不能取得会话写权。原写者恢复后继续写入，释放后另一台才可以写入。
- 真正的 `pih daemon run` 使用共享状态和 fake Graph。A 持有 WAL、
  B 待机。A 被 `SIGKILL` 后，B 接管并打开新 generation 的 WAL。
  系统调用追踪检查 B 待机时未打开旧 DB/WAL，接管时只以只读方式
  打开旧 DB/WAL 来复制快照，且未打开旧 SHM。

mailbox 测试沿用 `internal/core/exchange/recovery_test.go` 的崩溃边界，
通过生产 exchange 和 store 接口注入退出。当前 daemon 尚未调用
跨主机收件箱接口。P1-8 的远端工具提问、两端抢答和按 run 定向取消
需等待应用层接线。直接运行 Go 包测试仅执行追踪校验单测，完整
验收使用上述容器入口。
