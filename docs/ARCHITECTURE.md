# pih 代码架构与后端设计 v11

- UX 合同：`UX-DIFF.md`（逐条审批完成）。实现期的 UX 决定：`PLAN.md` §6（Q1–Q5，已决定）。本文只决定"怎么实现"。
- 实施计划、预算与验收：`PLAN.md`。
- 历史版本与各轮 review：`history/`。各轮 review 意见的处理见附录 A。
- 基线：
  - cxp：以 P0 冻结时最新的 `origin/main` 为准，不早于 v0.1.24。2026-12-07 的 `origin/main` 是 `91d1f011`，相对 v0.1.24 只多了兼容表更新。
  - pi：`1.8.0`（`7bfd08b`）。

---

## 0. 审批结论（实现以此为准）

| 主题 | 结论 |
|---|---|
| 名称 | `pih`，兼容名 `pi-helper` |
| 文案 | 指代 agent 的 Codex 改成 Pi；control chat 标题 `🏠 Pi Control - <机器>`；命令前缀 `cx`/`codex` 改 `pi`；群聊 `@codex` 改 `@pi`；其余逐字照搬 cxp |
| 安装 | 一行安装；`pi` 指向 pih 管理的那份；首次运行：代理 → 登录或 provider 包 → 默认模型 → 推荐配置（v1 为空） |
| provider | provider 包（R1）；思考级别按模型映射（R2）；内网信息不进公开仓库 |
| 模型切换 | 直接用 pi 的 `setModel` / `setThinkingLevel`（R3） |
| pi 升级 | pi 自己检查更新；所有升级入口走同一条路径（R7） |
| 信任 / 审批 / 沙箱 | 已保存的信任决定照用，没有决定时默认信任；没有审批；没有沙箱 |
| 共用会话 | 托管会话可以随时接入，固定 fullscreen（Q1）；空闲回收（R4）；彩色标记（R5）；画面完整要充分测试（R8） |
| 主路径 | 用户只用 pih（Q2）；直接运行 `pi` 是降级路径 |
| Teams | 消息选取与格式照搬；追平按 v0.1.24（Q3）；首次启动选默认模型（R6）；goal 预留（R9） |
| 跨主机 | 失联主机打开着的会话不自动接管（Q4） |
| Windows | 接入后台会话可以晚于其他平台上线，优先保证 TUI 体验（Q5） |
| channel | v1 只有 Teams；用"机器人风格"假 channel 从第一天验证抽象 |

---

## 1. 设计原则

1. **一份真相。** 业务状态只放在业务库里，用类型化列，不用 JSON 列，不用 trigger。会话内容的真相是 pi 自己的 JSONL。
2. **事务里不做 I/O。** 事务内不访问网络，不和 pi 进程通信，不读写会话文件。
3. **每个状态都有出口。** 要么走到终态，要么有下次执行时间，要么标记"需要人处理"并通知。
4. **结果未知的外部写入绝不盲目重放。** 只做对账；对不上就保持未知，并给出处理入口。
5. **每个业务动作只有一份重试状态，就存在该动作自己的行里。** 不在进程内 sleep 重试，也不靠重启进程来重试。
6. **健康等于进度。** 看的是每个 loop 最后完成工作的时间、每个队列最老一项的年龄，而不是进程是否活着。
7. **工作量与新增量成正比。** 未变化的输入零写入。
8. **写会话文件前必须先持有该会话的写权。**
9. **托管会话的所有输入（TUI 和 Teams）都经过 pih-host 的单一提交入口，按顺序串行；归属和 entry ID 来自 pih 自己持有的对象，不靠事件推断。**
10. **核心不认识具体的 channel 和 provider。**
11. **移植而不重写。** cxp 已验证的部分连同测试一起搬，只改 Codex → pi 的边界。
12. **时间、随机数、主机名都可注入。** 只有一个测试接缝，并且它不改变任何决策。
13. **只用 pi 公开导出的 API。** 每个依赖点都有合同测试；不 fork pi。

---

## 2. 进程模型

```
OS 服务管理器（唯一重启权威）
 └─ pihd（每台主机一个，pih daemon run）
      ├─ 本机服务（不需要 Teams，也不需要 owner lease）：
      │    代理栈（含按 host 选择上游的本机 CONNECT 代理）、资产管理器、会话宿主控制（hostctl）、终端接入、本机状态
      └─ Teams 引擎（只在持有 Teams 状态域 owner lease 的那台主机上运行）：
           业务库、Graph 适配器、各个 loop、ASR worker、公式子进程
 pih-host × N（node 进程，每个托管会话一个）：pi SDK runtime + InteractiveMode（虚拟终端）+ pih 控制扩展
 本地 socket（主机本地运行目录，0700 + 能力 token）：
      pih CLI / 历史 TUI / pih open（接入客户端） / pi 启动器
```

- **两层分开。** 代理、本地会话、历史 TUI、终端接入属于"本机服务"。没配 Teams、Teams 已 stop、或本机不是 owner 时都照常工作。只有 Teams 引擎受 owner lease 约束。
- **托管会话在哪台主机上跑。**
  - 用户从某台主机打开的会话，就在那台主机的 pihd 上托管。
  - Teams 发起的会话，在 owner 主机上托管。
  - 会话健康地托管在另一台主机上时，Teams 输入经**跨主机收件箱**送到那台主机的 pihd，再由它交给 pih-host；输出由 owner 从共享的 JSONL 镜像。只有那台主机失联时才进入 Q4 的排队（§4.4）。
- **pih-host 每个会话一个进程。** 好处是崩溃隔离、回收时释放内存、代理环境变量按进程隔离（pi 的 undici dispatcher 是进程全局的）。

---

## 3. 代码目录

```
cmd/pih/                     Go 入口（argv[0] 为 pi-helper 时同样工作）
internal/
  app/ cli/                  进程角色装配；cobra 命令
  local/                     本机服务：hostctl（宿主状态机、槽位、回收）、attach（接入代理）、本机状态
  core/
    store/ lease/            业务库；owner lease（原样移植 cxp core/lease 及测试）
    sessionlease/            会话写权（复用 lease 的 link(2) 原语，§4.3）
    exchange/                CLI → owner 的 mailbox（原样移植 cxp teams exchange 及测试）
    engine/ commands/ catalog/ domain/
  channel/ channeltest/ teams/
  agent/ session/            宿主协议；JSONL 增量读取与对账（移植 cxp transcript reader 机制）
  history/ tui/ proxy/ assets/ asr/ math/ provider/ secrets/ config/ service/ update/ skills/ setup/ delegate/
  goal/                      预留（R9）
  testseam/
node/
  pih-host/                  托管宿主
  pi-launcher/               PATH 上的 pi 启动器
  pih-control/               进程内控制扩展（两种宿主共用）
  pih-bridge/                全局识别包（识别、默认信任）
e2e/  harness/ fakegraph/ fakemodel/ vtclient/ scenarios/ goldens/ catalog/
```

