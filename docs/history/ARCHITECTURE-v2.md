# pih 代码架构与后端设计 v2

- UX 合同：`UX-DIFF.md`（逐条审批完成）。本文只决定"怎么实现"，不改变用户可见行为；凡是实现上发现必须改 UX 的地方，都列在 `PLAN.md` §6 等你决定。
- 实施计划、预算、验收：`PLAN.md`。
- 历史版本：`history/`。其中 `ARCHITECTURE-v1.md` 及其 review（`review-arch-v1-gpt-6.2-astra-high.md`，24 条）的处理见附录 A。
- 基线：cxp 以 P0 冻结时最新的 `origin/main` 为准（不早于 v0.1.24 `72e4e200`；2026-12-07 的 `origin/main` 为 `91d1f011`，相对 v0.1.24 只多了兼容表更新）。pi 为 `1.8.0`（`7bfd08b`）。
- 实现期 UX 决定见 `PLAN.md` §6：Q1 托管会话固定 fullscreen；Q2 主路径只用 pih；Q3 追平按 v0.1.24；Q4 跨主机不自动接管；Q5 原生 Windows 的接入可以晚于其他平台上线。

---

## 0. 审批结论（实现以此为准）

| 主题 | 结论 |
|---|---|
| 名称 | `pih`，兼容名 `pi-helper` |
| 文案 | 只把指代 agent 的 Codex 换成 Pi；`🏠 Pi Control - <机器>`；前缀 `cx`/`codex` 改 `pi`；`@codex` 改 `@pi`；其余逐字照搬 cxp v0.1.24 |
| 安装 | 一行安装；`pi` 指向 pih 管理的那份；首次运行：代理 → 登录或 provider 包 → 默认模型 → 推荐配置（v1 为空） |
| provider | provider 包（R1）；思考级别按模型映射（R2）；内网信息不进公开仓库 |
| 模型切换 | 直接用 pi 的 `setModel` / `setThinkingLevel`（R3） |
| pi 升级 | pi 自己检查更新；所有升级入口走同一路径（R7）；pih 不另设版本门槛 |
| 信任/审批/沙箱 | 已保存的决定照用，没有决定时默认信任；没有审批；没有沙箱 |
| 共用会话 | 托管会话可随时接入；空闲回收（R4）；彩色标记（R5）；画面完整要充分测试（R8） |
| Teams | 消息选取与格式照搬；首次启动选默认模型（R6）；goal 预留（R9） |
| channel | v1 只有 Teams；用"机器人风格"假 channel 从第一天验证抽象 |
| 共存 | 与 cxp 完全独立 |

---

## 1. 设计原则

1. **一份真相。** 业务状态只在一个业务库里，类型化列，无 JSON 列、无 trigger。会话内容的真相是 pi 的 JSONL。
2. **事务里不做 I/O。** 事务内不访问网络，不和 pi 进程通信，不读写会话文件。
3. **每个状态都有出口。** 走到终态；或者有下次执行时间；或者标记"需要人处理"并通知。
4. **结果未知的外部写入绝不盲目重放。** 只对账；对不上就保持未知并给出处理入口。
5. **每个业务动作只有一份重试状态，存在该动作自己的行里。** 例如 outbox 行的 `next_attempt_at`。没有自己行的延迟工作才进 `tasks` 表。不用进程内 sleep 重试，也不靠重启进程来重试。
6. **健康等于进度。** 看每个 loop 最后完成工作的时间、各队列最老一项的年龄，而不是只看进程活着。
7. **工作量与新增量成正比。** 热路径不做全表扫描、不做全量加载；未变化的输入零写入。
8. **启动最小化，错误策略显式。** 每个 loop 声明错误类别对应的处理。
9. **写会话文件前必须先持有写权。** 写权在打开 `SessionManager` 之前取得，而不是在扩展事件里。
10. **核心不认识具体 channel、具体 provider。**
11. **移植而不重写。** cxp 已验证的部分连同测试一起搬，只改 Codex 换成 pi 的边界。
12. **时间、随机数、主机名可注入。** 只有一个测试接缝，且不改变任何决策。
13. **依赖 pi 的地方只用 pi 公开导出的 API。** 每个依赖点都有合同测试；pi 缺少的接口先本地绕开，再向上游提最小 PR，不 fork pi。

---

## 2. 与 v1 相比的关键变化

v1 设想的是：在 pty 里跑原生 `pi`，再用一个全局扩展当控制通道。review 用源码证明这条路有几处做不到（附录 A 的 #1、#3、#4、#5、#6、#9、#10）：
- 扩展拿到控制权时，pi 可能已经写过会话文件；
- 交互模式下 abort 会清空所有排队输入；
- 扩展事件拿不到 run 的边界，也拿不到重试事件；
- 扩展里执行 fork/new 会替换当前 TUI；
- 靠 resize 不能保证接入时重绘出完整画面。

