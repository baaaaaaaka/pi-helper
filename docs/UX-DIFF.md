# cxp → pih 用户体验差异清单（待逐条审批）

基准：cxp `v0.1.24`（你正在用的稳定版）。pih 是计划中的行为。

**怎么审批**：每条最后一行写 `同意` / `不同意` / 你的意见即可。标注"已批准"的是你之前定过的，只需确认。

**范围**：只列**差异**。没列出的行为一律和 cxp 完全一样，包括消息格式逐字照搬，只把指代 agent 的 Codex 换成 Pi。附录 A 列出了"保持不变"的主要部分，供你核对有没有漏。

**差异的四种类型**：
- 改名：只换名字，行为不变；
- 删除：pih 里没有这个功能；
- 变化：行为和 cxp 不一样；
- 限制：由 pi 本身决定、暂时做不到和 cxp 一样的地方。

---

## A. 名称与文案

### A1 命令名（改名）
- cxp：`cxp`，兼容名 `codex-proxy`。
- pih：`pih`，没有兼容名。
- 审批：兼容名 pi-helper

### A2 文案里的 "Codex" 换成 "Pi"（改名，已批准）
- 例子：`🤖 ✅ Codex answer` → `🤖 ✅ Pi answer`；`✅ Codex finished` → `✅ Pi finished`；`Codex is reconnecting` → `Pi is reconnecting`；帮助里的 "Codex session" → "Pi session"。
- 只换指代 agent 的词，其余一字不改。
- 审批：批准

### A3 control chat 标题（改名）
- cxp：`🏠 Codex Control - <机器名>`。
- pih：`🏠 Pi Control - <机器名>`。work chat 标题格式不变（`💬 <机器名> - <主题>`）。
- 审批：批准

### A4 文案里提到的本地命令（改名）
- cxp：帮助和提示里写 `cxp teams start`、`cxp skills install-builtin` 等。
- pih：全部换成对应的 `pih ...` 命令。
- 审批：批准

### A5 Teams 命令前缀（改名）
- cxp：`helper ...`、`!x`、`/x`、`cx x`、`codex x`、`helper: x` 都能用。
- pih：`helper`、`!`、`/`、`helper:` 不变；`cx`、`codex` 换成 `pi`（例如 `pi status`）。
- 审批：批准

### A6 群聊里唤起 agent 的写法（改名）
- cxp：群聊 work chat 里，同事要 @你本人或写 `@codex` 才会被当作给 agent 的输入。
- pih：`@codex` 换成 `@pi`，@你本人的规则不变。
- 审批：批准

---

## B. 安装与首次运行

### B1 一行安装命令（改名）
- cxp：`curl … codex-helper/main/install.sh | sh`，Windows 用 PowerShell 版。
- pih：同样形式，换成 pi-helper 仓库的地址；同样支持 Linux、macOS、WSL、Windows。
- 审批：批准

### B2 自动安装 agent（变化）
- cxp：缺 Codex 时自动装 `@openai/codex`；没有 Node 或 Node 太旧时自动准备私有 Node。
- pih：缺 pi 时自动装 pi，版本由 pih 锁定；Node 低于 22.19 时自动准备私有 Node，包括老 glibc 的集群节点。
- 审批：批准，另外 老 glibc 的集群节点 就不用考虑了：我想现在这些老的节点已经都被淘汰掉了

### B3 `pi` 命令指向谁（变化）
- cxp：把管理目录加进 PATH，`codex` 优先用 cxp 管理的那份；你另装的 codex 不受影响，只是不再优先。
- pih：同样的做法，`pi` 优先用 pih 管理的那份。如果你已经另外装了 pi（npm、nix 等），pih 不删也不改它。
- 审批：批准

### B4 首次运行流程（变化）
- cxp：只问一个问题：要不要用 SSH 代理。登录交给 Codex 自己。
- pih：先问要不要用代理；如果还没有任何可用的模型凭据，接着在终端里引导登录，列出 pi 支持的 provider（订阅登录或 API key），用 `pi auth login <provider>` 完成，然后自动检查是否可用。已经登录过就跳过。
- 原因：pi 支持很多 provider，需要选一个；登录必须在交互终端里做，Teams 里做不了。
- 审批：对于订阅，我希望能够提供一个接口，让用户可以执行一个命令就配置好 provider (这里要引导用户提供 key 以及验证 key 是否确实可用)。看一下本机 01a24f96-40de-7503-b077-f64ee15e1ee3 codex 对话中，inference hub 是怎么配置的，可以参考一下这个机制该如何设计。当然，inference 的机制只是一个参考：原因是我不希望在公开的 github repo 里面暴露任何和 inference hub 有关的信息：这是公司内部的秘密。并且未来可能不只需要支持 inference hub，可能会支持更多的平台。所以你要仔细思考一下这里该如何设计