依赖方向由测试强制：
- `core/*` 只依赖 `domain`、`channel` 接口和 `agent` 接口。
- Node 包只能 import pi 的公开导出。

---

## 4. 所有权与写权

### 4.1 Teams 状态域
一个状态域 = 一个 home 下的（Teams 账号 + profile）。它对应一个业务库、一个 control chat、一个活动 owner。

### 4.2 owner lease（原样移植 cxp）
- 写权：用 `link(2)` 按 generation 仲裁。
- 停跳判断：待机方用本机单调时钟判断 owner 是否停止心跳；心跳在独立的 goroutine 里。
- 只有持有者打开 SQLite。
- 跨主机接管：把库和 WAL 复制成新 generation 的文件，不复制 `-shm`。
- 每次写事务前、每次 Graph 写请求前，都重新核对 lease。
- 不抢占仍然活着的 owner；批处理节点延后 60 s 才参与接管；同主机上重复启动时，前台进程退出，服务进程待机。
- 支持 `DISABLED` 停用开关；NFS 上 `synchronous=FULL`。
- 判断持有者是否还活着，复用 cxp 的做法：PID namespace、进程启动时间、boot id。

### 4.3 会话写权
**按 pi 会话资源加锁，不按 Teams 状态域加锁。**
- 写权记录：`<pi 会话目录>/.pih-locks/<键>.lease`，共享 home 上所有主机、所有 profile 看到的是同一份。
  - 键 = 会话 ID；还没有 ID 的目标（用户指定的空文件、尚未创建的文件）用规范化后的绝对路径作为键。
  - 顺序：创建者先持路径锁；在发布首批记录**之前**取得正式的写锁（按内部会话标识）；然后原子发布首批记录；最后才释放路径锁。这样第二个打开者无论看到的是路径还是 ID，都拿不到写权。
  - 首次发布途中进程被强制结束时，残留的路径锁和半成品文件由下一个打开者识别并清理：持有者已死，且文件里没有完整的会话头。
- 规则：**每一次实际打开或替换会话，都先持锁再打开**，覆盖启动、切换、resume、fork、new。

| 入口 | 做法 |
|---|---|
| pih-host | 在 `SessionManager.open/create` 之前取锁；切换会话也由 pih-host 发起，先取锁 |
| 启动器 `--session`、`--fork`、新会话（含 `-p`、`--mode json/rpc`） | 用 `parseArgs` 确定目标，取锁后再调用 pi `main()` |
| 启动器 `-c/--continue` | 先解析出"最近会话"，改写成 `--session <文件>` |
| 启动器 `-r/--resume`（选择器） | 启动器先显示 pi 导出的原生会话选择器组件（外观与 pi 相同），只读取得路径，取锁后再以 `--session <文件>` 调用 `main()`；`--name` 等会写文件的参数在取锁之后才生效 |
| 运行中的 `/resume`、RPC `switch_session` | 启动器总是注入一个**只负责锁的守卫扩展**，即使带了 `--no-extensions` 也注入。它只取锁、不做别的，因此不违背"不加载用户扩展"的意图。守卫在 `session_before_switch` 里对目标取锁，取不到就取消切换；切换失败时保留原锁 |
| 新建、`/new`、`/fork` | 目标是新文件，子会话在第一次写入前（`session_start`）取锁 |

**写屏障（兜底，覆盖所有内部入口）。** pi 内部还有不经过上述事件的写入：选择器里的改名和删除、`/fork` 先写出子文件、读取时修补换行等。pih-host 和启动器都是 pih 自己的 Node 进程，所以在进程内包装 `fs` 的写类调用，以及调用 `trash` 的子进程：
- 范围：写入、追加、以写方式打开、rename、unlink、rm，只拦截路径位于 pi 会话目录内的调用。
- 规则：第一次写某个会话文件前，按需取该会话的锁；锁被别人持有就让这次写失败（`EBUSY`），pi 按自己的方式显示错误。
- 读取不受影响。

不论 pi 内部从哪个入口写，未持锁的一方都写不进去。上表的入口检查用来提供友好的体验（转接、取消切换），写屏障负责正确性。

**首次创建失败不留残文件。** 新会话第一次落盘时，pi 用 `wx` 创建文件再逐条写入。写屏障发现这次首次写入失败时，会删掉这个刚创建、尚未成功写完的文件（它是新文件，且由本进程持锁），保证下次创建不会遇到 `EEXIST`。

**追加失败不留半行。** 写屏障同时记录每次追加前的文件长度。追加失败（例如 `ENOSPC` 短写）时，先把文件截回这个边界，再允许下一次追加，避免下一条记录和半行拼在一起而被解析器跳过。

**旧格式迁移不丢历史。** pi 打开旧格式文件时，会先截断原文件再重写。持锁的 pih 进程在交给 pi 打开之前，先检查格式；需要迁移时，在同目录的临时副本上完成迁移，然后原子替换原文件。中途磁盘写满或进程退出，原文件保持完整。

**持有者的状态与处理：**
- 同主机持有者已死（判据：PID、进程启动时间、boot id）：立即接管。
- 跨主机持有者停跳：不自动接管（Q4）。`pih session release` 手动放行。
- 写权被健康的 pih-host 持有：启动器不调用 `main()`，在同一进程里转接到 `pih open`（E7）。

### 4.4 CLI、非 owner 主机、跨主机收件箱
- **查询**：只读 owner 的状态快照（带状态域、generation、写出时间、过期判断）。
- **控制**：原样移植 cxp 的 CLI mailbox（请求 ID、每批 128 条、完成与删除请求在同一事务、过期回收），P1 在双主机 NFS 上验证。
- **跨主机收件箱**：同一套 mailbox 机制反方向使用：owner 写入"给主机 H 上会话 S 的输入"，H 的 pihd 领取后交给 pih-host，回写交接结果。
  - H 在调用宿主**之前**，先在这条 mailbox 请求行上持久记下"已开始交接"。
  - 恢复时先按 `pih.input` 映射或回执对账；有"已开始交接"标记却没有证据，判为 `unknown`，不再自动投递。
