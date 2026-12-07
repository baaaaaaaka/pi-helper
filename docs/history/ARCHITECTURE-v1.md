# pih 代码架构与后端设计 v1

依据：`UX-DIFF.md`（逐条审批完成，2026-12-07）、`PLAN.md`（需求基线 §1、规模预算 §2）。
本文取代 `PLAN.md` 的 §3、§4、§7，其余章节继续有效。
UX 合同以 `UX-DIFF.md` 为准；本文只决定"怎么实现"，不改变任何用户可见行为。

---

## 0. 审批结论汇总（实现以此为准）

| 主题 | 结论 |
|---|---|
| 名称 | `pih`，兼容名 `pi-helper` |
| 文案 | 只把指代 agent 的 Codex 换成 Pi；control chat `🏠 Pi Control - <机器>`；前缀 `cx`/`codex` 改 `pi`；群聊 `@codex` 改 `@pi`；其余逐字照搬 cxp v0.1.24 |
| 安装 | 一行安装；缺 pi 就装（不考虑老 glibc）；`pi` 指向 pih 安装的那份；首次运行：代理 → 登录或 provider 包 → 默认模型 → 推荐配置（v1 为空） |
| provider | provider 包（R1）、思考级别按模型映射（R2）；内网细节不进公开仓库 |
| 模型切换 | 直接用 pi 自带的 `setModel` / `setThinkingLevel`（R3），不加额外机制 |
| pi 升级 | 让 pi 自己检查和执行更新（R7）；`pih --upgrade-pi` 和 Teams `pi update now` 都调用 `pi update`；pih 不做额外的版本验证门槛 |
| 信任/审批 | 默认信任，不弹确认；没有审批；没有沙箱 |
| 共用会话 | pty 托管交互式 pi + 终端接入；空闲回收（R4）；彩色标记（R5）；画面完整性要充分测试（R8） |
| Teams | 消息选取与格式逐字照搬；首次启动选默认模型（R6）；goal 预留（R9） |
| channel | v1 只有 Teams；架构为 Telegram/Slack 留口子，并用"机器人风格"假 channel 从第一天验证 |
| 共存 | 与 cxp 完全独立；不导入 cxp 的 chat；跨机器委派只在 pih 之间 |

---

## 1. 设计原则（全部来自 cxp 的教训，实现与评审都要对照）

1. **一份真相**：业务状态只在一个 SQLite 库里，类型化列，没有 JSON 列，没有 trigger；会话内容的真相是 pi 自己的 JSONL。
2. **事务里不做 I/O**：事务内不访问网络、不碰 pi 进程、不读写会话文件；外部动作都在事务提交之后执行。
3. **每个状态都有出口**：要么走到终态，要么有明确的下次执行时间，要么标记"需要人处理"并通知。
4. **结果未知的外部写入绝不盲目重放**（Graph POST、交给 pi 的输入）；只做对账。
5. **一种重试权威**：所有延迟工作都放在一张 `tasks` 表里，按 `due_at` 执行；不写进程内的 sleep 重试，也不靠重启进程来重试。
6. **健康等于进度**：记录每个 loop 最后完成工作的时间、每个队列最老一项的年龄，而不是只看进程是否活着。
7. **工作量与新增量成正比**：热路径没有全表扫描、没有全量加载；未变化输入零写入。
8. **启动最小化**：启动只做正确性必需的步骤；可选工作进入 loop，失败不阻止启动。
9. **错误策略显式**：每个 loop 都声明错误类别对应的处理（致命 / 降级 / 只影响该对象 / 限流日志）。
10. **核心不认识具体 channel、具体 provider**：差异只通过能力声明（Caps）和数据表达。
11. **移植而不重写**：cxp 里已经验证过的部分连同测试一起搬，改动只发生在 Codex 换成 pi 的边界。
12. **时间、随机数、主机名都可注入**；测试接缝只有一个，而且不改变任何决策。

---

## 2. 技术选型

| 部分 | 选择 | 理由 |
|---|---|---|
| pih 主体（CLI + daemon + TUI） | Go，`CGO_ENABLED=0`，单个静态二进制 | 可直接移植 cxp 的 Teams 适配器与渲染器、lease、代理栈、ASR、服务管理、fake Graph、165 份 golden 及测试；单二进制部署稳定 |
| SQLite | `modernc.org/sqlite`（与 cxp 相同） | 纯 Go，跨平台 |
| 终端 UI | `tcell`（与 cxp 相同） | 移植 cxp 的历史 TUI |
| pty | Unix 用 `creack/pty`；Windows 用 ConPTY | |
| 桥接扩展 | TypeScript pi 包 `pih-bridge` | 只能跑在 pi 进程里 |
| 公式渲染 worker | Node 脚本（移植 cxp `mathjs/renderer.mjs`：MathJax + resvg） | 复用 pi 本来就需要的 Node |
| ASR | llama-server + ffmpeg 子进程（移植 cxp `internal/asr`） | |

