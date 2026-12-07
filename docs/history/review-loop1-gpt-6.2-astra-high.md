**结论：现稿不能进入 P2。** 上一轮指出的写权、输入归属、定向取消和 final 判定仍有可由源码复现的反例。P0 可以冻结合同，P1 应先解决这四项，再决定托管宿主的实现方式。

本轮仅做静态审查。pi 为 `1.8.0`（`7bfd08b`），cxp 全部按 `origin/main`（`91d1f011`）读取。未修改文件，未操作 cxp、codex-helper 或 Teams 进程。下文 A、P、U 分别指 [ARCHITECTURE.md](/home/baka/project/pi_harness/261207_try_pi_harness/docs/ARCHITECTURE.md)、[PLAN.md](/home/baka/project/pi_harness/261207_try_pi_harness/docs/PLAN.md)、[UX-DIFF.md](/home/baka/project/pi_harness/261207_try_pi_harness/docs/UX-DIFF.md)。`UX-Rn` 指 UX 合同第二轮条目，与 [用户要求 R0–R5](/tmp/pih-research/loop/REQUIREMENTS.md) 区分。

**已核实可保留的部分。** cxp 的硬链接按代仲裁、待机方用本机单调时钟判断停跳、接管时隔离旧库都有源码依据。追平保留所选进度和压缩记录、抑制旧通知，符合 R5 指定的基线。162 份场景 golden 和 11 份 Teams 渲染 golden 数量正确。ASR 的六平台资产、回环服务和默认 30 分钟卸载也有现成实现。pi 确实导出宿主所列主要类，`InteractiveMode` 确实接受自定义终端。这些结论支持移植，未实测性能或平台表现。依据：cxp `internal/core/lease/lease.go:13,28,39`、`docs/teams-message-integrity.md:37`、`.github/workflows/llama-asr-assets.yml:6`、`internal/asr/server.go:48`、`internal/asr/managed.go:113`；pi `coding-agent/src/index.ts:269,308,422`、`interactive-mode.ts:748,770`。

## blocker

| # | 问题与依据 | 具体修改建议 | 服务要求 |
|---|---|---|---|
| B1 | **同一 JSONL 仍可同时有两个写者。** 锁按 Teams 账号和 profile 分域，pi 文件却可以由两个域打开。启动时 `--resume` 在扩展运行前已经选中并打开文件；`/new` 的前置事件没有目标 ID，`/fork` 只给父 entry。`-p --session`、RPC 又被启动器直接放行。打开文件本身就可能补写换行。A:144,157,161,213；pi `main.ts:400,457,468,751`、`agent-session-runtime.ts:178,254,261`、`session-manager.ts:673,1709`。 | 写权按共享的 pi 会话资源统一。已有会话先解析并固定目标，再持锁打开；新建和 fork 先分配子身份。所有会持久化的入口走同一规则。P1 加入双 profile、非交互入口、`--continue` 选择期间最新会话变化，以及 `/resume` 失败后旧锁仍有效。复用 cxp 的 PID namespace、进程启动时间和重启判定，避免误认持有者。cxp `internal/core/lease/ident.go:9`、`acquire.go:146`。 | R0、R1、R5；E7、F5、F7 |
| B2 | **FIFO 加“下一个事件的叶节点”会把别人的输入标为已送达。** `prompt()` 返回 `Promise<void>`，受理结果来自标为 internal 的回调；`steer()` 返回 queued 或 handled。handled 可以根本没有 user entry。`source:"extension"` 也不能区分 pih 和另一个扩展。user 消息通知发生在写 entry 之前。A:188,297–306；P:142；pi `agent-session.ts:338,1233,1256,2201,2272,2427`、`extensions/types.ts:1198`。 | 删除按 FIFO 猜 entry 的规则。托管路径在实际接纳输入处把请求 ID 与该条 user entry 关联，handled 单独结案。P1 要求普通成功请求能证明送达，只在真正的崩溃窗口允许 unknown；否则“全部 unknown”也能通过现有门槛。用 TUI、Teams、第三方扩展交错输入同文来验收。 | R0、R2；F1 |
| B3 | **按 run ID 调 `abort()` 不能实现按请求取消。** 已入 pi 队列、尚未落盘的 steer 没有按 ID 撤回接口。同一个 run 还能包含多方输入。`abort()` 确实不直接清队列，但中止后宿主退出自动续跑循环，幸存输入也未必自行执行。P1-5 失败后引用 Q2，而 Q2 只批准了直接运行 `pi` 的降级。A:189,307–310；P:143,170；pi `agent-session.ts:2007,2089,2638,2665`。 | pih 保管仍可撤回的输入。P1 分别验证撤回待送 steer、取消当前请求、保留 TUI follow-up，以及迟到的 cancel 不影响下一 run。验收以模型实际收到的请求为准，失败即阻断托管路径。 | R2、R5；F1 |
| B4 | **final 的关键证据用错了事件层。** 普通 `AgentSession` 订阅者收到的 `turn_end` 没有 entry ID；带 `messageEntryId` 的是扩展边界事件。一个高层请求还可能经历数次底层运行后才 settled。P1-6 的“turn_end 加进程退出状态”无法区分常驻宿主中已结束的多个请求。无 marker 的实时会话又只有“只用于追平”的规则，F7 的实时镜像没有出口。A:191,285–294；P:144；pi `agent/src/types.ts:534`、`agent-session.ts:953,1171,2007,2024`。 | 由控制扩展捕获准确的 assistant entry，宿主在高层 settle 时提交对应 run 结局，沿用 cxp 的 final 暂存和释放。删除进程退出推断。分别验收工具回合、重试、连续两次请求、结束标记前崩溃，以及无桥接会话实时追加时的选取和去重。 | R0、R1、R5；F1、F7、H5 |