- **Graph token**：沿用 cxp 的状态域 token 存储与刷新锁（锁内重读、轮换后在锁内持久化），**不放系统 keychain**，保证共享 home 上的新 owner 能直接使用。
- **provider key、代理凭据**：放在 `secrets`（0600 文件，位于共享 home 的配置目录），接管后的 owner 也能读取。
- **`config.sqlite` 与 `secrets` 的写入**：持跨进程互斥，回滚日志，FULL 同步。
- **只读跟随（F5）**：非 owner 主机直接读共享 JSONL，用 pih 预览视图显示，并提示 ssh 到会话所在主机。

## 5. pi 宿主

### 5.1 两种宿主

| 宿主 | 何时用 | 构造方式 |
|---|---|---|
| **pih-host**（主路径） | 从 pih TUI 或 `pih open` 打开的会话、Teams 发起的会话、后台恢复 | 按 pi `main()` 的步骤，用导出的 `createAgentSessionRuntime`、`SessionManager`、`InteractiveMode`（`terminal` 接 pih 的虚拟终端）构造，再加上进程内控制扩展 |
| **pi 启动器**（降级路径，Q2） | 用户在终端直接运行 `pi …` | 按 §4.3 取得写权后，调用 pi 导出的 `main(args, {extensionFactories: [pih-control]})`。CLI 行为就是 pi 自己的 |

- 启动器遇到 `--no-extensions` 时不注入控制扩展，只跟踪写权的生命周期，按 F7 处理。
- 完全绕开 pih 的 pi（直接执行 pi 包的真实路径）不受控，也按 F7 处理。全局安装的 `pih-bridge` 包让它们能被识别，并使用默认信任。

### 5.2 输入（F1）：单一提交入口
**做法。** pih-host 自己构造会话运行时。交给 `InteractiveMode` 的 `AgentSession` 和底层的 `SessionManager`，是 pih 包装过的对象（JS Proxy，包装的是 pih 自己创建的实例，不改 pi 内部代码）。
- TUI 的提交走 pi 原生的 `prompt()` / `steer()` / `followUp()`，经过 pih-host 的包装对象（只用来记账）；Teams 的提交走下面的回合边界钩子或空闲时的 `prompt()`。两者都经过 pih-host 的**单一提交入口**：
  - 每次提交分配 inputId，来源记为 tui 或 teams；
  - 提交按顺序执行，以接纳结果（queued / handled / started）放行下一条；落盘后再补记映射。
  - 通过包装 `SessionManager.appendMessage()`，拿到每条消息落盘后返回的 entry ID 和消息对象。用户消息由此精确对应到 inputId，assistant 消息由此精确对应到 run（M2）；
  - `handled` 由提交调用本身的结果确定，不靠"有没有出现 `agent_start`"推断。
- 落盘后，追加 `pih.input {inputId, entryId, source}` 自定义 entry，作为持久映射。
- 输入仍是原生用户消息：`/fork` 能选、搜索能搜到、第一条消息就建文件、输入处理器照常运行。

**两阶段记录，绝不自动重发已经开始交出的输入：**
- 交出前，业务库先记为 `requested`。
- 有映射：已送达。有 handled 结果：已处理。
- 处于 `requested` 但没有证据（宿主崩溃）：`unknown`。不重发。直接移植 cxp 的"交付未确认"处理：状态显示为 `interrupted`，发 cxp 原文通知；需要时用 `helper retry <turn-id>` 手动重试。
- 只有仍停在 pih 队列、从未交出的输入，才会自动送出。

**提交何时放行下一条：** 以接纳结果为准。
- TUI 的 `steer()` / `followUp()` 返回 queued 或 handled，就放行下一条。Teams 输入不进入 pi 的排队队列（见下文），不需要等待。
- prompt 只在空闲时使用，同一时刻只有一条。

**运行中的 Teams 输入：用 pi 的回合边界钩子注入，不进 pi 的排队队列。**（不依赖上游 PR，也不 fork pi。）
- pi 的 `Agent`（`packages/agent`）有一个公开字段 `prepareNextTurnWithContext`。agent loop 在每两个回合之间调用它，它返回的 `messages` 会在下一次模型请求之前插入对话；pi 照常为这些消息发 `message_start`/`message_end`，`AgentSession` 照常把它们作为用户消息落盘。见 `agent.ts:220,494`、`agent-loop.ts` 的 runLoop。
- `AgentSession.agent` 是公开的只读属性。`AgentSession` 自己也装了这个钩子。pih-host 在会话创建后**包一层**：先调用原钩子，再把 pih 队列里待送的 Teams 输入追加到返回的 `messages` 里。会话重建或 reload 后重新包装（P1-4 验证）。
- 这样做的效果：
  - **取消精确**：Teams 输入在被钩子取走的那一刻之前，一直只在 pih 自己的队列里。取消就是从 pih 队列删除，没有空档；不调用 `clearQueue`，TUI 的排队输入、图片、扩展的自定义消息都不受影响。
  - **归属精确**：注入的消息对象由 pih 创建。包装的 `appendMessage()` 收到的就是同一个对象，entry ID 直接对应到 inputId，不按内容或顺序推断。
  - **没有 handled 的歧义**：钩子注入的消息不经过输入处理器，一定会进入对话。cxp 的 Teams 输入也是直接交给 Codex，行为一致。
  - **语义与 cxp 一致**：运行中的 Teams 消息在下一次模型调用前加入当前任务，也就是 steer。
- 钩子只在两个回合之间调用。如果模型此时给出的是最终回答、run 即将结束，钩子不会再被调用。这时 Teams 输入在 run settle 后作为新的 prompt 送入，效果等同于"在当前任务之后继续"。
- **空闲时**：调用 `session.prompt(text)` 开始一个新 run。prompt 开始后这个 run 的第一条用户消息就是它（TUI 不能在同一时刻再开一个 run），由包装的 `appendMessage()` 记下 entry ID。如果 TUI 恰好抢先开始了 run，prompt 会因"正在运行"被拒绝，这条输入就改走钩子注入。
- **取消运行项**：按 cxp `cmdCancel` 的选择结果调用 `abort()`。已被钩子注入的输入属于被取消的请求，随它一起中止；仍在 pih 队列里的输入不受影响。

