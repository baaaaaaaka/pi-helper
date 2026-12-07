**现稿未满足全部要求。P0 可以冻结已审批合同，P1 可以做探针，暂不能进入 P2。** 三个阻断项都影响托管主路径：另一个窗口能直接改删正在使用的会话，异步输入可能记错归属，取消也可能中止别人的任务。

本轮只读核对 pi `1.8.0 / 7bfd08b`，cxp 源码均取自本地 `origin/main / 91d1f011`。未修改文件，未运行探针，未操作 cxp、codex-helper 或 Teams 进程。下文 A、P、U 分别指 [ARCHITECTURE.md](/home/baka/project/pi_harness/261207_try_pi_harness/docs/ARCHITECTURE.md)、[PLAN.md](/home/baka/project/pi_harness/261207_try_pi_harness/docs/PLAN.md)、[UX-DIFF.md](/home/baka/project/pi_harness/261207_try_pi_harness/docs/UX-DIFF.md)。`UX-Rn` 是 UX 合同第二轮的条目。

### 上轮逐项复核

| 上轮条目 | 本轮结论 |
|---|---|
| B1、B2、B3 | **B1 部分解决**，RPC `switch_session` 确实先发可取消事件再打开文件，但选择器还有旁路。**B2 的首条落盘问题已解决**，原生 user 的 `message_end` 在首次推理前被等待，随后同步建文件。输入归属仍有独立反例。**B3 未解决**，空队列检查与实际入队之间有 `await`。pi `core/agent-session-runtime.ts:223`、`agent/src/agent-loop.ts:126`、`core/session-manager.ts:1203`、`core/agent-session.ts:2399`。 |
| M1、M2、M3、M4、M5 | **M1** 已恢复 F7 实时提醒与追平静默。**M2** 正式请求有了探针，但网关改了已批配置。**M3** 已补远端普通输入和无 Teams 的本地提问，远端已绑定会话仍缺控制路径。**M4** 已恢复 Graph token 共享存储与锁内轮换。**M5** 已正确识别 TUI Esc 的 `Retry cancelled`。A:68、142、189、196、224；cxp `internal/core/engine/mirror_notify_test.go:38,107`、`internal/channel/teams/auth.go:359,394`；pi `core/agent-session.ts:3973`。 |
| M6、M7、M8、M9、M10 | **M6** 已保存叶节点与草稿，fullscreen 仍会退出。**M7** 已覆盖原生历史和子 chat 链接发布条件，但截止点仍可能落在工具调用中间。**M8** 已安排长历史对照，缺可判定的门槛。**M9** 托管路径已前置解析，启动器仍可能覆盖已存决定。**M10** 已提前 fake Graph、双机实验台和代理移植，S1 又依赖 S2 的本机服务。A:210、229、241、248；P:143、156、159、172–173。 |
| m1、m2 | **m1 部分解决**，配额和 429 已固定，消息构成尚未固定。**m2 已解决**，批准差异、CLI/Teams 入口和 Q2 引用均已修正。P:49、94、128、189。 |

R1 的 NFS 设计有直接依据。cxp 确实用硬链接仲裁每一代，由待机方用本机单调时钟判断停跳，跨机接管时隔离旧 WAL。CLI mailbox 也确实独立于业务 WAL，每批取 128 条，结果与请求删除同事务。应保留这两处移植。cxp `internal/core/lease/lease.go:13,28,39`、`internal/cli/teams_exchange_sqlite.go:16,75,107`。

### blocker