v2 改为**两种 pi 宿主，都由 pih 自己的 Node 程序加载 pi 的公开 SDK**。这样写权、输入、取消、run 边界、终端这些控制点都在 pih 手里：

| 宿主 | 何时使用 | 怎么构造 | 控制力 |
|---|---|---|---|
| **pih-host（托管宿主）** | daemon 托管的会话：Teams 发起、从 pih TUI 打开、后台恢复 | 用 pi 导出的 `createAgentSessionRuntime` + `SessionManager` + `InteractiveMode`（`terminal` 选项接 pih 的虚拟终端）+ pih 的进程内控制扩展 | 完全：先取写权再打开会话；直接调用 `AgentSession` 的 prompt/steer/abort，拿到受理结果；能订阅全部会话事件；虚拟终端由 pih 控制 |
| **pi 启动器（前台宿主）** | 用户在终端里直接敲 `pi …` | PATH 上的 `pi` 指向 pih 的启动器。启动器先用 pi 导出的 `parseArgs` 判断要打开哪个会话、先取写权，再调用 pi 导出的 `main(args, {extensionFactories: [pih 控制扩展]})` | CLI 行为与原生 pi 完全一致（就是 pi 自己的 main）；控制力受扩展 API 限制，限制见 §7.4 |

还有第三种情况：完全绕开 pih 的 pi（直接执行 pi 包的真实路径、IDE 插件等）。它们不受控，按 F7 只读镜像处理；全局安装的 `pih-bridge` 包让它们至少能被识别。

---

## 3. 技术选型

| 部分 | 选择 |
|---|---|
| pih 主体（CLI、daemon、历史 TUI、代理、Teams） | Go，`CGO_ENABLED=0`，单静态二进制；移植 cxp 代码与测试 |
| SQLite | `modernc.org/sqlite` |
| 历史 TUI | `tcell`（移植 cxp） |
| pih-host、pi 启动器、控制扩展、公式 worker | TypeScript/Node，用 pih 管理的 Node 运行；只 import pi 包的公开导出 |
| pty | 只用于运行第三方子进程（ffmpeg 等）；pi 宿主用虚拟终端，不需要 pty |
| ASR | llama-server + ffmpeg 子进程（移植 cxp） |

---

## 4. 进程模型

```
OS 服务管理器（唯一重启权威）
   └─ pihd（pih daemon run）── 每个状态域一个活动 owner，其他主机待机（lease，§6）
        ├─ Teams 适配器（Graph HTTP）
        ├─ 代理栈（ssh -D + HTTP CONNECT）
        ├─ ASR worker（llama-server）  公式 worker（node，空闲退出）
        └─ pih-host × N（node，每个活跃会话一个进程）
              └─ pi SDK runtime + InteractiveMode（虚拟终端）+ pih 控制扩展
   本地 socket（主机本地运行目录，0700 + 能力 token）
        ├─ pih CLI / pih 历史 TUI / pih open（终端接入客户端）
        └─ pi 启动器（用户直接运行 pi 时的前台宿主）
```

- **pihd**：只有 lease 持有者运行完整的 daemon，打开业务库。
- **pih-host**：一个会话一个进程。好处是崩溃隔离（扩展崩溃只影响这个会话），内存随回收释放，代理环境变量按进程隔离（pi 的 undici dispatcher 是进程全局的）。
- **pih open**：终端接入客户端，只做字节转发、窗口尺寸同步和终端恢复；画面由 pih-host 的虚拟终端负责。
- **非 owner 主机**：上面跑的 CLI、TUI 和启动器不打开业务库，通过共享目录里的请求队列与 owner 通信（§6.4）。

---

## 5. 代码目录

```
cmd/pih/                    Go 入口（argv[0] 为 pi-helper 时同样工作）
internal/
  app/ cli/                 进程角色装配；cobra 命令（只解析和调用）
  core/
    store/                  业务库（单写连接、owner fence、迁移）
    lease/                  所有权 lease（移植 cxp core/lease，原样含测试）
    sessionlease/           会话写权（复用 lease 的 link(2) 原语，规则见 §6.3）
    exchange/               非 owner 主机 → owner 的请求队列（§6.4）
    engine/                 固定 loop（§9）
    commands/               命令语法表（移植 cxp cmdtable/parse）
    catalog/                消息目录（文案逐字自 cxp，只换 Codex→Pi）
    domain/
  channel/  channeltest/  teams/     接口与 Caps；机器人风格假 channel 与合同测试；Teams 适配器与渲染器（移植）
  agent/
    hostctl/                启动、回收、上限、接入代理（Go 侧）
    hostproto/              与 pih-host / 启动器的协议
    session/                JSONL 增量读取、文件身份、对账（移植 cxp transcript reader 机制）
  history/ tui/             会话目录索引（缓存库）；历史 TUI（移植）
  proxy/ assets/ asr/ math/ provider/ secrets/ config/ service/ update/ skills/ setup/ delegate/
  goal/                     预留（R9）
  testseam/                 PIH_TEST_ONLY_SEAM
node/
  pih-host/                 托管宿主（SDK + InteractiveMode + 虚拟终端）
  pi-launcher/              PATH 上的 pi 启动器
  pih-control/              进程内控制扩展（两种宿主共用）
  pih-bridge/               全局安装的识别包（只做身份识别与只读告知）
  pih-math/                 公式 worker（移植 cxp mathjs）
e2e/  harness/ fakegraph/ fakemodel/ vtclient/ scenarios/ goldens/ catalog/
```