### B5 企业内部模型端点（新增）
- cxp：无（第三方模型支持已删除）。
- pih：pi 原生支持自定义端点（`models.json`）。pih 提供 `pih models add` 之类的引导命令，不需要手改 JSON。
- 审批：可以，并且这里和上一条一样，最好能够提供一个用户一键运行的命令：这样的话对于用户来讲方便的多，相当于少一个步骤。当然如果这样会让命令太长的话，就值得商榷具体应该怎么做了。我希望维持一个平衡点：命令长度与便利性。如果命令长度太长，我就会考虑是否应该提供一个工具（在公司内网的 gitlab 上面），通过这个工具来维护 inference hub 里面的各种入口。

### B6 项目信任不再弹确认（变化，已批准）
- cxp：Codex 在新目录里的信任提示照常出现。
- pih：pih 托管的 pi 和装了桥接扩展的 pi（也就是你本机所有 pi）都不再弹信任确认。已经保存过的决定照常沿用；没有决定时默认信任。
- 注意：这会让你本机**直接运行的 pi** 也不再问信任。你明确拒绝过的目录保持拒绝。
- 审批：批准

### B7 审批提示（删除）
- cxp：本地默认手动审批 Codex 的操作；TUI 里 `Ctrl+A` 切换自动审批（AAA）；有 `cxp run --aaa`。
- pih：pi 本身没有审批机制，所以没有审批提示，也没有 `Ctrl+A` 和 `--aaa`。
- 审批：批准

### B8 Teams 一键配置脚本（改名）
- cxp：`teams-auth-bootstrap.sh/.ps1`：填 tenant 和 client ID → 设备码登录 → 校验 → 装后台服务 → 提示去 control chat 发 `help`。
- pih：步骤和提示完全一样，换成 pih 的地址。
- 审批：批准

额外的点：我觉得首次启动的时候，最好加一个推荐配置，询问用户是否应用：比如自动安装 pi subagent 插件（如果没安装的话），默认添加一些推荐的 system prompt。这里只是在设计的时候保留这样一个接口，暂时先什么都不做，我还没想好推荐配置的第一版是什么样的

---

## C. 模型与思考级别

### C1 `model list` 显示什么（变化）
- cxp：列出你的 Codex 账号能用的模型，通常十个左右。
- pih：pi 可能配置了多个 provider，模型很多。默认只列"已登录、可用"的模型；如果你在 pi 里限定过模型范围（`enabledModels`），先列这些。`model list all` 列全部。显示格式沿用 cxp，模型名写成 `provider/model`。
- 审批：批准。和前面一样，这里也需要思考一下需要对兼容 inference hub 以及更多模型做哪些其他设计

### C2 `model use <model>` 的写法（变化）
- cxp：完整模型 ID 或显示名，后面可以跟 effort。
- pih：另外接受 pi 自己的模型写法，例如 `sonnet`、`anthropic/claude-sonnet-4-5`、`sonnet:high`。有歧义时列出候选，不猜。
- 审批：批准

### C3 effort 与 pi 的 thinking level（变化）
- cxp：`effort status|list|set|reset`；显示为 `Reasoning effort: high`。
- pih：命令照旧，可选值换成 pi 的级别（off/minimal/low/medium/high/xhigh/max），另外接受 `thinking` 作为别名。显示文字保持 `Reasoning effort:` 不变。
- 我的建议：保持 cxp 原文；如果你更想显示 `Thinking level:`，在这里写明。
- 审批：批准。另外这里我想到一个问题：不同模型的 thinking effort 的名字/支持的裆位可能不一样，要思考下这个机制（包括 model json ）如何设计

### C4 运行中切换模型（变化，更顺滑）
- cxp：任务运行中 `model use` 会先中断当前任务，再用新模型续上；附着了 TUI 时拒绝切换（"Close the attached TUI before switching…"）。
- pih：从下一次模型调用开始用新模型，不中断当前任务；TUI 附着时也能切换。如果 P1 验证 pi 做不到运行中生效，就退回 cxp 的"中断后续上"做法，文案不变。
- 审批：我希望这里和 cxp 一样，立刻生效；如果 pi 有内置的实时切换模型/thinking effort 的功能，就用内置的功能，如果没有就想办法实现出来等价的功能

