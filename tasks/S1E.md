S1E 处理 bug 扫描第 1 轮的跨分区遗留项（各分区报告：/tmp/pih-research/work/S1{A,B,C,D}.out.md；现在 S1A–S1D 都已合并进 master）。逐项先用已有或新写的复现测试确认，再修复：
- S1A #1：同一锁目录经两个不同的绝对挂载路径可以同时拿到 ID 锁（TestSweepSharedMountPathsMustContend）。Go 与 Node 统一采用与挂载路径无关的锁键。
- S1A #2 / #5、S1B B3：Node 侧仍用旧的启动时间判据；hello 与 attach 之间的会话切换竞态，Go 需把调用者请求的目标传入。两侧统一。
- S1A #6：drainMailbox 只领取 host='' 的 CLI 请求，跨主机收件箱（owner 投递 → 目标主机领取 → 回执、定向取消）在生产链路上没有接通。
- S1A #18 / #20、S1B B18：锁文件随开关会话无限增长（32 次留 32 个），代际查找与回收一起修。
- S1B B1 / S1D D1：daemon 需要把出站策略注入宿主。
- S1C #5（新会话 broker 路径）、#9（engine.Config.Updater 为空，helper update now / prerelease 不可用）、#14（终端升级 Gate 为空，需要 daemon 提供跨进程暂停与排空）、#15（切换 Pi 活动版本后宿主池仍用旧入口）。
- S1D：64 MiB 读取基准单次 26.3 ms 超过 B-CPU-3 的 20 ms，确认是否稳定复现，是则修复；#18 有界首尾窗口可能漏读改名记录。
完成后 ./scripts/check.sh、go test -race -count=1 ./...、离线容器全量 E2E（scripts/e2e-container.sh）全部通过。交付逐项结论表。提交带身份参数（baaaaaaaka noreply）。

补充（owner）：上一次执行在 17:19 因模型网关 502 中断，worktree 里留有约 40 个未提交的改动。先 `git status` / `git diff` 审阅这些改动，保留正确的部分继续完成，不要丢弃。
