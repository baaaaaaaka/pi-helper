**现稿尚未满足全部要求。P0 可以冻结，P1 可以继续。进入 P2 前，应先解决取消目标、取消后的残留输入和输入归属三个 blocker。** 其中，取消目标可以直接移植 cxp 的选择器和测试。

本轮只读核对了 pi `1.8.0 / 7bfd08b` 和 cxp 本地 `origin/main / 91d1f011`。未运行探针，未修改文件，未操作 cxp、codex-helper 或 Teams 进程。下文 A、P、U 分别指 [ARCHITECTURE.md](/home/baka/project/pi_harness/261207_try_pi_harness/docs/ARCHITECTURE.md)、[PLAN.md](/home/baka/project/pi_harness/261207_try_pi_harness/docs/PLAN.md)、[UX-DIFF.md](/home/baka/project/pi_harness/261207_try_pi_harness/docs/UX-DIFF.md)。

### 第 5 轮逐项复核

| 上轮项 | 判定 |
|---|---|
| B1 取消 | **部分解决。** 已删除清空队列后重新提交的做法。现稿对 cxp 取消目标的解释有误，pi 中尚未消费的 steer 也可能在取消后执行。见 B1、B2。 |
| B2 接纳与归属 | **部分解决。** `steer()` 确实返回 `queued` 或 `handled`。双队列归属和延迟 `prompt()` 的判定仍不成立。见 B3。 |
| B3 远端重复执行 | **已解决。** 远端调用宿主前持久记录“已开始交接”，无回执时对账。P1-8 已覆盖远端副作用发生后退出，要求恢复后零次自动重投。A:154–156，P:159。 |
| M1 追加短写 | **原问题已解决。** 已有文件追加失败后截回原边界，B-DISK-1 验证重开后的父链和投递次数。新文件首次写入走另一条路径，见 M1。A:142，P:73。 |
| M2 重定向 | **原问题已解决。** 同域、跨域跳转均以目标收到的总请求数为零验收。另有绕开 undici 的原生传输，见 M2。A:359–361，P:168。 |
| M3 固定全屏 | **已解决。** 已删除“切走再切回”，P1-2 检查完整终端序列及用户设置原值。A:236–239，P:153。 |
| M4 fork 混入兄弟分支 | **已解决。** 子 JSONL 和子 chat 共用祖先链快照，P1-13 用两个不同答案检验。pi 确实按指定叶取分支。A:285，P:166，pi `core/session-manager.ts:1671–1674`。 |
| M5 回收活动命令 | **已解决。** 两种回收入口共用含 `isBashRunning` 的判定，探针覆盖断开、超时和槽位压力。A:275，P:158，pi `core/agent-session.ts:4095–4099,4140–4142`。 |
| m1 过时实施项 | **已解决。** S1 已改为出站拦截器，S3 已删除 steer 晚绑定。A:441，P:172、174。 |

另已核实三项核心移植依据。cxp 确实用硬链接仲裁 generation，用待机方单调时钟判定停跳，跨主机接管使用新库文件。ASR 工作流覆盖六平台，公式渲染按批启动带超时的 Node 子进程。现稿保留这些机制，符合 R0、R1、R5。依据为 cxp `internal/core/lease/lease.go:13–16,28–34,39–45`、`.github/workflows/llama-asr-assets.yml:1–15`、`internal/channel/teams/mathnode.go:138–151`。

### blocker

| # | 问题与依据 | 具体修改建议 | 服务要求 |
|---|---|---|---|
| B1 | **`cancel last` 可能停错正在运行的任务。** A:200–203、P:156 把 `last`、`<turn-id>` 和 `running` 并列为中止当前请求。cxp 中，裸 `cancel` 和 `last` 优先选最新排队项，无排队项才选运行项。`queued` 只取消最新一条，显式 ID 也能选中排队项。cxp `internal/core/engine/turncmds.go:191–219,235–245`。 | 直接移植 `cmdCancel` 的选择逻辑，只适配选中运行项后的 pi 中止调用。把 cxp 已有的“一条运行、多条排队”测试移入 P1-5，逐项核对选中的 ID、剩余队列和原文回复。现成用例在 `internal/e2e/scenarios/turns/turn_commands_test.go:50–55,92–109`。 | R0、R1、R5；F1 |
| B2 | **已取消任务的附加指令可能在下一次运行中执行。** A:202 规定已 steer 的输入随当前任务中止，A:211 却要求中止后继续处理剩余队列。若 steer 在生成期间入队，pi 遇到 `aborted` 会直接结束；随后 `continue()` 会先取剩余 steer，再取 follow-up。pi `packages/agent/src/agent-loop.ts:254–264`、`packages/agent/src/agent.ts:403–413`。 | 在恢复队列前，按被取消的 run 处理它尚未消费的 steer，保留独立 follow-up 的原对象。P1-5 固定时序为“模型正在生成 → Teams steer 已入队 → TUI follow-up 已入队 → `cancel running`”，断言被取消指令执行零次，follow-up 执行一次。无需增加按条撤回命令。 | R0、R2；F1 |
| B3 | **按提交顺序补记 entry 会串号，`prompt()` 提前返回也会被误记为 `handled`。** TUI 先交 follow-up、Teams 后交 steer，pi 会先消费 steer；A:194 的 FIFO 会交换两个 `inputId`。另外，settled 回调里的 `prompt()` 可以先返回，回调结束后才真正提交，A:196 的“返回时无 user entry”同样会误判。A:178 与 A:190 对放行条件也互相矛盾。pi `packages/agent/src/agent-loop.ts:304–315`、`core/agent-session.ts:1177–1181,2201–2205,2454–2478`。 | 删除 FIFO 和“无 entry 即 handled”两条推断。按实际进入 pi 的消息对象关联 `inputId`，按明确的接纳结果放行。1.8.0 的 `preflightResult` 标为 internal；若坚持 A:46 的公开 API 原则，须把公开结果列为 P1-4 的实际依赖。增加“先 follow-up 后同文 steer”和“settled 延迟提交后正常进入模型”两例，分别核对落盘 ID、状态和执行次数。 | R0、R2；F1 |