依赖方向（由测试强制）：
- `core/*` 只依赖 `domain`、`channel` 接口和 `agent` 接口；
- Node 包只 import pi 包的公开导出；有 lint 禁止深路径 import。

---

## 6. 所有权、会话写权、跨主机

### 6.1 状态域
一个状态域 = 一个 home 下的（Teams 账号 + profile）。对应一个业务库、一个 control chat、一个活动 owner。

### 6.2 业务库 owner lease（原样移植 cxp）
- 写权用 `link(2)` 硬链接按 generation 分配，由 NFS 服务端仲裁。不依赖 flock、rename 覆盖或否定查找。
- 待机方用自己的单调时钟判断 owner 停跳；心跳单独一个 goroutine。
- 只有持有者打开 SQLite。跨主机接管时复制库和 WAL 成新 generation 的文件，不复制 `-shm`。
- 每次写事务前、每次 Graph 写请求前复核 lease。
- 不抢占活着的 owner；批处理节点延后 60 s；同主机重复进程：前台退出，服务模式待机。
- `DISABLED` 停用开关；NFS 上 `synchronous=FULL`。
- quiet period、未完成的 claim、挂载检查等细节与测试全部原样移植。

### 6.3 会话写权（新增）
**问题。** pi 的 JSONL 没有锁，路径固定，不能像业务库那样"换一个新文件"来隔离冻结后又苏醒的旧写者。所以会话写权的规则比 owner lease 更保守：
- 写权记录放在 `<状态域>/sessions/<会话ID>.lease`，用同一个 `link(2)` 原语，记录持有者的主机、boot id、pid、宿主类型和 generation。
- **取得时机**：
  - pih-host 在调用 `SessionManager.open/create` 之前取得；
  - 启动器在调用 pi `main()` 之前，按 `parseArgs` 的结果取得（`--session`、`--continue`、`--fork`、新会话）；
  - 启动器里由 pi 内部选择会话的路径（`--resume` 选择器、会话内的 `/resume`、`/new`、`/fork`），由控制扩展在 `session_before_switch` / `session_before_fork` 里取得目标会话的写权，取不到就取消这次切换。这一点 P1 要验证覆盖了全部入口；没覆盖到的入口记入 §7.4 的限制。
- **释放**：宿主正常退出、切换到别的会话时释放。
- **同主机持有者已死**（pid 不在、boot id 相同）：可以立即接管。
- **跨主机持有者停跳**：**不自动接管**。因为无法证明那台主机上的写者已经停止；它苏醒后会继续往同一文件追加，造成损坏。这个会话进入"held：正在 <主机> 上打开"状态：Teams 输入排队并发一次说明；那台主机的进程退出（写权释放）后自动继续。确定那台主机已经不在了时，用户可以 `pih session release <会话>` 手动放行。
- 打开时若发现写权被 pih-host 持有：启动器不调用 pi `main()`，直接进入 `pih open <会话>` 的接入流程（同一进程里切换，不与子进程争抢终端）。这就是 E7 的"转接"。

### 6.4 非 owner 主机与 CLI
- CLI 的查询只读 owner 写出的**状态快照**：含状态域、generation、写出时间、是否过期。不直接打开业务库。
- 控制类命令：
  - 本机是 owner 时，走本地 socket；
  - 否则在共享目录 `<状态域>/exchange/` 里用 `link(2)` 原子创建一个请求文件，owner 轮询读取，结果写回对应的结果文件。
  - 这是 NFS 安全的做法，不涉及多主机 SQLite 锁（取代 cxp 的 cli-exchange.sqlite）。
- `config.sqlite` 和 `secrets`：写入很少，只由 CLI 发起。写入时持有同一 `link(2)` 互斥，使用回滚日志、`synchronous=FULL`、短事务；daemon 按文件变化重读。
- **只读跟随（F5）**：非 owner 主机的 pih TUI 直接读共享的 JSONL，以 pih 自己的实时预览视图显示，并提示 ssh 到 owner 主机后再接入。

---

## 7. pi 宿主