---

## 3. 进程模型

```
                    ┌──────────── OS 服务管理器（systemd --user / launchd / 计划任务 / local-supervisor）
                    │  唯一的重启权威
                    ▼
              pihd（pih daemon run）── 每个状态域一个活动进程，其他主机/进程待机（lease）
     ┌──────────────┼──────────────────┬───────────────────┬──────────────┐
     ▼              ▼                  ▼                   ▼              ▼
 Teams 适配器    会话宿主            ASR worker          公式 worker     代理栈
 (Graph HTTP)   (pty × N)          (llama-server)      (node，空闲退出) (ssh -D + HTTP CONNECT)
                   │
                   ▼
            pi 交互进程 ×N ── 每个进程里都有 pih-bridge 扩展 ──┐
                                                            │ 本地 socket
 pih CLI / pih TUI / pih open（终端接入）────────────────────┤
 用户自己运行的 pi（同样加载 pih-bridge）─────────────────────┘
```

- **pih CLI**：短命令。查询读 daemon 写出的状态快照；控制类命令通过本地 socket 发给 daemon；daemon 没在运行时只读打开数据库（带超时）。
- **pihd**：持有业务库、channel 适配器、会话宿主和全部 worker。只有 lease 持有者打开业务库（§5）。
- **会话宿主**：每个"正在干活或有终端接入"的会话对应一个交互式 pi 进程，运行在 pihd 持有的 pty 里，属于独立的进程组（Unix）或 Job Object（Windows），整组可回收（§7）。
- **pih-bridge**：pi 进程里的扩展，是 pihd 控制 pi 的唯一通道（§8）。
- **用户自己运行的 pi**：这个 pi 进程本身就是该会话的宿主；pih-bridge 让它和 pihd 协作。
- **本地 socket**：放在主机本地的运行目录（`$XDG_RUNTIME_DIR/pih/`，没有时用 `/tmp/pih-<uid>/`，目录权限 0700；Windows 用命名管道）。连接时校验同一用户，并检查 0600 能力 token 文件。

---

## 4. 代码目录

```
cmd/pih/                     入口；argv[0] 为 pi-helper 时同样工作
internal/
  app/                       进程角色装配（cli / daemon / attach client）
  cli/                       cobra 命令（只做参数解析和调用，不含业务逻辑）
  core/
    store/                   业务库（单写连接、owner fence、schema 迁移）
    lease/                   所有权 lease（移植 cxp core/lease，含共享 NFS home 接管）
    engine/                  固定的一组 loop（§9）
    commands/                命令语法表与解析（channel 无关，移植 cxp cmdtable/parse）
    catalog/                 消息目录：消息 ID + 参数 → RichDoc（文案逐字取自 cxp，只换 Codex→Pi）
    domain/                  领域类型（Thread、Input、Run、Delivery…）
  channel/                   Channel 接口、Caps、错误分类、准入接口
    channeltest/             机器人风格的内存假 channel + channel 合同测试套件
    teams/                   Graph 适配器 + Teams 渲染器（移植）+ 公式图片 + Workflow 卡片
  agent/
    host/                    pty 宿主：启动、回收、上限、终端模式跟踪、接入代理
    bridge/                  与 pih-bridge 的协议（服务端）
    session/                 JSONL 增量读取、会话身份、对账
  history/                   会话目录索引（缓存库）
  tui/                       pih 历史 TUI
  proxy/                     代理栈（移植 cxp localproxy/stack/ssh/manager/proxysupervisor）
  assets/                    统一资产管理器（固定哈希、镜像、内容寻址、原子发布、GC）
  asr/                       语音识别（移植）
  math/                      公式 worker 客户端、字体覆盖检查（移植）
  provider/                  provider 包：拉取、校验、密钥、models.json 写入、探测
  secrets/                   密钥存储
  config/                    用户配置库
  service/                   各平台服务安装与诊断（移植）
  update/                    pih 自更新（移植并简化）；pi 升级调用
  skills/                    skill 订阅（移植）
  setup/                     首次运行流程、推荐配置包入口（R10，v1 为空）
  delegate/                  跨机器委派（移植，后续切片）
  goal/                      预留，v1 只有命令占位（R9）
  testseam/                  唯一测试接缝 PIH_TEST_ONLY_SEAM
packages/
  pih-bridge/                TS pi 扩展
  pih-math/                  公式渲染 worker（node）
e2e/
  harness/  fakegraph/  fakemodel/  vtclient/  scenarios/  catalog/  goldens/
```

依赖方向（由测试强制）：`core/*` 只依赖 `channel` 接口、`agent` 接口和 `domain`，不得 import `channel/teams`、`provider`、具体平台代码。

