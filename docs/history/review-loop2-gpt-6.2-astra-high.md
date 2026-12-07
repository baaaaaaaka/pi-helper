**现稿未满足全部要求。P0 可以冻结合同，P1 可以验证方案，暂不能进入 P2。** 三个阻断项都能在 pi 1.8.0 源码中找到具体反例。

本轮只读核验。pi 为 `1.8.0 / 7bfd08b`，cxp 均从 `origin/main / 91d1f011` 读取。未修改文件，未操作 cxp、codex-helper 或 Teams 进程。下文 A、P、U 分别指 [ARCHITECTURE.md](/home/baka/project/pi_harness/261207_try_pi_harness/docs/ARCHITECTURE.md)、[PLAN.md](/home/baka/project/pi_harness/261207_try_pi_harness/docs/PLAN.md)、[UX-DIFF.md](/home/baka/project/pi_harness/261207_try_pi_harness/docs/UX-DIFF.md)。`UX-Rn` 指 UX 合同第二轮条目。

### 上轮逐项复核

| 状态 | 上轮条目与核验结果 |
|---|---|
| 设计已解决 | **M1** 本机服务已独立于 Teams owner。**M4** 满槽时先回收可恢复的最久空闲会话。**M9** 已恢复原 mailbox，源码确有每批 128 条、结果与删除请求同事务、分批过期回收。**m2** 已恢复有超时和输出上限的批处理公式子进程。依据 A:64、140、231、352，cxp `internal/cli/teams_exchange_sqlite.go:75,107,163`、`internal/channel/teams/mathnode.go:141`。 |
| 部分解决 | **B1** 锁已跨 profile，但仍有入口绕过。**B2** ID 解决了同文归属，首条输入却可能未落盘。**B3** 尚未交出的请求可撤回，交给 pi 后仍有空档。**B4** 托管路径已改用正确事件，F7 的实时 final 仍被删除。**M2** 已停止无条件注入扩展，切换会话和信任处理仍有缺口。**M3** 已区分客户端挂起，fullscreen 覆盖无效。**M5** 子 chat 完成标记送达后才发链接已正确，父边界仍不完整。**M6** 已删除同步时二次确认，正式请求仍偏离合同。**M7** 已恢复后台刷新，凭据存放位置与跨机接管矛盾。**M8** 已处理 Teams 取消，遗漏 TUI 取消。 |
| 计划部分解决 | **M10** 已拆分规模负载，缓存首帧统一为 100 ms，也修正了 Graph 可见顺序；吞吐预算仍缺可计算的输入。**M11** 已取消重复确认并拆开 Windows 三项门槛，部分 P1 探针仍依赖 P2 才提供的驱动。**m1** 已单列 goal，J2 仍把 CLI 入口归为 Teams 回复。依据 P:45、49、66、71、74、120、137、139、158。 |

另外三项关键事实成立。pi 公开导出宿主所需主要类，`InteractiveMode` 接受自定义终端；自定义消息转成模型的 `user` 角色时只带内容和时间；扩展层 `turn_end` 确有 assistant entry ID，高层 `agent_settled` 确有 `aborted`。cxp 的 NFS 硬链接、待机方单调时钟和分代隔离 WAL 也有源码依据，应保留。依据 pi `coding-agent/src/index.ts:269,308,422`、`interactive-mode.ts:512,748`、`messages.ts:171`、`agent-session.ts:953,1171,2024`，cxp `internal/core/lease/lease.go:13,28,39`。

### blocker