**目标会话核对：** 在托管 TUI 里执行 `/new`、`/resume` 会在同一个宿主内换会话。换绑会占用会话锁。单一入口在交出输入之前核对它的目标会话 ID：目标核对使用内部会话标识（§8），而不是仅用会话 ID。目标不是当前会话时不交出，转给目标会话的宿主。

**取消：直接移植 cxp `cmdCancel` 的选择逻辑与测试。**
- 裸 `cancel` / `cancel last`：优先选最新的排队项，没有排队项才选运行项；
- `cancel queued`：取消最新的一条排队项；
- 显式 ID：可以选中排队项，也可以选中运行项。
- 选中运行项时调用 `abort()`；选中排队项时从 pih 队列删除。回复用 cxp 原文。

**启动器路径（降级，Q2）**：只能通过扩展接口提交，归属判定按"有歧义就判 unknown"的保守规则处理。

`helper queue` 的输入在会话 settle 之后再送入。

### 5.3 取消与重试
- **运行中取消**：核对目标 run ID 后调用 `AgentSession.abort()`，这个调用不清空 pi 的队列。中止后如果队列里还有输入，pih-host 显式让 pi 继续处理。
- **启动器路径**：只能调用 `ctx.abort()`（Q2 已接受）。
- **容量续跑**：计数和"有进展就重置"原样移植 cxp。
- **区分"被取消"和"重试用尽"**，两种都表现为 `auto_retry_end(success:false)`：
  - Teams cancel 已持久化，或 pi 给出 `finalError: "Retry cancelled"`（TUI 按 Esc 的情况）：都算取消，不发 `continue`；
  - 其他情况才算重试用尽。

### 5.4 run 边界与 final（F1、F7、H5）
- **托管会话**：assistant 消息的 entry ID 直接取自包装过的 `SessionManager.appendMessage()` 的返回值。`agent_settled` 时，用本次 run 最后一条 assistant entry 加上结局，追加 `pih.run` entry。不读 settled 时刻的叶节点，也不依赖其他事件的顺序。
- **启动器会话**：控制扩展在 `message_end` 之后的下一个事件里读取叶节点，用同样的规则记录。
- **宿主崩溃**（没有结束 entry）：按 cxp 的"中断恢复"处理，不从进程退出推断结局。
- **未受控会话（F7）**：移植 cxp 对本地会话的规则——实时 final 照常发卡片或 @，追平时静默。没有 `pih.run` 时，"无工具调用的 `stop` assistant 消息"就是一个 final。P1-6 验证工具回合、压缩、正常完成、重启追平。
- outbox 是唯一发布入口；final 的暂存与释放原样移植 cxp。

### 5.5 虚拟终端、接入与画面（R8、F2、F3、Q1）
- **虚拟终端**：
  - 有客户端时，输出转给客户端；没有时丢弃输出，但保留终端模式状态。
  - 终端查询每次只有一个应答方：有客户端时转给客户端；没有时由 pih-host 用保守值应答。只覆盖 pi 实际会发出的查询：kitty 键盘协议、DA1、OSC 10/11/4、OSC 7501、`CSI 16 t`。
- **接入**：
  1. 按客户端尺寸调整虚拟终端；
  2. 调用 TUI 强制整屏渲染；
  3. 首帧完整写出后，客户端撤掉"正在接入…"提示。
- **断开**：先复位 pi 打开过的全部终端模式，再恢复客户端终端；pih-host 继续运行。
- **能力**：会话空闲时接入，pih-host 用客户端的环境重启这个会话的运行时，pi 按真实终端重新协商能力。运行中接入时先用保守能力，在第一个安全空闲点无感重启。
- **Ctrl+Z**：虚拟终端在把输入交给 pi 之前截住挂起键，改为"客户端挂起"：客户端恢复终端后让自己挂起，pih-host 照常运行，Teams 照常收到进度。客户端恢复时先重放终端模式，再整屏渲染。
- **fullscreen 固定（Q1）**：
  - 托管会话的运行时使用 pih 包装过的 `SettingsManager`：`tuiMode` 的写入不落到用户的设置文件，其他设置照常保存。
  - 在实际切换模式的入口把托管会话固定为 fullscreen，全程不离开备用屏幕（P1-2 验证）。
  - 如果 pi 1.8 做不到，作为 UX 问题交给用户决定，不自行增加切回动作或提示文案。
- **第二个客户端接入**：先切断旧客户端的输入，再发"已在别处接入"并断开它。
- **慢客户端**：输出用有界缓冲，写不出去时只断开该客户端，不阻塞宿主。
- **断开快捷键**：用 `registerShortcut` 注册，P1 选一个确定不冲突的组合；冲突时退回客户端侧的前缀键。

### 5.6 提问（F6）
- pih 的 `ask_user` 工具：
  - 问题先在业务库登记，得到稳定的 `Qn`；
  - 同时在 TUI（`ctx.ui.select/input`，带 `AbortSignal`）和 Teams 上展示；
  - 任一端回答时，在业务库里按问题 ID 原子认领，认领成功才生效，然后取消另一端；
  - 状态区分已回答、跳过、超时、工具中止、断线。
- 敏感问题按 cxp 规则只在 TUI 回答。
- 第三方扩展的原生对话框：只在 TUI 里回答，Teams 收到一次"正在等待 TUI 输入"。
- 非阻塞问题：工具立即返回，答案以后作为一条普通输入送达（§5.2）。
- 会话没有绑定 Teams，或 Teams 未配置、已停止时：问题只在本地 TUI 里问，记录在 pih-host 本地，不依赖业务库。
- 会话托管在另一台健康主机上时：问题登记、答案、定向取消都经同一个跨主机 mailbox 传递，沿用问题 ID、run ID 和 owner 的认领事务。

### 5.7 信任（B6）
- pi 会先调用扩展，第一个明确结果直接生效，所以不能依赖扩展的加载顺序。
- 因此**在构造运行时之前**，用 pi 的信任存储按目标 cwd 解析决定，包括父目录上保存的决定：
  - pih-host 把结果显式传给运行时；
  - 启动器总是把解析出的值显式传给 pi：已保存允许或没有决定，传 `--approve`；已保存拒绝，传 `--no-approve`。命令行参数优先于扩展，所以其他扩展返回 `remember` 也改不了已保存的决定。