### C5 `default model/effort`（改名）
- cxp：管理未来启动和新 chat 的全局默认值。
- pih：同样的命令，写入 pi 自己的默认设置（`defaultModel`、`defaultThinkingLevel`）。改了之后，你直接运行 pi 时也会用这个默认值。
- 审批：批准

### C6 新 chat 的就绪消息（改名）
- cxp：`Model: Codex account default`、`Reasoning effort: model default`。
- pih：`Model: Pi default`、`Reasoning effort: model default`。
- 审批：批准

---

## D. 代理

### D1 代理本身（不变）
SSH 代理的选择、配置、`Ctrl+P` 切换、`proxy start/list/stop/prune/reset/doctor` 全部照搬，略。

### D2 `run` 的默认命令（改名）
- cxp：`cxp run --` 后面不写命令时启动 codex。
- pih：`pih run --` 后面不写命令时启动 pi。
- 审批：批准

### D3 代理覆盖的范围（变化，更广）
- cxp：Codex 的模型请求和 ChatGPT 控制面流量走代理。
- pih：pi 的所有 provider 请求、安装和下载（Node、pi、ASR 和公式资产）、浏览器登录都走同一个代理；本机回环地址不走代理。
- 审批：批准

---

## E. 历史 TUI 与本地使用

### E1 列出的会话（变化）
- cxp：列 Codex 会话（`~/.codex/sessions`）。
- pih：只列 pi 会话（`~/.pi/agent/sessions`），不显示 Codex 会话。
- 审批：批准

### E2 新建入口的名字（改名）
- cxp：会话列表第一项是 `(New Agent)`。
- pih：`(New Session)`。`Ctrl+N` 不变。
- 审批：批准

### E3 子 agent 展开（变化）
- cxp：`Ctrl+O` 展开 Codex 的子 agent 会话。
- pih：pi 原生没有子 agent。`Ctrl+O` 改为展开这个会话 fork 出来的子会话；如果某个扩展产生了子会话，也一并显示。
- 审批：批准

### E4 打开会话后关掉终端（变化，更好）
- cxp：在 cxp TUI 里打开会话：helper 在运行时，关掉 TUI 任务继续；helper 没在运行时，关掉 TUI 就结束 Codex。
- pih：在 pih TUI 里打开的会话，关掉终端窗口只是断开，任务继续在后台跑，随时可以重新接上。只有在 pi 里输入 `/quit` 才真正退出。
- 审批：那这样有个问题：后台运行的终端岂不是会越来越多，占用大量系统资源？这里要思考下如何优雅的处理，尽量不要占用太多系统资源

### E5 正在后台运行的会话有标记（新增）
- cxp：无。
- pih：会话列表里标出"正在运行（Teams）""正在运行（后台）"，选中后按 Enter 直接接上去，实时看到进展。
- 审批：我想不应该用文字，而是用不同颜色的前缀（emoji 或者方块之类的来标记），并且在 tui 某个地方说明这些标记都是怎么回事。原因是如果加上这些问题，那么 tui 的列表就会非常拥挤，根本看不清标题。你看一下会话列表的宽度就明白了

### E6 `Ctrl+A`（删除）
- 同 B7。
- 审批：批准

### E7 直接运行普通 `pi`（变化）
- cxp：直接运行的 `codex` 不经过 cxp 的代理和审批，但 Teams 仍能镜像它的会话。
- pih：直接运行的 `pi` 也会加载 pih 的桥接扩展。Teams 能看到它的进展，也能往里发消息；关掉它 pi 就退出，这是 pi 的原生行为。如果它要打开一个 pih 正在后台跑的会话，不会另开一份，而是转接到那个会话上。
- 审批：批准

### E8 pi 自己的升级提示（变化）
- cxp：Codex 由 cxp 管理版本。
- pih：pi 由 pih 锁定版本。pi 启动时自己的"有新版本"提示关掉；运行 `pi update` 会交给 pih 处理。
- 审批：这里设计不太好。如果有可能的话，最好能够有一种机制，在 pi 里面的更新和 pih --upgrade-pi ，或者 pi update 的更新路径是一致的：这样才不会造成用户的困惑，或者让用户找不到升级的按钮。思考一下怎么做的。