### 7.1 pih-host 的组成
- **会话运行时**：按 pi `main()` 的同样步骤构造运行时：设置、资源加载、项目信任、扩展（含用户安装的全部 pi 包与扩展）、模型恢复。每一步都调用 pi 的导出函数；用合同测试对比同一 cwd、同一会话下 pih-host 与原生 `pi` 的行为（加载的扩展、工具、模型、思考级别、系统提示）。P1 要证明这条路可行；不可行时的退路见 `PLAN.md` P1-1。
- **InteractiveMode + 虚拟终端**：pi 的 `InteractiveMode` 接受自定义 `terminal`。pih 提供一个虚拟终端实现：
  - 输出：有客户端时转给客户端；没有客户端时丢弃，但保留终端模式状态；
  - 输入：来自客户端；
  - 尺寸：没有客户端时用默认值，有客户端时用客户端的；
  - 终端查询：有客户端时转给客户端，每次查询只指定一个应答方；没有客户端时由 pih-host 用一组保守能力应答（只覆盖 pi 实际发出的查询：kitty 键盘协议、DA1、OSC 10/11/4、OSC 7501、`CSI 16 t`）。
- **控制扩展**（进程内、内联 factory）加上对 `AgentSession` 的直接调用：
  - 输入：`prompt` / `steer` 拿到受理结果（started/queued/handled），立即回报 pihd；
  - 取消：`AgentSession.abort()`，**不**调用交互模式快捷键路径里那个会清空全部队列的逻辑，所以 TUI 里用户自己排的输入保留；
  - 模型：`setModel` / `setThinkingLevel`，并核对返回值和实际生效的级别；
  - 事件：订阅 `AgentSession` 的完整事件，包括 `auto_retry_start/end`、`turn_end`（带 entry ID）、`agent_settled`；
  - 提问工具 `ask_user`（§7.3）；
  - 信任：`project_trust` 处理器（§7.5）。

### 7.2 接入、断开、重绘（R8）
- **接入**：客户端连上后，pih-host 按客户端尺寸调整虚拟终端，并调用 TUI 的强制整屏渲染（不靠 resize 合并的偶然性）。确认首帧完整输出后，客户端才撤掉"正在接入…"提示。
- **断开**：pih-host 先把它打开过的终端模式全部复位（退出全屏、关鼠标、关括号粘贴、弹出键盘协议、显示光标）并发给客户端，客户端再恢复自己的终端；之后 pih-host 继续运行。
- **能力**：会话空闲时接入，pih-host 用客户端的环境（`TERM`、`COLORTERM` 等）**重启**这个会话的运行时，pi 按真实终端重新协商能力。运行中接入时先用保守能力，等这次运行结束后在第一个安全空闲点无感重启（F3）。
- **第二个客户端接入**：先切断旧客户端的输入，再发"已在别处接入"并断开它（F2）。
- **慢客户端**：输出有界缓冲，写不出去时只断开该客户端，绝不阻塞 pih-host。
- **断开快捷键**：用 `registerShortcut` 注册；与已有按键冲突时按 pi 的规则失效，所以 P1 要选一个确定不冲突的组合，并在合同测试里断言它可用。
- **画面模式**：托管会话固定用 pi 的 fullscreen 模式，因为 regular 模式下接入时无法重建终端回滚区。（已批准，PLAN Q1）

### 7.3 提问（F6）
- `ask_user` 工具：参数含问题、选项、是否阻塞、是否敏感。
- 每个问题先在业务库里登记，得到稳定的 `Qn`；然后同时在 TUI（`ctx.ui.select/input`，带 `AbortSignal`）和 Teams 上展示。
- **仲裁**：任一端回答时，先在业务库里按问题 ID 原子地"认领答案"，认领成功才生效，然后取消另一端并显示"已回答"。状态区分：已回答、跳过、超时、工具中止、断线。
- **敏感问题**沿用 cxp 规则：Teams 上只显示提示和跳过，不接收答案，只能在 TUI 回答。
- 第三方扩展的原生对话框：pih-host 能看到 `ui_prompt_start/end`，Teams 只收到一次"正在等待 TUI 输入"；pih 自己的问题不重复提醒。
- 非阻塞问题：工具立即返回，答案以后作为一条普通输入送达（走 §9.1 的准入队列）。

### 7.4 pi 启动器（用户直接运行 pi）
- 非交互模式（`-p`、`--mode json/rpc`）和子命令（`install`、`update`、`auth`、`mcp`…）原样交给 pi 的 `main()`，只加上代理环境变量。
- 交互模式：先取写权（§6.3），再调用 `main(args, {extensionFactories: [pih-control]})`。用户看到的就是原生 pi，CLI 行为完全一致。
- 控制力受扩展 API 限制，与 pih-host 相比：
  - Teams 输入用 `pi.sendUserMessage`（`deliverAs: steer/followUp`），没有受理结果返回，送达状态靠 JSONL 对账（§9.3）；
  - 扩展收不到 `auto_retry` 事件，所以这类会话在 Teams 上没有 "Pi is reconnecting" 提示，只有最终结果；
  - Teams 发出的 cancel 只能调用扩展的 `ctx.abort()`，这个调用会把 TUI 里排队的输入移回编辑器（pi 交互模式的原生行为）。

  这几点已接受（PLAN Q2）：主路径是只用 pih，直接运行的 `pi` 是降级路径。