---

## 5. 所有权与共享 home

直接移植 cxp `internal/core/lease`，规则不变：
- lease 文件在业务库旁边，由固定大小的 slot 组成。每个 generation 的写权 = `link(2)` 硬链接，由 NFS 服务端仲裁；不依赖 flock、rename 覆盖或"文件不存在"判断。
- 待机方用自己的单调时钟判断 owner 是否停止心跳，不需要跨主机时钟同步。心跳单独一个 goroutine。
- 只有 lease 持有者打开 SQLite。跨主机接管或接管停滞的 owner 时，把前任的库和 WAL 复制成以新 generation 命名的新文件，不复制 `-shm`。
- 每次业务写事务前、每次 Graph 写请求前复核 lease；被取代就关库退出。
- 不抢占活着的 owner；批处理节点延后 60 s 再接管；同主机重复进程：前台运行就退出，服务模式就待机。
- 停用开关 `DISABLED`：先打开目录再检查文件。
- NFS 上 `synchronous=FULL`。

**会话写者 lease（pih 新增，复用同一个 lease 库）**：每个会话一个，放在 `<状态目录>/sessions/<会话 ID>.lease`。pih-bridge 在 pi 第一次写会话文件前取得（§8.3）。这样同一主机、跨主机的 pi 都保证单写者。

---

## 6. 存储

### 6.1 文件
| 文件 | 内容 | 位置 |
|---|---|---|
| `core.sqlite` | 全部业务状态（§6.2） | 状态目录（可能在共享 NFS 上） |
| `config.sqlite` | 代理 profile、全局设置、provider 包订阅、skills 订阅 | 配置目录 |
| `secrets` | provider key、Graph token。系统 keychain 可用时用 keychain，否则用 0600 的 SQLite 文件 | 配置目录 |
| `cache.sqlite` | 会话目录索引、预览缓存，可以随时删除重建 | 缓存目录（主机本地） |
| `status` | daemon 定期写出的小快照，供 CLI 免开库读取 | 状态目录 |

资产目录（ASR、公式、字体）用内容寻址的不可变目录，清单是固定格式的文本文件（`sha256  size  path`），写完就不再修改。

### 6.2 业务表（类型化列；业务行永不删除）
- `meta`、`owner`（generation）。
- `accounts`：channel、账号身份、能力快照。
- `threads`：一个 work 会话。编号 `sNNN`，状态 creating/active/parked/closed/held，park 策略，模型与思考级别的会话级设置，goal 预留列（R9，v1 恒为空）。
- `bindings`：thread ↔ channel 线程（外部 ID 是不透明字符串），每个 channel 最多一条。
- `sessions`：thread ↔ pi 会话（会话 ID、文件身份、cwd）。
- `inbound`：`(binding, 外部消息 ID)` 唯一；作者类型 owner/peer/bot/system；状态。
- `inputs`：准入队列。类型 prompt/steer/queue/answer/command；状态 received → handed → started → settled，或 unknown/cancelled/failed；附件就绪情况。
- `runs`：每次 pi 执行。起止 entry ID、结果、中断证据。
- `outbox`、`outbox_parts`、`outbox_files`：每个 binding 内的序号；类型（ack/progress/final/mirror/notice/title/control）；状态 queued/sending/sent/unknown/failed；尝试 token；正文 hash；通知意图；`append_to`（编辑原消息）。
- `mirror_cursors`：会话文件身份、已提交字节偏移、最后 entry ID、叶节点。
- `questions`、`question_options`。
- `notifications`（Workflow 卡片 / @mention 意图）。
- `gates`：限流闸，按作用域。
- `tasks`：唯一的延迟工作表：`kind`、`key`（唯一）、`due_at`、`attempts`、`last_error`。
- `dashboard_views`（编号导航，10 分钟有效）。
- `registry`（跨机器委派，后续切片）。

索引原则：每个热查询都有专用的部分索引（例如 `WHERE state IN ('queued','sending')`）；计数类查询只读索引，不读正文。

---

## 7. 会话宿主（pty 托管的交互式 pi）

### 7.1 生命周期
- **启动**：需要时启动。触发条件：Teams 输入要送达、用户接入、恢复中断的任务。命令行 `pi --session <文件>`，环境变量包括 pih 代理变量、`PIH_BRIDGE_SOCKET`；终端尺寸默认 120×40。
- **回收（R4）**：没有终端接入、pi 空闲（已 settle，没有待送的输入、没有未答问题）满 5 分钟后，通过 bridge 请求 pi 正常退出（`ctx.shutdown()`）；超时则结束整个进程组。
- **上限**：最多同时运行的 pi 数量 = min(配置值, 可用内存 ÷ 实测单进程 RSS × 0.5)。超过时先回收最久没用的空闲进程；正在干活的永远不回收；新的输入排队，并显示一条排队提示（沿用 cxp 文案）。
- **崩溃**：进程异常退出时，执行中的 run 按 cxp 的"中断恢复"规则处理：同一会话续上，并发一条中断提示。

