# M25c 移植状态

合并基点是 master `5fd263c8`，合并提交为 `1049249`。
strict 清点为 **154/154** 个适用冻结场景和 **74/74** 个 UX 条目。
8 个旧迁移场景按既有 owner 裁定撤销。三项原生 SQLite 入口场景保留在清点中。
合并后 master 继续推进到 F4。该批生产代码及其待解冲突不属于本报告的运行基点。

## 移植变化

- F1 的原生 Pi transcript、F3 的接管与中断断言和 M25b 的模型请求次数及用户可见行为共同保留。
- 在 M25b 的 112 项之外新增 42 项冻结场景。另有 5 个 F1 与 M25b 重复登记的既有场景，合并项为 `IMPORT-AGAIN`、`IMPORT-CRASH`、`R-9-10`、`MIR-PROGRESS-CATCHUP`、`MIR-REWRITE`。重复定义与未再使用的旧 fixture helper 已删除。
- cxp fake app-server、Codex rollout、rc.59 JSON/legacy owner launcher 改为真实 Pi、fake model、Pi v3 JSONL、SQLite、Teams lease 和本地监督器。事件检查保留 Graph 请求、模型次数、进程切换与持久化证据。
- `ENTRY-OLDANSWER` 将已送达的 final 置为 SQLite 的 sending 状态。`ENTRY-RESUMECHECK` 插入原生 transcript 检查点及 Graph 历史。`ENTRY-WATCHDOG-LEGACY` 直接安装并运行本地 SQLite 监督器，以 Graph 请求和子进程版本验证接管与升级。
- 冻结 golden 继续做 SHA-256 校验。场景标题、输入文本、原生启动顺序和标记有夹具差分，仍保留于原始日志。这些差分未追加到批准登记。

## 离线结果

用 README 的容器方式运行，挂载本地 Go 1.26.3、Node 22.21.1、Pi 1.8.0。首次全包命令遇到 Go 默认 10 分钟超时，其余场景分两批用 `-timeout=30m` 补跑。收紧断言的场景单独复跑。下表使用每个场景最近一次完整结果。缺少前置事件的场景可能还有断言尚未执行。

适用冻结场景共 **154** 个场景中 **32 通过，122 失败**。pih 补充场景共 **13** 个场景中 **6 通过，7 失败**。合计 **167** 个场景中 **38 通过，129 失败**。冻结失败中 76 项归为生产缺陷，46 项涉及已批准差异。

通过的冻结场景为 `CMD-CLOSE`、`CMD-CONTROL-FORMS`、`CTL-QA-RESTART`、`DASH-FLOW`、`DUP`、`IDLE`、`IMPORT-AGAIN`、`IMPORT-CRASH`、`KILL-SWITCH`、`NEW-CRASH`、`NOTIFY-BURST`、`NOTIFY-NOWH`、`NOTIFY-WH`、`NOTIFY-WH500`、`NOTIFY-WHDOWN`、`PARK-CTL`、`PARK-POLICY`、`R-1-2-3`、`R-11`、`R-12`、`R-36`、`R-43`、`R-5`、`R-5a-crash`、`R-6`、`RESTART`、`TAKEOVER-KILLED`、`TAKEOVER-SAME-HOST`、`TAKEOVER-SIMULTANEOUS`、`THROTTLE-CRASH`、`WAKE-SYNTAX`、`WORKFLOW-LIVE`。

通过的 pih 补充场景为 `COEXISTENCE`、`LINKS`、`RUN-DEFAULT-PI`、`TEAMS-READ`、`TERMINAL-CTRL-A`、`TERMINAL-QUIT`。

### 生产缺陷

下表记录合并树的行为和定位。涉及事件次序的条目保留了复现疑问。