- 退出：pi 原生行为（E7）。

### 7.5 信任（B6）
- `project_trust` 处理器先用 pi 的信任存储解析当前目录：精确匹配，以及父目录上已保存的决定。
- 有决定就照用（包括拒绝）；只有"没有任何决定"时才返回"本次信任"。
- 处理器装在 pih 控制扩展里（两种宿主都有）。要验证它在其他全局处理器之前生效，还是之后。

### 7.6 生命周期与资源（R4）
每个会话的状态机由 Go 侧 `hostctl` 管理：

```
stopped → starting → idle ⇄ busy → stopping → stopped
```

- 接入、送达输入、回收**争用同一把会话级锁**，按序转换。
- **启动前预留槽位**：上限 N = min(配置值, 内存预算 ÷ 实测单进程峰值 RSS)；启动中的进程也计入。满了时新的输入排队，并给出 cxp 原文的排队提示。
- **只回收同时满足以下全部条件的会话**：没有客户端、空闲满 5 分钟、没有待送输入、没有未答问题、编辑器里没有草稿（断开时 pih-host 用 `getEditorText` 保存草稿，下次启动用 `setEditorText` 恢复）。
- **回收方式**：请求运行时正常 dispose；超时则结束进程（整个进程组或 Job Object）。
- **崩溃**：按 cxp 中断恢复规则处理：同一会话续上，并发一条中断提示。

---

## 8. 存储

### 8.1 文件与读写者

| 文件 | 内容 | 写者 | 位置 |
|---|---|---|---|
| `core.sqlite` | 业务状态 | 只有 owner | 状态域目录（可能在 NFS 上） |
| `config.sqlite` | 代理 profile、全局设置、provider 包与 skills 订阅、provider 字段归属记录 | CLI，持互斥 | 配置目录 |
| `secrets` | provider key、Graph token（有系统 keychain 时用 keychain） | CLI，持互斥 | 配置目录 |
| `cache.sqlite` | 会话目录索引、预览、公式渲染缓存 | 各主机各一份 | 主机本地缓存目录 |
| `status` | owner 写出的状态快照 | 只有 owner | 状态域目录 |
| `sessions/*.lease`、`exchange/*` | 会话写权、跨主机请求 | `link(2)` 原子创建 | 状态域目录 |

资产目录是不可变的内容寻址目录，清单用固定格式文本（`sha256 size path`）。

### 8.2 业务表（类型化；业务行永不删除）
`meta`、`owner`、`accounts`、`threads`（含会话级模型和思考级别，以及 goal 预留列）、`bindings`、`sessions`（逻辑会话 ↔ 当前物理文件身份）、`inbound`、`inputs`、`runs`、`outbox`/`outbox_parts`/`outbox_files`、`mirror_cursors`、`questions`/`question_options`、`notifications`、`gates`、`tasks`、`dashboard_views`、`unsupported_levels`（模型、级别、包版本）、`registry`（委派，后续）。

- outbox 原样移植 cxp：冻结每次尝试的正文和身份、`next_attempt_at`、按作用域的限流闸、`unknown` 状态与对账、final 暂存与释放、通知依赖。
- 积压容量与历史保留分开统计：待办量有上限，超出时排队并可见；已完成的历史永久保留。

---

## 9. 引擎

### 9.1 loop 一览

| loop | 职责 | 来源 |
|---|---|---|
| receiver | 活动扫描 + 冷热分层（Teams）；channel 的更新流或推送 | 移植 |
| admission | 一个事务内完成：去重、分类、写 inbound/input、生成 ACK 等 outbox | 移植 |
| commands | 每个 thread 内按序执行；紧急 cancel 走独立通道 | 移植 |
| dispatcher | 把输入交给会话宿主（必要时先启动） | 新写 |
| hostctl | 宿主状态机（§7.6） | 新写 |
| mirror | 会话记录 → progress/final/mirror（§9.2） | 机制移植，读取适配 pi |
| sender / resolver / notifier | 发送、对账、通知 | 移植 |
| media | 附件、ASR、公式 | 移植 |
| maintenance | park、标题、清理、健康快照 | 移植 |
| updater | pih 自更新；pi 升级的 drain 与执行 | 移植 + 新写 |

### 9.2 输出（F1、H5）
- **outbox 是唯一的发布入口**，生产者有两个，各管一段：
  - 宿主（pih-host 或启动器的控制扩展）在 run 开始和结束时，向会话 JSONL 追加 `pih.run` 自定义 entry：run ID、起始 entry、最终 entry、结局（成功、截断、错误、取消、崩溃）。这是写进会话文件的持久边界，pi 不会把它放进模型上下文。
  - mirror 读取器负责正文和顺序。
