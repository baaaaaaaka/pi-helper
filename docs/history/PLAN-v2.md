# pi-helper 完整计划（v2，已吸收用户反馈与 gpt-6.2-astra high review）

基线：cxp 源码 `v0.1.24`（`72e4e200`，即本机正在运行的稳定版），pi `earendil-works/pi` `7bfd08b`（包版本 1.8.0）。
配套文件：`report-v1.md`（第一版报告）、`review-v1-gpt-6.2-astra-high.md`（review 原文）。

---

## 0. 本版相对 v1 的修正

| # | v1 的说法 | 修正后 | 依据 |
|---|---|---|---|
| 1 | NFS hard-link lease 是屎山，状态放每台主机本地 | **照搬 cxp 的共享 home 接管协议**。这是真实部署（集群共享 NFS home、systemd unit 在共享 `~/.config` 里、每台主机都会拉起服务），且有事故和用户裁定支撑 | ORIGINS「Concrete setup」；用户 2026-11-05 裁定；`internal/core/lease/lease.go` |
| 2 | ASR、公式渲染是可选功能 | **核心功能，首版必须达到零配置验收**；重计算放在受监督的子进程里，失败只影响那一条消息 | 用户反馈；`voice-asr-assets-goal`；`mathnode.go`/`mathplan.go` |
| 3 | 消息格式"沿用" | **逐字照搬**：冻结 cxp v0.1.24 的 165 份 golden 作为外部基准，零项未解释差异才能发布；产品名等字面量替换单列审批 | 用户反馈；用户 2026-11-04 裁定「format must match exactly」 |
| 4 | 命令别名爆炸不该照搬 | **命令语法也是 UX 合同，照搬**；实现用一张命令表（cxp 新 core 的 `cmdtable.go` 已是这种形态） | 行为目录 batch C；Appendix A |
| 5 | 每张表有保留策略 | **业务数据永不删除**（用户规则）；磁盘上限只约束缓存、临时文件、并发和单次工作量；磁盘满时背压并保留检查点 | `teams-cleanup-decisions` |
| 6 | 单一执行者 + 交接 | **一个会话只有一个 runtime（唯一写者）**：daemon 把会话作为交互式 pi 跑在自己的 pty 里，TUI 按需接入（像 tmux attach），两边同时工作、实时显示；Teams 输入经桥接扩展送入（第二轮更新，见 §3.3） | review #3；pi 无 attach；JSONL 无锁 |
| 7 | 直接定 Go + RPC 进程池 + TS 扩展 | 倾向 Go daemon + pty 宿主 + 桥接扩展，P1 量化后定稿（§3.2） | review #5 |
| 8 | cursor = entry id；`get_entries since` 增量 | **自己按字节增量读 JSONL**；去重键 = (会话文件身份, entry id)；`get_entries` 每次复制全部 entry 再 `findIndex`，不能用于热路径；fork 会复制原 entry id | review #7；`rpc-mode.ts:645`；`session-manager.ts:1694` |
| 9 | 只用隐藏 marker 对账 | **照搬 cxp sender 的完整对账**：marker 不可信时按发送者 + 时间窗 + 正文 hash；回读缺失不等于失败 | `sender.go:933`；`teams-message-integrity.md` |
| 10 | 安装：`pi auth login --no-browser` + `pi auth check --json` | `pi auth login <provider> [--no-browser]` **需要交互终端**；`pi auth check --provider <p> --json`（或 `--model`） | `docs/cli.md:307` |
| 11 | 待拍板 8 项 | 已裁定的需求直接列为需求（§1），真正需要拍板的收窄为 §9 | review #10 |
| 12 | 历史数字 | `b4a2d9bb` 共删 395,053 行，其中 `internal/teams` 363,263 行，非测试 Go 151,393 行；重写后到基线可达 566 个提交（第一父链 195 个）；复盘 input token 15.75 亿含 15.41 亿缓存 | review #11 |
| 13 | 冻结候选只验证一次 | 每次影响合同的修复都重跑相关差分；最终在**同一个发布候选**上完成真实 pi、打包产物、原生平台、双主机 NFS 验收 | review #11 |

### 0.1 2026-12-07 用户裁定（第二轮）
- 指代 agent 的 "Codex" 一律改成 "Pi"（如 `🤖 ✅ Pi answer`、`✅ Pi finished`、`🏠 Pi Control - <machine>`），其他字面量不动。
- TUI 与 Teams 共用会话：目标是和 Codex 一样，两边同时工作，TUI 实时显示进展（方案见 §3.3）。
- 项目信任：Teams 触发的会话沿用已保存的信任决定；没有决定时**默认信任**，不问用户。总原则：尽量减少权限、沙箱、安全设置对用户的打扰。
- ASR 资产在 pi-helper 仓库重新发布一份。
- 名称和 CLI：`pih`。
- Channel：v1 只做 Teams，但必须为 Telegram（大概率）和 Slack（可能）留好扩展性，不能和 Teams 绑死（见 §4.15）。

---

## 1. 需求基线（已裁定，直接作为需求，不再重问）

### 1.1 四大核心功能
1. 代理（SSH/SOCKS + 本地 HTTP CONNECT；不健康就断，宁可失败也不直连）。
2. 管理 pi 对话（历史 TUI、跨项目目录、带代理打开、新建、fork、统计）。
3. 协助安装 pi（Node、pi、登录、企业端点、扩展与 skills、升级）。
4. 通过 Teams 控制 pi（control chat + work chat 全套交互）。