额外的内容：这里要思考下怎样让 tui 的性能尽可能地好：包括用户操作的延迟，启动的延迟，缓存设计等。能无缝的地方尽可能无缝，没加载完的时候就要显示正在加载，并且加载速度要尽可能快，减少用户等待时间；另外也要思考下 tui 启动 pi 之后，尽可能避免各种 pi tui 显示的问题（思考一下 tui 常见的坑）

---

## F. 本地 TUI 与 Teams 同时使用一个会话

### F1 基本体验（不变）
两边同时输入、TUI 实时显示进展、Teams 同步收到进展和最终答案、`helper queue` 独立排队、只取消指定的请求，这些都和 cxp 一样。

### F2 同一时刻只有一个终端能操作（限制）
- cxp：可以开多个 TUI 窗口附着同一个后台会话。
- pih：同一时刻只有一个终端能交互；第二个终端接入时会接管，前一个变成断开状态，和 `tmux attach -d` 一样。
- 审批：批准

### F3 中途接入时的显示能力（限制）
- cxp：无此问题。
- pih：会话由后台启动时，pi 不知道你的终端支持什么，只能先用保守设置，例如不显示内联图片。会话空闲时接入，会按你的终端无感重启一次，用户看不出来；运行中接入，要等这次任务结束后才切换到完整显示。
- 审批：批准。但是要仔细思考一下怎样做才能尽量不让画面破损

### F4 在 TUI 里 `/quit`（限制）
- cxp：退出 TUI 不影响后台任务。
- pih：`/quit` 会真的退出 pi，正在跑的任务按 pi 的原生方式中止；下一条 Teams 消息到来时自动重新启动这个会话。只想离开请直接关窗口，或用 pih 提供的"断开"快捷键。
- 审批：批准

### F5 共享 home 的另一台主机（限制）
- cxp：另一台主机上的 Codex 会话可以被 owner 主机的 helper 镜像。
- pih：镜像照旧。但不能从另一台主机直接接入 owner 主机上正在跑的会话，只能只读跟随；那台主机上会提示你 ssh 到 owner 主机后再接入。
- 审批：批准

### F6 第三方扩展弹出的对话框（限制）
- cxp：Codex 的提问在两边都能回答。
- pih：pi 主动提问（pih 提供的提问工具）在两边都能回答，格式和 cxp 一样。别的扩展弹的原生对话框只能在 TUI 里回答，Teams 只收到一条"正在等待 TUI 输入"的提醒。
- 审批：批准

### F7 没装桥接扩展的 pi（限制）
- 例如用 `pi --no-extensions` 打开的会话：Teams 只能只读镜像；发到这个 chat 的消息先排队，发一次说明，等那个 pi 关掉后再执行。
- 审批：批准

---

## G. Teams control chat

### G1 `codex update now`（改名）
- cxp：等进行中的任务做完，再升级 cxp 管理的 Codex CLI。
- pih：`pi update now`，等任务做完再升级 pih 管理的 pi。
- 审批：批准

### G2 `p` / `projects` 的含义（改名）
- cxp：列出"有本地 Codex 历史的目录"。
- pih：列出"有本地 pi 历史的目录"。编号、翻页、`1` 选择、`new`、`s`、`c <n>` 全部不变。
- 审批：批准

### G3 `ask`：在 control chat 里直接问问题（不变）
照旧，由 Pi 回答，使用控制聊天自己的模型和思考级别设置。
用户意见：我意识到一个问题：第一次启动 teams service 的时候，用户需要设置一下默认的 model 和 effort。pi 和 codex 不一样，没有系统下发的默认值

### G4 `skills` / `helper skills ...`（变化）
- cxp：管理装在 `~/.agents/skills` 的 skill 订阅。
- pih：pi 也读取 `~/.agents/skills`，所以 pih 管理**同一个目录**。cxp 管理的订阅在 pih 里显示为"由 cxp 管理"，只读不动，避免两个工具抢着同步同一个 skill。内置 skill 从 `cxp` 换成 `pih`。
- 审批：批准

### G5 `cxp skills migrate`（删除）
- 这是 cxp 从 `~/.codex/skills` 迁移旧 skill 的命令，pih 不需要。
- 审批：批准

---

## H. Teams work chat

### H1 `helper goal`（删除）
- cxp：`helper goal` / `helper goal <目标>` / `helper goal active` / `helper goal pause`，使用 Codex 原生的 goal 功能，Codex 会自己持续推进；回答下面带当前目标一行。
- pih：pi 没有对应的原生功能，所以删除。
- 如果你想保留，pih 可以自己实现"有目标时自动续推"，但这属于新行为，不在照搬范围内。请选：删除 / 自己实现。
- 审批：保留性批准。在代码里面保留这部分的注释，并且假设未来可能会新增这个功能：goal 很重要，但是我得再想一想 pi 里面使用 goal 的最佳实践

