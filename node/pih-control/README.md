# pih-control

M09 的进程内控制。Submissions 包装当前 AgentSession 和 SessionManager，
以原生消息对象记录归属。write-barrier 为托管路径协调跨进程写权。

## 接口

`Submissions.use` 安装回合钩子。宿主将 SessionManager 包装后交给 SDK。
`installWriteBarrier` 适用于每个宿主一个 Node 进程。传入会话根路径、
主机与进程身份、时钟和随机源。应用必须在打开会话前 pin，关闭时释放。

ID 锁键是规范绝对路径、NUL 和 Pi ID 拼接后的 SHA-256 十六进制串，
作为 Go sessionlease 的 ID 键。Pi 默认项目目录沿用 Go 会话根。
外部 JSONL 以实际父目录定位写锁。锁记录仍使用 M02 的代际布局。
同步写可以在 Pi 的同一次调用里完成取锁和发布，故 Node 直接执行
硬链接协议，减少每次取锁的 Go 子进程开销。

## 不变量

有归属的原生 user message 对应一个 pih.input entry。
宿主从真实 assistant entry 取得 pih.run 的 final。取消 Teams 排队项
只移除该项。刷新和原生 prompt 准备期间同样可取消。运行项用 AgentSession 的 abort。
Pi 缺少续跑成员时，原生队列留到下一次输入，宿主报告 `continuation unavailable`。
新文件先在同目录暂存，取得 ID 锁后原子发布，最后释放路径锁。
追加失败回滚到原文件长度。Linux boot ID 和 PID namespace 一致时，
即使主机标签不同，也能检查原进程是否已经退出。僵尸进程不能继续写入。
同一开机周期内，macOS 用 boot session UUID 和 `ps` 确认持有者。
Windows 使用与 Go 相同的注册表 BootId 和进程 FILETIME。
当前版本的写屏障拒绝会话目录内的异步写方式 open 和写入流。
写屏障拒绝为带硬链接的会话取锁，也拒绝创建指向受保护会话的硬链接。
读取会话头时跳过空行和损坏行，第一个可解析条目必须是会话头。

## 测试

在 [pih-host README](../pih-host/README.md) 所述容器中运行
`./node/pih-host/test/run.sh`。真实 Pi 写屏障测试
由 Go helper 验证双向锁冲突，短写注入验证 ENOSPC 回滚。
取消用例沿用 cxp 基准，源路径与 commit 见 pih-host README。

用 Node 22.19 或更高版本运行 `node --test node/pih-control/test/identity.test.ts`。

## P4 编译缓存

`startCompileCache` 在宿主和启动器加载 Pi 前启用 Node 22 编译缓存。
Go 启动的模型目录、配置、探针、公式和 npm 进程通过预加载使用同一实现。
Pi 进程使用同一 V8 内存回收参数，供 Node 复用同一个字节码分区。
预加载在运行子命令之前恢复原有 `NODE_OPTIONS`。

缓存位于 pih 缓存目录的 `node-compile` 子目录。Node 和 Pi 版本决定缓存分区。
非 Pi 工具用独立分区。没有包版本的外部入口用入口路径隔离。
缓存发布后清理到 64 MiB 和 8192 个字节码文件以内。并发写入期间可以暂时超过上限。
缓存根目录超出保留数量时，优先保留活跃分区并清理其他分区。缓存不可用时继续启动。Node 自带的 `NODE_DISABLE_COMPILE_CACHE` 和
`NODE_COMPILE_CACHE` 设置优先。用户指定的外部缓存由用户管理。

在有 Node 22 的离线容器中运行 `go test -race -count=1 ./node/pih-control/...`。
用 `go test -run '^$' -bench BenchmarkPiImport -benchmem ./node/pih-control/...`
对比未启用缓存和已预热缓存的 Pi 导入 CPU。
基准需要设置 `PIH_PI_ENTRY`，指向已安装 Pi 包的 `dist/index.js`。
