# pih 代码架构与后端设计 v4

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
9. **pih 的输入以原生用户消息送进 pi，交接按顺序串行，送达用持久映射证明，不靠猜。**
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
      │    代理栈、本机 provider 网关、资产管理器、会话宿主控制（hostctl）、终端接入、本机状态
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
- 写权记录：`<pi 会话目录>/.pih-locks/<会话 ID>.lease`，共享 home 上所有主机、所有 profile 看到的是同一份。
- 规则：**每一次实际打开或替换会话，都先持锁再打开**，覆盖启动、切换、resume、fork、new。

| 入口 | 做法 |
|---|---|
| pih-host | 在 `SessionManager.open/create` 之前取锁；切换会话也由 pih-host 发起，先取锁 |
| 启动器 `--session`、`--fork`、新会话（含 `-p`、`--mode json/rpc`） | 用 `parseArgs` 确定目标，取锁后再调用 pi `main()` |
| 启动器 `-c/--continue` | 先解析出"最近会话"，改写成 `--session <文件>` |
| 启动器 `-r/--resume`（选择器） | 启动器先显示 pih 的会话选择器，只读返回路径，取锁后以 `--session <文件>` 调用 `main()`。`--name` 等会写文件的参数在取锁之后才生效。见 PLAN Q6 |
| 运行中的 `/resume`、RPC `switch_session` | 启动器总是注入一个**只负责锁的守卫扩展**，即使带了 `--no-extensions` 也注入。它只取锁、不做别的，因此不违背"不加载用户扩展"的意图。守卫在 `session_before_switch` 里对目标取锁，取不到就取消切换；切换失败时保留原锁 |
| 新建、`/new`、`/fork` | 目标是新文件，子会话在第一次写入前（`session_start`）取锁 |

**持有者的状态与处理：**
- 同主机持有者已死（判据：PID、进程启动时间、boot id）：立即接管。
- 跨主机持有者停跳：不自动接管（Q4）。`pih session release` 手动放行。
- 写权被健康的 pih-host 持有：启动器不调用 `main()`，在同一进程里转接到 `pih open`（E7）。

### 4.4 CLI、非 owner 主机、跨主机收件箱
- **查询**：只读 owner 的状态快照（带状态域、generation、写出时间、过期判断）。
- **控制**：原样移植 cxp 的 CLI mailbox（请求 ID、每批 128 条、完成与删除请求在同一事务、过期回收），P1 在双主机 NFS 上验证。
- **跨主机收件箱**：同一套 mailbox 机制反方向使用：owner 写入"给主机 H 上会话 S 的输入"，H 的 pihd 领取后交给 pih-host，回写交接结果。去重靠 inputId。
- **Graph token**：沿用 cxp 的状态域 token 存储与刷新锁（锁内重读、轮换后在锁内持久化），**不放系统 keychain**，保证共享 home 上的新 owner 能直接使用。
- **provider key、代理凭据**：放在 `secrets`，有系统 keychain 时优先用。它们只在本机使用。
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

### 5.2 输入（F1）
**用原生用户消息。** Teams 输入通过 `session.prompt()` / `session.steer()` 送入，所以 pi 的全部原生语义都保留：`/fork` 能选、搜索能搜到、技能和模板照常展开、第一条消息就会创建会话文件。

**串行交接，保证映射确定：**
1. pih-host 只在 pi 的待处理队列为空时（公开接口 `hasPendingMessages()`），才交出一条 Teams 输入，并记下"下一条用户消息属于 inputId"。
2. Node 单线程：检查队列为空到调用 steer 之间不会插入别的代码。交出后用户在 TUI 里再排的输入，必然排在这一条后面。
3. 这条输入对应的用户消息落盘后（叶节点就是它），pih-host 追加 `pih.input {inputId, entryId}` 自定义 entry。
4. 交接结果：
   - steer 返回 `handled` 或 `queued`；
   - prompt 用"之后是否出现 `agent_start`"区分 started 和 handled。

**steer 时机：**
- 会话空闲时立即 `prompt`。
- 运行中先留在 pih 队列，在回合边界交出。交出时机有两种方案，P1-5 按预算选一个：
  - (a) 扩展层 `turn_end`：pi 会 await 它，交出后在下一次模型调用前取走，取消最精确；
  - (b) 会话订阅事件：更省，但可能晚一个回合。
- 交出前，取消就是从 pih 队列删除。交出后到被取走之前，取消按"取消当前请求"处理（§5.3）。

**崩溃对账：**
- 会话文件里有 `pih.input` 映射：已送达。
- 文件里没有这条用户消息：pi 在 assistant 消息落盘之后才执行工具，所以没有用户消息就意味着模型没有完成任何回合、没有执行任何工具，**可以安全重新交出**。
- 有用户消息但没有映射（落盘与写映射之间的极短窗口）：判为 `unknown`。不重发，在 Teams 上说明一次，并给出 `helper retry` 入口。

`helper queue` 的输入在会话 settle 之后再送入。

### 5.3 取消与重试
- **运行中取消**：核对目标 run ID 后调用 `AgentSession.abort()`，这个调用不清空 pi 的队列。中止后如果队列里还有输入，pih-host 显式让 pi 继续处理。
- **启动器路径**：只能调用 `ctx.abort()`（Q2 已接受）。
- **容量续跑**：计数和"有进展就重置"原样移植 cxp。
- **区分"被取消"和"重试用尽"**，两种都表现为 `auto_retry_end(success:false)`：
  - Teams cancel 已持久化，或 pi 给出 `finalError: "Retry cancelled"`（TUI 按 Esc 的情况）：都算取消，不发 `continue`；
  - 其他情况才算重试用尽。