- **一个事务**内提交：读取游标、全部分片、附件、通知意图。
- **final 选择规则**（按结局分别定义）：
  - 成功：`pih.run` 结束 entry 指向的最终 assistant entry；
  - 截断、错误、取消：沿用 cxp 对应的失败或中断文案；
  - 宿主崩溃（没有结束 entry）：按 cxp "中断恢复"处理；
  - 没有 `pih.run` 的历史会话或不受控 pi：以"下一条用户消息之前的最后一条 `stop` 消息"作为候选，只用于追平。
- final 暂存与释放沿用 cxp 机制（`teams-message-integrity.md`），保证 final 排在它之前的进度后面。
- **追平**：从检查点追到"开始追平时记下的文件末尾"，这一段静默；之后为实时。追平时的内容选择以 v0.1.24 为准（已批准，PLAN Q3）。

### 9.3 输入（F1）
- 准入队列状态：`received → requested → accepted(started|queued|handled) → delivered(user entry 已落盘) → settled`，外加 `unknown`、`cancelled`、`failed`。
- **pih-host**：
  - 受理结果同步拿到；
  - pih-host 内部按 FIFO 记录"已受理、尚未进入 JSONL"的输入；
  - 用户消息落盘后，下一个事件时读取叶节点 entry ID，写 `pih.input {inputId, entryId}`，并回报 pihd。
- **启动器**：
  - `sendUserMessage` 没有返回结果；
  - 控制扩展在 `input` 事件里按 FIFO 认领"来源是本扩展"的输入；
  - 落盘后同样写 `pih.input`。
- **崩溃后对账**：只有 `pih.input` entry 才能证明送达；没有就是 `unknown`。`unknown` 输入不重发，在 Teams 上给出一次说明和 `helper retry` 入口（沿用 cxp 文案）。正文 hash 只作为诊断信息，不作为送达证明。
- **steer / queue / cancel**：
  - 普通消息：运行中 steer，空闲时 prompt；
  - `helper queue`：留在 pih 队列里，等 settle 后再送；
  - 取消：未送达的输入按 ID 取消；运行中的 cancel 先校验目标 run ID，再调用 `abort()`，pi 队列里其他人的输入保留（启动器例外，见 §7.4）。
- **模型（R3）**：直接调用 `setModel` / `setThinkingLevel`，核对返回值和实际生效的级别后再写业务库。
- **思考级别（R2）**：
  - 预校验：只接受当前模型实际可用的级别；
  - 换模型导致级别失效时：按"相对旧有效级别最近"的规则选择。pi 自己是先向上找再向下找，可能跳过更近的低档，所以 pih 先算好再显式设置，并在回复里写明调整结果；
  - 服务端拒绝某个级别时：写入 `unsupported_levels`，绑定模型和包版本。
- **重连（H3）**：
  - pih-host 收到 `auto_retry_start` 时按 cxp 规则发 `Pi is reconnecting`，最多每 5 分钟一次；
  - 重试耗尽后只发 "continue" 续上，退避状态存在该 input 自己的行里；任务从未开始时才重发原 prompt。

### 9.4 fork / new（Teams）
- **Teams 的 `fork`**：
  1. 在业务库里固定父会话的"最后完成 run"边界；
  2. 用 `SessionManager` 的 fork 接口在一个独立的 pih-host 里生成子会话，父会话的运行不受影响；
  3. 导入子历史，提交绑定；
  4. 最后才发链接。

  导入中途崩溃时可以从业务库记录的步骤续上。
- **TUI 里的 `/fork`、`/new`**：保留 pi 的原生语义（替换当前界面）；会话写权随切换转移（§6.3）。

---

## 10. 会话读取与历史目录

- **物理文件与逻辑会话分开**：文件身份 = 设备号 + inode（Windows 用 file ID）+ 会话头里的会话 ID；逻辑会话 = 会话 ID。投递键 = (逻辑会话, entry ID, binding)，所以 fork 复制过来的 entry ID 不会冲突。
- **增量读取**：按字节偏移读，只在完整换行处推进；单行上限 64 MiB；超大行先流式定位关键字段，找不到就记为不可分类，不阻塞后续。
- **异常处理**：同 inode 重写、截断、旧叶节点丢失时，按 entry ID 分段重新对齐（移植 cxp reader 与 mirror 的分段恢复机制）。
- **发现**：
  - 目录 mtime 只用于发现新文件；
  - 已知的活跃文件直接按 stat 跟踪；
  - 冷文件由有预算的后台巡检兜底，保证不漏更新，也不会无限追赶。
- **分支**：在 TUI 里切换 `/tree` 只改内存中的叶节点。mirror 以 `pih.run` 和落盘的新 entry 为准，切到新分支后在新分支上产生的内容按顺序补发。
- **历史目录（`cache.sqlite`）**：
  - 第一帧读缓存，后台增量刷新，选中项保持不变；
  - 预览按需读取，LRU 6 个、24 MiB，切换时取消未完成的读取；
  - 状态标记来自 owner 的状态快照，每秒最多刷新一次。