### 7.2 终端接入（R8 的核心）
- `pih open <会话>` 或在 TUI 里按 Enter：客户端通过本地 socket 连到 pihd，双向转发字节流。
- **空闲时接入**：pihd 用接入终端的环境变量（`TERM`、`COLORTERM`、尺寸等）重新启动这个 pi，pi 从会话文件恢复，按真实终端初始化。用户只看到"正在启动 Pi…"，随后是 pi 的正常界面。
- **运行中接入**：直接接到现有 pi。
- **终端模式跟踪器**：pihd 解析 pi 的输出，只跟踪一小组模式，不做完整终端模拟：
  - 全屏（1049）、鼠标（1000/1002/1003/1006）、括号粘贴（2004）、焦点事件（1004）、光标可见（25）、同步输出（2026）；
  - kitty 键盘协议（`CSI > n u` 压栈、`CSI < u` 出栈）、modifyOtherKeys、光标形状；
  - 窗口标题、OSC 133 等无害序列原样转发。
- **接入顺序**：
  1. 进入全屏；
  2. 重放当前模式；
  3. 把 pty 尺寸设为客户端尺寸；若尺寸相同，先改一列再改回，强制 pi 整屏重绘；
  4. pi 画出第一帧后再撤掉"正在接入…"提示。
- **断开**：
  1. 按跟踪表逆序复位所有模式（退出全屏、关鼠标、关括号粘贴、弹出键盘协议、显示光标）；
  2. 恢复客户端终端原状；
  3. pi 继续在 pty 里跑。
- **终端应答**：客户端终端对查询的应答（DA、OSC 10/11、XTVERSION 等）原样转给 pi。没有客户端时，pihd 用一组固定的保守应答代答，保证 pi 不卡在等待上。
- **其余输入**：pih-bridge 注册一个"断开"快捷键，调用 pihd 断开当前客户端。第二个客户端接入时，前一个收到"已在别处接入"的提示后断开（F2）。
- **窗口尺寸**：客户端尺寸变化时同步给 pty。
- **pi 退出**：用户输入 `/quit` 或 pi 崩溃时，客户端恢复终端并回到 pih TUI（若是从 TUI 进入的）。

### 7.3 输出与 CPU
- 没有客户端时，pihd 持续读走 pty 输出（只更新模式跟踪器，不保存画面），所以 pi 不会被阻塞。
- 预算：没有客户端时，单个会话流式输出期间 pi 的渲染 CPU 计入 §2 的门槛。P1 实测；超标时的缓解：没有客户端时把 pty 设成极小尺寸（如 20×5），减少每帧渲染量。

---

## 8. pih-bridge 扩展

### 8.1 安装与加载
- pih 把 `packages/pih-bridge` 随自身版本发布，安装为 pi 的全局包（本地路径形式，指向 pih 当前版本目录）。pih 升级时切换路径。
- 只使用 pi 文档化的扩展 API，并做能力探测。缺少某个 API 时向 pihd 报告"降级"，pihd 在状态里显示。

### 8.2 协议
- 连接 `PIH_BRIDGE_SOCKET`（没有这个环境变量时用默认路径）。用户自己运行的 pi 也会连上。连不上时 bridge 不报错，pi 照常使用（相当于未受管）。
- 帧格式：长度前缀 + JSON。带协议版本号和请求 ID。
- **bridge → pihd**：
  - `hello`：会话 ID、文件、cwd、pid、模式、pi 版本、扩展能力；
  - 事件：`agent_start`、`turn_end`、`message_end`（只带 entry ID 和类型，不带正文）、`agent_settled`、`ui_prompt_start/end`、`model_select`、`thinking_level_select`、`session_info_changed`、`auto_retry_start/end`；
  - lease 结果；提问工具的调用。
- **pihd → bridge**：
  - `deliver`：输入 ID、文本、图片、`deliverAs`；
  - `abort`、`set_model`、`set_thinking`、`set_name`、`fork`/`new`（经扩展自注册的隐藏命令拿到 command context）；
  - `answer`（问题答案）、`status_line`（显示升级提示等）、`detach_client`、`shutdown`。
- 事件只用于低延迟唤醒；正确性以 JSONL 为准（§10）。

### 8.3 关键行为
- **写者 lease**：在 `session_start` 时尝试取得会话写者 lease。
  - 取不到（另一个 pi 正在写这个会话）：如果持有者是 pihd 的宿主，bridge 让当前 pi 退出，并在终端打印一行，同时启动 `pih open <会话>` 接管终端（E7 的"转接"）。P1 验证"退出后由子进程接管终端"的细节；不行就退化为一行提示加命令，但无论如何都不会出现第二个写者。
  - 未受管的 pi（没有 bridge）无法被约束，pihd 检测到会话文件有未知写者在增长时，进入只读镜像（F7）。