### 5.4 run 边界与 final（F1、F7、H5）
- **托管会话**：pih-host 订阅会话事件，在 `agent_settled` 时用 `sessionManager.getLeafId()` 拿到最终 assistant entry，追加 `pih.run` entry（run ID、起始输入、最终 entry、结局）。一次高层请求里的工具回合和重试都在这一个 run 内。
- **启动器会话**：控制扩展用 `agent_settled` 加 `ctx.sessionManager.getLeafId()` 做同样的事。不注册昂贵的边界处理器。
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
- **fullscreen 固定（Q1）**：托管会话启动时用 fullscreen。如果在会话里用 `/settings` 切到了 regular，pih-host 在下一个空闲点用 fullscreen 无感重建运行时（P1-2 实测 `/settings` 的路径）。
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

### 5.7 信任（B6）
- pi 会先调用扩展，第一个明确结果直接生效，所以不能依赖扩展的加载顺序。
- 因此**在构造运行时之前**，用 pi 的信任存储按目标 cwd 解析决定，包括父目录上保存的决定：
  - pih-host 把结果显式传给运行时；
  - 启动器在没有任何决定时追加 `--approve`；有保存的拒绝时不加，pi 照旧拒绝。
- 会话切换后 cwd 变了，守卫扩展按新 cwd 重新解析。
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
- **回收**：空闲 5 分钟后，dispose 运行时；超时则结束进程组或 Job Object。
- **崩溃**：按 cxp 中断恢复规则处理。

### 5.9 Teams 的 fork（附录 A）
- 移植 cxp 的 fork 流程。父边界的确定：
  - 父会话有宿主时，由父宿主在当前分支上确定最后一个已完成的 assistant entry；
  - 父会话没有宿主时，用只读快照确定：截到最后一个完整的行、最后一个已完成的 assistant entry。

  这覆盖了用 `c <n>` 导入的、从未受 pih 控制的原生会话。
- 子宿主**只打开快照**，从边界 entry 建出子会话，不会触碰正在追加的父文件。
- 导入历史，子 chat 的完成标记送达后才发布链接；中途崩溃可以续上。
- TUI 里的 `/fork`、`/new` 保持 pi 原生语义。

## 6. 存储

| 文件 | 内容 | 写者 | 位置 |
|---|---|---|---|
| `core.sqlite` | Teams 业务状态 | owner | Teams 状态域目录 |
| `exchange.sqlite` | CLI mailbox 与跨主机收件箱（移植） | CLI、owner、各主机 pihd | Teams 状态域目录 |
| `config.sqlite` | 代理、全局设置、provider 包与 skills 订阅、provider 字段归属 | CLI，持互斥 | 配置目录 |
| `secrets` | provider key、代理凭据（优先放系统 keychain） | CLI，持互斥 | 配置目录 |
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

- **身份**：物理文件身份 = 设备号 + inode（Windows 用 file ID）+ 会话头 ID。逻辑会话 = 会话 ID。投递键 = (逻辑会话, entry ID, binding)。
- **增量读取**：只在完整的换行处推进；单行上限 64 MiB；超大行流式定位关键字段。
- **重写、截断、叶节点丢失**：按 entry ID 分段重新对齐，移植 cxp 的 reader 与 mirror 机制。
- **发现**：
  - 目录 mtime 只用来发现新文件；
  - 已知的活跃文件直接按 stat 跟踪；
  - 冷文件由有预算的后台巡检兜底。
- **历史目录**：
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
- **清单内容**：端点和 API 类型、密钥声明、模型或目录（带 sha256）、每个模型的 `thinkingLevelMap` / `compat` / 请求头 / 上下文长度 / 价格、是否必须走代理、推荐子集和默认值、验证探针。
- **本机 provider 网关**：provider 包里的 provider 在 `models.json` 中的 `baseUrl` 指向 pihd 的本机网关（`http://127.0.0.1:<端口>/p/<包>/<provider>`），`apiKey` 只是占位值。由网关来：
  - 加上真实的 key（从 `secrets` 取，pi 进程根本拿不到 key）；
  - 只转发到已批准的 origin（scheme + host + port），不跟随重定向；
  - 按模型或路由选择直连还是走代理上游；
  - 加上包声明的额外请求头（例如会话亲和性）。

  这样"key 只发往已批准地址、禁止重定向、按模型决定是否走代理"在每个实际请求上都成立，满足 UX-R1 和 D3。网关只是流式转发，不缓存、不改写正文。pihd 不在运行时，这些 provider 不可用，`pih doctor` 会指出原因。官方订阅类 provider 不经过网关。
- **添加**：唯一一次确认，展示已批准的地址；验证探针经过网关执行。
- **自动同步**：只应用已批准地址范围内的变更；越界变更不应用，保留旧配置，只在 `pih provider status` 里提示。
- **写入 `models.json`**：持锁重读，按字段归属三方合并，冲突时保留用户的内容；原子替换；与 `config.sqlite` 的记账用可恢复的步骤。
- **浏览器登录（D3）**：移植 cxp 的 `app auth` 做法：在独立的浏览器配置文件里使用同一个代理打开验证页面；没有可用浏览器时，打印网址和一次性码。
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