---

## 11. Channel 层
- 移植 cxp 的接口、Caps 与错误分类，并补齐：身份模型、能否编辑用户消息、收消息模型、线程拓扑、通知原语、尺寸单位、owner 绑定。
- 三种收消息模型都调用同一个准入接口；准入是一个不做网络 I/O 的事务。
- 建线程：本地 intent 按 key 去重；对外的建 chat 请求不可重试（沿用 cxp），结果未知时停下等待处理。
- 产品专属的命名空间：marker 前缀、registry 和 inbox 的 chat key、机器卡片都带 `pih` 前缀，避免与同账号下的 cxp 互认。owner/peer 权限与自回声熔断（3 条/60 s）原样移植。
- 文案（`core/catalog`）与渲染分离；Teams 渲染器移植，由冻结的 golden 锁死。
- 防止和 Teams 绑死：机器人风格假 channel、channel 合同测试、import 检查。

---

## 12. provider 包（R1、R2）
- **包清单**（JSON，外部不可变输入，带 schema 校验）：端点、API 类型、密钥声明（获取提示、可选导入来源）、模型或目录（带 sha256）、每个模型的 `thinkingLevelMap`/`compat`/请求头/上下文长度/价格、需要直连的 host、推荐子集与默认值、验证探针。
- **授权绑定**：添加包时，用户确认的是精确的 scheme+host+port 集合，这是唯一一次确认。之后：
  - 验证探针只连这些地址，禁止重定向；
  - `models.json` 里写 `apiKey: "!pih secret get <名字> --for <provider>"`。pih 返回 key 之前，先核对该 provider 当前的 `baseUrl` 仍在授权集合内，从而把"带凭据的实际推理请求"也约束在授权范围；
  - 包同步时如果新增了地址，不自动继承授权，需要用户重新确认一次。
- **写 `models.json`**：
  - 持互斥锁，重新读取文件；
  - 按字段归属做三方合并：pih 拥有的字段、用户改过的字段、上次应用的摘要；冲突时保留用户的内容并提示；
  - 先写临时文件再原子替换；
  - 文件与 `config.sqlite` 的记账用"先记意图、后写文件、再确认"的可恢复步骤；
  - 处理同 ID 冲突、两个包争用同一 provider、同步删除。
- **代理**：pih 按包声明设置 `NO_PROXY`，使需要直连的 host 不走代理。粒度是 host（同一个 host 不能既走代理又直连），这一点写在包规范里。
- **刷新**：包同步后，正在运行的 pih-host 会被通知刷新模型注册表；运行中的会话保留当前模型，核对它仍然可用。
- 公开仓库只含通用机制和一个测试用的假包。

---

## 13. ASR、公式、资产
- **统一资产管理器**：固定 URL、镜像、sha256、内容寻址目录、原子发布与回滚、NFS 上每个写者独立的 partial 文件、走代理下载、稳定的失败类别、回收无人使用的旧版本。
- **ASR**（移植 cxp）：
  - 资产在 pi-helper 仓库重新发布：移植 `llama-asr-assets` 工作流，六平台，新构建用新的 asset_rev；
  - llama-server 常驻 127.0.0.1，随机 key，空闲 30 分钟卸载，最多 4 线程；
  - 用户体验照搬：首次准备只提示一次，这条输入标为"附件未就绪"，转写 PATCH 到原语音消息下；
  - 夜间从已发布资产下载、转写真实音频（六平台）；
  - Windows 缺 VC++ 运行库的问题在 P1 验证。
- **公式**（移植 cxp）：`pih-math` 用 pih 管理的 Node 运行，依赖作为固定哈希资产安装；常驻批量渲染，有超时，空闲退出；结果按 TeX hash 缓存在 `cache.sqlite`（有上限）；字体按需下载并检查 cmap；失败时显示 TeX；绝不阻塞答案。

---

## 14. 安装、升级、代理、服务

### 14.1 安装与路径（B2、B3）
- **Node**：系统 Node 低于 22.19 时，安装 pih 管理的私有 Node（固定哈希资产）。
- **pi**：用 npm 安装到 pih 的**按版本分目录**的私有前缀 `…/pi/versions/<版本>/`（`--ignore-scripts`），再切换 `current` 指针。正在运行的进程继续用自己启动时的目录；没有进程使用的旧目录才回收。这样可以避免"连续升级后旧窗口延迟加载文件失败"。
- **PATH**：PATH 上的 `pi` 是 pih 的启动器，用绝对路径加载 `current` 下的 pi 包。不改动用户另外安装的 pi。
- **`--upgrade-pi-path <绝对路径>`**：升级用户指定的那一份外部 pi。
- **桥接包**：`pih-bridge` 用一个稳定的包声明全局安装一次；pih 升级时就地更新其内容，不改变包身份，避免出现两份。