### H2 `helper stats` 的内容（变化）
- cxp：按"模型 × 服务档位"统计 token，附带缓存命中、上下文分析、速率限制信息（来自 Codex 记录）。
- pih：标题和版式照旧。内容换成 pi 能提供的：按模型统计 token（输入、输出、缓存读、缓存写）和**费用**，以及上下文占用。没有"服务档位"和"速率限制"这两部分，因为 pi 不记录。
- 审批：批准

### H3 容量不足、网络重连时的状态（变化）
- cxp：Codex 报"模型满载"时最多重试 10 次（有进展就重置计数）；重连时最多每 5 分钟显示一次 `Codex is reconnecting`。
- pih：pi 自己会自动重试（例如 529 overloaded）。重试期间显示同样格式的 `Pi is reconnecting`，频率限制不变。pi 的自动重试用完以后，再按 cxp 的规则只发 "continue" 续上。
- 审批：批准

### H4 模型满载时的重试计数（变化）
- 具体次数改为"pi 自己的重试 + pih 的续上"，用户看到的提示文案不变。如果你希望保持 cxp 的"最多 10 次"整体上限，在这里注明。
- 审批：批准

### H5 回答下面的附加行（变化）
- cxp：回答末尾可能有当前目标、当前模型两行。
- pih：只有当前模型一行（没有目标，见 H1）。模型写成 `provider/model`。
- 审批：批准。当然这里对 goal 的要求同前面的批注。

---

## I. 升级

### I1 pih 自身升级（改名）
- `pih upgrade`、TUI 静默更新、Teams 里 `helper update now|prerelease`、后台按 p0/p1/p2 自动更新，全部照搬 cxp 的规则。
- 审批：批准

### I2 升级 agent（改名）
- cxp：`cxp --upgrade-codex`、`--upgrade-codex-path`；Codex 太旧时自动升级。
- pih：`pih --upgrade-pi`、`--upgrade-pi-path`；pi 版本不满足要求时自动升级。
- 审批：批准

---

## J. 删除的功能（pi 没有对应物）

### J1 Codex 桌面 App 相关（删除）
- `cxp app`、`cxp app auth`、`--upgrade-codex-app`。pi 没有桌面 App。
- 审批：批准

### J2 已在 cxp 里删除或不需要的（删除）
- beacon、第三方模型 API、`helper reload`、`restore-thread`、`teams recover`；以及 Codex 专属的审批（AAA）、ChatGPT 网关。这些在 pih 里都没有。
- 审批：批准

---

## K. 与 cxp 共存

### K1 同一台机器、同一个 Teams 账号同时用 cxp 和 pih（变化）
- 两者完全独立：各自的 control chat（`🏠 Codex Control` 和 `🏠 Pi Control`）、各自的 work chat，互不读取、互不误认对方的消息。
- 审批：批准

### K2 不导入 cxp 的现有 chat（变化）
- pih 第一次启动时新建自己的 control chat，不接管 cxp 的 chat，也不导入 cxp 的会话。
- 审批：批准

### K3 跨机器委派分开（变化）
- 只有 pih 的机器之间能互相委派；cxp 的机器和 pih 的机器互相看不见。
- 原因：两边的 agent 不同，混在一起，委派到对方后跑的是另一种 agent，容易出错。
- 审批：批准

### K4 代理配置与 skills 是否共用（变化）
- 建议：首次运行时，如果发现 cxp 已有 SSH 代理配置，问一次"是否沿用"。skills 目录本来就共用（见 G4）。
- 审批：批准

---

## 附录 A：保持不变的主要部分（不需要逐条审批，发现漏项请指出）