| 场景 | 定位 | 现象 |
|---|---|---|
| `ACTIVE-WRITER` | internal/core/piagent/run.go `hostStartFailure` 与 internal/core/engine/runner_retry.go `waitForWriter` | 离线行为断言通过。只发一次不含路径的排队说明，释放后在原会话执行一次。冻结 transcript 仍要求拒绝并手动重发，且夹具输入和原生镜像记录不同。 |
| `ACTIVE-WRITER-RESUME` | internal/core/piagent/run.go `hostStartFailure` 与 internal/core/engine/runner_retry.go `waitForWriter` | daemon 重启后的行为断言通过。只发一次排队说明，释放后在原会话执行一次。冻结 transcript 仍要求拒绝并手动重发，且夹具输入和原生镜像记录不同。 |
| `AUTH-SCOPES` | internal/cli/teams.go `newTeamsAuthConfigCmd` | 拒绝超范围 Graph 权限，但配置入口的拒绝答复与冻结格式不同。 |
| `B-5` | node/pih-control/src/submission.ts `Submissions` 与 internal/core/piagent/run.go `awaitRun` | 离线行为断言通过。宕机前出现中间进度，重启后发出中断说明一次，继续使用原会话。冻结 transcript 的聊天顺序、夹具输入和模型附行仍有差分。 |
| `CAP-CONTINUE` | internal/core/engine/runner_retry.go `retryInput` 与 internal/core/piagent/lookup.go `outcome` | 529 后调用 provider 三次，只发布一个最终答复。Pi 在首次 HTTP 529 前已持久化输入，两次续跑均发送 `continue`。夹具把首次 529 当成提交被拒，仍断言第二次请求带原 prompt；冻结 transcript 也有差分。 |
| `CAP-WINDOW` | internal/core/engine/runner.go `failureRetry` 与 internal/core/piagent/lookup.go `outcome` | 离线行为断言通过。旧窗口到期后仍可续跑并得到一次最终答复。冻结标题、容量说明和模型附行仍有差分。 |
| `CATCHUP-CRASH` | internal/core/engine/mirror.go `mirrorRead`、internal/core/engine/announce.go `announcePass` | 中断后验证了回读和逐条去重。追平期间另有 1 次 owner mention；上限为 0。两次宕机后观察到 2 条格式有效且去重的投递不确定通知，符合上限 4 条。 |
| `CHILD-GUARD` | internal/app/hostprocess.go `hostPool.spawn`、internal/cli/teams_stop.go `teamsStop` | Pi 子进程没有 CLI 环境或身份标记。工具调用 teams stop 和 pause 返回 0，stop 创建了 DISABLED，首个回合的最终答案和后续回合都未出现在 Teams。 |
| `CLI-READONLY` | internal/cli/teams.go `newTeamsDoctorCmd` | doctor --live 验证了 /me，但未读控制聊天的 messages 路由。 |
| `CMD-DEFAULT` | internal/core/engine/defaults.go `defaultModelSet`、`newChatThread` | 全局 selector 或 thinking 默认值与原生 Pi 配置不一致。新 Work 实际使用的模型及 thinking level 见结果。 |
| `CMD-DEFAULT-CONFIG` | internal/core/engine/defaults.go `defaultModelSet`、`newChatThread` | 全局 selector 或 thinking 默认值与原生 Pi 配置不一致。新 Work 实际使用的模型及 thinking level 见结果。 |
| `CMD-FORK` | internal/core/engine/fork.go `forkPrepare` 与 internal/core/engine/import.go `importFinish` | 子聊天已创建，但导入完成标记缺失，或前置历史没有完整出现，后续请求受阻。 |
| `CMD-MODEL` | internal/core/engine/modelcmds.go `modelAndEffort` | 把 fake/quick:low 整体作为模型查找并报未知，未切换配置。 |
| `CMD-SKILLS` | internal/core/engine/commands_ext.go `cmdSkills` | 真实 Teams 运行答复 Skills are not available，未走订阅、安装和手工修改保护。 |
| `CMD-STATS` | internal/core/engine/stats.go `usageOf` | 原生会话已有 assistant usage，统计仍通过 Codex usage cache 读取，Work 和 Control 报无 usage。 |
| `CODEX-CONFIG` | node/pih-host/src/host.ts `refreshPromptFiles` | 离线行为断言通过。运行中保留旧 APPEND_SYSTEM.md，下一条请求加载更新。冻结 transcript 的夹具与模型附行仍有差分。 |
| `CODEX-UPGRADE` | internal/core/engine/upgrade.go `cmdCodexUpdate` | 外部安装的 Pi 已被拒绝升级，但答复仍建议 Codex 专属参数 `--codex-path`，与 I2 不符。 |
| `CONTROL-RECREATE` | internal/cli/teams.go `newTeamsCmd` | 子命令保留为 M24 占位；确认、目标或历史参数无法进入冻结的 CLI 流程。 |
| `CTL-QA-VOICE` | internal/core/engine/annotations.go `labelVoice`、internal/core/engine/runner.go `voiceFailure` | 离线复测收到 Control 消息，模型调用为 0。转录和语音路由仍需在入站处理层定位。 |
| `DASH-ORDER` | internal/core/engine/stats.go `usageOf` | 原生会话已有 assistant usage，统计仍通过 Codex usage cache 读取，Work 和 Control 报无 usage。 |
| `DELEG-RESTART` | internal/cli/teams.go `newTeamsCmd` | `teams run --machine-registry` 拒绝参数，注册、SDK 委派和机器 inbox 验证在启动处结束。 |
| `DELEG-RT` | internal/cli/teams.go `newTeamsCmd` | `teams run --machine-registry` 拒绝参数，注册、SDK 委派和机器 inbox 验证在启动处结束。 |
| `EDIT-GENERATED-TITLE` | internal/core/piagent/run.go `Adapter.Run` | 离线复测只有普通答复的模型调用。仍缺隔离的标题请求和原会话标题持久化。 |
| `EDIT-TITLE-HELD` | internal/core/piagent/run.go `Adapter.Run` | 离线复测只有普通答复的模型调用，未到达标题流屏障，无法验证手工改名时取消。 |
| `EDIT-TITLE-RESTART` | internal/core/piagent/run.go `Adapter.Run` | 离线复测只有普通答复的模型调用，未到达标题流屏障，无法验证重启时取消。 |
| `EDIT-UNREAD` | internal/core/engine/mirror.go `mirrorRead`、internal/core/engine/notify.go `notifyLoop` | 在线通知及未读编辑断言通过。冻结记录里的探测会话新增通知和本地完成通知未单独发出。 |
| `EDIT-VOICE` | internal/core/engine/annotations.go `labelVoice`、internal/core/engine/runner.go `voiceFailure` | 离线复测收到原始回执，释放 ASR 夹具后仍无模型调用。转录和语音路由仍需在入站处理层定位。 |
| `ENTRY-OLDANSWER` | internal/core/engine/sender.go `reportUnknown`、internal/core/engine/receive.go `classify` | 两次重启保留同一 Graph 消息 ID，只有 1 次最终 POST 和 1 次模型调用。首次恢复已投递的答案期间仍发出了 Delivery unconfirmed。 |
| `ENTRY-WATCHDOG-LEGACY` | internal/service/local_linux.go `serveLocal`、internal/cli/selfupdate.go `activeExecutable` | local-supervisor 与 v9.9.0 子 daemon 正常启动。运行中激活 v9.9.1 后同一监督器的子 daemon 仍是 v9.9.0。 |
| `ENTRY-WATCHDOG-RUNTIME` | internal/service/local_linux.go `serveLocal`、internal/cli/selfupdate.go `activeExecutable` | local-supervisor 与 v9.9.0 子 daemon 正常启动。运行中激活 v9.9.1 后同一监督器的子 daemon 仍是 v9.9.0。 |
| `F-MIR-8` | internal/core/engine/mirror.go `renderMirrorMode`、internal/core/engine/transcript/pi_tracker.go `Tracker.ReadPi` | 本地 Pi JSONL 里的 citation canary 和 citation_entries 传到了 Teams。 |
| `F-TRN-14` | internal/core/engine/envelope.go `codexInput` | 提交给 Pi 的提示还引用 `cxp skill` 和 `cxp delegate`，应使用 pih 对应名称。 |
| `FORK-CRASH` | internal/core/engine/fork.go `forkPrepare` 与 internal/core/engine/import.go `importFinish` | 子聊天已创建，但导入完成标记缺失，或前置历史没有完整出现，后续请求受阻。 |
| `FORK-CTL` | internal/core/engine/fork.go `forkPrepare` 与 internal/core/engine/import.go `importFinish` | 子聊天已创建，但导入完成标记缺失，或前置历史没有完整出现，后续请求受阻。 |
| `FORK-RUNNING` | internal/core/engine/fork.go `forkPrepare` 与 internal/core/engine/import.go `importFinish` | 子聊天已创建，但导入完成标记缺失，或前置历史没有完整出现，后续请求受阻。 |
| `GRAPH-OUTAGE` | internal/core/engine/mirror.go `mirrorRead`、internal/core/engine/notify.go `notifyLoop` | Graph 故障前，探测会话回答已镜像，预期的独立完成通知未到。测试因此未进入后续恢复断言。 |
| `HISTORY-PI` | internal/cli/commands_pending.go `newHistoryCmd` | CLI 返回 history index (M17) is unavailable，原生历史列表不可用。 |
| `INBOX` | internal/cli/teams.go `newTeamsCmd` | `teams run --machine-registry` 拒绝参数，注册、SDK 委派和机器 inbox 验证在启动处结束。 |
| `INSTALL-ENTRYPOINTS` | 仓库根目录 `install.sh`、`install.ps1` 安装入口 | 合并树没有这两个入口，无法验证冻结安装脚本的行为。 |
| `MIR-BAD-RECORDS` | internal/core/engine/transcript/pi_tracker.go `Tracker.ReadPi` | 带大图、工具记录和未知记录的 Pi JSONL 之后，下一条有效回答未镜像。 |
| `MIR-REWRITE` | internal/core/engine/rename.go `autoName` | 原生文件替换后未重建聊天或重复旧记录，但完成通知的聊天标题改成了替换记录的请求标题。 |
| `MODEL-SWITCH-BUSY` | internal/core/engine/receive.go `ackHeld`、internal/core/engine/silence.go `textQueuedAck` | 忙碌时后续请求未得到冻结的排队确认，模型切换流程因前置条件缺失而终止。 |
| `MOVED-HOME` | internal/core/engine/takeover.go `supersededBy`、`standDown` 与 internal/app/hosts.go `hostPool.acquire` | 复制或迁移后的新节点取得 Teams 权限，未继续回答原会话，或旧节点未发布预期退让与已处理提示。 |
| `MOVED-LIVE-BOTH` | internal/core/engine/takeover.go `supersededBy`、`standDown` 与 internal/app/hosts.go `hostPool.acquire` | 复制或迁移后的新节点取得 Teams 权限，未继续回答原会话，或旧节点未发布预期退让与已处理提示。 |
| `MOVED-LIVE-STOPPED` | internal/core/engine/takeover.go `supersededBy`、`standDown` 与 internal/app/hosts.go `hostPool.acquire` | 复制或迁移后的新节点取得 Teams 权限，未继续回答原会话，或旧节点未发布预期退让与已处理提示。 |
| `NO-WINDOW` | internal/core/engine/mirror.go `mirrorLoop` | 冻结场景没有新聊天追平通知，合并树在相同测试路径发出了这条通知。 |
| `PAUSE-ALIAS` | internal/cli/teams_stop.go `teamsStopDescription` | 停止或 alias 运行后，状态输出与冻结格式不同。多节点 held 请求结果见各场景原始输出。 |
| `PI-UPDATE-ENTRYPOINTS` | node/pi-launcher/src/main.ts `launch` | 原生 Pi 的更新动作未调用 pih --upgrade-pi，违反 R7。 |
| `PUBLISH-HISTORY-CLI` | internal/cli/teams.go `newTeamsCmd` | teams chat 仍是 M24 占位命令，拒绝 --full 和 --yes。 |
| `R-37-out` | internal/core/engine/outbound.go `manifestBlocks` | 文件清单场景有模型调用，答案和附件没有作为冻结 final 发出。 |
| `R-4-paging` | internal/channel/teams/receive.go `messagesURL`、internal/channel/teams/adapter.go `pageSize` | 两条请求均按顺序各执行一次，nextLink 已实测。冻结夹具放入 30 条系统事件，移植为跨越生产 50 条页边界放入 50 条，golden 的系统事件数和消息编号因此变化。暂列为生产分页配置差异，功能缺陷待裁定。 |
| `REMOTE-TERMINAL` | internal/app/hosts.go `hostPool.terminal` | 共享会话的另一台主机打开终端得到通用 host exited，未得到拥有端与 SSH 提示。 |
| `RETRY-CMDS` | internal/core/piagent/lookup.go `providerError` | 离线重试行为断言通过，HTTP 错误诊断从包装中提取。冻结 transcript 的夹具和模型附行仍有差分。 |
| `RETRY-STATUS` | internal/core/engine/runner.go `progressRecord`、internal/core/piagent/interrupt.go `notify` | 离线复测的诊断已经脱敏，最终答复只发一次。Pi 的 `auto_retry_start` 落在同一个状态窗口内，只发布一次；夹具用 HTTP `Retry-After` 预期两个窗口。冻结 transcript 仍有差分。 |
| `RUN-INTERVAL` | internal/cli/teams.go `newTeamsCmd` | `teams run` 拒绝 `--interval` 或 `--once`，无法测试节奏及一次轮询退出。 |
| `RUN-ONCE` | internal/cli/teams.go `newTeamsCmd` | `teams run` 拒绝 `--interval` 或 `--once`，无法测试节奏及一次轮询退出。 |
| `SEND-FILE-CLI` | internal/cli/teams.go `newTeamsCmd` | 子命令保留为 M24 占位；确认、目标或历史参数无法进入冻结的 CLI 流程。 |
| `SERVICE-STANDBY` | internal/app/teams.go `teamsRuntime.run`、internal/core/piagent/run.go `Adapter.Run` | 离线复测通过停用、待机静默和重新启用断言。待机节点开始轮询 Graph，原 Work 排队请求仍未给出最终答复。 |
| `SETUP-CXP-PROXY` | internal/cli/setup.go `firstRun` | 显式提供了既有 cxp 代理夹具，pih setup 无复用选项。 |
| `SETUP-ERR` | internal/core/piagent/run.go `hostStartFailure` | 离线行为断言通过。Node 缺失诊断、手动重试提示和原请求仅执行一次均已验证。冻结 transcript 的启动包装和模型附行仍有差分。 |
| `SHARED-INPUT` | node/pih-control/src/submission.ts `Submissions` | 离线复测在首个模型响应屏障仍关闭时等不到 TUI 排队输入的镜像。Pi 在取出输入时才将其写入会话。 |
| `SHARED-LOCAL-FIRST` | node/pih-control/src/submission.ts `Submissions` | 离线复测本地输入会建立 Work 聊天且旧记录保持私密。Teams 跟进在前一回合收尾后触发第二次模型调用，夹具要求只有一次。 |
| `SHARED-NEW-TUI` | node/pih-control/src/submission.ts `Submissions` | 离线复测首个 TUI 输入已镜像。Teams 跟进在前一回合收尾后触发第二次模型调用，夹具要求只有一次。 |
| `SHUTDOWN` | internal/cli/teams_stop.go `teamsStopDescription` | 停止或 alias 运行后，状态输出与冻结格式不同。多节点 held 请求结果见各场景原始输出。 |
| `SHUTDOWN-FORMS` | internal/cli/teams_stop.go `teamsStopDescription` | 停止或 alias 运行后，状态输出与冻结格式不同。多节点 held 请求结果见各场景原始输出。 |
| `SKILLS-PUSH` | internal/core/engine/commands_ext.go `cmdSkills` | 真实 Teams 运行答复 Skills are not available，未走订阅、安装和手工修改保护。 |
| `STANDBY-LOCKED` | internal/app/teams.go `teamsRuntime.run`、internal/app/hosts.go `hostPool.acquire` | B 取得 Teams lease，仍没有执行原会话的等候请求，旧 owner 仅冻结或还占用会话。 |
| `STANDBY-TAKEOVER` | internal/app/teams.go `teamsRuntime.run`、internal/app/hosts.go `hostPool.acquire` | B 取得 Teams lease，仍没有执行原会话的等候请求，旧 owner 仅冻结或还占用会话。 |
| `STATS-RESETS` | internal/core/engine/stats.go `usageOf` | 原生 assistant usage 跨重启与会话变更后未计入预期的用量统计。 |
| `STATUS-SOURCE` | internal/cli/daemon.go `teamsStatus` | 输出不含运行、安装、待启用版本与最近轮询的冻结状态行。 |
| `STATUS-VERSIONS` | internal/cli/daemon.go `teamsStatus` | 输出不含运行、安装、待启用版本与最近轮询的冻结状态行。 |
| `STOP-RESTART` | internal/cli/daemon.go `runDaemon` | 已停 Teams 后前台入口返回同机 daemon 锁冲突，缺少全机停止原因和启动指令；另主机恢复后待办没有最终答案。 |
| `STOP-SHARED` | internal/cli/teams_stop.go `teamsStopDescription`、internal/app/teams.go `teamsRuntime.run` | 全机停止的状态格式不同。B 启动后，停机期间的 held 请求仍无最终答案。 |
| `STOP-START` | internal/cli/teams_stop.go `teamsStopDescription` | 停止或 alias 运行后，状态输出与冻结格式不同。多节点 held 请求结果见各场景原始输出。 |
| `TAKEOVER-LEFTOVER` | internal/core/engine/takeover.go `announceTakeover` | 接管后缺少一次带新主机名的 control 提示。 |
| `TERMINAL-EXTENSION-QUESTIONS` | node/pih-host/src/host.ts `startInteractive` | 离线复测可在 Pi 终端完成对话。空闲 Teams 会话没有订阅宿主的 UI 事件，仍缺通用说明。 |
| `TURN-PROGRESS-BATCH-CRASH` | node/pih-control/src/submission.ts `Submissions` 与 internal/core/piagent/run.go `awaitRun` | 离线行为断言通过。Graph 接受合并进度后宕机，恢复后进度按序且各出现一次。冻结 transcript 的夹具和模型附行仍有差分。 |
| `TURN-PROGRESS-INTEGRITY` | node/pih-control/src/submission.ts `Submissions` 与 internal/core/piagent/run.go `awaitRun` | 离线行为断言通过。120 条进度在合并、429 和重启后完整且有序。冻结标题、提及夹具和模型附行仍有差分。 |
| `TURN-UNPHASED` | node/pih-control/src/submission.ts `Submissions` 与 internal/core/piagent/run.go `awaitRun` | 离线行为断言通过。工具调用之间的两段文本为进度，最终答复只出现一次。冻结标题和模型附行仍有差分。 |
| `VOICE` | internal/core/engine/annotations.go `labelVoice`、internal/core/engine/runner.go `voiceFailure` | 离线复测首条语音后模型调用为 0，无法进入后续故障用例。转录和语音路由仍需在入站处理层定位。 |
| `WEBHOOK-CTL` | internal/core/engine/webhook.go `cmdWebhook` | 命令被拒为 Workflow webhooks are not available，未返回 setup 与 test 指令。 |
| `WORK-RECREATE` | internal/cli/teams.go `newTeamsCmd` | 子命令保留为 M24 占位；确认、目标或历史参数无法进入冻结的 CLI 流程。 |

