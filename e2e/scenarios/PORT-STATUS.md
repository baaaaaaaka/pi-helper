# M25 移植状态

M25 尚未达到完整验收。已登记 39 个有冻结 golden 的场景和 3 个直接断言场景。
`LINKS` 和 `TEAMS-READ` 沿用 cxp 源测试的直接断言。
`COEXISTENCE` 是覆盖 K1、K2 的 pih 专属场景。
strict 覆盖检查报告 53/74 个 UX-DIFF 条目和 123/162 份场景 golden 没有映射。

最终离线容器运行了 42 个真实场景，3 个通过，39 个失败。
`WAKE-SYNTAX` 匹配冻结 golden，`LINKS` 和 `COEXISTENCE` 的直接断言通过。
38 个场景报告字面差分，`TEAMS-READ` 在直接断言阶段失败。

## 移植变更

- cxp 的 fake app-server 改成 Pi 的 OpenAI 兼容测试 provider。用实际 HTTP 请求、流屏障和 Graph 可见事件代替 Codex 调用记录、脚本延迟和固定休眠。
- `cxp teams run` 改成 `pih daemon run`。停止 Teams 的场景观察 daemon 中 Teams lease 停用，daemon 仍服务本地会话。
- 首次启动场景用只读 SQLite 查询等待 outbox 清空，用文件身份检查重启前后是否为同一个 store。
- 工作区场景写入 Pi v3 JSONL，保留固定时间、原始父链和历史前缀。分页场景放入 50 条系统消息以跨越 pih 请求的 50 条一页。
- 原场景中的 Codex 原生 goal 执行和目标状态检查改为 R9 的未开放回复及零模型调用。排队场景沿用 cxp 对第二条回执的归一化。
- `APPROVED-DIFFS.md` 登记 H5 的模型附加行和 R9 的首条 goal 回复。其余 H5、R9 差异尚未逐行登记。冻结 MANIFEST 与 cxp golden 原样保留。

## 已定位的非格式失败

| 场景 | 实际差异和原因 |
|---|---|
| `DASH-FLOW` | `p` 显示没有本地工作区。生产 `internal/core/engine/transcript/discover.go` 的扫描只接受 `rollout-*.jsonl`，原生 Pi 会话文件因此未进入列表。后续的编号选择、导入和续接未执行到。 |
| `TAKEOVER-KILLED` | B 接管后读到了等待任务。聊天收到 `Pi did not start this request (host exited unexpectedly exit status 1)`，没有 final。Pi host 的退出原因待查。 |
| `R-4-29` | 队列中的 B、C 均完成。A 收到 `Pi reported an error … unknown error`，缺少一次明确的中断提示。 |
| `PARK-POLICY` | `pih teams service park` 返回 unknown command。Teams 聊天入口与 CLI 路径分开验证。 |
| `NOTIFY-WH`、`NOTIFY-WH500`、`NOTIFY-WHDOWN` | `pih teams workflow enable` 返回 M24 配置入口未实现。卡片投递和回退断言尚未执行到。 |
| `TEAMS-READ` | 第一个 `pih teams read` 返回结构化读取错误，fake Graph 收到 0 请求。独立 CLI 的 Graph reader 未接到 daemon 使用的离线 HTTP 接缝。 |
| `DELETED-CLI` | Teams path 返回 M24 未实现。设备码登录尝试外部 URL 并被容器内不可达代理阻断。read-status 的前缀与基准不同。 |
| `CMD-CONTROL-FORMS` | `pi p` 返回工作区列表，cxp 的 `cx p` 返回 continue 用法。G2 批准工作区数据源的变化，该命令别名语义差异仍在差分中。 |
| `SHUTDOWN-FORMS`、`STOP-START` | stop 与 start 的输出是 `Teams is stopped.` 和 `Teams is enabled.`。缺少冻结输出中的停用来源、执行主机、重启指引和重复操作提示。 |
| `CMD-MODEL-CTL` | Control 的真实模型请求使用 `quick` 和 `low`。本次运行的进程树 CPU 为 5.64 s，超过 M20 的 5 s 场景预算。 |
| `R-4-paging` | Pi 按顺序得到两页任务。最终运行的 M20 `no-loop` 检查发现一秒内读取同一聊天 12 次，上限为 10。 |

## Golden 差分

离线容器使用 Node 22.21.1 和 Pi 1.8.0。以下表补充具体格式差异。
上表的故障场景也保留完整比较输出。逐行差分见验收日志的 `GOLDEN <ID>`。
多个成功发出答案的场景共同缺少两项内容。回答末尾缺少 H5 的
`model - fake/probe` 附加行，M20 transcript 缺少 cxp 的调用诊断段。