- **Teams 交互**：control chat 与 work chat 的分工；所有命令的语法和别名（除 A5、A6）；编号导航与 10 分钟有效期；`new <目录>` 自动建目录；`c <n>` 导入旧会话；`st`、`d`、`m`；park/unpark 与自动 park（48 h、可按会话关闭）；`r <n>`；`fork`；`rename`、`rename hostname`；`helper close`；`helper publish-history [full]`；`helper file`；`helper queue`；`helper cancel/retry`（各种范围）；`helper status`；`helper unpause`；`shutdown`；`helper restart [now]`；`helper webhook ...`。
- **消息**：所有消息的文字、emoji、标签、版式、分片（`[part i/n]`）、接收回执追加在原消息下面、进度合并、final 只发一次、每个 final 都提醒（有 Workflow 卡片就发卡片，否则 @mention）并标为未读、沉默提示、排队提示 `⏳ Queued`、中断恢复提示、冻结（park）提示及其恢复说明、新本地会话检测提示、跨主机接管提示、帮助文本（只做 A2、A4 的替换）。
- **输入**：引用消息、附件、图片、语音（零配置 ASR，转写追加在原语音消息下面）、公式（零配置渲染，失败显示 TeX）、产物 manifest 自动上传、明文 API key 拒绝、重复 prompt 保护、自回声熔断、群聊规则（除 A6）。
- **追平与镜像**：本地会话镜像到 work chat；追平从检查点追到最新，没有时间窗，追平期间静默；park 的 chat 不轮询，本地有新活动时唤醒。
- **Questions**：格式（`❓ Qn`、选项、引用回答、`helper answer Qn`、跳过）、提醒和恢复规则。
- **服务与运维**：`pih teams status/doctor/control/auth/run/service .../path .../workflow .../stop/start`；Linux systemd 或 local-supervisor；macOS LaunchAgent；Windows 计划任务；WSL 计划任务 → 告知后 UAC → Startup 回退；共享 home 的自动接管、待机、停用开关。
- **代理**：见 D1。
- **历史 TUI**：两列布局、`[current]`、预览、搜索、`Ctrl+P` 代理切换、`Ctrl+K` skills、`Ctrl+U` 更新、`r` 刷新、`history list/show/open` 命令（除 E1–E8）。

---

# 第二轮：对你批注的回应（需要再审的条目）

已直接按你的批注记录、不需要再审的：A1 增加兼容名 `pi-helper`；B2 不再考虑老 glibc 节点；H1/H5 goal 先不做，但在命令表、数据模型和代码注释里预留位置（见 R9）；其余"批准"项照原文执行。

> 说明：本文档以后可能进入公开仓库，所以下面不写任何公司内部平台的名字、地址或模型清单，只描述通用机制。

### R1 一条命令配置 provider：provider 包（回应 B4、B5、C1）
**问题。** pi 的 provider 和模型配置散在 `models.json`、密钥、思考级别映射、缓存相关的请求头、是否走代理等好几处。公司内部平台还有自己的细节，例如部分模型需要会话亲和性才能命中缓存，同一个模型有多家供应商、价格不同。这些细节不能写进公开仓库，而且以后还会有别的平台。

**设计：pih 只提供通用的"provider 包"机制，具体平台的包放在内网仓库。**
- 一个 provider 包就是一个 git 仓库或一个 https 地址，里面是一份 pih 定义的清单，包含：
  - 端点和 API 类型；
  - 需要哪些密钥，以及给用户看的"去哪里拿 key"的提示；
  - 可选：从本机已有的位置导入 key，比如某个环境变量或某个本地 token 文件。这类声明只写在内网包里；
  - 模型列表，或者一个带 sha256 校验的模型目录地址；
  - 每个模型的思考级别映射、兼容性设置、额外请求头、上下文长度、价格；
  - 哪些模型必须走代理；
  - 推荐子集，以及推荐的默认模型和默认思考级别；
  - 验证方法：先列模型，再对几个推荐模型各做一次极短的生成。
- 用户只需要一条命令：`pih provider add <内网包地址>`。pih 会：
  1. 下载包，显示它会把 key 发到哪些地址；
  2. 能自动导入 key 就导入，导入不了就提示输入（不回显）；
  3. 验证 key 和推荐模型都能用，并报告哪些模型需要代理；
  4. 把配置写进 pi 的 `models.json`。key 本身不写进这个文件，而是写成 `"!pih secret get <名字>"`，pi 运行时向 pih 取；
  5. 如果你还没设过默认模型，用包推荐的默认值（也会问你，见 R6）。