### 1.2 从 cxp 继承的用户裁定（来源：`teams-cleanup-decisions`、`voice-asr-assets-goal`、ORIGINS）
- 状态用原生 SQLite + 类型化行，不用 JSON 存业务状态。
- **数据永不丢**：行、正文、去重键永久保留；靠"不膨胀"控制体积（cxp 实测 4.5 个月正文约 48 MB）。
- **后台 CPU 门槛**：空闲平均 ≤0.2% 单核；任意 1 s 窗口 ≤10%；单次定时工作 ≤~20 ms；在约 8k 个会话文件、数 GB 历史、前台 TUI 持续追加大输出时仍须满足。
- 消息选取（发什么、不发什么）、消息类型、Teams 文本格式与 cxp 一致；禁止改变格式的优化（例如 ACK 折叠被否决过）。
- 不允许消息风暴、不允许循环；自回声熔断（3 条/60 s）不能去掉（来源：2026-06-25 两台共享 home 的机器同时开服务导致死循环）。
- 追平：每个落后的会话从检查点追到最新，无时间窗；追平期间静默（只发 prompt 和 final，不 @、不发卡）；追到 EOF 后恢复正常行为。
- 通知：每个 final 一次（有 Workflow 卡片就发卡，否则 @mention）；不做 10 s 批量合并。Workflow 卡片是必需功能。
- park：被 park 的 chat 不轮询 Graph；本地会话有新活动时唤醒；park 提示必须说明 park 期间发的消息会在唤醒后执行；`r <n>` 用法不变。
- 容量重试只发 "continue"；只有任务从未开始时才重发原 prompt。
- 停用开关：一个概念"所有机器上都停止，直到 start"：`stop` / `start` + control chat `shutdown`，底层是 `DISABLED` 文件。
- 保留：Teams 内 `skills` 命令、跨机器委派与机器注册、Workflow、ASR、公式忠实渲染（失败退回代码块显示 TeX）。
- 删除：beacon、第三方模型 API（pi 本身多 provider，不再需要 cxp 的那层）、`helper reload`、`restore-thread`、`teams recover`、分离 token、`teams path` 的 captured-terminal/service 模式。
- ASR：六平台（linux/macos/windows × x64/arm64）零配置；自建 llama.cpp 构建、Qwen3-ASR 模型 + mmproj、音频版 LGPL ffmpeg 全部放 GitHub release，HF 同哈希回退；Linux 只用 CPU；不做 GPU 附加包、不做资产镜像 URL 设置；离线主机靠共享 NFS 下载缓存。
- 存储与消息 DB 必须与 channel 无关（以后接 Telegram 等）。
- 端到端黑盒测试是重构的最大痛点，必须是一等公民。
- 共享 NFS home：要稳健的**自动接管**；SQLite WAL 绝不能被两台主机同时打开。
- WSL：普通（Limited）Windows 用户无法创建计划任务时，用 Startup 目录回退；UAC 前先明确告知用户；只做当前用户。

### 1.3 本次新增的需求
- 从第一天起按"海量数据、海量请求"设计（§2）。
- 后端从一开始就简单可靠，不重演"补丁叠补丁"。
- 对端到端测试友好，不容易产生 corner case。

---

## 2. 规模假设与资源预算（设计和测试都按它来）

| 维度 | 假设 |
|---|---|
| 会话 | 10 万+ 个 JSONL；单文件数百 MB；单行数十 MB（base64 图片） |
| Teams | 1 万+ work chat；50+ 会话同时活跃；Graph 429 是常态 |
| 主机 | 多台主机共享 NFS home；批处理节点随时出现和消失；任何进程随时可能被 kill -9 或冻结 |

| 预算 | 门槛 |
|---|---|
| CPU | §1.2 的三个门槛（空闲、1 s 窗口、单次定时工作） |
| 启动 | 正常启动与历史规模无关；首建索引和灾后重建单独给预算，并且先显示最近页 |
| 每个事件 | 有界的索引读写；未变化输入零写入 |
| 空闲 | 不逐个 chat 轮询（活动扫描 + 冷热分层，park 不轮询）；没有变化就零写盘 |
| 内存 | 流式读，单行有上限，所有缓存有 LRU 上限 |
| 磁盘 | 业务数据永久保留但不膨胀；缓存、临时附件、运行时旧版本有 GC；磁盘满时背压 |
| 队列 | 全部有界，溢出行为对用户可见 |

---

## 3. 架构

### 3.1 组件
- **`pih` CLI**：短命令。查询读状态快照，不开业务库；控制类命令经本地交换通道交给 daemon。`pih open/attach` 把当前终端接到一个会话上（§3.3）。
- **`pihd` daemon**：每个"状态域"（一个 home 下一个账号 + profile）只有一个活动进程，其余主机或进程待机。它独占业务库、channel 适配器、代理栈、资产管理器、ASR/公式 worker 和会话宿主。
- **会话宿主（pty host）**：daemon 把每个由它托管的会话作为一个**真正的交互式 pi 进程**运行在自己持有的伪终端（pty；Windows 用 ConPTY）里。没有终端接入时 daemon 持续读走输出；有终端接入时原样转发（dtach/tmux 模型）。空闲且无人接入时回收进程，下次需要时再起（会话状态在磁盘上）。
- **pi-helper 桥接扩展**（TS pi 包，pih 安装并锁版本，全局加载）：在每个受管 pi 进程里运行，是 daemon 控制会话的唯一控制面：
  - 写者 lease：会话第一次写入前取得；
  - 输入：`pi.sendUserMessage(..., {deliverAs: "steer" | "followUp"})`，先写一条自定义 entry 记录 pih 输入 ID，用于崩溃后对账；
  - 控制：`ctx.abort()`、`pi.setModel()`、`pi.setThinkingLevel()`、`pi.setSessionName()`；fork/new 走扩展自注册命令拿到的 command context；
  - 事件：把 `agent_start/turn_end/message_end/agent_settled/ui_prompt_start` 等推给 daemon（只是低延迟唤醒；正确性以 JSONL 为准）；
  - 提问工具：注册 pih 的 ask-user 工具，同时在 TUI（`ctx.ui`）和 Teams 上提问，先答者为准；
  - 信任：处理 `project_trust` 事件，没有已保存决定时返回"信任"；
  - 产物 manifest 工具。