### 未登记的已批准差异

这些场景的可见差分涉及既有 UX-DIFF 条目。其余 fixture 差分也仍交由 golden 检查。

| 场景 | UX-DIFF | 现象 |
|---|---|---|
| `BREAKER` | A2、H5 | 原生 Pi 提示和回答附行尚有可见差分。原生回显夹具使用其实际聊天和通知，见移植变化。 |
| `BREAKER-BACKLOG` | A2、H5 | 原生 Pi 提示和回答附行尚有可见差分。原生回显夹具使用其实际聊天和通知，见移植变化。 |
| `CANCEL-CMDS` | A2、H1、H5、R9 | 取消及状态中的 goal 检查和状态行被移除，Pi 停顿提示和回答使用原生词汇及模型行。 |
| `CAP-RETRY` | H3、H4、H5 | Pi 529 触发自动重连提示和续上，通知与冻结 Codex 重试记录不同。 |
| `CATCHUP-LIVE` | A2、H5 | 16 个本地会话追平时，4 个在线请求按实时路径答复。Pi 的汇总和完成文案仍有行级差分；汇总与在线回复的相对顺序也与冻结记录不同。 |
| `CMD-EFFORT` | C1、C2、R2、H5 | 模型列表、选择器和回答模型行采用 Pi 的 provider/model 及可用 thinking level。 |
| `CMD-GOAL` | H1、H5、R9 | goal 命令回复未开放。没有 goal 模型调用及产物；冻结记录仍包含 Codex goal 的回答和通知。 |
| `CMD-HELP` | A2、H2、J2 | 命令帮助及 stats 描述换为 Pi，部分描述未登记。已删除命令的断言保留。 |
| `CMD-MODEL-CTL` | C1、C2、R2、H5 | 模型列表、选择器和回答模型行采用 Pi 的 provider/model 及可用 thinking level。 |
| `CMD-WORK-FORMS` | A2、H1、H5、R9 | 取消及状态中的 goal 检查和状态行被移除，Pi 停顿提示和回答使用原生词汇及模型行。 |
| `CODEX-LOST` | A2、H5 | 已完成和中断的 Pi 回合按 SQLite 与 transcript 事件区分。完成与中断通知仍有可见差分；app-server 丢回调夹具已换为原生检查点。 |
| `CODEX-MANAGED` | A2、B2、I2、H5 | 托管 agent 已接入并完成问答。原生 Pi 的可见回答、模型行和升级文案尚有冻结差分。 |
| `CTL-ATTACH` | A2、H5 | 拒绝、请求收据或恢复提示仍有 Codex → Pi 的未登记行级差分。 |
| `CTL-QA` | A2、G3、H5 | 原生 Pi 问答的标签和模型行有差分，夹具 token 与顺序变化单列。 |
| `DELETED-CLI` | A1、J2 | 删除的入口全部被拒，保留入口可用。冻结场景标题仍写 cxp 命令。 |
| `DELETED-CMDS` | A2、H2、J2 | 命令帮助及 stats 描述换为 Pi，部分描述未登记。已删除命令的断言保留。 |
| `DUP-EDGE` | H5 | 各重复过滤边界断言通过，回答附行使用 fake/probe。目录和请求文本差分来自夹具。 |
| `EDIT-FREEZE` | A2 | 冻结通知仍有 Codex → Pi 文案差分；同一通知锚点的内部标记和时间占位也产生了差分。 |
| `EDIT-LABEL` | A2、H5 | 同一条请求上的收据与状态更新断言通过。进度和答案模型附行使用原生 Pi。 |
| `EDIT-RENAME` | A3 | 控制聊天能手工改名。冻结记录使用 Codex Control 标题。 |
| `EDIT-TITLE` | H5 | Teams 改名的行为断言通过；回答尾部仍比较 Codex 模型、effort 和 tier。 |
| `ENTRY-FRESH` | A2、A3、H5 | 新建及续跑均使用同一 SQLite 文件，Pi 可见标签和模型行保留差分。 |
| `ENTRY-RESUMECHECK` | A2、A3、K2 | 原生 SQLite 历史判断确认检查点，旧前缀不重发，后缀各一次。原 cxp 迁移聊天夹具和迁移报告缺席。 |
| `F-RND-8` | A2、H5 | 拒绝、请求收据或恢复提示仍有 Codex → Pi 的未登记行级差分。 |
| `F-RND-9` | A2、H5 | 引用或转发回答的 Pi 模型行有差分。冻结 transcript 中答案文本和顺序的夹具差异见输出。 |
| `FORMULA` | H5 | 三项公式行为通过，包括安装期间代码、成功渲染的图及 413 回退。冻结记录还有冷启动夹具额外请求。 |
| `GOAL-ARTIFACTS` | H1、H5、R9 | goal 命令回复未开放。没有 goal 模型调用及产物；冻结记录仍包含 Codex goal 的回答和通知。 |
| `GROUP-CMDS` | A2、H1、H5、R9 | 取消及状态中的 goal 检查和状态行被移除，Pi 停顿提示和回答使用原生词汇及模型行。 |
| `INT-NOTICE` | A2、H5 | 拒绝、请求收据或恢复提示仍有 Codex → Pi 的未登记行级差分。 |
| `MIR-PROGRESS-CATCHUP` | A2、H5 | Pi 追平和回复断言通过，压缩提示及模型附行仍有冻结差分。 |
| `MODEL-SHOWN` | C1、C2、R2、H5 | 模型列表、选择器和回答模型行采用 Pi 的 provider/model 及可用 thinking level。 |
| `NEW-MKDIR` | C1、C2、R2、H5 | 模型列表、选择器和回答模型行采用 Pi 的 provider/model 及可用 thinking level。 |
| `PARK` | A2、H5 | 原生本地会话唤醒时的完成文案及回答附行未登记。 |
| `R-20-33` | A2、H1、H5、R9 | 取消及状态中的 goal 检查和状态行被移除，Pi 停顿提示和回答使用原生词汇及模型行。 |
| `R-26` | A2、H5 | 拒绝、请求收据或恢复提示仍有 Codex → Pi 的未登记行级差分。 |
| `R-37` | A2、H5 | 拒绝、请求收据或恢复提示仍有 Codex → Pi 的未登记行级差分。 |
| `R-4-29` | A2、H5 | 拒绝、请求收据或恢复提示仍有 Codex → Pi 的未登记行级差分。 |
| `R-5b` | H1、R9 | 未确认发件状态和文本仍在；Native turn 和 Goal status 行与冻结记录不同。 |
| `R-7` | A2、H5 | 工作提示、中断通知和后续回答使用 Pi 文案；行为断言通过。 |
| `R-9-10` | A2、H5 | Pi 追平和回复断言通过，压缩提示及模型附行仍有冻结差分。 |
| `RESTART-DRAIN` | A2、H5 | 工作提示、中断通知和后续回答使用 Pi 文案；行为断言通过。 |
| `SEND-FILE` | A1、A2、K1、H5 | 可见出站根目录搬到原生 pih 账户域，答案模型附行变化。 |
| `SILENCE` | A2、H1、H5、R9 | 取消及状态中的 goal 检查和状态行被移除，Pi 停顿提示和回答使用原生词汇及模型行。 |
| `TAKEOVER-BATCH` | A2、H5 | 接管或回暖行为中的 Pi 回答模型行缺行级登记。不同故障和请求夹具另见日志。 |
| `TAKEOVER-CRASH-MID` | A2、H5 | 接管或回暖行为中的 Pi 回答模型行缺行级登记。不同故障和请求夹具另见日志。 |
| `TAKEOVER-THAW-EARLY` | A2、H5 | 接管或回暖行为中的 Pi 回答模型行缺行级登记。不同故障和请求夹具另见日志。 |