- **输入送达**：
  1. 先 `pi.appendEntry("pih.input", {id})`；
  2. 再 `pi.sendUserMessage(text, {deliverAs})`；
  3. 回报结果。

  崩溃后对账：JSONL 里出现 `pih.input` entry，且其后出现正文 hash 一致的用户消息，才算已送达；否则为结果未知，不重发（§9.3）。
- **信任**：处理 `project_trust` 事件。有已保存的决定就沿用；没有就返回"信任"。用户拒绝过的目录保持拒绝。
- **提问工具** `ask_user`：参数包括问题、选项、是否阻塞、是否敏感。同时在 TUI（`ctx.ui.select/input`）和 pihd 发起提问，先回答的一方生效，另一方被取消并显示"已回答"。非阻塞问题立即返回，答案以后作为 followUp 送达。
- **升级提示**：pi 自己的版本检查保持开启（R7）。bridge 只额外注册 `/update` 命令，调用 `pi update` 的同一路径，不另起提示。
- **goal**：不注册任何 goal 相关的东西，只在代码里注明预留位置（R9）。

---

## 9. 引擎（固定的一组 loop）

所有 loop 都由"创建工作的事务"唤醒，外加一个 `tasks` 调度器；不为每个会话、每个 chat 开 goroutine 或计时器。

| loop | 职责 | 移植来源 |
|---|---|---|
| receiver | 按 channel 能力收消息：活动扫描 + 冷热分层（Teams）；更新流（Telegram）；推送（Slack） | cxp receive/activity/pace |
| admission | 单事务：去重、分类（命令/输入/系统/回声）、写 inbound 和 input、生成 ACK 等 outbox | cxp receive/envelope |
| commands | 每个 thread 内按序执行；紧急的 cancel 走独立通道 | cxp cmdtable/commands |
| dispatcher | 把输入交给会话宿主（必要时先启动 pi） | 新写（替代 cxp runner） |
| host | pty 进程启动、回收、上限、接入 | 新写 |
| mirror | 增量读 JSONL → progress/final/mirror 消息；唯一的输出发布者 | cxp mirror 思路，读取器新写 |
| sender | 每个 chat 内 FIFO；账号级节流；进度合并；分片；编辑原消息 | cxp sender/outbound |
| resolver | 结果未知的发送低频回读对账 | cxp sender 对账逻辑 |
| notifier | 每个 final 一次：有 Workflow 卡片就发卡片，否则 @mention，并标为未读 | cxp notify |
| media | 附件下载、ASR、公式渲染调度 | cxp files/voice |
| maintenance | park、标题、问题清理、缓存与临时文件 GC、健康快照 | cxp maint |
| updater | pih 自更新检查（p0/p1/p2）、`pi update` 的 drain 与执行 | cxp upgrade |

### 9.1 输入语义
- **普通消息**：会话在运行就 steer（`deliverAs: "steer"`），空闲就作为 prompt 送入。
- **`helper queue`**：留在 pih 自己的队列里，等会话 settle 后再作为新 prompt 送入。不使用 pi 的 followUp 队列，这样取消可以精确到每一条。
- **取消**：取消运行中的任务用 `abort`；取消排队的直接从 pih 队列删除。不清空 pi 的队列。
- **模型 / 思考级别**：直接调用 `setModel` / `setThinkingLevel`（R3），会话级设置同时写入 `threads`。从 pi 的下一次请求开始生效。
- **思考级别校验（R2）**：
  - 可用级别以 pi 对该模型的可用列表为准；
  - `effort set` 设置不可用的级别时拒绝，并列出可选项；
  - 换模型导致当前级别不可用时，按 pi 的规则调到最接近的可用级别，回复里写明调整结果；
  - 服务端拒绝某个级别时，把它记入"该模型已知不支持"表，并提示更新对应的 provider 包。
- **容量与重连（H3）**：
  - pi 自动重试时（`auto_retry_start`），按 cxp 规则发 `Pi is reconnecting`，最多每 5 分钟一次；
  - pi 放弃后，只发 "continue" 续上，由 `tasks` 退避调度；任务从未开始时才重发原 prompt。

### 9.2 输出语义
- mirror 是唯一的输出发布者。无论任务由 Teams 发起还是由 TUI 发起，都从 JSONL 产出消息，避免两个来源各发一次 final。
- **final 判定**：一次 run 的最后一条 assistant 消息（`stopReason=stop` 且没有工具调用），并且满足以下任一条件：
  - 收到 bridge 的 `agent_settled`；
  - pi 进程已退出；
  - 会话文件安静超过阈值，且 pi 报告空闲。