## major

| # | 问题与依据 | 具体修改建议 | 服务要求 |
|---|---|---|---|
| M1 | **本地三项核心功能缺少独立运行路径。** A:84–98 把代理和本地宿主放进唯一 owner 的 pihd；A:144 又要求状态域含 Teams 账号。首次安装尚无账号、Teams 已 stop、另一主机是 owner 时，本机如何启动代理和打开自己的会话均未定义。F5 只限制接入另一台机器正在跑的会话。P:14–17,153–155；U:136,168,216。 | 明确本机代理、历史 TUI 和宿主如何在 Teams 未配置或已停用时工作。将账号 owner 限于需要它的业务。S1/S3 用无 Teams 凭据完成安装、代理和本地打开，再测试共享 home 上打开未占用的会话。 | R0；B4、D1、E4、F5 |
| M2 | **`--no-extensions` 的行为与 F7 相反，默认信任也漏了一条路径。** 启动器无条件注入 control factory；pi 过滤磁盘扩展后仍追加 inline factory。反过来，绕过启动器但装有全局 bridge 的 pi 只有识别功能，B6 的处理器却只在 control 中。A:63,130,214,226；U:79–83,226–228；pi `resource-loader.ts:618,823,829`、`project-trust.ts:56,74,79`。 | 启动器识别 `--no-extensions`，只跟踪写者生命周期，按 F7 排队、说明一次、退出后执行。默认信任优先复用 pi 已有的存储和 `defaultProjectTrust`；验收真实包入口、父目录已有决定和其他全局 handler，不增加提示。 | R2、R5；B6、F7 |
| M3 | **终端探针能通过画面对比，却仍冻住后台任务。** pi 原生 Ctrl+Z 向宿主进程组发送 `SIGTSTP`；`/settings` 还能在启动后把 fullscreen 切回 regular。A:97,196–202 的字节转发和启动选项均未处理这两个入口。P:93–104；pi `interactive-mode.ts:4792,5433`。 | 在接入客户端处理挂起和恢复。P1 验证客户端挂起期间 Teams 仍收到进度，恢复后先重建终端模式、再显示完整首帧；同时验证托管窗口运行期间始终 fullscreen。P1-1 若退回 PTY，仍须通过输入、取消和 final 三组探针。 | R2、R5；E4、F2、F3、UX-R8 |
| M4 | **积满槽位时的行为改了 UX。** 合同要求先回收最久未用的空闲进程。架构改成满了就排队，未满五分钟或有草稿就不回收。N 个已断开且有草稿的窗口可以长期挡住下一条 Teams 消息。A:235–238；P:145；U:397–403。 | 用已设计的草稿保存与恢复，满载时先回收最久未用且可恢复的空闲会话。只有全部槽位确实被占用时才排队。以 N 个断开窗口加第 N+1 条消息验证，同时检查原草稿。 | R0；E4、UX-R4 |
| M5 | **运行中 fork 可能复制未完成内容，链接也可能提前发布。** pi `forkFrom()` 复制所有非 header entry，没有截止 entry 参数；其读取器甚至可能修补源文件。cxp 已有固定父边界、历史快照和子 chat 完成标记送达后才发布链接的实现。A:320–327 只写了“导入、提交绑定、发链接”。pi `session-manager.ts:673,1852,1893`；cxp `internal/core/engine/fork.go:21,35`。 | 移植 cxp 的快照、恢复和链接发布条件，只适配 pi 的分支和 entry 边界。用父任务正在执行工具、子 chat 遭遇 429、导入中重启验收。 | R0、R1、R5；UX 附录 A `fork` |
| M6 | **provider 包改变了已审批的交互和路由。** 合同只在添加时确认一次，并按模型声明必须代理；架构要求同步新增地址时再次确认，且把声明换成按 host 直连。读取磁盘 `baseUrl` 后返回 key，也不能证明正在运行的模型最终用了该地址或禁用了重定向。A:360–372；U:363–374；pi `model-runtime.ts:685,694`。 | 删除同步时的确认分支；自动同步仅应用原授权范围内的变更，越界项保留旧配置。按批准的模型路由处理实际请求。在 P1 用接收端验证目标地址、重定向、同 host 不同模型，以及浏览器登录路径；pi 登录实际调用 OS 浏览器。pi `utils/open-browser.ts:10`。 | R2；D3、UX-R1 |
| M7 | **Graph token 写者表与长期无人值守运行冲突。** A:173,251 把 token 写入限定为 CLI。cxp 后台收到 401 后会刷新，且在跨进程锁内保存轮换后的 refresh token。仅保留在内存时，重启或接管可能重新要求登录。cxp `internal/channel/teams/graph.go:149`、`auth.go:359,391`。 | 直接移植 cxp 已有的凭据刷新、持久化和并发控制；在写者表注明后台刷新路径。用 fake Graph 轮换 token 后重启并接管，验收继续收发。 | R0、R1；B8、UX 附录 A 服务 |
| M8 | **失败重试仍可能复活用户已取消的任务。** pi 取消重试和重试耗尽都会发 `auto_retry_end(success:false)`；A:316–318 没有给出如何区分二者，也没有落实有进展时重置续跑计数。pi `agent-session.ts:2106,3973`；U:272–279。 | 移植 cxp 的容量计数与重置规则，结合目标 run 和已持久化的取消状态判断。P1 加入退避期间 cancel、重启后迟到的重试事件，以及有进展后再次满载，断言实际发送的 `continue` 次数。 | R0、R5；F1、H3、H4 |
| M9 | **跨主机 CLI 队列在重写已有机制，且丢了恢复和工作量边界。** `link(2)` 只能保证创建单个请求文件，不能保证“命令执行成功、结果尚未写回”时只执行一次。A:169–173 未说明去重、确认、清理或扫描上限。cxp 的现成 mailbox 独立于业务 WAL，有请求 ID、每批 128 条、事务完成和过期回收。cxp `internal/cli/teams_exchange_sqlite.go:16,75,107,163`。 | 优先移植 mailbox 和对应测试，在指定双机 NFS 上验证。若实测必须换文件传输，保留原请求 ID 和业务去重，验证 owner 在执行后、回结果前死亡，并量测积压下每轮扫描量。 | R0、R1、R5；F5、UX 附录 A 服务 |
| M10 | **规模与顺序门槛会让正确实现失败，也会让性能退化通过。** P:45 把 10 万文件和单文件 500 MB 同列为 fixture，按每文件生成约 50 TB。P:63 允许有缓存的冷启动首帧达 300 ms，U:439 的目标是 100 ms。P:68 的吞吐没有数值判据，P:89 的绝对顺序又与 Graph 延迟接受后的实际可见顺序冲突。cxp `docs/teams-message-integrity.md:67`。 | 分开定义 10 万条目录索引、少量真实大文件、单条大图三种负载；有缓存首帧统一按 100 ms 验收。给 fake Graph 固定限额和 429 序列，测排空时间。分别断言本地提交顺序、发送尝试顺序、未知 POST 不重发。 | R0、R1、R5；UX-R8 |
| M11 | **P0/P1 的出口仍可把已知失败带进实现。** P0 要求再次确认已经裁定的 §6；P1 允许启用退路后过关。P1-5 借用了不适用于托管会话的 Q2；P1-12 把 Windows 接入和 ASR 放在一起，Q5 的延期仅适用于接入。P2 才提供 P1 已需要的 fake 模型和终端驱动。P:129–133,139–150,169–173。 | 删除 P0 重复确认。把 P1 所需的最小驱动提前，按被验证的能力分别判定通过；退路必须重跑所有受影响合同。Windows 接入可延期，Windows TUI 和六平台 ASR 继续独立验收。 | R0、R1、R3、R5；F1、UX-R8 |