### 14.2 pi 升级（R7）
- pi 自己的更新检查保持开启。pi 的 `selfUpdateCommand` 设为 pih 的升级命令。
- 所有入口最终执行同一个动作：终端里的 `pi update`、pi 里的 `/update`（控制扩展注册）、`pih --upgrade-pi`、Teams `pi update now`。动作内容：安装新版本目录 → 切换 `current`。
- 由 pih 发起时，先停止接收新的输入、等托管会话 drain 完再切换；正在打开的窗口继续用旧版本。
- 连续两次升级、升级失败回滚都要验收。

### 14.3 代理
- 移植 cxp 代理栈。代理的选择在第一个下载之前完成（首次运行流程的第一步）。
- pih-host、启动器、资产下载、npm、浏览器登录都使用同一套代理设置；`NO_PROXY` 包含 loopback 和 pih socket。
- 代理不健康时，受影响的宿主进程被终止，宁可失败也不直连。

### 14.4 服务
移植 cxp：systemd --user / local-supervisor / launchd / Windows 计划任务 / WSL（计划任务 → 告知后 UAC → Startup 回退）。每个平台只有一个重启权威。

### 14.5 pih 自更新
移植 cxp 的不可变版本目录、原子切换、失败回滚、p0/p1/p2、TUI 静默更新和 Teams `helper update now|prerelease`。去掉全部历史迁移桥。

---

## 15. 可观测性
- **状态快照**：每个 loop 最后完成工作的时间；各队列最老一项的创建时间（年龄在读取时计算，所以没有变化时快照不需要重写）；宿主数量、RSS、槽位；lease；channel 闸门；宿主与 pi API 的兼容状态。只在内容变化时写入，并限频。
- **日志**：关键状态转换必须记录；重复错误按（loop，错误类别）限流；不记录正文、chat ID、token。
- 不退出进程的 goroutine dump 入口：触发文件，Windows 也适用。

---

## 附录 A：架构 review v1（24 条）的处理

| # | 问题 | 本版处理 |
|---|---|---|
| 1 | 写权取得太晚 | 原则 9；§6.3 在打开 SessionManager 之前取得 |
| 2 | 跨主机单写、只读跟随 | §6.3 跨主机不自动接管；§6.4 只读跟随 |
| 3 | 输入送达无法证明 | §9.3 状态细分 + `pih.input`；对不上就保持 unknown |
| 4 | abort 清空他人队列 | §7.1 pih-host 直接调用 `AgentSession.abort()`；启动器的例外列入 PLAN §6 |
| 5 | final 缺少完成证据 | §9.2 `pih.run` 边界 + 按结局分别定义 + 移植暂存与释放 |
| 6 | fork 改变父会话 | §9.4 独立宿主生成子会话 |
| 7 | CLI 开库违反所有权 | §6.4 快照 + 共享请求队列；§8.1 写者表 |
| 8 | 扩展收不到重试事件 | §7.1 pih-host 订阅 `AgentSession` 事件；启动器例外列入 PLAN §6 |
| 9 | resize 不保证完整首帧 | §7.2 虚拟终端 + 强制整屏渲染；托管会话固定 fullscreen |
| 10 | 终端查询应答 | §7.1 每次查询一个应答方，只覆盖实测发出的查询 |
| 11 | 空闲回收丢状态、上限无硬边界 | §7.6 同一把锁、预留槽位、草稿保存、回收条件 |
| 12 | 历史发现漏更新 | §10 活跃文件直接跟踪 + 有预算的巡检 + 分段恢复 |
| 13 | 问题两端仲裁 | §7.3 原子认领 + 敏感题规则 |
| 14 | 信任顺序 | §7.5 |
| 15 | 安装与更新目标 | §14.1、§14.2 |
| 16 | provider 包覆盖用户配置 | §12 三方合并、授权绑定、可恢复步骤 |
| 17 | 模型配置生效语义 | §9.3、§12 刷新与核对 |
| 18 | 发送、重试、身份边界 | 原则 5、§8.2 原样移植 outbox、§11 命名空间 |
| 19 | 差分基准冲突与 golden 数量 | §9.2 追平冲突列入 PLAN §6；golden 按路径和哈希冻结（162 + 11，见 PLAN） |
| 20 | 命令与首次运行只写了总括 | PLAN P0 的逐项映射 |
| 21 | TUI 与文案缺验收 | PLAN §4 验收矩阵 |
| 22 | 桥接包安装与升级 | §14.1 稳定包身份；握手失败时进入 F7 的可见等待 |
| 23 | 规模门槛不可执行 | PLAN §3 可执行预算 |
| 24 | P1/P4 缺决定性门槛 | PLAN P1 探针的通过标准；P4 的环境矩阵 |