- **worker 子进程**：llama-server（ASR）、ffmpeg、公式渲染 worker。都由 daemon 监督，有超时，崩溃只影响当次请求。

### 3.2 语言与宿主形态（P1 验证后定稿）
- daemon 倾向 Go：Teams 渲染器、对账、lease、代理、ASR、服务管理、fake Graph 和 165 份 golden 都能连同测试一起**移植而不是重写**，格式走样风险最低。
- 宿主形态改为"pty 里的交互式 pi"，不再以 RPC 模式为主。原因：只有这样，TUI 才能在任务运行中途接入，看到原生界面和实时进展（§3.3）。
- P1 要量化的点：50 个托管 pi 进程的 RSS 和冷启动；无人接入时 pi 仍在渲染，流式输出期间的 CPU 是否满足 §2 门槛（不满足时的缓解：无人接入时把 pty 缩到很小，或请求 pi 提供无头渲染开关）；一个扩展崩溃的影响范围（只影响该会话）；代理 profile 按进程环境变量隔离。
- RPC 模式只作为备选，用于以后可能出现的纯后台批处理，不作为默认路径。

### 3.3 TUI 与 Teams 共用会话（目标：和 Codex 一样两边同时工作）
**限制在哪里。** Codex 的 app-server 是一个服务，TUI 只是它的客户端（`--remote`），所以 Teams helper 和 TUI 能同时连到同一个后台 thread，关掉 TUI 不影响任务。pi 不是这样：
- pi 的 TUI 和 runtime 在同一个进程里，没有"接到另一个进程的会话上"的接口；
- RPC 模式只服务一个客户端（stdin/stdout）；
- 会话 JSONL 没有锁，第一次用 `wx` 创建，之后直接 append。两个 pi 进程同时打开同一个会话，就是两个写者，会把会话树写叉。

所以"daemon 里跑一个 RPC 进程 + 用户另开一个 `pi --session X`"行不通。

**解决办法：让唯一的 runtime 就是一个交互式 pi，终端按需接上去。**
- daemon 托管的会话本来就是 pty 里的交互式 pi。用户在 `pih` 历史 TUI 里按 Enter，或运行 `pih open <会话>`，就是把自己的终端接到这个 pty 上：
  - 接入时把 pty 设成用户终端的尺寸。pi 默认是全屏（alternate screen）模式，尺寸变化会触发整屏重绘（`tui-alt-screen.ts` 中 width/height 变化即 fullRedraw），所以接上就看到完整的当前界面和对话；
  - Teams 正在跑的任务也能中途接入，看到的就是原生 pi 的实时进展；
  - TUI 里打字、Teams 里发消息同时进行：两边的输入都进同一个 runtime（Teams 输入经桥接扩展以 steer/followUp 送入）；
  - 关掉终端窗口只是断开（detach），任务继续，Teams 继续收到进展和 final；
  - 桥接扩展注册一个 detach 快捷键，方便主动断开而不退出 pi。
- 用户直接运行普通的 `pi`（不经 pih）：这个进程自己成为 runtime 宿主，桥接扩展负责中继 Teams 输入和推送进展，体验同样是两边同时工作、实时显示。区别是关掉它 pi 就退出了（pi 原生行为）。
- 用户用普通 `pi` 打开一个 daemon 正在托管的会话：桥接扩展在第一次写入前发现写者 lease 被占用，不再另起写者，而是把当前终端转接到那个会话（具体做法在 P1 验证；底线是一行提示加 `pih open` 命令，绝不双写）。
- 没加载桥接扩展的 pi（例如 `--no-extensions`）：无法保证单写者，只做只读镜像，Teams 输入入队并发一条一次性说明。

**仍然存在的限制（如实说明）：**
1. 终端能力探测：pi 启动时探测终端（真彩、图片协议、超链接）。daemon 起的 pi 启动时没有真实终端，只能用保守默认值。缓解：接入时如果会话空闲，用接入终端的环境变量重启这个 pi 进程（状态在磁盘上，用户感觉不到）；运行中接入则先用保守能力，任务结束后再无感重启。
2. 同一时刻只支持一个可交互的终端接入；第二个接入会接管（或只读跟随），和 `tmux attach -d` 一样。
3. 在接入的 TUI 里执行 `/quit` 会退出这个 pi（原生行为）；运行中的任务按 pi 原生方式中止。下一条 Teams 消息到来时 daemon 再起 pi，会话从磁盘继续。
4. 跨主机：共享 home 的另一台主机不能直接接入 owner 主机上的 pty。v1 在那台主机上提供只读跟随（读 JSONL），以及"通过 ssh 接到 owner 主机"的提示。
5. 其他第三方扩展弹出的原生对话框（`ctx.ui.select` 等）只能在 TUI 里回答；Teams 只收到"正在等待 TUI 输入"的提醒（来自 `ui_prompt_start` 事件）。pih 自己的提问工具两边都能答。
6. Windows 原生终端需要 ConPTY 实现；WSL、Linux、macOS 先行。