- 会话切换后 cwd 变了：
  - pih-host 用新目录的值重新构造运行时；
  - 启动器路径下，守卫扩展取消这次跨目录切换，改为用目标会话重新启动启动器。用户只会看到一次很短的重新加载（降级路径）。
- `pih-bridge` 包对完全不经过 pih 的 pi 尽力提供默认信任（属于降级路径）。
- 不弹任何提示。

### 5.8 生命周期与槽位（R4）
- 状态机：`stopped → starting → idle ⇄ busy → stopping → stopped`。
- 接入、送达输入、回收这三件事，争用同一把会话级锁。
- **槽位**：
  - 启动前先预留槽位；
  - 上限 N = min(配置值, 内存预算 ÷ 实测单进程峰值 RSS)；
  - 满了时**先回收最久没用、且可以恢复的空闲会话**。可恢复的条件：没有客户端、没有待送输入、没有未答问题。回收前保存**编辑器草稿和当前叶节点**；恢复时先导航回原叶节点，再还原草稿，然后才接受输入；
  - 只有全部槽位都被正在干活或有客户端的会话占着时，新的输入才排队，并给出 cxp 原文的排队提示。
- **回收**：空闲 5 分钟后，dispose 运行时；超时则结束进程组或 Job Object。回收和"接入时重建运行时"使用同一个空闲判定：既要 pi 报告空闲，也不能有 `!` 命令在执行。
- **崩溃**：按 cxp 中断恢复规则处理。

### 5.9 Teams 的 fork（附录 A）
- 移植 cxp 的 fork 流程。截止点取"最后一个已完成的交互"：
  - 托管历史：最后一个以成功结局结束的 `pih.run` 的最终 entry；
  - 导入的原生历史：当前分支上最后一条没有待执行工具调用的 `stop` assistant 消息。

  两种截止点都不会留下没有结果的工具调用。
- 父会话有宿主时由父宿主确定截止点；没有宿主时从只读快照确定（截到最后一个完整行）。
- 按截止 entry 的**祖先链**生成快照，只包含选中的分支。子会话和子 chat 的历史导入共用这一份快照，不复制父文件的字节前缀，因此不会把兄弟分支的内容发进子 chat。cxp 的发消息、去重和完成标记流程照搬。
- 子会话头里的 `parentSession` 写成**真实的父会话路径**，不是快照路径。子文件是新文件且由子宿主持锁，写入是安全的。这样 E3 能在原父会话下展开它。
- 子 chat 的完成标记送达后才发布链接；中途崩溃可以续上。
- TUI 里的 `/fork`、`/new` 保持 pi 原生语义。

## 6. 存储

| 文件 | 内容 | 写者 | 位置 |
|---|---|---|---|
| `core.sqlite` | Teams 业务状态 | owner | Teams 状态域目录 |
| `exchange.sqlite` | CLI mailbox 与跨主机收件箱（移植） | CLI、owner、各主机 pihd | Teams 状态域目录 |
| `config.sqlite` | 代理、全局设置、provider 包与 skills 订阅、provider 字段归属 | CLI，持互斥 | 配置目录 |
| `secrets` | provider key、代理凭据。0600 的 SQLite 文件，不用系统 keychain，这样共享 home 上的任何主机（包括接管后的 owner）都能读取 | CLI，持互斥 | 配置目录 |
| Graph token 存储 | 移植 cxp 的状态域 token 表与刷新锁 | CLI 登录与 owner 刷新，持互斥 | Teams 状态域目录 |
| `cache.sqlite` | 会话目录索引、预览 | 本机 | 主机本地缓存目录 |
| 本机状态 | 托管会话、槽位、接入状态（内存 + 小快照） | 本机 pihd | 主机本地运行目录 |
| `status` | Teams 引擎状态快照 | owner | Teams 状态域目录 |
| `.pih-locks/*.lease` | 会话写权 | `link(2)` | pi 会话目录 |

业务表（类型化，业务行永不删除）：
- `meta`、`owner`、`accounts`、`threads`（含会话级模型、思考级别，以及 goal 预留列）、`bindings`、`sessions`、`inbound`、`inputs`、`runs`
- `outbox` / `outbox_parts` / `outbox_files`：原样移植 cxp，包括冻结尝试、`next_attempt_at`、按作用域的限流闸、`unknown` 状态与对账、final 暂存、通知依赖
- `mirror_cursors`、`questions`、`notifications`、`gates`、`tasks`（只放没有自己行的延迟工作）、`dashboard_views`、`unsupported_levels`、`registry`

---

## 7. 引擎（固定的一组 loop，由创建工作的事务唤醒）

- receiver、admission、commands、sender、resolver、notifier、media、maintenance、updater：从 cxp 移植。
- dispatcher（把输入交给宿主）、mirror 读取器：按 pi 适配。
- 思考级别（R2）：
  - 预校验，只接受当前模型实际可用的级别；
  - 换模型时，按"离旧级别最近"选一个可用级别，先算好再显式设置，并在回复里写明；
  - 服务端拒绝某个级别时，记入 `unsupported_levels`，键为模型加包版本。
- 模型切换（R3）：调用 `setModel` / `setThinkingLevel`，核对返回值和实际生效的级别后再写入业务库。
- 重连（H3）：只有 pih-host 能订阅 `auto_retry_start`，收到时发 `Pi is reconnecting`，最多每 5 分钟一次。启动器路径没有这条提示（Q2）。
- 追平（Q3）：完全按 v0.1.24：从检查点追到"开始追平时记下的文件末尾"；保留选中的进度和压缩记录；不发旧的完成通知。

---

## 8. 会话读取与历史目录

- **身份**：物理文件身份 = 设备号 + inode（Windows 用 file ID）+ 会话头 ID。
  - **内部会话标识** = 规范化的会话文件路径 + 会话头 ID。pi 的会话 ID 不是全局唯一的（`--session-id daily` 可以在两个项目里各有一份），所以历史索引、Teams 绑定、宿主路由、交出前的目标核对都使用这个内部标识。
  - 投递键 = (内部会话标识, entry ID, binding)。
- **增量读取**：只在完整的换行处推进；单行上限 64 MiB；超大行流式定位关键字段。
  - 尚未写完的行：持久检查点仍停在它之前；进程内另记"这一行已经扫描到哪里"，下次只读新追加的部分。这样分块追加一个超大行时，总读取量随新增字节线性增长。