- **追平**：从检查点追到最新，追平期间静默（只发 prompt 和 final，不 @、不发卡片），追到文件末尾后恢复正常（照搬 cxp 裁定）。
- **顺序**：final 排在它之前的进度后面；结果未知的发送不挡住后面的消息。

### 9.3 外部副作用的分类
| 动作 | 类别 | 处理 |
|---|---|---|
| Graph GET、编辑消息、改标题 | 幂等 | 可以重试 |
| Graph 发消息 | 不幂等，可对账 | 隐藏 marker；marker 不可信时按"作者 + 时间窗 + 正文 hash"匹配；结果未知时保持未知、低频回读，不重发 |
| Graph 建 chat | 不幂等，不可对账 | 先持久化 intent，禁止自动重定向和重试；结果未知时停下，等人处理 |
| 交给 pi 的输入 | 不幂等，可对账 | 按 `pih.input` entry 对账；结果未知时不重发 |
| 执行 `pi update` | 幂等 | 先 drain，再执行，最后校验版本 |

---

## 10. 会话读取与历史目录

### 10.1 JSONL 增量读取（mirror 和历史共用）
- **会话文件身份**：设备号 + inode（Windows 用 file ID）+ 会话头里的会话 ID。
- 按字节偏移增量读，只在完整的换行处推进；单行最大 64 MiB，超过的行只做有界分类（读取 type、id、role 等前缀字段），不整行解码。
- 去重键 = (会话 ID, entry ID)。
- **文件被替换、截断或迁移格式时**（身份变化或尺寸变小）：按 entry ID 重新对齐，只扫描到上次的叶节点为止，不重发已发过的内容。
- **分支**：镜像沿当前叶节点所在的分支；切换分支时，新分支上未发过的 entry 按顺序补发，branch_summary 作为一条普通通知发出。具体文案在消息目录里定义。

### 10.2 历史目录（`cache.sqlite`）
- 每个会话一行：文件身份、路径、cwd、会话名、第一条用户消息摘要、最后活动时间、entry 数、大小、mtime、父会话。按 cwd 和最后活动时间建索引。
- **刷新**：
  - 用目录 mtime 跳过没有变化的目录；
  - 文件 stat 没变就跳过；
  - 变了就从上次偏移增量读。
  - 启动时第一帧直接读缓存，后台刷新。
- **预览**：按需读取，有大小上限的 LRU（照搬 cxp：6 个、24 MiB）；切换时取消未完成的读取。
- **搜索**：列表搜索在索引里做；预览内搜索在当前预览里做。
- 状态标记（R5）来自 pihd 的状态快照（哪些会话正在运行、由谁发起、是否在等回答），每秒最多刷新一次，不阻塞列表。

---

## 11. Channel 层

### 11.1 接口
移植 cxp `internal/channel` 的接口、Caps 和错误分类，并补齐以下能力：
- 身份模型：以 owner 身份发，或以机器人身份发；
- 能否编辑用户的消息；
- 收消息模型：按线程拉取、账号级更新流、推送 + 确认期限；
- 线程拓扑：`OpenThread(space, key, title)`，按 key 幂等；
- 通知原语：@mention、标为未读、卡片、静默发送；
- 尺寸单位：字节或字符；
- owner 绑定方式。

三种收消息模型都调用同一个准入接口 `Admit(batch) → cursor/ack`。准入是一个事务、不做网络 I/O，保证能赶上推送的确认期限。

### 11.2 文案与渲染分离
- `core/catalog`：每条用户可见消息一个 ID 和一组参数，产出中立的 RichDoc。文案从 cxp v0.1.24 逐字迁入，只做批准过的替换。
- `channel/teams` 的渲染器从 cxp 移植，由冻结的 cxp golden 锁死。
- Telegram、Slack 以后各写一个渲染器，文案不变，只换标记。

### 11.3 防止和 Teams 绑死
- `channeltest` 里有一个机器人风格的假 channel，能力与 Teams 尽量相反。核心的场景测试同时跑在 fake Teams 和它上面。
- channel 合同测试套件：每个适配器都必须通过。
- import 检查：`core/*` 不得 import 具体 channel 包。

---

## 12. provider 包（R1、R2）

- **包清单**（JSON，来自外部的不可变输入，带 schema 校验）包含：
  - 包 ID、显示名；
  - 端点和 API 类型；
  - 密钥声明：名字、获取提示，以及可选的导入来源（环境变量名，或"本地文件 + 键名"）；
  - 模型列表，或一个带 sha256 的模型目录地址；
  - 每个模型：`thinkingLevelMap`、`compat`、额外请求头、上下文长度、价格、是否必须走代理；
  - 推荐子集、推荐的默认模型和默认思考级别；
  - 验证探针。