**验收**：真实 PTY + fake Graph。覆盖：TUI 和 Teams 同时输入、steer 和 queue、只取消指定请求、运行中接入、断开后任务继续、关闭后重新接入、两个终端争抢接入、`/quit` 后 Teams 再发消息、普通 `pi` 打开托管会话。最后核对 JSONL 树完整、final 只发一次。

## 4. 关键子系统要点

### 4.1 所有权与共享 home（照搬 cxp 协议）
- 业务库旁有 lease 文件，由固定大小的 slot 组成。
  - 每个 generation 的写权 = 用 `link(2)` 创建硬链接 `<base>.lease.<N>`，由 NFS 服务端仲裁，丢失的应答靠 link count 识别。
  - 不依赖 flock/fcntl、不依赖 rename 覆盖、不依赖"文件不存在"（NFS 会缓存否定查找）。
- 存活判断：待机方用**自己的单调时钟**观察 owner 的 slot 字节是否停止变化，不需要跨主机时钟同步。
- **只有 lease 持有者打开 SQLite**。跨主机接管、接管停滞的 owner、非正常 claim 时，把前任的库和 WAL 复制成以新 generation 命名的新文件，**不复制 `-shm`**。这样冻结后醒来的旧 owner 只会写进没人再用的旧文件。
- 每次业务写事务前、每次 Graph 写请求前复核 lease；被取代就关库退出。
- 心跳单独一个 goroutine，不受其他工作阻塞。
- 策略：
  - 永不抢占活着的 owner；
  - 批处理节点（SLURM/PBS/LSF/K8s）延后 60 s 再接管；
  - 同主机第二个进程：前台运行就退出，服务模式就待机；
  - 同主机重启或干净停止：立即接管，不复制、不发通知；
  - 跨主机接管：control chat 一条通知，写明新旧主机；
  - NFS 上 `synchronous=FULL`。
- 停用开关 `DISABLED`：先打开目录再检查（强制重新验证 NFS 目录属性），任何主机都优先服从。
- 已知前提：NFS 不能挂成 `nocto`；各主机 hostname 唯一（同名主机被当作另一台主机等待，不会原地打开）；所有节点都升级后才能多主机运行。
- 单主机（例如 WSL）的行为和启动时间不变。
- 来历：control chat 只有一个、状态库只有一份、服务会在所有主机上被拉起；历史事故包括 06-25 双开死循环、05-11 双版本同时回答、07-29 错库发出 13 条消息、`.nfs` silly-rename 导致旧二进制继续运行。

### 4.2 存储
- 每个状态域一份业务库：类型化列、无 JSON、无 trigger；单一写连接、`BEGIN IMMEDIATE` + generation fence；事务内不做网络或 runtime I/O。
- 一份缓存库（会话目录、预览、全文索引），随时可删、可重建。
- 凭据单独 0600 存放，按 provider/账号区分；Graph token 读写分离。
- 每个状态枚举写明出口；只读命令和同值保存零写入；schema 只往前迁移，每一步一个事务。

### 4.3 输入语义（映射 pi，不做"直接等同"）
- 持久准入队列。状态：已接收 → 已交给 pi（经桥接扩展；记录结果：已启动/已排队/被扩展命令处理）→ 已开始 → 已 settle（以 `agent_settled` 为准，不看 `agent_end`）/ 结果未知。
- steer 在当前 assistant turn 的工具调用结束后、下一次模型调用前送入；followUp 在空闲后送入。`helper queue` 由 pi-helper 自己的队列准入，不提前塞进 pi 的队列。
- 交给 pi 后与扩展的连接断开 = 结果未知，**不重发原 prompt**；靠桥接扩展写的输入 ID entry 对账。
- 取消只针对确切的请求；不清空 pi 的整个队列（那会把 TUI 里用户自己排的输入一起清掉）。
- Questions：来源是 pih 桥接扩展注册的提问工具；稳定 `Q 编号` 绑定到（runtime 代际，工具调用 ID）。TUI 与 Teams 同时展示，先答者为准，另一端随即更新为已回答。第三方扩展的原生对话框只能在 TUI 回答，Teams 收到等待提醒（§3.3 限制 5）。测试两端抢答、超时、重启后的旧答案、引用回答、敏感输入。

### 4.4 镜像与历史索引
- 按字节增量读 JSONL：记录（文件身份 inode/size/mtime、已提交的换行边界、叶节点）；单行有上限，超大记录做有界分类。
- 去重键 = (会话文件身份, entry id)。文件被替换、截断或迁移格式时，按 entry id 重新对齐，不依赖内容 hash。
- 分支：镜像活跃分支；`/tree` 切换和 branch_summary 的呈现方式在 P0 行为目录里定。
- 桥接扩展的事件只用于低延迟唤醒；正确性以文件为准，不依赖 watcher 一定触发。
- 历史 TUI：持久索引先出最近页，预览和搜索按需加载，异步，不阻塞按键。