- **重写、截断、叶节点丢失**：按 entry ID 分段重新对齐，移植 cxp 的 reader 与 mirror 机制。
- **发现**：
  - 目录 mtime 只用来发现新文件；
  - 已知的活跃文件直接按 stat 跟踪；
  - 冷文件由有预算的后台巡检兜底。
- **历史目录**：
  - 缓存有大小预算（`cache.sqlite` 默认上限 512 MiB）。
    - 文件损坏或无法打开：丢弃并在后台重建；重建期间 TUI 先从会话文件读取最近页显示，原始会话不受影响（移植 cxp 预览缓存的回退逻辑）。
    - 正常超出预算：按预算淘汰预览和冷条目，不整库重建；
  - 第一帧直接读缓存，后台增量刷新，刷新时选中项不变；
  - 预览用 LRU（6 个、24 MiB），切换时取消未完成的读取；
  - 彩色标记来自本机状态和 Teams 状态快照，每秒最多刷新一次。

---

## 9. Channel 层
- 移植 cxp 的接口、Caps 和错误分类，并补齐：身份模型、能否编辑用户消息、收消息模型、线程拓扑、通知原语、尺寸单位、owner 绑定。
- 三种收消息模型共用同一个准入事务，事务内不做网络 I/O。
- 建 chat：本地 intent 按 key 去重；对外请求不重试，结果未知就停下（沿用 cxp）。
- 产品专属命名空间：marker 前缀和 registry/inbox 的 key 都带 `pih`。owner/peer 权限、自回声熔断原样移植。
- 文案与渲染分离；Teams 渲染器由冻结的 golden 锁死。
- 防止和 Teams 绑死：机器人风格假 channel、channel 合同测试、import 检查。

---

## 10. provider 包（R1、R2）
- **清单内容**：端点与 API 类型、密钥声明、模型或目录（带 sha256）、每个模型的 `thinkingLevelMap` / `compat` / 请求头 / 上下文长度 / 价格、需要走代理的模型、推荐子集与默认值、验证探针。
- **写入 `models.json`（照 R1 批准的产物）**：
  - `baseUrl` 写真实的已批准地址；
  - `apiKey` 写成 `"!pih secret get <名字>"`；
  - 持锁重读，按字段归属三方合并，冲突时保留用户的内容；原子替换；记账用可恢复的步骤。
- **地址约束**：
  - `pih secret get` 返回 key 之前，核对 provider 当前的 `baseUrl` 是否在已批准的 origin 内；
  - pih 托管的进程里，出站请求经过 pih 安装在 undici 上的拦截器：provider 包所管 provider 的请求，凡最终 origin 不在已批准范围内就拒绝；30x 一律拒绝，不论同域还是跨域。这把"禁止重定向"落到了实际请求上，满足 UX-R1。P1-15 先验证 pi 设置全局 dispatcher 之后，拦截器仍然生效；做不到时，在启动 pi 之前就把拦截器组合进 pi 使用的 dispatcher；
  - 验证探针同样禁止重定向；
  - 自动同步只应用已批准范围内的变更，越界的变更不应用，在 `pih provider status` 里提示。
- **支持的 API 类型**：保留已批准的包格式，pi 支持的 API 类型都可以使用。
  - 经 undici/fetch 发出的请求，由出站拦截器约束；
  - 使用自带 HTTP handler 的类型（例如 Bedrock 的 AWS SDK），在它实际使用的 handler 上做同样的约束：pi 为它传入的代理 agent 由 pih 提供，pih 在其中核对最终端点（包括按 region 推导出的地址）并拒绝重定向。P1-15 用 Bedrock 测试端点验证。
- **按模型走代理（D3）**：pih 托管进程的出站流量都经过本机 CONNECT 代理，它按目标 host 选择直连或 SSH 上游。
- **浏览器登录（D3）**：按 pi 的两种登录事件分别处理。
  - `auth_url`（浏览器回调）：在独立的浏览器配置里用同一个代理打开。macOS、Windows、WSL 移植 cxp 的做法；原生 Linux 新增，找到 Chromium 系浏览器就用 `--proxy-server` 和独立配置启动它；找不到时打印网址，提示在已配置代理的浏览器里打开，绝不静默使用未配置代理的浏览器。
  - `device_code`：显示网址和一次性码。
- **刷新**：包同步后通知 pih-host 刷新模型注册表；运行中的会话保留当前模型，并核对它仍然可用。

## 11. ASR、公式、资产
- **资产管理器**：
  - 固定 URL、镜像、sha256；
  - 内容寻址目录、原子发布与回滚；
  - NFS 上每个写者有独立的 partial 文件；
  - 下载走代理；
  - 失败类别稳定；
  - 回收无人使用的旧版本。
- **ASR**：原样移植 cxp。
  - 在 pih 仓库用移植的 `llama-asr-assets` 工作流发布资产；
  - llama-server 只监听回环地址，空闲 30 分钟卸载，最多 4 线程；
  - 用户体验照搬；
  - 六平台夜测：从已发布资产下载，转写真实音频。
- **公式**：原样移植 cxp 的批处理子进程。
  - 每批公式起一个 Node 子进程，带超时和输出上限，结束即回收；
  - 字体覆盖检查与 TeX 回退照搬；
  - Node 用 pih 管理的那份。
  - 不做常驻 worker，等基准数据证明需要再说。

---

## 12. 安装、升级、代理、服务
- **Node**：系统 Node 低于 22.19 时，安装私有 Node（固定哈希资产）。
- **pi**：
  - 用 npm 装进 pih 管理的版本目录 `…/pi/versions/<版本>/`（`--ignore-scripts`），然后切换 `current`；
  - 正在运行的进程继续用旧目录，没人用了才回收；
  - PATH 上的 `pi` 是 pih 的启动器；
  - `--upgrade-pi-path` 用来升级用户另外装的那份 pi。
- **pi 升级（R7）**：
  - pi 自己的更新检查保持开启，`selfUpdateCommand` 设为 pih；
  - 终端里的 `pi update`、pi 里的 `/update`、`pih --upgrade-pi`、Teams 的 `pi update now`，都执行同一个动作：安装新版本目录，再切换 `current`；
  - 由 pih 发起时，先停止接收新输入，等任务 drain 完再切换；
  - 连续两次升级、升级失败回滚都要验收。