- **来源**：git 仓库或 https 地址，可附 `#sha256=` 固定版本；和 skill 订阅共用同步机制，每天检查一次。
- **`pih provider add <地址>`** 的步骤：
  1. 拉取包并校验 schema；
  2. 显示 key 将发往的地址（唯一一次确认）；
  3. 按声明导入 key，导入不了就提示输入（不回显），存进 `secrets`；
  4. 运行验证探针（只连声明的 host，禁止重定向）；
  5. 写入 pi 的 `models.json`：
     - 只改包所声明的 provider ID；
     - `apiKey` 写成 `"!pih secret get <名字>"`，key 不落进这个文件；
     - 先写临时文件再原子替换，保留用户自己的其他条目；
     - 在 `config.sqlite` 里记录"这些 provider 归 pih 管理"；
  6. 如果没有默认模型，进入 R6 的选择。
- `model list` 的推荐、来源标签、`model details` 都来自包的元数据。
- 公开仓库只含通用机制和一个测试用的假包；任何具体平台的包都在仓库之外。

---

## 13. ASR 与公式

### 13.1 统一资产管理器（`internal/assets`）
- 每个资产：固定 URL、镜像列表、sha256、大小、格式。下载走当前代理。
- 内容寻址目录、原子发布与回滚；NFS 上每个写者用独立的 partial 文件；共享下载缓存。
- 失败类别稳定（网络、校验、磁盘、平台不支持）；有进度事件。
- 回收：没有被引用、也没有进程在用的旧版本。
- 使用者：ASR runtime、模型、ffmpeg、公式渲染包、字体。

### 13.2 ASR（移植 cxp `internal/asr`）
- 资产在 pi-helper 仓库重新发布：移植 cxp 的 `llama-asr-assets` 工作流，六平台，每次新构建用新的 asset_rev。
- llama-server 常驻在 127.0.0.1，随机 API key，空闲 30 分钟卸载，最多 4 线程。运行记录写在 `run/` 下，用于清理孤儿进程。
- 用户体验照搬：第一次收到语音时只提示一次；这条输入在 `inputs` 里标为"附件未就绪"，不阻塞其他输入；转写结果 PATCH 到原语音消息下面，再提交一次给 pi。
- Windows 缺 VC++ 运行库的问题：P1 验证静态链接或应用本地 DLL。

### 13.3 公式（移植 cxp math）
- `pih-math` worker 用 pih 找到的 Node 运行。依赖随 pih 发布，作为固定哈希的资产安装，不依赖 npm registry。
- 常驻并批量渲染，带超时，空闲退出；结果按 TeX 内容的 hash 缓存在 `cache.sqlite`，有上限。
- 字体按需下载，检查 cmap 覆盖；缺字、失败或离线时显示 TeX 代码块；渲染绝不阻塞答案发送。

---

## 14. 代理、安装、升级、服务

- **代理**：移植 cxp 代理栈。pihd 启动 pi 时注入 `HTTP(S)_PROXY`，`NO_PROXY` 包含 loopback 和 pih socket；pi 的 provider 请求、安装下载、资产下载、浏览器登录都走同一个代理。代理不健康时，受影响的 pi 进程被终止，不会直连（照搬 cxp 的"不健康就断"）。
- **安装**：
  - `install.sh` / `install.ps1` 安装 pih 二进制；
  - 缺 Node（低于 22.19）或缺 pi 时，用 pi 官方安装器安装，这样 `pi update` 原生可用；
  - 安装 pih-bridge 包；
  - 把 pi 的位置加进 PATH；
  - 然后进入首次运行流程（`internal/setup`）。
- **pih 自更新**：移植 cxp 的不可变版本目录 + 原子切换 + 失败回滚，以及 p0/p1/p2 规则；去掉所有历史迁移桥。
- **pi 升级（R7）**：
  - `pih --upgrade-pi`、Teams `pi update now`、pi 里的 `/update`、终端里的 `pi update` 都执行 `pi update`；
  - 由 pih 发起时，先等会话宿主里正在干活的任务结束；
  - 升级后正在运行的 pi 进程继续用旧版本，回收后再启动的用新版本。
- **服务**：移植 cxp：systemd --user / local-supervisor / launchd / Windows 计划任务 / WSL（计划任务 → 告知后 UAC → Startup 回退）。每个平台只有一个重启权威。

---

## 15. 可观测性

- `status` 快照：每个 loop 最后完成的时间、各队列最老一项的年龄、会话宿主数量与内存、lease 状态、channel 闸门、bridge 降级情况。只在内容变化时写，并限频。
- 日志：关键状态转换必须记录；重复错误按（loop，错误类别）限流，首次出现和类别变化时立即打印；不记录正文、chat ID、token。
- 不退出进程的 goroutine dump 入口：触发文件，Windows 也适用。