| # | 问题与依据 | 具体修改建议 | 服务要求 |
|---|---|---|---|
| B1 | **托管窗口 A 的 `/resume` 选择器可直接改删正在运行的 B。** 改名回调自行 `SessionManager.open(B)` 并追加名称；删除回调直接 trash 或 unlink。两者都不经过 `session_before_switch`。原生 `/fork` 也可先写出子文件，随后才发 `session_start`。A:122、130–131；pi `modes/interactive/interactive-mode.ts:6070`、`components/session-selector.ts:866`、`core/agent-session-runtime.ts:340,350`、`core/session-manager.ts:1758`。 | 把写权检查放到实际改名、删除、创建子文件的入口。P1-3 用两个真实窗口，让 A 对 B 执行改名和删除，验 B 的路径仍在、历史可恢复、未持锁方零写入。`pi -r` 可复用 pi 已导出的原生选择器外观；删除 P:198 尚待确认的换界面、加彩标提案。pi `index.ts:465`。 | R0、R4、R5；E4、E7 |
| B2 | **“下一条 user 属于这个 inputId”仍会记错，也可能重复执行。** `steer()` 等待 input handler 后才真正入队，TUI 或另一扩展可在等待期间先送入同文。`prompt()` 的 handler 还可完成外部动作并返回 `handled`，全程没有 user entry；此时宿主崩溃，A:179 会把已执行的动作再交一次。A:163–180；pi `core/agent-session.ts:2159,2272,2345,2399,2411`。 | 在托管宿主把 inputId 关联到这一次实际接纳的原生消息或 `handled` 结果。缺少归属证据时保留 `unknown`，仅对能证明尚未交出的请求自动重发。P1-4 用屏障暂停 Teams 的 handler，让 TUI 同文抢先；再让 `handled` 产生可计数副作用后杀宿主。分别断言 entry 归属和副作用次数。 | R0、R2；F1 |
| B3 | **已交出但尚未消费的 Teams steer，仍不能按请求取消。** 此时正在运行的可能是 TUI 请求。A:175 改按“取消当前请求”处理，而 `abort()` 中止整个活动 run，也不移除指定 steer。错误回合会在再次取队列前返回。P1-5 只固定了 Teams **仍在等待**时的 cancel。A:172–185；P:156；pi `core/agent-session.ts:2665`、`agent/src/agent-loop.ts:254,304`。 | 将仍可撤回的请求留在 pih，直到能明确归入下一次模型调用。P1-5 增加“Teams 已交出、pi 尚未取走”屏障，此时取消 Teams 请求。断言当前 TUI 请求完成、Teams 输入未到模型、后续输入各执行一次。两种方案都先过此门槛，再比较性能。 | R2、R5；F1 |

### major