### 4.5 Teams channel
- 移植 cxp 的 `channel.Channel` 接口、Caps、错误分类（Rejected/Ambiguous/Throttled[chat/account/call/unknown]/AuthRequired/WindowTooLarge）和 Teams 适配器。
- 发送：事务内冻结每次尝试的正文和身份，事务提交后再发送；结果未知的写入持久保留、低频回读对账，同时不阻塞其他 chat。
- 对账逻辑照搬 `sender.go`：先找 marker；marker 不可信时，按"由 owner 发出 + 时间窗 + 正文 hash + 尚未被认领"匹配。
- 建 chat 不幂等：先持久化 intent，禁止自动重定向和重试。
- 分片：打包目标 24 KiB，单片上限 32 KiB（Graph 实测上限约 102 KiB）。
- 读：活动扫描 + 冷热分层（2/5/10/30 s；48 h 自动 park）；账号级读写节流；读凭据遇到未知作用域的 429 时回退借用完整凭据。

### 4.6 消息格式（逐字照搬）
- **基准**：冻结 cxp `v0.1.24` 的 165 份 golden、`v0120_parity_test.go` 的精确 HTML 用例、行为目录 Appendix A 的命令和帮助原文、Workflow 卡片字段。
- **移植**：渲染器（Markdown → Teams HTML、标签、footer/notes、`[part i/n]`、公式）、所有文案常量、命令语法表、prompt 信封（User 段、Teams safety 段、outbound root + manifest 说明、`<m>` 公式合同）逐字移植。
- **替换表**：已批准——指代 agent 的 "Codex" 一律换成 "Pi"；marker 前缀换成 pih 专用（避免和同账号下的 cxp 互相误认）。除此之外的字面量替换都要先列出出现位置并经你批准。
- **比较内容**：
  - 消息选取（不该发的必须为零）、目标 chat、顺序；
  - 原消息上的 PATCH（用户标签、接收回执、语音转写、冻结提示、问题入口）；
  - 逐字 HTML、分片、mention、卡片、附件、公式图片。
  - 只有 cxp golden 已经归一化的易变值可以归一化。
- **门槛**：零项未解释差异；禁止在同一次改动里重新生成 golden 来消掉差异。

### 4.7 ASR（核心，零配置）
- 资产：与 cxp 同一套固定哈希资产（自建 llama.cpp 六平台构建、Qwen3-ASR GGUF + mmproj、音频版 LGPL ffmpeg）；**在 pi-helper 仓库重新发布一份**（沿用 cxp 的 llama-asr-assets 工作流：上游 tag + 固定 commit、不维护 fork、新构建用新的 asset_rev，发布任务拒绝覆盖已有 release）；GitHub release 优先、HF 同哈希回退；六平台夜间从已发布资产下载并转写真实样本。
- 运行：llama-server 常驻在 127.0.0.1，随机 API key；空闲 30 min 卸载；最多 4 线程；运行记录写在 `run/` 下，方便后来的 helper 清理孤儿进程。
- 用户体验照搬 cxp：
  - 第一次收到语音时自动准备，发一次 "preparing" 提示；
  - 这条输入保留待办，不阻塞其他消息；
  - 转写成功后 PATCH 到原语音消息下面，再向 pi 提交一次，并注明"来自自动语音识别"；
  - 失败按稳定类别给出提示文案；语音文件不删；可重试。
- 已知缺口：cxp 在没有 VC++ 运行库的 Windows 上仍会失败（0xc0000135）。P1 验证静态链接或应用本地 DLL 能否解决。
- 验收：空缓存首用、断网暖缓存、损坏资产、半更新缓存、重启、语音和普通消息同时到达；六平台夜间真实音频测试。

### 4.8 公式渲染（核心，零配置）
- 合同照搬：`<m>TeX</m>` 只对 agent 写的文字生效；排版规则照 `mathplan.go`（行内保留代码样式；顶层展示公式保留 TeX 并附图）；MathJax + resvg；按需下载并校验字体，检查 cmap 覆盖；缺字、离线或失败时显示原 TeX 代码块；渲染**绝不阻塞**答案发送。
- pi-helper 的优势：pi 本来就需要 Node（由 pih 管理），渲染器直接用同一个 Node。渲染器 `node_modules` 随 pih release 以带锁定文件的压缩包分发，安装时就位，不依赖 npm registry。
- 运行：常驻 worker，批量请求，有超时；结果按内容 hash 缓存，缓存有上限；安装失败退避 10 min 起、翻倍到 24 h。
- 验收：中文 `\text{}` 缺字、错误公式、离线、worker 崩溃、超大批量。

### 4.9 统一资产管理器
Node、pi、桥接扩展、公式渲染器、字体、llama runtime、ASR 模型、ffmpeg 共用一个模块：
- 固定版本和 SHA256、镜像列表；
- 内容寻址目录、原子发布与回滚；
- NFS 安全（每个写者用独立的 partial 文件）、共享下载缓存；
- 下载走当前代理；稳定的失败类别和进度事件；
- 回收没人引用、也没在运行的旧版本。

用户看到的始终是"第一次用到时自动准备好"。

### 4.10 代理
- 照搬：固定的 HTTP 监听端口；候选 SSH/SOCKS 后端在 TCP、SOCKS、路由三项探测都通过后才切换；旧连接排空；故障探测合并；恢复预算持久化、跨重启有效；不健康就断。
- 注入 `HTTP(S)_PROXY`，并把 loopback 放进 `NO_PROXY`（OAuth 回调和 daemon socket 不走代理）。
- 分别验证这些流量的实际路线：pi 推理、npm/Node 下载、ASR/字体下载、浏览器登录、loopback 回调、MCP/bash 子进程。