- 以后自动同步：和 skill 订阅一样，每天检查包有没有更新（模型增减、价格、映射修正），`pih provider sync` 可以手动触发；更新后重新做一次轻量验证。
- 命令长度：只有一个地址参数，大约 60–80 个字符，内网 wiki 上给一行可复制的命令即可。你说的"内网 gitlab 上维护入口的工具"，就是这个包仓库本身：维护者在仓库里改清单，所有用户自动同步。需要更短的话，可以让内网仓库再提供一个一行安装脚本，内部调用这条命令。
- 安全：key 只发给包里声明的地址（照搬你在那次测试里用的"禁止发到非预期 origin、禁止重定向"做法）；添加包时显示一次将访问的地址。这是唯一的确认，之后不再打扰。
- 订阅类 provider（官方订阅登录）照旧走 `pi auth login <provider>`，pih 在终端里引导。
- `model list` 的显示：默认列"推荐且可用"的模型；多个 provider 混在一起时，名字后面带来源标签，例如 `GLM 5.3 (内网平台名)`、`GPT-6 Luna (OpenAI)`；`model list all` 列全部。价格只在 `model details <名字>` 里显示，不挤进列表。
- 审批：批准

### R2 不同模型支持的思考级别不一样（回应 C3）
- pih 对用户统一使用 pi 的级别名：off / minimal / low / medium / high / xhigh / max。
- 每个模型实际支持哪些级别，由 pi 的 `thinkingLevelMap` 决定（值为 null 表示这个级别不可用；xhigh 和 max 默认不开放，必须映射了才可用）。provider 包负责写对这份映射，例如某模型只接受 low/high/max。
- `effort list` 只列当前模型实际可用的级别。
- `effort set <级别>` 遇到当前模型不支持的级别：明确拒绝，并列出可用的级别。不像 pi 默认那样悄悄换成最接近的级别。
- 切换模型时，如果原来的级别新模型不支持：自动换成最接近的可用级别，并在回复里写明"已从 medium 调整为 high"。
- 某个级别被服务端拒绝时（实测确实会出现），pih 把它记为"该模型不支持此级别"，下次直接按上面的规则处理。同时提示你这个包的映射需要更新。
- 审批：批准

### R3 运行中立即切换模型和思考级别（回应 C4）
- pi 自带的 `setModel` / `setThinkingLevel` 只改"下一次模型调用"。当前正在生成的这一段回答，仍然用旧模型一直写完。
- 所以 pih 的做法是：
  - 切换时如果模型**正在生成回答**：中断这一段回答，用新模型从当前状态续上。续接提示和文案照搬 cxp。
  - 如果此刻正在**执行工具**（比如跑一个命令）：不打断工具，只修改设置，工具结束后的下一次模型调用就用新模型。
  - 空闲时：直接生效。
- TUI 附着时同样可以切换。cxp 里的"请先关闭 TUI 再切换"这条限制取消。
- 审批：直接用 pi 自带的 `setModel` / `setThinkingLevel`  就行，不用增加更多的机制

### R4 后台进程不会越积越多（回应 E4）
- 后台的 pi 进程只在两种情况下存在：正在干活，或者有终端接着它。
- 会话空闲、又没有终端接着，几分钟后（暂定 5 分钟）pi 进程自动退出，会话状态都在磁盘上，什么都不丢。
- 下次你接入，或者 Teams 来了消息，再秒级重新启动（启动期间显示"正在启动 Pi…"）。
- 另设一个总上限（例如同时最多 N 个后台 pi，N 按内存自动决定）。超过时先回收最久没用的空闲进程；正在干活的永远不回收。
- 效果：你开过一百个会话，后台常驻的也只有正在干活的那几个。这也顺带解决了 F3 的大部分问题：多数接入都是新起一个 pi，它直接按你的终端初始化。
- 审批：批准

### R5 会话列表用彩色标记，不用文字（回应 E5）
- cxp 的会话列宽只有 32–60 列，加文字会挤掉标题，你说得对。
- 标题前加一个**单列宽**的彩色符号：
  - 绿色 `●`：正在运行（Teams 发起）；
  - 蓝色 `●`：正在运行（本地或后台）；
  - 黄色 `●`：在等你回答问题或对话框；
  - 灰色 `○`：已关联 Teams，目前空闲；
  - 没有关联则不加符号。
- 不用 emoji。emoji 在不同终端里的显示宽度不一致，会把整列对齐打乱，这是 TUI 常见的坑。终端不支持颜色时，退化成 `R`/`T`/`?` 这类 ASCII 字母。
- 底部状态栏常驻一行简短图例；按 `?` 显示完整说明。
- 审批：批准