- **pih-bridge**：用稳定的包声明全局安装一次，升级时就地更新内容。宿主握手失败时，该会话按 F7 处理，并显示可见的等待状态。
- **代理**：
  - 移植 cxp 的代理栈；
  - 代理选择在任何下载之前完成；
  - `NO_PROXY` 包含 loopback 和 pih 的 socket；
  - 代理不健康时，宁可失败也不直连。
- **服务**：移植 cxp 的 systemd --user、local-supervisor、launchd、Windows 计划任务、WSL（计划任务 → 告知后 UAC → Startup 回退）。每个平台只有一个重启权威。
- **pih 自更新**：移植 cxp，去掉全部历史迁移桥。

---

## 13. 可观测性
- **状态快照**内容：每个 loop 最后完成工作的时间；各队列最老一项的创建时间（年龄在读取时计算，避免为刷新年龄而写入）；宿主数量、RSS、槽位；lease；channel 闸门；宿主兼容状态。
  只在内容变化时写，并且限频。
- **日志**：
  - 关键状态转换必须记录；
  - 重复错误按（loop，错误类别）限流；
  - 不记录正文、chat ID、token。
- 提供一个不退出进程的 goroutine dump 入口。

---

## 附录 A：各轮 review 的处理

### 架构 review v1（24 条，history/review-arch-v1-gpt-6.2-astra-high.md）
v2 已处理，见 `history/ARCHITECTURE-v2.md` 的附录 A。v3 对其中几条做了进一步修正，见下表。

### 第 9 版修订（用户指出上游 PR 不现实）
- 删除对上游 PR 的依赖和 Q7。
- 运行中的 Teams 输入改为通过 `Agent.prepareNextTurnWithContext` 钩子在回合边界注入（§5.2），一并解决第 7 轮 B1、B2 的根因。

### 迭代 review 第 8 轮（history/review-loop8-gpt-6.2-astra-high.md）

| # | 问题 | v10 处理 |
|---|---|---|
| B1 | 会话 ID 不是全局唯一 | §8 使用内部会话标识（路径 + 头 ID） |
| M1 | 路径锁与写锁的交接顺序 | §4.3 先取正式写锁，再发布，最后释放路径锁 |
| M2 | CPU 验收漏掉持续追加的负载 | PLAN B-CPU-5 |
| m1 | 放行条件前后矛盾 | §5.2 只按接纳结果放行 |
| m2 | 裸 `helper retry` 的指引 | §5.2 统一为 cxp 原文处理 |

### 迭代 review 第 7 轮（history/review-loop7-gpt-6.2-astra-high.md）

| # | 问题 | v9 处理 |
|---|---|---|
| B1 | `clearQueue` 会丢失图片和扩展消息 | §5.2 不再使用 `clearQueue`；改为依赖上游的 `removeQueued(handle)`；PR 合入前启用临时语义（PLAN Q7） |
| B2 | 按内容关联会串号；空闲时判定 handled 不可靠 | §5.2 依赖上游的句柄与接纳结果；临时语义下 pi 队列里没有 Teams 输入 |
| M1 | 按传输类型拒绝合法的包 | §10 恢复已批准的包格式，在实际使用的 handler 上做约束 |
| M2 | 新会话的路径锁释放过早 | §4.3 路径锁持有到首批记录发布 |
| M3 | 缓存长期超预算时反复全量重建 | §8 超预算时只淘汰，不整库重建 |
| m1 | 裸 `helper retry` 的指引 | §5.2 直接移植 cxp 的"交付未确认"处理 |

### 迭代 review 第 6 轮（history/review-loop6-gpt-6.2-astra-high.md）

| # | 问题 | v8 处理 |
|---|---|---|
| B1 | `cancel last` 选错目标 | §5.2 移植 cxp `cmdCancel` 的选择逻辑与测试 |
| B2 | 已取消请求的 steer 在下一次运行中执行 | §5.2 中止后丢弃属于该请求的 steer，follow-up 重新提交；已知限制 + 上游 PR |
| B3 | 按顺序关联会串号；handled 误判 | §5.2 按内容关联，有歧义判 unknown；handled 等到空闲才判定 |
| M1 | 首次创建写一半 | §4.3 删除未写完的新文件 |
| M2 | 原生 SDK 传输绕开拦截器 | §10 v1 只支持经 fetch 发请求的 API 类型 |
| M3 | 切换会话后 Teams 输入进错会话 | §5.2 交出前核对目标会话 |
| M4 | unknown 后的 retry 入口 | §5.2 移植 cxp 的"交付未确认"处理 |
| m1 | 缓存损坏无验收 | §8 缓存预算与损坏重建；PLAN B-REC-1 |

### 迭代 review 第 5 轮（history/review-loop5-gpt-6.2-astra-high.md）

| # | 问题 | v7 处理 |
|---|---|---|
| B1 | `clearQueue` 后放回会影响其他输入 | §5.2 删除按条撤回，取消范围照搬 cxp（cxp 本来就没有"撤回一条已 steer 的输入"） |
| B2 | "落盘才放行"导致等待；prompt 的 handled | §5.2 以"已接纳"放行；entry ID 按队列顺序补记；prompt handled 的判定 + 上游 PR |
| B3 | 远端执行后、回执前退出 | §4.4 mailbox 行上先记"已开始交接" |
| M1 | 追加失败留下半行 | §4.3 写屏障截回边界 |
| M2 | 重定向限制不完整 | §10 拒绝所有 30x；删除只允许 `Authorization` 头的限制 |
| M3 | fullscreen 的退路 | §5.5 删除退路；做不到时交给用户决定 |
| M4 | fork 混入兄弟分支 | §5.9 按祖先链生成快照 |
| M5 | 回收会中止正在执行的 `!` 命令 | §5.8 空闲判定加入 `isBashRunning` |
| m1 | 计划里仍写着已删除的方案 | PLAN S1/S3 已更新。第 4 轮 m1（处理器开销）随晚绑定的删除而关闭 |

### 迭代 review 第 4 轮（history/review-loop4-gpt-6.2-astra-high.md）

