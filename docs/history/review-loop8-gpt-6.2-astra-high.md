**现稿尚未满足全部要求。P0、P1 可以继续，进入 P2 前应先修正会话身份。** pi 允许两个项目使用相同的会话 ID。按现稿实现，发给 A 项目的 Teams 输入可能通过目标核对，进入 B 项目。

本轮只读核对了 pi `1.8.0 / 7bfd08b` 和 cxp 本地 `origin/main / 91d1f011`。未运行探针，未修改文件或操作服务进程。下文 A、P、U 分别指 [ARCHITECTURE.md](/home/baka/project/pi_harness/261207_try_pi_harness/docs/ARCHITECTURE.md)、[PLAN.md](/home/baka/project/pi_harness/261207_try_pi_harness/docs/PLAN.md)、[UX-DIFF.md](/home/baka/project/pi_harness/261207_try_pi_harness/docs/UX-DIFF.md)。

### 第 7 轮逐项复核

| 上轮项 | 判定 |
|---|---|
| B1 取消误删其他输入 | **已处理。** A:197–205 改用句柄精确移除，P:156 检查图片、自定义消息及送达次数。上游依赖已列 Q7。 |
| B2 输入归属和 `handled` | **已处理。** A:198–204 改用句柄和明确的接纳结果，P:155 覆盖输入改写和延迟提交。正文仍有一处放行条件冲突，见 m1。 |
| M1 合法 provider 包被拒 | **已处理，待 P1 实证。** A:380–382 恢复合法包，P:168 同时要求合法生成成功、越界接收端零请求。pi 的 Bedrock 适配器自行构造 HTTP handler，能否接入约束仍须跑探针。[pi 源码](/tmp/pi-src/packages/ai/src/api/bedrock-converse-stream.ts:237) |
| M2 首次发布与换锁 | **部分解决。** A:123 已要求持路径锁直到原子发布，P:154 已加入并发和强退。发布与取得 ID 锁之间仍有空档，见 M1。 |
| M3 超预算反复重建 | **已处理。** A:350–353 区分损坏重建和正常淘汰，P:72 要求无新增数据时第二次启动不再全扫。 |
| m1 未确认后的裸 `retry` | **未解决。** P:176 的测试已区分两个入口，A:190 仍指导用户执行裸命令，见 m2。 |

### Blocker

1. **B1　会话 ID 在 pi 中并非全局唯一，可能跨项目错投。** A:341 把逻辑会话等同于会话头 ID，A:212 交付前也只核对这个 ID。pi 的 `--session-id daily` 只在当前项目查找，找不到就按指定 ID 新建。因此两个项目可以各有一份合法的 `daily` 历史。**修改建议：** 让历史索引、Teams 绑定、宿主路由和交付核对共用同一个内部会话标识，至少包含规范化的会话文件位置和头 ID。把 P:155 的切换用例改成更强的版本：A、B 使用相同 ID，各绑一个 chat；切换后发给 A 的输入只在 A 执行一次，两个 chat 各自只收到本项目的输出。**服务 R0、R2、E7、F1。** [pi 按项目查找](/tmp/pi-src/packages/coding-agent/src/main.ts:285) · [找不到即按指定 ID 创建](/tmp/pi-src/packages/coding-agent/src/main.ts:478)

### Major

1. **M1　先发布文件、后取得 ID 锁，第二个打开者可以抢先。** 按 A:122–124，首批记录一旦可见，后来的进程就会按 ID 取锁；此时创建者仍可能只持路径锁。即使首条消息完整，创建者也可能失去继续该会话的写权。P:154 只数有效会话头、检查首条消息，不能证明写权交接正确。**修改建议：** 创建者持路径锁时先取得目标资源的正式写锁，再原子发布首批记录，最后释放路径锁。P1-3 在发布后、释放路径锁前暂停创建者，让第二个进程打开；断言它不能取得写权，创建者恢复后仍能追加下一条记录。pi 在写文件前已经生成 ID，顺序可以这样安排。**服务 R0、E4、F1。** [pi 分配 ID](/tmp/pi-src/packages/coding-agent/src/core/session-manager.ts:1081) · [首次逐条写入](/tmp/pi-src/packages/coding-agent/src/core/session-manager.ts:1203)

2. **M2　后台 CPU 验收漏掉了用户明确指定的负载。** P:59–60 的平均值和峰值都只在目录静止、无输入时测。P:46 已有持续追加的大文件，但 P:62 测的是流式输出时的 `pih-host`，无法检出 `pihd` 镜像读取器反复扫描大文件造成的尖峰。**修改建议：** 复用现有 L-INDEX 和 L-BIG，让独立 TUI 持续追加大块工具输出，单独计量 `pihd` 镜像侧，沿用已有的 1 秒峰值和单次定时工作门槛。无需新增阶段。**服务 R0。** [原始 CPU 裁定](/tmp/pih-research/teams-cleanup-decisions.md:50) · [计划预算](/home/baka/project/pi_harness/261207_try_pi_harness/docs/PLAN.md:59)

### Minor

1. **m1　输入队列有两种互斥的放行条件。** A:181 要等上一条落盘或 `handled`，A:193–195 则允许 `queued` 后立即放行。若按前者实现，一个长工具调用就能让第二条输入一直等到工具结束，与 P:155 的接纳延迟门槛冲突。删除 A:181 的旧条件，以接纳结果放行，落盘后再补记映射。pi 现有排队接口已经区分 `queued` 和 `handled`。**服务 R0、F1。** [pi 返回类型](/tmp/pi-src/packages/coding-agent/src/core/agent-session.ts:325) · [steer 实现](/tmp/pi-src/packages/coding-agent/src/core/agent-session.ts:2427)

2. **m2　交付未确认时，裸 `helper retry` 可能执行另一条输入。** A:190 与 A:458、P:176 不一致。cxp 的裸命令专门重试最近因重复而忽略的输入，没有该项便显示用法。删除 A:190 的裸命令指引，直接移植 cxp 的未确认通知和 `interrupted` 状态；用户手动重试指定请求时沿用 `helper retry <turn-id>`。**服务 R1、R5、F1、UX 附录 A。** 依据为 cxp `internal/core/engine/turncmds.go:382–400`、`internal/core/engine/steer.go:265–278`。

其余抽查支持现有移植路线。cxp 的 NFS lease 确实用硬链接仲裁、待机方单调时钟判断停跳，跨主机接管使用新一代库文件。取消选择器也确实让裸命令和 `last` 优先选最新排队项。现有 P0–P4 阶段可以保留，上述反例可直接并入已有门槛。依据为 cxp `internal/core/lease/lease.go:13–45`、`internal/core/engine/turncmds.go:191–244`。

稳定性：blocker=1 major=2 minor=2