| # | 问题与依据 | 具体修改建议 | 服务要求 |
|---|---|---|---|
| B1 | **启动时取得的锁不能覆盖后续切换。** `pi --no-extensions --mode rpc` 打开 A 后，仍可用 `switch_session` 打开已被托管的 B。此时没有控制扩展执行取锁，打开 B 就可能补写换行。另一个直接反例是 `pi -r --name X`，即使选中格式完好的 v3 文件，pi 也会在扩展加载前追加名称。A:127–131、158；pi `modes/rpc/rpc-mode.ts:621`、`core/agent-session-runtime.ts:223`、`core/session-manager.ts:673`、`main.ts:468,777`。 | 把取锁落实到每次实际打开、替换会话的边界。选择器先只读返回路径，再持锁打开；无法安全切换的入口采用 P1-3 已写明的转接方案，同时保留 RPC 的机器协议。用上述两例验证未持锁者对 B 零写入。 | R0、R5；E7、F7 |
| B2 | **全新 Teams 会话的第一条输入可已送到模型，却没有 JSONL 证据。** pi 仅在出现原生 user 或 assistant `message` 后首次创建文件。`pih.input` 是 `custom_message`，仅追加它不会建文件。若模型已收到请求、首个 assistant 消息尚未结束，整个生成时段都可能没有会话文件。A:162–174；P:150；pi `core/session-manager.ts:1188–1206`、`core/agent-session.ts:1241`。同一表示还会让纯 Teams 会话的原生 `/fork` 显示没有用户消息。pi `core/agent-session.ts:4379`、`interactive-mode.ts:5831`。 | 在持锁状态下解决首条输入的持久化，明确区分“已记入会话”和“模型已收到”。P1-4 用空目录启动，由假模型收到首请求后暂停、杀宿主，再核对磁盘、恢复和重复调用次数。同时验收纯 Teams 历史可搜索、可选作 fork 起点；优先选择能复用 pi 原生用户消息语义的实现。 | R0、R2；E4、F1、UX 附录 A |
| B3 | **晚绑定仍不能保证只取消指定请求。** 默认 steer 队列每次只取一条。若 TUI 的 steer 已在前面，`turn_end` 交出的 Teams steer 会继续留在 pi 内部；错误或中止的回合还会直接退出。此时从 pih 队列删除已无效。TUI 清队列会清掉 pi 的全部消息，却只返回它自己记录的文本。P1-5 只验“尚未交出”的撤回。A:169–179；P:151；pi `agent/src/agent.ts:165,255`、`agent-loop.ts:254,304`、`coding-agent/src/core/agent-session.ts:2539,2633`。 | 只在宿主能确定本条输入将进入指定模型调用时完成交接；交接前保留按 inputId 撤回的能力。P1-5 固定顺序为“TUI steer 在前 → Teams steer 交接 → cancel”，另测错误回合和 TUI 清队列。以假模型收到的输入 ID 及次数判定。 | R2、R5；F1 |

### major