### 4.11 安装与升级
- 安装：一行命令；只问是否用代理；自动补齐 Node ≥22.19（含老 glibc 主机的回退构建；先评估能否复用 pi 官方安装器）；pi 装到管理前缀并锁版本。
- 登录：`pi auth login <provider>` 需要交互终端，由 `pih` 在终端里引导；用 `pi auth check --provider <p> --json` 校验；企业端点写 `models.json`；安装桥接扩展和 skills。
- pih 自更新：不可变的版本目录 + 原子切换 + 失败回滚；正在运行的窗口不受影响；p0/p1/p2 发布标记。从第一天就按这个布局实现，以后不需要迁移桥。
- pi 升级：等任务 drain 完再切换；按 pi 版本跑兼容合同测试；可以用 `PI_SELF_UPDATE_COMMAND` 把 `pi update` 接到 pih 上。
- 验收：干净主机、已有 pi 配置的主机、断点续传、升级失败回滚、历史保留。

### 4.12 服务管理
- 后端：systemd --user / local-supervisor（setsid + 文件锁）/ launchd / Windows 计划任务 / WSL（计划任务 → 告知后 UAC → Startup 回退）。
- 每个平台只有一个重启权威。可选把服务钉在安装主机上（直接解决 05-29"只想让其中一台跑"）。
- 健康 = 进度：记录每个 loop 最后完成的时间、队列最老项的年龄；区分内部卡死和外部限流或认证问题。

### 4.13 安全边界
- control chat 只接受 owner。work 群聊沿用 cxp 规则：同事 @ 后可以提交普通输入，管理命令一律拒绝。
- 信封里的 Teams safety 段照搬；拒绝明文 API key；token 文件 0600；日志不含正文、chat id、token。
- **原则：尽量不打扰用户。** 不做审批、不做沙箱、不弹权限确认；安全措施只保留用户看不见的那部分。
- 项目信任：沿用已保存的信任决定（`~/.pi/agent/trust.json`）；没有决定时桥接扩展在 `project_trust` 事件里返回"信任"，Teams 和 TUI 都不弹确认，保证 Teams 和 TUI 加载同一套工具。
- 不改 pi 的全局 `defaultProjectTrust` 设置，只在 pih 托管或加载了桥接扩展的进程里生效；用户已经明确拒绝过的目录保持拒绝。
- 保留且对用户无感的部分：control chat 只接受 owner；work 群聊沿用 cxp 规则（同事 @ 后可提交普通输入，管理命令拒绝）；信封里的 Teams safety 段照搬（防止 agent 误杀 helper）；拒绝明文 API key；token 文件 0600；日志不含正文、chat id、token。
- 安装和服务尽量不要管理员权限：只装当前用户；WSL 先试计划任务，失败时在告知后才请求 UAC，再失败用 Startup 回退。

### 4.14 可观测性
- 状态快照文件，CLI 不必开库就能看状态。
- 关键状态转换必须记日志；重复错误按（loop，错误类别）限流，首次出现和类别变化立即打印。
- 不退出进程的 goroutine dump 入口（覆盖 Windows）。

### 4.15 Channel 扩展性（v1 只做 Teams，但为 Telegram、Slack 留好口子）

**问题。** cxp 的核心虽然已经有 `channel.Channel` 接口，但很多 UX 默认了 Teams 的几个特性：
- helper 以**用户本人**身份发消息（委托身份），所以要靠隐藏 marker 识别自己的消息；
- owner 收不到自己发的消息的通知，所以要 @mention、MarkUnread、Workflow 卡片；
- 能编辑用户自己的消息，所以接收回执、语音转写、冻结提示都追加在原消息下面；
- 能用 Graph 回读历史，所以结果未知的发送可以事后对账；
- 能直接创建 chat，所以每个会话一个 work chat。

Telegram 和 Slack 的机器人恰好在这些点上都不一样：
- 机器人身份：通过作者 ID 就能识别自己的消息；机器人发的消息本身就会通知用户；
- 机器人不能编辑用户的消息；
- Telegram 机器人不能读聊天历史，也不能建群；它的"每会话一个线程"只能用超级群里的 forum topic 实现；
- 收消息方式不同：Telegram 用 `getUpdates` 长轮询，是账号级的更新流；Slack Socket Mode 是推送，事件必须在约 3 s 内确认；
- Telegram 单条 4096 字符、单聊约 1 条/秒；Slack 有按方法分级的限流。

如果核心里写死了 Teams 的这些假设，以后每加一个 channel 都要改核心。

**设计。**
1. **四层分开，核心只认中立概念。**
   - 核心（engine + store）：Account、Space（control）、Thread（work 会话）、Inbound、Delivery、意图标志。不出现 Teams、Graph、HTML。
   - 消息目录（文案层，与 channel 无关）：每条用户可见消息有 ID 和参数，例如 `ack.queued`、`final.answer`、`park.notice`、`help.control`。它产出中立的 RichDoc（标签、段落、代码块、列表、链接、公式片段、notes/footer、文件、通知意图）。**文案逐字取自 cxp（只把 Codex 换成 Pi），所有 channel 共用同一份文案。**
   - 渲染器（每个 channel 一个）：RichDoc → 该 channel 的标记和分片。Teams 渲染器移植 cxp，由 golden 锁死；Telegram 用 HTML 子集，Slack 用 mrkdwn/blocks。各 channel 之间只有标记不同，文字相同。
   - 适配器（每个 channel 一个）：收发、建线程、上传下载、限流分类、身份。