| # | 问题 | v6 处理 |
|---|---|---|
| B1 | 交出 steer 后仍有取消空档 | §5.2 单一提交入口 + `clearQueue` 后按原序重新放回；删除晚绑定 |
| B2 | 归属仍靠推断 | §5.2 所有提交串行经过单一入口；entry ID 取自包装的 `appendMessage` |
| B3 | 同一个空文件可能拿到两把锁 | §4.3 没有 ID 时按路径加锁 |
| B4 | key 可能被发到批准范围外 | §10 只允许 `Authorization` 头 + undici 拦截器拒绝越界和 30x |
| M1 | 旧格式迁移可能丢历史 | §4.3 在临时副本上迁移，再原子替换 |
| M2 | final 可能指向上一条 entry | §5.4 用 `appendMessage` 的返回值 |
| M3 | fullscreen 退路违反 Q1 | §5.5 首选在入口固定；退路改为立即切回 |
| M4 | 原生 Linux 浏览器登录 | §10 区分两种登录事件；Linux 用 Chromium 加代理 |
| M5 | 已保存的允许被覆盖；跨目录切换 | §5.7 |
| M6 | 双机探针不够深 | PLAN P1-8、P1-14 |
| M7 | 超大行重复读取 | §8 进程内扫描位置 |
| m1 | "额外 CPU 为 0"无判据 | PLAN P1-5 改为处理器调用次数为零 |

### 迭代 review 第 3 轮（history/review-loop3-gpt-6.2-astra-high.md）

| # | 问题 | v5 处理 |
|---|---|---|
| B1 | 选择器里的改名、删除和 `/fork` 绕过写锁 | §4.3 进程内写屏障；`-r` 改用 pi 导出的原生选择器组件，撤销 Q6 |
| B2 | 归属判定与 handled 时的重复执行 | §5.2 两阶段记录，不自动重发已开始交出的输入；有歧义判 unknown；上游 PR |
| B3 | 已交出、尚未取走的 steer 无法取消 | §5.2 只在 `turn_end` 且本回合正常结束时交出，交出与取走之间没有空档 |
| M1 | final 可能指向扩展追加的 entry | §5.4 改为记录已落盘的 assistant entry ID |
| M2 | 网关改动了已批准的配置；原生 Linux 的浏览器登录 | §10 恢复已批准的产物，地址约束改为 secret 取值检查 + CONNECT 路由；原生 Linux 打印网址和码 |
| M3 | 远端会话的提问与取消 | §5.6 经 mailbox 传递 |
| M4 | `/settings` 切换 fullscreen | §5.5 包装 SettingsManager |
| M5 | fork 截在工具调用中间；`parentSession` | §5.9 |
| M6 | 已保存的拒绝被覆盖 | §5.7 `--no-approve` |
| M7 | 接管后读不到 provider key | §4.4、§6 `secrets` 改为共享 home 上的 0600 文件 |
| M8 | steer 两方案的取舍无法判定 | §5.2 只在需要时注册 `turn_end`；PLAN P1-5 固定增量门槛 |
| m1 | 积压输入不固定 | PLAN P0 冻结积压输入 |

### 迭代 review 第 2 轮（history/review-loop2-gpt-6.2-astra-high.md）

| # | 问题 | v4 处理 |
|---|---|---|
| B1 | 切换会话、`-r --name` 绕过写锁 | §4.3 守卫扩展；`-r` 由 pih 选择器解析（PLAN Q6） |
| B2 | 首条输入在落盘前就送到了模型 | §5.2 改用原生用户消息（首条就建文件）；"文件里没有这条用户消息 ⇒ 可以安全重新交出" |
| B3 | 晚绑定仍不精确 | §5.2 只在 pi 队列为空时交出；两种交出时机由 P1-5 选择 |
| M1 | F7 的实时 final 提醒被删 | §5.4 移植 cxp 规则 |
| M2 | 正式请求不受授权和代理约束 | §10 本机 provider 网关；浏览器登录移植 cxp 做法 |
| M3 | 健康的远端会话也排队；本地提问依赖业务库 | §2、§4.4 跨主机收件箱；§5.6 本地提问 |
| M4 | Graph token 放 keychain，接管后读不到 | §4.4 沿用 cxp 的状态域存储 |
| M5 | TUI 的 Esc 被误判为重试用尽 | §5.3 按 `finalError` 区分 |
| M6 | fullscreen 与叶节点 | §5.5 空闲时重建；§5.8 保存叶节点 |
| M7 | fork 边界不覆盖导入的原生历史 | §5.9 父宿主或只读快照 |
| M8 | `turn_end` 处理器的开销 | §5.2 两种方案按 P1-5 预算选择；§5.4 不注册 |
| M9 | 信任处理的顺序 | §5.7 构造运行时前解析 |
| M10 | 计划的交付顺序 | PLAN §5 |
| m1 | 吞吐门槛无法复算 | PLAN §2 固定配额 |
| m2 | 批准差异的登记与 J2 | PLAN §4 |

### 迭代 review 第 1 轮（history/review-loop1-gpt-6.2-astra-high.md）

| # | 问题 | v3 处理 |
|---|---|---|
| B1 | 同一 JSONL 可能有两个写者 | §4.3 写权按会话资源加锁；逐个入口定义取锁时机；`-c` 先解析目标；`-r` 是已知的残余风险（降级路径） |
| B2 | 按 FIFO 猜测送达 | §5.2 用带 inputId 的自定义消息，以 entry 证明送达 |
| B3 | 无法按请求取消 | §5.2 steer 晚绑定；§5.3 abort 之后让 pi 继续处理剩余队列 |
| B4 | final 依据的事件层不对 | §5.4 使用扩展层的 `turn_end` 和 `agent_settled`；不从进程退出推断 |
| M1 | 本地功能依赖 Teams owner | §2 本机服务与 Teams 引擎分层 |
| M2 | `--no-extensions` 与信任处理 | §5.1、§5.7 |
| M3 | Ctrl+Z 与 `/settings` | §5.5 |
| M4 | 槽位满时的行为 | §5.8 先回收可恢复的空闲会话 |
| M5 | 运行中 fork | §5.9 移植 cxp 流程 |
| M6 | provider 同步时再确认，改变了 UX | §10 去掉再确认；越界变更不应用 |
| M7 | Graph token 由后台刷新 | §4.4 移植 cxp 的刷新与持久化 |
| M8 | 失败重试复活已取消的任务 | §5.3 |
| M9 | CLI 队列被重写 | §4.4 原样移植 cxp mailbox |
| M10 | 规模与顺序门槛 | PLAN §2–§3 |
| M11 | P0/P1 出口门槛 | PLAN §5 |
| m1 | 删除项的负例 | PLAN §4.2 |
| m2 | 公式常驻 worker | §11 改为原样移植批处理 |