| 场景 | 差分中可见的内容 |
|---|---|
| `R-1-2-3` | 原消息 ACK、一次模型请求和一次 final 的断言通过。差分为 H5 分隔线、`model - fake/probe` 及调用诊断段。 |
| `CMD-CLOSE`、`DUP`、`ENTRY-FRESH`、`PARK-CTL`、`RESTART`、`R-5`、`R-5a-crash`、`R-11`、`R-12`、`R-36`、`R-43`、`NOTIFY-BURST`、`NOTIFY-NOWH` | 回答的分隔线、模型附加行和 cxp 调用诊断段缺失。相关投递、重试、停用、分片和通知断言由各场景独立检查。 |
| `R-5b` | 上述回答差异之外，status 多出 `Auto park: on.`。 |
| `R-6` | 上述回答差异之外，第三条排队回执的文案及展示时序不同。第二条使用 cxp 的既有归一化。 |
| `R-7` | 上述回答差异之外，回声 fixture 中的 agent 标签和隐藏 marker 与冻结文本不同。 |
| `R-4-paging` | 上述回答差异之外，跨页所需的 20 条额外系统消息出现在实际 transcript 中。 |
| `R-20-33` | 基准中的 goal 检查通知及目标状态行缺失。若干回复的消息编号和正文位置随之变化。 |
| `CMD-HELP`、`DELETED-CMDS`、`CMD-WORK-FORMS` | 帮助中的 stats 摘要、goal/skills 命令项、Control cancel 提示及错误指引有文字变化。部分 Work 状态回复多出 auto park 字段。 |
| `CTL-ATTACH` | 附件拒绝说明中的支持范围、命令和路径文字不同。 |
| `CMD-MODEL-CTL` | 模型列表、设置摘要及内部调用段从 cxp 的模型和 effort 文本变化为 Pi 实际结果或缺失。 |
| `CMD-GOAL` | 首条未开放回复已按 R9 调整。被冻结的原生 goal 创建、激活、暂停、自动执行和相关回复仍在差分中。 |
| `EDIT-LABEL` | 原消息标签、原附件和图片、每条消息一次 PATCH 的断言通过。差分包括模型附加行、Work 状态及文件资产记录。 |
| `GROUP-CMDS` | 群聊用 `@pi` 触发并获得引用回执。Work 标题保留初始名称，基准使用首条群聊请求标题。 |

## 尚未移植的冻结场景

以下 ID 对应 MANIFEST 的 `internal/e2e/scenarios/<目录>/testdata/<ID>.golden`。
它们尚未运行，具体故障状态未知。其中 `ENTRY-MIGRATE*`、`ENTRY-AUTOMIGRATE`
和 `ENTRY-CONTROLSEEN` 依赖 cxp 旧版状态迁移。保留这些 ID 的缺项，供裁定哪些旧数据场景应撤销登记。

