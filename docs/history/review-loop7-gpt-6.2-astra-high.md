**现稿尚未满足全部要求。P0 可以冻结，P1 可以开展，进入 P2 前须解决两个 blocker：取消会丢失其他输入，按正文匹配会把执行记录归给错误的请求。** 两项都有确定的反例，可以直接加入现有探针。

本轮只读核对了 pi `1.8.0 / 7bfd08b` 和 cxp 本地 `origin/main / 91d1f011`。下文 A、P、U 分别指 [ARCHITECTURE.md](/home/baka/project/pi_harness/261207_try_pi_harness/docs/ARCHITECTURE.md)、[PLAN.md](/home/baka/project/pi_harness/261207_try_pi_harness/docs/PLAN.md)、[UX-DIFF.md](/home/baka/project/pi_harness/261207_try_pi_harness/docs/UX-DIFF.md)。结论是设计审查结果，未运行探针，未修改文件或操作相关进程。

### 第 6 轮逐项复核

| 上轮项 | 判定 |
|---|---|
| B1 取消目标 | **已解决。** A:210–220、P:156 明确移植选择器和测试。裸命令及 `last` 优先选最新排队项，显式 ID 可选排队项，与 cxp `internal/core/engine/turncmds.go:191–244` 一致。 |
| B2 取消后的残留输入 | **部分解决。** 已处理被取消的 steer。独立 follow-up 的图片和扩展消息仍可能丢失，见本轮 B1。 |
| B3 输入归属与 handled | **未解决。** 已处理同文歧义，但不同原文经处理后也会碰撞，空闲也不能证明 handled，见本轮 B2。 |
| M1 首次写满磁盘 | **原问题已解决。** A:142、P:73 已覆盖捕获 `ENOSPC` 后清除残文件、同宿主继续并重开。首次发布前的并发与强退另见 M2。 |
| M2 原生 SDK 传输 | **部分解决。** A:380、P:168 通过拒绝整个 API 类型避开了越界请求，同时缩小了 provider 包合同，见 M1。 |
| M3 切换会话错投 | **已解决。** A:206–208 按锁排序并核对目标 ID，P:155 要求 B 零接收、A 接收一次。pi 确会在同一宿主替换会话，见 `core/agent-session-runtime.ts:223–245`。 |
| M4 未确认后的重试 | **计划已解决，正文未同步。** P:176 已区分裸命令与显式 ID，A:189 仍指向裸命令，见 m1。 |
| m1 缓存损坏 | **原问题已解决。** A:352、P:72 已加入损坏回退及原始会话完整性检查。真实数据持续超过预算时另见 M3。 |

### Blocker

1. **B1　取消运行项会丢失无关的排队内容。** A:215–218 要求 `clearQueue()` 后重新提交 follow-up。pi 只返回两个文本数组，并清空底层两条队列。图片保存在底层消息对象里，扩展自定义 follow-up 更是直接进入底层队列，返回数组中没有它。按正文实施，P:156 的“混排图片和自定义消息仍完整送达”无法通过。建议在 `AgentSession` 层只清理该运行项待消费的 steer，并同步 TUI 队列显示，让原 follow-up 对象留在队列中。P1-5 核对图片内容、自定义消息 `details` 和各自的送达次数。已登记的处理器重复执行不单列为 blocker。**服务 R0、R2、F1。** [pi 图片入队](/tmp/pi-src/packages/coding-agent/src/core/agent-session.ts:2469) · [扩展消息入队](/tmp/pi-src/packages/coding-agent/src/core/agent-session.ts:2539) · [清队列实现](/tmp/pi-src/packages/coding-agent/src/core/agent-session.ts:2633)

2. **B2　“唯一内容匹配”仍会串号，空闲判断还会掩盖错投。** A:196–202 的反例是 TUI 先排入原文 `Y` 的 follow-up，Teams 随后提交 `X`，输入处理器把 `X` 改成 `Y`。steer 先落盘时，按原文查找恰好只命中 TUI 项，于是写入错误的 `pih.input`。此外，pi 在执行 settled 回调前就把运行标为空闲，延迟提交在回调结束后才执行，此时队列可以为空。建议沿实际入队的消息对象传递 `inputId`，只凭明确的接纳结果记 `handled`，无证据保留 `unknown`。同步 A:180、193 的放行条件。P:155 增加上述 `X→Y` 用例，分别核对两个 entry 的来源；若公开 API 无法提供证据，将 A:204 的上游接口列为相应能力的 P2 前置条件。**服务 R0、R2、F1。** [pi 输入变换](/tmp/pi-src/packages/coding-agent/src/core/agent-session.ts:2159) · [队列消费顺序](/tmp/pi-src/packages/agent/src/agent-loop.ts:304) · [settled 与延迟执行顺序](/tmp/pi-src/packages/coding-agent/src/core/agent-session.ts:1165)