| # | 问题与依据 | 具体修改建议 | 服务要求 |
|---|---|---|---|
| M1 | **托管 final 可能指向扩展状态。** A:193 在 `agent_settled` 取叶节点。但 pi 先运行扩展的 settled handler，再通知宿主；扩展一次合法的 `appendEntry()` 就能改变叶节点。`getLeafId()` 只返回当前叶，不检查角色。pi `core/agent-session.ts:1171,3626`、`core/session-manager.ts:1443`；P:157。 | 处理本次 run 的增量事件时保留已落盘的 assistant entry ID，settled 时结合结局决定是否发布。P1-6 让第三方扩展在 settled 时追加 entry，验证 Teams 发布正确正文且只提醒一次。 | R0、R1；F1、H5、UX 附录 A |
| M2 | **provider 网关改了明确审批的配置，浏览器移植也缺一条平台路径。** U:370 指定 `apiKey` 写成 `!pih secret get <名字>`；A:319–325 改成占位值、本机 URL，并新增 pihd 离线时 provider 不可用。A:329 引用的 cxp 浏览器实现仅支持 macOS、Windows 和 WSL，原生 Linux 返回不支持；pi 登录默认调用系统浏览器。cxp `internal/cli/app_auth.go:993`；pi `cli/auth-terminal.ts:28`。 | 恢复批准的 `models.json` 产物，把地址和代理约束落实到实际请求路径。P1-15 同时检查生成文件、正式推理和浏览器实际出口，原生 Linux 单列。S1 需要的本机服务部分随 S1 交付，消除 P:172 对 P:173 的倒置依赖。 | R0、R4；B4、D3、UX-R1 |
| M3 | **健康远端宿主的双向控制仍不完整。** A:141 只定义了向主机 H 投递输入及回执；已绑定会话的 `ask_user` 却要求先写仅 owner 可开的业务库，再原子认领答案。普通输入能到 H，不能证明 Teams 回答能解除 H 上阻塞的工具，也不能证明 cancel 能到达正在执行的 run。A:68、112、141、217–224；P:159。 | 复用同一个 mailbox 传递问题登记、答案和定向取消，沿用问题 ID、run ID 与 owner 的认领事务。双机用例跑完“远端工具提问 → 两端同时回答 → 只生效一次”，再取消一次远端活动请求。 | R0、R2；F1、F5、F6 |
| M4 | **托管 fullscreen 仍会实际切到 regular，并写入用户设置。** A:210 等下一个空闲点重建；pi 的 `/settings` 已先切 renderer，再保存模式。重建无法消除中间画面或撤销那次设置写入。P:153、188；pi `modes/interactive/interactive-mode.ts:5433`。 | 在托管模式的实际切换入口固定 fullscreen。P1-2 操作 `/settings` 后连续检查终端模式和磁盘设置，覆盖任务尚未空闲的时段。 | R2、R5；F3、UX-R8 |
| M5 | **fork 截到“已完成的 assistant entry”可能留下没有结果的工具调用。** pi 先完成 assistant 消息，再执行工具；此时该 entry 完整，但用户这次任务尚未完成。cxp 固定的是最后一个完成的 turn。另外，pi 从快照分支时默认把快照路径写成 `parentSession`，会影响 E3 按原父会话展开。A:248–253；pi `agent/src/agent-loop.ts:251,279`、`core/session-manager.ts:1720`；cxp `internal/core/engine/fork.go:19`。 | 托管历史按已结束的 run 截取，导入历史按当前分支上完整的交互截取，并保留真实父会话关系。P1-13 在工具尚未返回时 fork，断言子历史无悬空调用、能继续推理，原父项下能找到子项。 | R0、R1、R5；E3、UX 附录 A `fork` |
| M6 | **启动器可能永久覆盖用户已保存的拒绝。** A:230 在已有拒绝时只是不传 `--approve`。pi 对含项目资源的目录先询问扩展；返回 `yes, remember:true` 会直接写回信任存储，然后才有机会读取旧决定。这里会改坏已存数据。pi `core/project-trust.ts:49,56,67,74`。 | 对已解析的拒绝显式传 pi 已有的 `--no-approve`，切换 cwd 后使用新目录的决定。P1-9 加入会返回 `remember:true` 的 handler，核对运行结果与保存值。pi `cli/args.ts:287`。 | R2；B6 |
| M7 | **Graph 接管成功，仍可能无法执行下一条 Teams 请求。** A:143、263 把 provider key 优先放本机 keychain；A:67 却让新 owner 在本机启动新会话。若另一台机器只有共享 home，它能刷新 Graph token、发回执，却取不到模型 key。P:167 只验 Graph 收发。 | 对共享状态域所用的 provider 凭据指定接管后可读取的来源，复用已批准的 secret 取值入口。P1-14 保留两个独立 keychain，接管后用原 provider 完成一次真实 pi 到假模型的推理，并收到 final。 | R0、R5；UX-R1、UX 附录 A 服务 |
| M8 | **长历史开销已有测量安排，但两种 steer 方案的取舍不能判定。** P:62–63 的预算要在 P1 测完才定，P:156 却要求按预算选方案。pi 有 `turn_end` handler 时会在调用前后重建上下文，其中会复制整条分支并重建投影。pi `core/extensions/runner.ts:1056,1081`、`core/agent-session.ts:1074,1090`。 | P1-5 在同一长历史、同一批短工具回合上先测原生基线，再测两种方案。比较 pih 新增的 CPU、峰值 RSS 和每回合延迟，预先固定可接受增量；正确性或性能均未通过时阻断 P2。 | R0；UX-R4、UX-R8 |

### minor

| # | 问题与依据 | 具体修改建议 | 服务要求 |
|---|---|---|---|
| m1 | **积压排空上限仍不能由现有参数唯一算出。** P:49 固定了配额，但“正文 1–60 KB”未固定每个 chat 的分片数、卡片或 mention 数。它们直接改变写请求数和第 500 次写触发 429 的位置。P:71。 | P0 冻结一份带种子或逐条列明的积压输入，由同一份输入生成请求数、429 时间表和预期排空上限。 | R0 |

稳定性：blocker=3 major=8 minor=1