2. **用能力（Caps）表达差异，核心只看 Caps，不看 channel 类型。** 在 cxp 的 Caps 基础上补齐 Teams 隐含的假设：
   - 身份模型：以 owner 身份发（Teams）或以机器人身份发（Telegram/Slack）。它决定自回声识别方式（marker 还是作者 ID）和通知方式。
   - 能否编辑用户消息：不能时，接收回执、语音转写、冻结提示改为"回复原消息"，这是一个声明好的固定回退，不是临时拼凑。
   - 能否回读：不能时，结果未知的发送保持未知并提示用户，规则仍然是不盲目重发。
   - 线程拓扑：用 `OpenThread(space, key, title)` 抽象建线程，按 key 幂等。Teams 是建 chat，Telegram 是建 forum topic，Slack 是建 channel 或 thread。
   - 收消息模型：按线程拉取（Teams）、账号级更新流（Telegram）、推送 + 确认期限（Slack）。三者都汇入同一个**准入接口**：一次事务写入，然后才推进 cursor 或确认。准入里不做网络 I/O，保证 Slack 的确认期限能赶上。
   - 通知原语：@mention、MarkUnread、Workflow 卡片、静默发送（Telegram `disable_notification`）。核心只表达意图（不通知 / 静默 / 需要 owner 注意），由适配器映射。cxp 已经把"通知意图"和正文分开存储。
   - 尺寸和格式：单片字节数或字符数上限、表格、内联图片（公式）、附件个数和大小上限。
   - owner 绑定：Teams 是登录账号本人；Telegram 用配对码（`pih telegram pair` 显示一次性码，用户给机器人发 `/start <码>`）；Slack 用安装授权时的用户 ID。
3. **命令语法与 channel 无关。** 适配器把消息规范化成纯文本加引用信息，交给同一个命令表解析。Telegram 的 `/cmd@bot` 和 Slack 的 slash command 也规范化成同一种文本；cxp 的语法本来就接受 `/x` 前缀。
4. **存储与 channel 无关。** 外部 ID、cursor、渲染后的正文都是适配器拥有的不透明字符串，核心只存储和比较，不解析。一个 pi 会话在每个 channel 上最多绑定一个线程；数据模型允许同时绑定多个 channel（各自独立的 outbox 和 cursor），v1 只启用 Teams。
5. **用测试防止"绑死"，而不是靠自觉。**
   - **channel 合同测试**：每个适配器都必须通过，覆盖顺序、幂等建线程、自回声识别、限流分类、结果未知、超大窗口、按 Caps 的编辑语义。
   - **第二个假 channel 从第一天起就有**：一个"机器人风格"的内存 fake，Caps 与 Teams 尽量相反（机器人身份、不能编辑用户消息、不能回读、推送 + 确认期限、单片很小、没有 marker）。核心的场景测试同时跑在 fake Teams 和这个 fake 上。核心里只要偷偷依赖了 Teams 的特性，这套测试就会失败。v1 不必实现 Telegram 也能证明抽象成立。
   - **导入边界检查**：核心包不得 import 任何具体 channel 包（照 cxp e2e 的 import lint 做法）。
6. **接 Telegram/Slack 前就要知道的外部约束（列入风险）。**
   - Telegram：机器人 token 需要用户在 BotFather 创建，这是唯一的手动步骤；`api.telegram.org` 在公司网络可能被封，要走 pih 代理；机器人下载文件约 20 MB 上限。
   - Slack：cxp 当年就遇到 IT 禁止创建 Slack App；需要 Socket Mode 的 app-level token。

---

## 5. 测试与验收体系（P2 先于业务代码就位）
1. **唯一测试接缝**（一个环境变量）：把 Graph、登录、webhook 指向 loopback；按比例缩短等待；伪装主机名。不改变任何决策；测试跑的是发布构建。
2. **fake Graph**：从 cxp `internal/e2e/fakegraph` 移植，含 listing 延迟、lastMessagePreview、编辑、三种作用域的 429、Ambiguous、超大窗口、drive 上传。
   **机器人风格 fake channel**（§4.15）：核心场景测试同时跑在 fake Graph 和它上面；另有每个适配器都要通过的 channel 合同测试。
3. **真实 pi**：`models.json` 指向 loopback 上的脚本化模型端点；CI 里没有任何真实账号。会话宿主用真实 pty；共用会话场景用真实 PTY 客户端接入（§3.3 验收）。
4. **格式差分**：pi-helper 场景输出 vs 冻结的 cxp golden（§4.6）。
5. **场景结束时自动检查的全局不变量**：无重复、每个 chat 内有序、崩溃后不多发、空闲零写、速率上限、无循环、追平期间不 @、CPU 预算。
6. **行为目录 strict 模式**：标为 keep 的行没有覆盖场景就失败。
7. **故障类**：崩溃点扫描（kill -9 / SIGSTOP，在 fake 观察到的请求边界上触发）、故障矩阵、带种子的随机模型测试、规模场景（10 万会话、1 万 chat、超大单行）。
8. **双主机 NFS 实验台**：内核 NFS 服务器容器 + 两个客户端（v3 / v4.2）；最后在真实集群节点上演练：STOP/CONT/kill -9、批处理节点、停用开关传播。
9. 平台：真实 Linux/macOS/Windows/WSL runner；交叉编译不能代替原生执行。
10. 所有真实进程测试都放在一次性 Docker 里，不碰宿主机上的 helper 和数据。