### Major

1. **M1　把“拒绝合法 provider 包”写成了通过标准。** U:356–374 批准按端点、API 类型和凭据配置通用包。A:380、P:168 新增了按传输实现拒绝整类包的限制。Bedrock 是 pi 明列支持的 API，其 Node 适配器支持 bearer key，也已有代理 handler。建议保留批准的包格式，在实际使用的传输上验证最终端点和重定向。P1-15 应同时要求合法包完成一次生成、越界接收端收到零请求。**服务 R4、UX-R1、D3。** [pi 支持的 API](/tmp/pi-src/packages/coding-agent/docs/custom-provider.md:164) · [bearer key](/tmp/pi-src/packages/ai/src/api/bedrock-converse-stream.ts:199) · [原生代理路径](/tmp/pi-src/packages/ai/src/api/bedrock-converse-stream.ts:237)

2. **M2　新会话的路径锁可能在其他进程能读到 ID 之前释放。** A:121–124 规定一旦确定 ID 就把路径锁换成 ID 锁。对尚不存在的指定路径，pi 在内存中生成 ID，直到首次对话才创建文件。此时第二个进程仍可能按同一路径取得锁并生成另一个 ID，最终争写同一文件。首次写入途中若被强退，A:142 的失败清理也没有机会执行。建议持有路径锁直到完整首批记录原子发布、第二个打开者能读到同一 ID。P:154 的并发用例应同时覆盖预建空文件和不存在的路径，并在首次发布中途强退后重开。**服务 R0、E4、F1。** [pi 分配 ID](/tmp/pi-src/packages/coding-agent/src/core/session-manager.ts:1070) · [延迟创建并逐条写入](/tmp/pi-src/packages/coding-agent/src/core/session-manager.ts:1203)

3. **M3　索引长期大于预算时会反复全量重建。** A:352 对损坏和超限都执行整库丢弃。若同一批会话重建后仍超过 512 MiB，下一次检查又会触发相同工作。P:72 只验一次重建及首屏，无法检出反复扫描。建议仅在损坏时整库重建，正常超限时按预算淘汰预览或冷条目。用小预算连续启动两次，要求第二次无新增数据时不再全量扫描，最近页仍可用。**服务 R0、UX-R8。** [缓存策略](/home/baka/project/pi_harness/261207_try_pi_harness/docs/ARCHITECTURE.md:352) · [恢复门槛](/home/baka/project/pi_harness/261207_try_pi_harness/docs/PLAN.md:72)

### Minor

1. **m1　删除未确认分支里的裸 `helper retry` 指引。** A:189 与 A:457、P:176 不一致。cxp 的裸命令会重试最近被忽略的重复输入，没有该项则显示用法。按 A:189 操作可能跑起另一条消息。正文应直接引用 cxp 的未确认通知与 `interrupted` 状态，手动重试沿用 `helper retry <turn-id>`；S5 同时核对通知原文和实际命中的请求。**服务 R1、R5、F1、UX 附录 A。** 依据为 cxp `internal/core/engine/turncmds.go:382–400`、`internal/core/engine/steer.go:265–278`。

其余关键移植依据成立。cxp 的 NFS lease 确实用硬链接仲裁、用待机方单调时钟判断停跳，跨主机接管使用新库文件；ASR 发布工作流覆盖六平台，公式渲染按批启动带超时和输出上限的 Node 子进程。P:85 所列两组 golden 数量也与该 commit 相符，为 162 和 11。依据为 cxp `internal/core/lease/lease.go:13–45`、`.github/workflows/llama-asr-assets.yml:5–15`、`internal/channel/teams/mathnode.go:142–152`。现有阶段划分可执行，无需新增阶段。

稳定性：blocker=2 major=3 minor=1