---

## 16. 测试体系

1. **唯一接缝 `PIH_TEST_ONLY_SEAM`**：
   - Graph、登录、webhook、provider 包地址、资产地址都指向 loopback；
   - 等待时间按比例缩短；
   - 伪装主机名。

   不改变任何决策；黑盒测试跑的是发布构建。
2. **fake Graph**：移植 cxp `internal/e2e/fakegraph`。
3. **fake 模型服务**：loopback 上的 OpenAI 兼容服务，按脚本流式返回文本、工具调用、错误、429、慢速输出。真实 pi 通过测试用的 provider 包连接它。
4. **格式差分**：pih 场景的 Teams 输出与冻结的 cxp v0.1.24 golden 逐字比较（只允许批准过的替换和 cxp 已有的易变值归一化）；零项未解释差异；禁止在同一次改动中重新生成 golden。
5. **场景结束时检查的全局不变量**：
   - 无重复消息、chat 内有序、崩溃后不多发；
   - 空闲零写、速率上限、无循环、追平期间不 @；
   - CPU 门槛；
   - JSONL 树完整（单写者）。
6. **行为目录 strict 模式**：`UX-DIFF.md` 和 cxp 行为目录中每一条 keep 都必须映射到场景。
7. **终端测试（R8）**：
   - 测试客户端内置一个无头终端模拟器（`e2e/vtclient`），通过真实 pty 接入，检查接入、断开、再接入、调整尺寸后的屏幕内容和终端模式状态。
   - 覆盖不同 `TERM` 和颜色能力、tmux 里套 pih、SSH 场景（ESC 延迟）、中文和 emoji 宽度、粘贴大段文本、窄小终端、Ctrl+Z。
   - 原生 Windows 在真实 runner 上跑 ConPTY。
   - pih 历史 TUI 用 tcell 的模拟屏幕做按键/帧延迟基准（照搬 cxp 的 P95 测法）。
8. **规模与故障**：
   - 10 万会话、1 万 chat、超大单行的 fixture；
   - 在 fake 观察到的请求边界上 kill -9 / SIGSTOP 做崩溃点扫描；
   - 带种子的随机模型测试；
   - 双主机 NFS 实验台（移植 cxp 的做法）。
9. **channel 合同测试**：同时跑 fake Teams 和机器人风格假 channel。
10. **pi 兼容性**：每晚用最新发布的 pi 跑一遍 bridge 合同测试和核心场景。失败时通知维护者（R7：不阻止用户升级）。兼容结果不提交到 main。
11. 所有真实进程测试都放在一次性 Docker 里，不碰宿主机上的 helper 和数据。

---

## 17. 实施顺序

| 阶段 | 内容 | 出口 |
|---|---|---|
| P0 合同冻结 | 冻结 cxp v0.1.24 golden 与消息原文；生成替换表；把 `UX-DIFF.md` 转成行为目录（每条带 ID 和场景占位） | 目录检查能跑，全部为"待覆盖" |
| P1 技术探针（约一周，产物可丢弃） | pty 宿主：接入重绘、模式跟踪、空闲重启、50 个 pi 的内存与无人接入时的 CPU；bridge：`sendUserMessage`/`abort`/`setModel`/`project_trust`/`appendEntry`/`ui_prompt_*` 在交互模式下的行为；转接方式；两个写者损坏 JSONL 的复现；Windows ConPTY；ASR 的 VC++ 问题 | 一页结论；有不可行项时回到你这里改 UX |
| P2 骨架 | 仓库、CI、测试接缝、fake Graph、fake 模型服务、vtclient、格式差分（先拿 cxp 自己验证零差异）、机器人风格假 channel | 骨架跑出红绿 |
| P3 纵向切片 | 按下面顺序，每片：代码 + 黑盒场景 + 格式差分全绿 | |
| P4 发布验收 | 同一个 RC 上：真实 pi、打包产物、原生平台、双主机 NFS、真实集群演练；经你批准后 live canary | 零未解释差异，全部门槛通过 |

P3 切片顺序：
1. 安装、首次运行、provider 包、默认模型、代理；
2. 存储、lease、服务、状态快照；
3. 会话宿主、bridge、终端接入，以及 pih 历史 TUI 的打开流程；
4. Teams bootstrap → control chat → `new` → work chat → prompt → ACK → final → 通知；
5. steer/queue/cancel/retry/status、沉默提示、重连提示、中断恢复、升级 drain；
6. 镜像与追平、TUI 与 Teams 共用、park/unpark、导入和发布历史；
7. 附件、引用、ASR、公式；
8. Questions、model/effort/default、fork、rename、stats、skills、Workflow；
9. pih 自更新与 pi 升级；跨机器委派。