### major

| # | 问题与依据 | 具体修改建议 | 服务要求 |
|---|---|---|---|
| M1 | **全新会话首次写满磁盘后，释放空间仍可能无法继续。** 首次落盘使用 `openSync(...,"wx")` 创建文件，再逐条写入。中间失败会留下文件，`flushed` 仍为假；同一宿主下一次创建会遇到 `EEXIST`。A:142 的追加回退覆盖不到。pi `core/session-manager.ts:1203–1216,1225–1233`，P:73、155。 | 把持锁的首次创建作为一次完整写入，整批成功后才发布目标文件。B-DISK-1 增加“首条消息写到一半 ENOSPC”，释放空间后在同一宿主继续，再重开核对唯一会话头、父链和投递次数。 | R0；E4、F1 |
| M2 | **通用 provider 包的地址约束只覆盖了部分实际传输。** A:359–363、P:168 把正式请求检查放在 undici。pi 的 Bedrock 适配器可使用 bearer key，在 Node 下使用 AWS SDK 自己的 HTTP handler；实际端点也可能受 region 影响。只测普通 HTTP provider，P1-15 可以通过而漏掉越界请求。pi `packages/ai/src/api/bedrock-converse-stream.ts:185–205,237–246,274–280`。 | 在实际传输使用的最终端点核对已批准 origin。P1-15 增加一个走原生 SDK handler 的 provider，用测试端点验证正常调用成功、越界目标收到零请求。沿用已批准的包格式。 | R4；D3、UX-R1 |
| M3 | **TUI 切换会话时，已在途的 Teams 输入可能进入另一个项目。** A:59 按会话分配宿主，A:128、269 规定写锁和接入锁，却没有规定旧会话的在途请求如何与宿主换绑排序。pi 的 `/new` 和 `/resume` 会在同一 runtime host 内替换 `AgentSession`。P:154、160 检查锁和信任，均未检验消息目的地。pi `core/agent-session-runtime.ts:223–245,259–281`。 | 将宿主换绑纳入现有会话锁，交给 pi 前核对请求目标会话 ID。P1 暂停一条发往 A 的输入，让终端切到 B 后再放行，要求 B 的模型和 JSONL 都未收到该输入，A 最终只收到一次。 | R0、R2；E4、F1 |
| M4 | **`unknown` 后提示的裸 `helper retry` 可能重试另一条消息。** A:185–188 给出该入口。cxp 的裸命令专用于上次因重复而被忽略的输入，没有此项时只显示用法；交付未确认的 steer 已有 `interrupted` 状态和固定通知。cxp `internal/core/engine/turncmds.go:382–399`、`internal/core/engine/steer.go:265–278`。 | 移植现有未确认通知，将内部 `unknown` 对应到可按原 turn ID 手动重试的状态。S5 同时构造一条重复输入和一条交付未确认输入，核对裸命令与显式 ID 各自的目标，保留零次自动重投。 | R0、R1、R5；F1、UX 附录 A |

### minor

| # | 问题与依据 | 具体修改建议 | 服务要求 |
|---|---|---|---|
| m1 | **历史缓存损坏没有对应的验收。** UX 明确要求缓存有上限，损坏时自动重建。A:299、337 只明确了预览 LRU 上限，P:72 只测删除缓存；损坏的 SQLite 文件仍存在，实际走不同路径。U:439–442。 | 给持久缓存写明大小预算。在现有 B-REC-1 中加入损坏缓存和达到预算两种输入，核对 TUI 能显示最近页、后台能重建、原始会话完整。cxp 已有预览缓存读取失败后回读源文件的逻辑，可直接参考 `internal/codexhistory/session_preview_cache.go:43–53`。 | R0、R4；UX-R8 |

稳定性：blocker=3 major=4 minor=1