### R6 第一次启动 Teams 时设置默认模型（回应 G3）
- `pih teams setup`（一键配置脚本）最后一步：如果 pi 还没有默认模型，在终端里列出可用模型，标出推荐项（来自 provider 包），让你选一次模型和思考级别，写成 pi 的全局默认。
- 如果到了 Teams 里仍然没有默认值（比如跳过了这一步），第一次 `new` 时，helper 回一条模型列表让你用编号选，选完再创建 work chat。以后不再问。
- 审批：批准

### R7 升级路径统一（回应 E8）
**问题。** pi 自己会提示"有新版本，运行 `pi update`"；pih 又有 `pih --upgrade-pi` 和 Teams 的 `pi update now`。三条路径版本规则不一致，你会困惑。

**设计：只有一个版本规则，所有入口都走同一条升级路径。**
- 版本规则：pih 使用"通过了 pih 兼容测试的最新 pi 版本"。
- pi 自己的版本检查关掉，改由 pih 的桥接扩展在 pi 界面里显示同一位置、同一风格的提示："Pi x.y 可用，运行 `pi update`"。
- 下面这些入口全部调用 pih 的同一个升级动作，结果也一样：
  - 在终端运行 `pi update`（通过 pi 的 `selfUpdateCommand` 设置交给 pih）；
  - 在 pi 里输入 `/update`（桥接扩展注册的命令）；
  - `pih --upgrade-pi`；
  - Teams 的 `pi update now`。
- 如果上游已经发布了更新的版本，但还没通过 pih 的验证：提示里写"已是 pih 验证过的最新版本"；想抢先用，执行 `pi update --latest`。
- 升级时如果有会话正在后台干活：等它们完成再切换。正在打开的窗口继续用旧版本，下次启动用新版本。
- 审批：通过了 pih 兼容测试 这个检查有点多余了；只用最简单的让 pi 自己检查更新就好

### R8 TUI 的流畅度，以及接入 pi 时画面不坏（回应 E 组的补充和 F3）
**pih 自己的历史 TUI：**
- 启动先用缓存画出第一帧（最近的会话），目标 100 ms 内出现；完整索引在后台补齐，补齐过程中列表不跳动，选中项保持不变。
- 预览、搜索、刷新都在后台进行，按键始终立刻响应。还没准备好的地方显示"正在加载…"，绝不显示别的会话的内容（照搬 cxp 已经打磨过的做法）。
- 网络相关的事（检查更新、同步 provider 包和 skills）全部放在第一帧之后，失败也不拖慢启动。
- 缓存都可以重建，有大小上限；损坏就丢弃重建，不报错打断你。

**从 pih 进入 pi、离开 pi 时（最容易出问题的地方）：**
- 按 Enter 进入时，先显示"正在启动/接入 Pi…"，pi 画出第一屏后再切换过去，中间不出现空白或残影。
- pih 在中间记录 pi 打开过的终端模式：全屏、鼠标、括号粘贴、键盘协议、光标显示、同步输出等。
  - 断开时把你的终端恢复干净，不会留下鼠标乱码或光标消失；
  - 重新接入时先恢复这些模式，再让 pi 整屏重绘。

  这正是 tmux 处理的那一类问题，也是"画面破损"最常见的来源。
- 接入时把 pi 的窗口尺寸设成你终端的大小，并触发整屏重绘；之后你调整窗口大小也同步过去。
- 终端发回来的应答（颜色查询、能力查询等）原样交给 pi。pi 在后台启动、还没有终端时，由 pih 代答一组保守的值，pi 不会卡住等待。
- 其他已知的坑都要验收：SSH 下 ESC 键延迟、tmux 里套 pih、Windows 终端、中文和 emoji 宽度、Ctrl+Z 挂起、粘贴大段文本、终端很窄或很矮。
- 审批：批准。这里要想办法添加并进行充分的测试

### R9 goal 预留（回应 H1、H5）
- v1 不实现。
- `helper goal ...` 会回复"这个 helper 版本还没有 goal 功能"（沿用 cxp 对未开放命令的统一回复格式）。
- 命令表、消息目录、回答附加行（H5）、数据模型都给 goal 留好位置，代码里注明"预留给 goal"。以后你想好了 pi 上 goal 的最佳实践，再按同样的方式审批。
- 审批：批准

### R10 首次启动的"推荐配置"入口（回应 B 组补充）
- 首次运行流程最后预留一步："是否应用推荐配置？"，内容包括比如安装 pi 子 agent 插件、加入推荐的 system prompt。
- 推荐配置也是一个可同步的包（和 R1 的 provider 包同一种机制），v1 内容为空。为空时这一步不出现，不打扰你。
- 审批：批准