## minor

| # | 问题与依据 | 具体修改建议 | 服务要求 |
|---|---|---|---|
| m1 | **删除项不能统一验“拒绝命令并回复原文”。** `Ctrl+A` 是按键，删除的 CLI 看退出码，`helper goal` 有专门批准的未开放回复。现有 cxp goal golden 还包含 active/pause 和 footer。P:81–87,116；U:85,178,456–460；cxp `internal/e2e/scenarios/commands/removed_commands_test.go:49`、`commands/testdata/CMD-GOAL.golden:1`。 | P0 按入口冻结断言：按键无审批副作用、CLI 退出码、Teams 精确回复。给已批准的行为差异单独列预期，保留原版 golden 供核对。 | R2、R4；B7、E6、H1、J1、J2、UX-R9 |
| m2 | **公式“移植”额外引入了常驻进程。** cxp 已按批处理公式，用子进程超时、输出上限和退出回收资源；现有 JS 每批结束调用 `MathJax.done()`。A:385 的常驻、空闲退出和跨批缓存会增加生命周期工作，目前没有基准证明需要。cxp `internal/channel/teams/mathnode.go:141`、`mathjs/renderer.mjs:139`。 | 第一版直接移植批处理、字体覆盖检查、TeX 回退及 golden，指定 pih 管理的 Node。以真实公式批次量测后，再决定是否值得常驻。 | R0、R1、R5；UX 附录 A 公式 |

稳定性：blocker=4 major=11 minor=2