- `chats`（10） `DUP-EDGE`, `F-MIR-8`, `F-RND-8`, `F-RND-9`, `F-TRN-14`, `R-26`, `R-37`, `R-37-out`, `SEND-FILE`, `VOICE`
- `commands`（19） `CMD-DEFAULT`, `CMD-DEFAULT-CONFIG`, `CMD-EFFORT`, `CMD-FORK`, `CMD-MODEL`, `CMD-SKILLS`, `CMD-STATS`, `CTL-QA`, `CTL-QA-RESTART`, `CTL-QA-VOICE`, `FORK-CRASH`, `FORK-CTL`, `FORK-RUNNING`, `GOAL-ARTIFACTS`, `MODEL-SHOWN`, `MODEL-SWITCH-BUSY`, `SKILLS-PUSH`, `STATS-RESETS`, `WEBHOOK-CTL`
- `cost`（2） `IDLE`, `INBOX`
- `crash`（5） `B-5`, `CATCHUP-CRASH`, `INT-NOTICE`, `NEW-CRASH`, `THROTTLE-CRASH`
- `dashboard`（8） `CONTROL-RECREATE`, `DASH-ORDER`, `IMPORT-AGAIN`, `IMPORT-CRASH`, `NEW-MKDIR`, `PUBLISH-HISTORY-CLI`, `SEND-FILE-CLI`, `WORK-RECREATE`
- `delegation`（2） `DELEG-RESTART`, `DELEG-RT`
- `edits`（8） `EDIT-FREEZE`, `EDIT-GENERATED-TITLE`, `EDIT-RENAME`, `EDIT-TITLE`, `EDIT-TITLE-HELD`, `EDIT-TITLE-RESTART`, `EDIT-UNREAD`, `EDIT-VOICE`
- `entry`（20） `AUTH-SCOPES`, `BREAKER-BACKLOG`, `CATCHUP-LIVE`, `CLI-READONLY`, `ENTRY-AUTOMIGRATE`, `ENTRY-CONTROLSEEN`, `ENTRY-MIGRATE`, `ENTRY-MIGRATE-FENCED-IMPORT`, `ENTRY-MIGRATE-IMPORT-CRASH`, `ENTRY-MIGRATE-MISSING-DB`, `ENTRY-MIGRATE-RESTART`, `ENTRY-MIGRATE-TAKEOVER`, `ENTRY-OLDANSWER`, `ENTRY-RESUMECHECK`, `ENTRY-WATCHDOG-LEGACY`, `ENTRY-WATCHDOG-RUNTIME`, `RUN-INTERVAL`, `RUN-ONCE`, `STATUS-SOURCE`, `STATUS-VERSIONS`
- `faults`（2） `GRAPH-OUTAGE`, `SETUP-ERR`
- `lifecycle`（6） `BREAKER`, `CODEX-MANAGED`, `CODEX-UPGRADE`, `NO-WINDOW`, `PARK`, `RESTART-DRAIN`
- `notify`（1） `WORKFLOW-LIVE`
- `restart`（4） `MIR-BAD-RECORDS`, `MIR-PROGRESS-CATCHUP`, `MIR-REWRITE`, `R-9-10`
- `sharedhome`（17） `KILL-SWITCH`, `MOVED-HOME`, `MOVED-LIVE-BOTH`, `MOVED-LIVE-STOPPED`, `PAUSE-ALIAS`, `SERVICE-STANDBY`, `SHUTDOWN`, `STANDBY-LOCKED`, `STANDBY-TAKEOVER`, `STOP-RESTART`, `STOP-SHARED`, `TAKEOVER-BATCH`, `TAKEOVER-CRASH-MID`, `TAKEOVER-LEFTOVER`, `TAKEOVER-SAME-HOST`, `TAKEOVER-SIMULTANEOUS`, `TAKEOVER-THAW-EARLY`
- `turns`（19） `ACTIVE-WRITER`, `ACTIVE-WRITER-RESUME`, `CANCEL-CMDS`, `CAP-CONTINUE`, `CAP-RETRY`, `CAP-WINDOW`, `CHILD-GUARD`, `CODEX-CONFIG`, `CODEX-LOST`, `FORMULA`, `RETRY-CMDS`, `RETRY-STATUS`, `SHARED-INPUT`, `SHARED-LOCAL-FIRST`, `SHARED-NEW-TUI`, `SILENCE`, `TURN-PROGRESS-BATCH-CRASH`, `TURN-PROGRESS-INTEGRITY`, `TURN-UNPHASED`

### cxp 无 golden 的源场景

静态 ID 清点中还有以下场景没有 golden，也没有对应移植。源目录中由参数组合生成
的测试仍需逐项对照，静态 ID 清点无法覆盖它们。

- `commands` `SKILLS-SQLITE-UPGRADE`
- `delegation` `DELEG-SQLITE-UPGRADE`
- `entry` `AGENT-RUNTIME`、`ENTRY-MIGRATION-STOPPED-WATCHDOG`、`ACCEPT-REALSTORE`、`SHADOW-REALDATA`、`TEAMS-READ-PROXY`、`ENTRY-TYPED-SQLITE-UPGRADE`
- `faults` `UNKNOWN-PROGRESS`、`UNKNOWN-READBACK`
- `lifecycle` `CODEX-AUTO-UPGRADE`、`CODEX-AUTO-UPGRADE-FAIL`、`CODEX-MANUAL-UPGRADE`
- `notify` `NOTIFY-SQLITE-BACKLOG`、`NOTIFY-SQLITE-CARD-CRASH`
- `restart` `MIR-RECOVERY-BATCH`
- `turns` `TURN-UNKNOWN-BATCH`、`NATIVE-GOAL-QUIET`、`QUESTIONS-CANCEL`、`QUESTIONS-ASYNC-CANCEL`、`QUESTIONS-RESTART`、`QUESTIONS-ROUTING`、`QUESTIONS-SYNC`、`QUESTIONS-MARKER-MOVE`、`QUESTIONS-ASYNC`、`QUESTIONS-TUI`

### 待裁定

- M20 的 transcript 包含 Teams 和 CLI 内容。cxp golden 还记录 `== codex turns`
  诊断，包括 Codex 模型、努力级别和 prompt。已独立检查真实 Pi 模型请求。
  是否需要 M20 输出 Pi 诊断，以及历史诊断如何参加字面差分，需要确定。
- 旧 cxp 存储迁移、原生 goal、Codex 自更新测试仍保留在冻结清单。
  它们的适用范围需要单独裁定。