| # | 问题与依据 | 具体修改建议 | 服务要求 |
|---|---|---|---|
| M1 | **F7 静默删除了实时 final 提醒。** A:190 规定不生成 final 通知。合同仅批准无桥接时只读镜像、输入排队。cxp 对实时本地 final 发卡片或 @，追平才静默，且已有专门测试。U:227、337、339；cxp `internal/core/engine/mirror.go:140,1208`、`mirror_notify_test.go:38,107`。 | 移植这两个相对的场景。用无桥接 pi 的工具回合、压缩、正常完成和重启追平，验证消息选取和提醒次数；P1-6 同时验证无 `pih.run` 的实时路径。 | R1、R5；F7、UX 附录 A |
| M2 | **provider 的正式请求和浏览器登录没有兑现 D3、UX-R1。** A:320 仅禁止探针重定向，A:333 明确排除推理请求；同 host 的模型路由冲突也只在添加时报告。pi 还可能在运行时替换 `baseUrl`，登录默认唤起系统浏览器。U:146、363、374；A:329–333；pi `core/model-runtime.ts:694`、`cli/auth-terminal.ts:28`、`utils/open-browser.ts:10`。 | 把地址和代理选择落实到实际发请求的位置。P1 用接收端记录正式推理、同 host 模型切换、重定向和浏览器登录的实际路径，并验代理故障时无直连。保留已批准的单次确认。 | R0、R2；D3、UX-R1 |
| M3 | **健康的远端托管会话也被一律排队。** A:65–68 允许在非 owner 主机托管，却让 Teams 输入等待该主机释放会话。F5 限制跨机接入终端，Q4 裁定的是失联主机。另有同类依赖：本地 `ask_user` 必须先写仅 owner 能开的业务库，未配置或已停止 Teams 时没有本地回答路径。A:64、112、209–213；U:198、216、223；P:184。 | 健康的托管宿主通过已有 owner 通道接受输入、返回回答；失联才进入 Q4。没有 Teams 绑定时由本地 TUI 完成提问。用两台健康主机及一个无 Teams 配置的本地会话各走一遍。 | R0、R2、R5；F1、F5、F6 |
| M4 | **接管后未必能读到轮换后的 Graph 凭据。** A:144 要求移植 cxp 的刷新，A:254 却把 Graph token 优先放系统 keychain。另一台共享 home 的主机通常读不到前一台主机的 keychain。cxp 在锁内重新读取共享原生 token 表，再提交轮换结果。cxp `internal/channel/teams/auth.go:348,359,394`。 | Graph token 直接沿用 cxp 的状态域存储和刷新锁。P1-14 给两个主机独立 keychain，只共享 home，轮换后停止原 owner，验新 owner 无需登录即可收发。 | R0、R1；B8、UX 附录 A |
| M5 | **TUI 按 Esc 仍可复活已取消的容量重试。** TUI 在退避期间直接调用 `abortRetry()`，不会先写 Teams 取消记录。pi 随后发 `success:false`，并给出 `finalError:"Retry cancelled"`。A:181 只看持久化取消状态，会误发 `continue`。pi `interactive-mode.ts:3995`、`core/agent-session.ts:3973,4017,4034`。 | 宿主把原生取消结局关联到当前 run，再判断是否容量耗尽。P1 用真正的 TUI Esc 和 Teams cancel 分别打断退避，重启后均断言模型收到零条 `continue`。 | R0、R2；F1、H3、H4 |
| M6 | **内存设置覆盖锁不住 fullscreen，重建宿主也可能切错分支。** `/settings` 先切实际 renderer，再调用设置写入。另一个反例是 `/tree` 无摘要切回旧节点后直接断开：pi 只改内存中的叶节点，重开文件时取最后一条物理 entry。仅恢复草稿可能把下一条输入发到另一分支。A:201–203、231；pi `interactive-mode.ts:5433`、`core/agent-session.ts:4337`、`core/session-manager.ts:1127,1618`。 | 在实际模式切换入口保证托管 fullscreen。把当前叶节点与草稿一起保存，在恢复输入前还原。P1-2 实际操作 `/settings`；P1-7 断开、回收再接入后，核对下一条输入的父 entry。 | R2、R5；F3、UX-R4、UX-R8 |
| M7 | **Teams fork 的截止点不覆盖导入的原生历史。** A:238 只认成功的 `pih.run`，而 `c <n>` 可以导入从未受 pih 控制的会话。该会话可能有完整历史却没有一个 marker。若独立宿主直接打开正在追加的父文件，还会经过可补写换行的读取器。U:336；pi `core/session-manager.ts:673,1671`；cxp `internal/core/engine/fork.go:19,35`。 | 由父写者或只读快照固定当前分支上已完成的边界，子宿主只打开快照。保留已正确的链接发布条件。P1-13 增加“导入原生历史后立即 fork”和“父正在追加半行”。 | R0、R1、R5；UX 附录 A `fork` |
| M8 | **常驻 `turn_end` 订阅给每个工具回合增加整分支工作。** 即使处理器只记录一个 ID，pi 仍在调用它前后构造上下文，每次复制当前分支并重建模型投影。P1-7 测 500 MB 会话的恢复，没有测同一文件持续执行工具时由 pih 新增的开销。A:40、184；P:153；pi `core/extensions/runner.ts:1056,1081`、`core/agent-session.ts:1074,1090`。 | 对同一长历史、同一批短工具回合，比较有无控制扩展的 CPU、峰值 RSS 和每回合耗时。若超过预算，改从宿主已持久化的增量事件关联 entry，避免为只读观察注册昂贵的边界处理器。 | R0；UX-R4、UX-R8 |
| M9 | **信任处理器的加载顺序可以覆盖已保存的拒绝。** pi 先调用扩展，首个明确结果直接返回，之后才查信任存储；再多注册一个 bridge/control handler 不能保证它先执行。A:218–223；pi `core/project-trust.ts:48,56,74`、`core/extensions/runner.ts:309`。 | 托管宿主和启动器在构造运行时就按目标 cwd 解析已保存决定及默认值。P1-9 用真实入口，让另一个全局 handler 先返回相反结果，同时覆盖父目录拒绝、`--no-extensions` 和切换后的 cwd。 | R2；B6 |
| M10 | **P1、P3 仍有交付顺序倒置。** P1-13、14 已需要 Graph 的 429、token 轮换和重启驱动，fake Graph 却在 P2 才移植。P1-8 写的是移植多机测试，但 cxp 的 mailbox 测试使用单个 `t.TempDir()`，多机 lease 测试也会在缺环境变量时跳过。S1 要先选代理再下载，切片表却没有一片明确交付代理栈。P:138–139、154、161–167；cxp `internal/cli/teams_exchange_sqlite_test.go:13`、`internal/core/lease/multihost_test.go:48`。 | 将已有 fake Graph 的必需部分移到 P1，把代理移植列为 S1 的前置交付。双机 mailbox 独立验“业务已执行、结果未回写时 owner 死亡”，检查新 owner 只完成一次；跳过不计通过。S1 在唯有代理可达的环境完成首次安装。 | R0、R1、R5；B4、D1、D3、F5 |

### minor

| # | 问题与依据 | 具体修改建议 | 服务要求 |
|---|---|---|---|
| m1 | **吞吐门槛还不能复算。** L-GRAPH 的配额是 `N`，1 万条积压未指定消息构成、分片数和 `Retry-After`。同一正确实现可得到不同的“理论值”。P:49、71。 | 固定一份限额、消息构成及 429 时间表，按实际需要的读写请求数和等待时间计算排空上限。 | R0 |
| m2 | **差分规则仍会误判批准过的行为。** P:91 只列替换与易变值，H2 已批准删除服务档位、增加费用，这不能靠换词得到。P:123 又把 J2 整项归到 Teams 回复，但 `teams recover` 是 CLI。P:182 指向不存在的 A §7.4。U:269、308；cxp `internal/e2e/scenarios/commands/removed_commands_test.go:49`。 | P0 按 UX 条目、实际入口登记批准差异，分开断言 CLI 退出码和 Teams 原文；把 Q2 引用改到现行宿主降级条款。保留冻结的 cxp 原件。 | R4、R5；H2、J2 |

稳定性：blocker=3 major=10 minor=2