---

## 6. 阶段计划与出口门槛

| 阶段 | 内容 | 出口门槛 |
|---|---|---|
| **P0 合同冻结**（不写产品代码） | ①需求基线（§1）；②行为目录 v1：以 cxp BEHAVIOR-CATALOG + docs 为底，每行标 keep/change/drop，写明 pi 的映射；③冻结格式基准与替换表；④不变量与预算（§2、§4）；⑤每条历史结论写成"故障 → 用户损失 → 裁定 → 验收场景" | 你逐条签收 |
| **P1 技术验证**（有时间盒，产物可丢弃） | ①pty 宿主验证（§3.2、§3.3）：接入时整屏重绘、运行中接入、detach 后任务继续、50 个托管 pi 的 RSS/冷启动、无人接入时流式输出的 CPU、接入时无感重启以换终端能力、普通 `pi` 打开托管会话时的转接；②桥接扩展能力探针：`sendUserMessage` 的 steer/followUp、`ctx.abort`、`setModel`/`setThinkingLevel`、经自注册命令做 fork/new、`project_trust` 返回信任、`ui_prompt_start`、输入 ID entry 对账、`agent_settled`；③pi 语义：fork 后的 entry id、整文件重写路径、两个写者损坏 JSONL 的复现；④lease 移植后在 NFS 实验台上跑通；⑤Windows ASR 的 VC++ 问题；⑥机器人风格 fake channel 下核心抽象的可行性 | 一份决策备忘录给你拍板 |
| **P2 测试骨架** | §5 的 1–6 项全部可用，并先用 cxp 自身验证格式差分工具（cxp 对自己必须零差异） | 骨架能跑出红绿 |
| **P3 纵向切片** | 每片 = 代码 + 黑盒场景 + 格式差分全绿；同一时间只有一个执行者负责一片，片内的普通修正不逐项请示 | 每片的场景与差分全绿 |
| **P4 发布验收** | 同一个 RC 上完成：真实 pi、打包产物、原生平台、双主机 NFS、真实集群演练；经你批准后做 live canary | 零未解释差异 + 全部门槛 |

P3 的切片顺序：
1. S1 安装 / doctor / 代理 / 资产管理器（Node、pi、登录、路线核验）
2. S2 存储 + lease + 服务（单主机、共享 home 接管、停用开关、各平台后端）
3. S3 Teams bootstrap → control chat → `new` → work chat → prompt → ACK → final → 卡片或 @ → MarkUnread
4. S4 steer/queue/cancel/retry/status、沉默提示、容量 continue、中断恢复、升级 drain
5. S5 镜像（本地 TUI ↔ Teams）、共用会话中继、导入/发布历史、park/unpark、追平
6. S6 附件进出、引用、ASR、公式
7. S7 Questions、model/thinking、fork、rename、stats、skills、Workflow
8. S8 历史 TUI
9. S9 pih/pi 自更新、跨机器委派与机器注册

---

## 7. 移植策略（防止重演"重写后不停擦屁股"）
- 默认**移植**：cxp v0.1.24 的 channel 接口与 Teams 适配器（含渲染器、对账、限流、读回退）、lease、代理栈、ASR、公式、服务管理、fake Graph、golden，连同它们的测试一起搬。
- 不移植：所有 legacy 迁移和兼容代码（v0.1.20 / rc.59 转换器、legacy hash、`.published` seal、boot 协议迁移桥）、beacon、第三方模型、Codex 专属的审批 broker / gateway / Desktop App。
- 需要改写的部分只在"Codex → pi"的边界：runtime 适配、镜像读取、输入语义、Questions 来源。改写以 P0 行为目录和格式基准为合同，不以旧代码为合同。

---

## 8. 风险清单
- pi 版本更新频繁：锁版本 + 合同测试门禁；兼容结果不提交到 main。
- pty 宿主方案依赖 pi 全屏模式的整屏重绘和扩展 API；pi 改动这些行为会影响共用体验。缓解：锁版本 + P1 探针变成长期合同测试。
- 无人接入时托管的 pi 仍在渲染，大量会话同时流式输出时可能超出 CPU 门槛：P1 实测，必要时向 pi 上游提无头渲染开关。
- 跨主机接入：v1 只做只读跟随 + ssh 提示。
- Telegram/Slack 的外部约束（§4.15 第 6 点）。
- Graph 配额与租户策略可能变化：保留读凭据回退和作用域节流。
- 老 glibc 集群上的 Node：需要准备回退构建。
- 同一 Teams 账号同时跑 cxp 和 pih：control chat 标题、marker 前缀必须区分，不能互相误认自己的消息。

---

## 9. 剩余待定事项
已裁定的见 §0.1。仍待定的：
1. **语言和宿主形态定稿**：P1 出数据后确认"Go daemon + pty 里的交互式 pi"。
2. **普通 `pi` 打开托管会话时的转接方式**：P1 验证可行做法后给你看效果。
3. 要不要导入现有 cxp 的 chat 绑定？默认不导入，pih 用新的 control chat，标题为 `🏠 Pi Control - <machine>`，marker 前缀改为 pih 专用。
4. 命令前缀：照搬 cxp 的 `helper`、`!`、`/` 前缀；cxp 里的 `cx`/`codex` 前缀别名是否改成 `pi`（默认改）。
