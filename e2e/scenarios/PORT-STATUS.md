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

适用冻结场景共 **154** 个场景中 **32 通过，122 失败**。pih 补充场景共 **13** 个场景中 **6 通过，7 失败**。合计 **167** 个场景中 **38 通过，129 失败**。该次运行将冻结失败的 76 项初列为生产缺陷，其余 46 项交由 G5 核对。

通过的冻结场景为 `CMD-CLOSE`、`CMD-CONTROL-FORMS`、`CTL-QA-RESTART`、`DASH-FLOW`、`DUP`、`IDLE`、`IMPORT-AGAIN`、`IMPORT-CRASH`、`KILL-SWITCH`、`NEW-CRASH`、`NOTIFY-BURST`、`NOTIFY-NOWH`、`NOTIFY-WH`、`NOTIFY-WH500`、`NOTIFY-WHDOWN`、`PARK-CTL`、`PARK-POLICY`、`R-1-2-3`、`R-11`、`R-12`、`R-36`、`R-43`、`R-5`、`R-5a-crash`、`R-6`、`RESTART`、`TAKEOVER-KILLED`、`TAKEOVER-SAME-HOST`、`TAKEOVER-SIMULTANEOUS`、`THROTTLE-CRASH`、`WAKE-SYNTAX`、`WORKFLOW-LIVE`。

通过的 pih 补充场景为 `COEXISTENCE`、`LINKS`、`RUN-DEFAULT-PI`、`TEAMS-READ`、`TERMINAL-CTRL-A`、`TERMINAL-QUIT`。

### 生产缺陷

下表记录合并树的行为和定位。涉及事件次序的条目保留了复现疑问。
G5 新增行也记录夹具和比较器残差，现象栏注明可定位的来源。
新增行的定位以 cxp 冻结文件为准。仅新增的输出以最接近的冻结行作锚点。

| 场景 | 定位 | 现象 |
|---|---|---|
| `ACTIVE-WRITER` | internal/core/piagent/run.go `Adapter.Run` 与 internal/core/engine/runner.go `failureRetry` | 原生 Pi 写入期间未给出单次只读排队说明，释放写权后未执行已排队的 Teams 请求。 |
| `ACTIVE-WRITER-RESUME` | internal/core/piagent/run.go `Adapter.Run` 与 internal/core/engine/runner.go `failureRetry` | 原生 Pi 写入期间未给出单次只读排队说明，释放写权后未执行已排队的 Teams 请求。 |
| `AUTH-SCOPES` | internal/cli/teams.go `newTeamsAuthConfigCmd` | 拒绝超范围 Graph 权限，但配置入口的拒绝答复与冻结格式不同。 |
| `B-5` | node/pih-control/src/submission.ts `Submissions` 与 internal/core/piagent/run.go `awaitRun` | Pi 在两次模型请求之间处理工具调用，Teams 没有收到中间文本。合并 POST、429 与宕机回读依赖这些文本。 |
| `CAP-CONTINUE` | internal/core/engine/runner.go `failureRetry` 与 internal/core/piagent/run.go `awaitRun` | 529 后的原生运行结束没有进入要求的续上阶段，未收到后续 provider 调用。 |
| `CAP-WINDOW` | internal/core/engine/runner.go `failureRetry` 与 internal/core/piagent/run.go `awaitRun` | 529 后的原生运行结束没有进入要求的续上阶段，未收到后续 provider 调用。 |
| `CATCHUP-CRASH` | internal/core/engine/mirror.go `mirrorRead`、internal/core/engine/announce.go `announcePass` | 中断后验证了回读和逐条去重。追平期间另有 1 次 owner mention；上限为 0。两次宕机后观察到 2 条格式有效且去重的投递不确定通知，符合上限 4 条。 |
| `CHILD-GUARD` | internal/app/hostprocess.go `hostPool.spawn`、internal/cli/teams_stop.go `teamsStop` | Pi 已收到可执行的 CLI 路径和 Teams 子进程标记。离线临时副本接入 G1 的 stop/pause 守卫后，两条命令均被拒，未创建 DISABLED，两轮各交付一次。完整场景仍需 CLI 拒绝 service restart、upgrade，并通过冻结文本比较。 |
| `CLI-READONLY` | internal/cli/teams.go `newTeamsDoctorCmd` | doctor --live 验证了 /me，但未读控制聊天的 messages 路由。 |
| `CMD-DEFAULT` | internal/core/engine/defaults.go `defaultModelSet`、`newChatThread` | 全局 selector 或 thinking 默认值与原生 Pi 配置不一致。新 Work 实际使用的模型及 thinking level 见结果。 |
| `CMD-DEFAULT-CONFIG` | internal/core/engine/defaults.go `defaultModelSet`、`newChatThread` | 全局 selector 或 thinking 默认值与原生 Pi 配置不一致。新 Work 实际使用的模型及 thinking level 见结果。 |
| `CMD-FORK` | internal/core/engine/fork.go `forkPrepare` 与 internal/core/engine/import.go `importFinish` | 子聊天已创建，但导入完成标记缺失，或前置历史没有完整出现，后续请求受阻。 |
| `CMD-MODEL` | internal/core/engine/modelcmds.go `modelAndEffort` | 把 fake/quick:low 整体作为模型查找并报未知，未切换配置。 |
| `CMD-SKILLS` | internal/core/engine/commands_ext.go `cmdSkills` | 真实 Teams 运行答复 Skills are not available，未走订阅、安装和手工修改保护。 |
| `CMD-STATS` | internal/core/engine/stats.go `usageOf` | 原生会话已有 assistant usage，统计仍通过 Codex usage cache 读取，Work 和 Control 报无 usage。 |
| `CODEX-CONFIG` | node/pih-host/src/host.ts `createHost`、`makeRuntime` | 用原生 APPEND_SYSTEM.md 验证改动：首次与进行中的请求有旧指令，下个新请求仍用旧指令。 |
| `CODEX-UPGRADE` | internal/core/engine/upgrade.go `cmdCodexUpdate` | 外部安装的 Pi 已被拒绝升级，但答复仍建议 Codex 专属参数 `--codex-path`，与 I2 不符。 |
| `CONTROL-RECREATE` | internal/cli/teams.go `newTeamsCmd` | 子命令保留为 M24 占位；确认、目标或历史参数无法进入冻结的 CLI 流程。 |
| `CTL-QA-VOICE` | internal/core/engine/annotations.go `labelVoice`、internal/core/engine/runner.go `voiceFailure` | 语音消息未进入预期模型调用，部分场景有原始回执但缺少转录文本和语音问答。 |
| `DASH-ORDER` | internal/core/engine/stats.go `usageOf` | 原生会话已有 assistant usage，统计仍通过 Codex usage cache 读取，Work 和 Control 报无 usage。 |
| `DELEG-RESTART` | internal/cli/teams.go `newTeamsCmd` | `teams run --machine-registry` 拒绝参数，注册、SDK 委派和机器 inbox 验证在启动处结束。 |
| `DELEG-RT` | internal/cli/teams.go `newTeamsCmd` | `teams run --machine-registry` 拒绝参数，注册、SDK 委派和机器 inbox 验证在启动处结束。 |
| `EDIT-GENERATED-TITLE` | internal/core/piagent/run.go `Adapter.Run` | 普通答复已发布，但没有消费生成标题请求。标题的持久化、手工改名及恢复窗口无法进入。 |
| `EDIT-TITLE-HELD` | internal/core/piagent/run.go `Adapter.Run` | 普通答复已发布，但没有消费生成标题请求。标题的持久化、手工改名及恢复窗口无法进入。 |
| `EDIT-TITLE-RESTART` | internal/core/piagent/run.go `Adapter.Run` | 普通答复已发布，但没有消费生成标题请求。标题的持久化、手工改名及恢复窗口无法进入。 |
| `EDIT-UNREAD` | internal/core/engine/mirror.go `mirrorRead`、internal/core/engine/notify.go `notifyLoop` | 在线通知及未读编辑断言通过。冻结记录里的探测会话新增通知和本地完成通知未单独发出。 |
| `EDIT-VOICE` | internal/core/engine/annotations.go `labelVoice`、internal/core/engine/runner.go `voiceFailure` | 语音消息未进入预期模型调用，部分场景有原始回执但缺少转录文本和语音问答。 |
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
| `MOVED-HOME` | internal/core/engine/takeover.go `supersededBy`、`standDown` 与 internal/app/hosts.go `hostPool.acquire` | 新节点取得 Teams lease，续跑仍使用旧会话根目录下的绝对路径。新 Pi 宿主的写屏障拒绝该路径（ENOTSUP），搬迁期间的请求未得到回答。 |
| `MOVED-LIVE-BOTH` | internal/core/engine/takeover.go `supersededBy`、`standDown` 与 internal/app/hosts.go `hostPool.acquire` | 旧节点已报告退让原因，之后没有 Graph 写入。新节点续跑原 Work 时 Pi 宿主启动退出。参见 MOVED-HOME 的旧路径问题。 |
| `MOVED-LIVE-STOPPED` | internal/core/engine/takeover.go `supersededBy`、`standDown` 与 internal/app/hosts.go `hostPool.acquire` | 新节点取得 Teams lease，续跑原 Work 时 Pi 宿主启动退出。参见 MOVED-HOME 的旧路径问题。场景在检查已处理提示前结束。 |
| `NO-WINDOW` | internal/core/engine/mirror.go `mirrorLoop` | 冻结场景没有新聊天追平通知，合并树在相同测试路径发出了这条通知。 |
| `PAUSE-ALIAS` | internal/cli/teams_stop.go `teamsStopDescription` | 停止或 alias 运行后，状态输出与冻结格式不同。多节点 held 请求结果见各场景原始输出。 |
| `PI-UPDATE-ENTRYPOINTS` | node/pi-launcher/src/main.ts `launch` | 原生 Pi 的更新动作未调用 pih --upgrade-pi，违反 R7。 |
| `PUBLISH-HISTORY-CLI` | internal/cli/teams.go `newTeamsCmd` | teams chat 仍是 M24 占位命令，拒绝 --full 和 --yes。 |
| `R-37-out` | internal/core/engine/outbound.go `manifestBlocks` | 文件清单场景有模型调用，答案和附件没有作为冻结 final 发出。 |
| `R-4-paging` | internal/channel/teams/receive.go `messagesURL`、internal/channel/teams/adapter.go `pageSize` | 两条请求均按顺序各执行一次，nextLink 已实测。冻结夹具放入 30 条系统事件，移植为跨越生产 50 条页边界放入 50 条，golden 的系统事件数和消息编号因此变化。暂列为生产分页配置差异，功能缺陷待裁定。 |
| `RETRY-CMDS` | internal/core/engine/runner.go `failureRetry` | 重试答复直接暴露 provider 400 错误包装，冻结文案只含诊断正文。 |
| `RETRY-STATUS` | internal/core/engine/runner.go `progressRecord`、internal/core/piagent/run.go `awaitRun` | 原生 529 重试的分窗口状态、脱敏诊断和最终结果未满足冻结约束。 |
| `RUN-INTERVAL` | internal/cli/teams.go `newTeamsCmd` | `teams run` 拒绝 `--interval` 或 `--once`，无法测试节奏及一次轮询退出。 |
| `RUN-ONCE` | internal/cli/teams.go `newTeamsCmd` | `teams run` 拒绝 `--interval` 或 `--once`，无法测试节奏及一次轮询退出。 |
| `SEND-FILE-CLI` | internal/cli/teams.go `newTeamsCmd` | 子命令保留为 M24 占位；确认、目标或历史参数无法进入冻结的 CLI 流程。 |
| `SERVICE-STANDBY` | internal/app/teams.go `teamsRuntime.run`、internal/core/piagent/run.go `Adapter.Run` | 开关移除后，同一待机进程取得 Teams lease 并恰好回答等待请求一次。完整场景仍有冻结文本差分，包括夹具请求、Pi 模型行和 CLI 输出。 |
| `SETUP-CXP-PROXY` | internal/cli/setup.go `firstRun` | 显式提供了既有 cxp 代理夹具，pih setup 无复用选项。 |
| `SETUP-ERR` | internal/core/piagent/agent.go `notStarted`、internal/core/engine/runner.go `failureRetry` | 主机启动失败未回报可操作的 Node 诊断和明确的重试提示。 |
| `SHARED-INPUT` | node/pih-control/src/submission.ts `Submissions` | 共享 Pi 会话没有按预期镜像 TUI 入站，或跟进请求额外进入 provider 调用。 |
| `SHARED-LOCAL-FIRST` | node/pih-control/src/submission.ts `Submissions` | 共享 Pi 会话没有按预期镜像 TUI 入站，或跟进请求额外进入 provider 调用。 |
| `SHARED-NEW-TUI` | node/pih-control/src/submission.ts `Submissions` | 共享 Pi 会话没有按预期镜像 TUI 入站，或跟进请求额外进入 provider 调用。 |
| `SHUTDOWN` | internal/cli/teams_stop.go `teamsStopDescription` | 停止或 alias 运行后，状态输出与冻结格式不同。多节点 held 请求结果见各场景原始输出。 |
| `SHUTDOWN-FORMS` | internal/cli/teams_stop.go `teamsStopDescription` | 停止或 alias 运行后，状态输出与冻结格式不同。多节点 held 请求结果见各场景原始输出。 |
| `SKILLS-PUSH` | internal/core/engine/commands_ext.go `cmdSkills` | 真实 Teams 运行答复 Skills are not available，未走订阅、安装和手工修改保护。 |
| `STANDBY-LOCKED` | internal/app/teams.go `teamsRuntime.run`、internal/app/hosts.go `hostPool.acquire` | B 在 SQLite 锁仍被持有时取得 Teams lease。冻结 daemon 旗下的 Pi 宿主仍持有会话写权，新 Pi 宿主报 EBUSY，B 未回答等待请求。 |
| `STANDBY-TAKEOVER` | internal/app/teams.go `teamsRuntime.run`、internal/app/hosts.go `hostPool.acquire` | B 取得 Teams lease，冻结 daemon 旗下的 Pi 宿主仍持有会话写权。等待请求没有交付最终答案。 |
| `STATS-RESETS` | internal/core/engine/stats.go `usageOf` | 原生 assistant usage 跨重启与会话变更后未计入预期的用量统计。 |
| `STATUS-SOURCE` | internal/cli/daemon.go `teamsStatus` | 输出不含运行、安装、待启用版本与最近轮询的冻结状态行。 |
| `STATUS-VERSIONS` | internal/cli/daemon.go `teamsStatus` | 输出不含运行、安装、待启用版本与最近轮询的冻结状态行。 |
| `STOP-RESTART` | internal/cli/daemon.go `runDaemon` | 已停 Teams 后前台入口返回同机 daemon 锁冲突，缺少全机停止原因和启动指令；另主机恢复后待办没有最终答案。 |
| `STOP-SHARED` | internal/cli/teams_stop.go `teamsStopDescription`、internal/app/teams.go `teamsRuntime.run` | B 启动后恰好回答停机期间的等待请求一次。CLI 停止状态格式和冻结文本仍有差分。 |
| `STOP-START` | internal/cli/teams_stop.go `teamsStopDescription` | 停止或 alias 运行后，状态输出与冻结格式不同。多节点 held 请求结果见各场景原始输出。 |
| `TAKEOVER-LEFTOVER` | internal/core/engine/takeover.go `announceTakeover` | 接管后缺少一次带新主机名的 control 提示。 |
| `TERMINAL-EXTENSION-QUESTIONS` | node/pih-host/src/host.ts `startInteractive` | 第三方对话可由 Pi 终端回答，无 Teams 等待 TUI 输入通用说明。 |
| `TERMINAL-NO-BRIDGE` | internal/core/piagent/run.go `Adapter.Run` 与 internal/core/engine/runner.go `failureRetry` | 原生 Pi 写入期间未给出单次只读排队说明，释放写权后未执行已排队的 Teams 请求。 |
| `TURN-PROGRESS-BATCH-CRASH` | node/pih-control/src/submission.ts `Submissions` 与 internal/core/piagent/run.go `awaitRun` | Pi 在两次模型请求之间处理工具调用，Teams 没有收到中间文本。合并 POST、429 与宕机回读依赖这些文本。 |
| `TURN-PROGRESS-INTEGRITY` | node/pih-control/src/submission.ts `Submissions` 与 internal/core/piagent/run.go `awaitRun` | Pi 在两次模型请求之间处理工具调用，Teams 没有收到中间文本。合并 POST、429 与宕机回读依赖这些文本。 |
| `TURN-UNPHASED` | node/pih-control/src/submission.ts `Submissions` 与 internal/core/piagent/run.go `awaitRun` | Pi 在两次模型请求之间处理工具调用，Teams 没有收到中间文本。合并 POST、429 与宕机回读依赖这些文本。 |
| `VOICE` | internal/core/engine/annotations.go `labelVoice`、internal/core/engine/runner.go `voiceFailure` | 语音消息未进入预期模型调用，部分场景有原始回执但缺少转录文本和语音问答。 |
| `WEBHOOK-CTL` | internal/core/engine/webhook.go `cmdWebhook` | 命令被拒为 Workflow webhooks are not available，未返回 setup 与 test 指令。 |
| `WORK-RECREATE` | internal/cli/teams.go `newTeamsCmd` | 子命令保留为 M24 占位；确认、目标或历史参数无法进入冻结的 CLI 流程。 |
| `BREAKER` | `lifecycle/testdata/BREAKER.golden` 第 1, 34, 36–41, 43, 63, 70, 73–76, 87, 91, 106, 112, 119, 146, 166, 173, 176, 184, 187, 195, 198, 205, 208, 212, 218 行。 | 回显、暂停期间输入、排队文案与完成通知的呈现和排序仍有差分。见 breaker_test.go 的 TestSelfEchoBreaker 及 ../harness/golden.go 的 renderChat。 |
| `BREAKER-BACKLOG` | `entry/testdata/BREAKER-BACKLOG.golden` 第 1, 4–5, 8, 10–38, 40, 48, 50–75, 77, 81, 84–85, 87, 92, 95–96, 98, 103, 106–107, 109, 114, 117–118, 120, 124, 127, 130–131, 133, 135, 139, 141, 145, 147, 151, 153, 157, 159, 163, 165, 169, 172, 174, 178, 181, 183–196, 198, 202, 205–206, 208, 213, 216–217, 219, 224, 227–228, 230, 235, 238–239, 241, 245, 248, 251–252, 254, 256, 260, 262, 266, 268, 272, 274, 278, 281–282, 284 行。 | 迁移夹具换成原生工作聊天，历史预置消息、收据、队列请求和完成通知的内容、目标与顺序不同。见 breaker_test.go 的 TestBreakerIgnoresBacklogAfterGap 及 ../harness/golden.go 的 renderChat。 |
| `CANCEL-CMDS` | `turns/testdata/CANCEL-CMDS.golden` 第 179–180, 182, 188, 197, 203, 207 行。 | goal 专属确认消失后，后续消息标题和收据链接的归一化编号相对冻结记录偏移。见 ../harness/golden.go 的 renderMessage，核对收据是否仍链接原请求。 |
| `CAP-RETRY` | `turns/testdata/CAP-RETRY.golden` 第 60 行。 | 容量提示被替换为断线重连提示并附原始 529 响应。H3/H4 保留用户可见提示格式。见 ../../internal/core/engine/runner.go 的 progressRecord。 |
| `CATCHUP-LIVE` | `entry/testdata/CATCHUP-LIVE.golden` 第 1, 4–5, 7–8, 10–11, 13–14, 16–17, 19–20, 22–23, 25–26, 28, 31, 34, 37, 40, 43, 46, 49, 52, 55, 58, 61, 64, 67, 70, 73, 76, 79, 82, 85, 88, 91, 94, 97, 100, 103, 106, 109, 112, 115, 118, 121, 124, 127, 130, 133, 136, 139, 142, 145, 148, 151, 154, 157, 160, 163, 166, 169, 172, 175, 178, 181, 184, 187, 190, 193, 196, 199, 202, 205, 208, 211, 214, 217, 220, 223, 226, 229, 232, 235, 238, 241, 244, 247, 250, 253, 256, 259, 262, 265, 268, 271, 274, 277, 280, 283, 286, 289, 292, 295, 298, 301, 304, 307, 310, 313, 316, 319, 322, 325, 328, 331, 334, 337, 340, 343, 346, 349, 352, 355, 358, 361, 364, 367, 370, 373, 376, 379, 382, 385, 388, 391, 394, 397, 400, 403, 406, 409, 412, 415, 418, 421, 424, 427, 430, 433, 436, 439, 442, 445, 448, 451, 454, 457, 460, 463, 466, 469, 472, 475, 478, 481, 484, 487, 490, 493, 496, 499, 502, 505, 508, 511, 514, 517, 520, 523, 526, 529, 532, 535, 538, 541, 544, 547, 550, 553, 556, 559, 562, 565, 568, 571, 574, 577, 580, 583, 586, 589, 592, 595, 598, 601, 604, 607, 610, 613, 616, 619, 622, 625, 628, 631, 634, 637, 640, 643, 646, 649, 652, 655, 658, 661, 664, 667, 670, 673, 676, 679, 682, 685, 688, 691, 694, 697, 700, 703, 706, 709, 712, 715, 718, 721, 724, 727, 730, 733, 736, 739, 742, 745, 748, 751, 754, 757, 760, 763, 766, 769, 772, 775, 778, 781, 784, 787, 790, 793, 796, 799, 802, 805, 808, 811, 814, 817, 820, 823, 826, 829, 832, 835, 838, 841, 844, 847, 850, 853, 856, 859, 862, 865, 868, 871, 874, 877, 880, 883, 886, 889, 892, 895, 898, 901, 904, 906–912, 914, 917, 920, 923, 926, 928–935, 937, 939, 950–995, 998–1015, 1017, 1019–1483, 1485–1499, 1501–1515, 1517–1531, 1533 行。 | 旧启动夹具的空聊天、原生追平条目、聊天链接、已处理提示、在线请求与汇总相对顺序仍有差分。见 catchup_recovery_test.go 的 TestCatchUpOwnerStaysLive、../../internal/core/engine/announce.go 的 announcePass 及 ../harness/golden.go 的 renderChats。 |
| `CMD-EFFORT` | `commands/testdata/CMD-EFFORT.golden` 第 311 行。 | Pi 的额外切换及 thinking 拒绝用例是追加夹具，包含完整的新交互，冻结侧没有对应消息。见 effort_cmd_test.go 的 TestEffortCommands。 |
| `CMD-GOAL` | `commands/testdata/CMD-GOAL.golden` 第 32–63, 65, 94–98, 101, 103–107, 110, 113, 120, 123, 130–135, 140–147, 150–157, 162–175, 177–192, 194–205, 210–220, 223–236, 238–247, 250–257, 262–272, 277–284, 287–288, 293, 299–316, 324–334, 339–359, 362–375, 377–378 行。 | 现有 R9 已登记直接 goal 回复。移植夹具另省略了普通提示、答复、取消与模型切换，也减少了 goal 命令调用次数。见 goal_cmds_test.go 的 TestGoalCommands。 |
| `CMD-HELP` | `commands/testdata/CMD-HELP.golden` 第 139, 162 行。 | 两条 stats 帮助缩为通用 token 用量，连仍支持的按模型分组和缓存/上下文描述也一起移除。见 ../../internal/core/catalog/messages/documents.jsonl 的 help.work、help.work-advanced。 |
| `CMD-MODEL-CTL` | `commands/testdata/CMD-MODEL-CTL.golden` 第 1 行。 | 场景标题被改写。见 model_cmds_test.go 的 TestControlModelCommands。 |
| `CMD-WORK-FORMS` | `commands/testdata/CMD-WORK-FORMS.golden` 第 56, 65, 74, 83, 92, 101, 136, 243, 271, 292 行。 | 状态行同时移除 Goal status 和 Native turn。stats 帮助省略按模型分组，拒绝上传文案的出站根目录也改变。见 ../../internal/core/engine/commands.go 的 workStatus、../../internal/core/catalog/messages/documents.jsonl 的 help.work、../../internal/core/engine/outbound.go。 |
| `CODEX-LOST` | `turns/testdata/CODEX-LOST.golden` 第 1, 11, 14, 23, 26, 34, 36–37, 41, 44–45, 47, 49, 52–53, 55, 58, 63, 70–71, 78, 85, 92, 99, 102, 107, 112, 119–120, 127, 134, 143, 150, 153 行。 | 已经完成的请求多出 Delivery unconfirmed。聊天、请求和通知链接还有原生检查点夹具差分。见 ../../internal/core/engine/sender.go 的 reportUnknown 和 native_turns_test.go 的 TestPiLostCompletionAndCrash。 |
| `CODEX-MANAGED` | `lifecycle/testdata/CODEX-MANAGED.golden` 第 68, 84 行。 | 两处 Answered by the managed Pi 来自 fake model 的回答正文。见 managed_pi_test.go 的 TestTeamsRunsManagedPi。 |
| `CTL-QA` | `commands/testdata/CTL-QA.golden` 第 11, 20, 23, 30, 39, 42, 58, 67, 78 行。 | 预置提问先后改变，三个请求及引用的 token 序号随之变化。见 control_qa_test.go 的 TestControlQuestion。 |
| `DELETED-CLI` | `commands/testdata/DELETED-CLI.golden` 第 1 行。 | 场景标题里的 CLI 名称来自测试说明。见 removed_commands_test.go 的 TestRemovedCLICommands。 |
| `DELETED-CMDS` | `commands/testdata/DELETED-CMDS.golden` 第 113, 141 行。 | 两处 stats 帮助同时省略仍支持的按模型分组。见 ../../internal/core/catalog/messages/documents.jsonl 的 help.work。 |
| `DUP-EDGE` | `chats/testdata/DUP-EDGE.golden` 第 1, 11, 14, 23, 26, 36–37, 44–45, 52, 59–60, 67–68, 75–76, 81, 86, 93–94, 101, 108, 111, 117, 124, 127, 134, 137, 143, 150, 153, 157, 164, 167, 173, 182, 186, 192, 198, 201, 205, 210, 215, 222–223, 230, 237, 240 行。 | 目录、重复输入、图片字节和模型应答夹具变化。错误状态从裸诊断变为带 provider 400 包装的诊断。见 duplicate_edges_test.go 的 TestDuplicateGuardEdges 与 ../../internal/core/engine/runner.go 的 failureRetry。 |
| `EDIT-FREEZE` | `edits/testdata/EDIT-FREEZE.golden` 第 91, 126 行。 | 暂停链接的 #pih-freeze 保留了原始时间戳，既有归一化只识别 #cxp-freeze。见 ../harness/normalize.go 的 genericRules 及 ../../internal/core/engine/annotations.go 的 freeze。 |
| `EDIT-LABEL` | `edits/testdata/EDIT-LABEL.golden` 第 111 行。 | 状态行同时移除 Goal status 和 Native turn。见 ../../internal/core/engine/commands.go 的 workStatus。 |
| `EDIT-TITLE` | `edits/testdata/EDIT-TITLE.golden` 第 1 行。 | 场景标题被改写。见 edit_title_test.go 的 TestWorkChatTitle。 |
| `ENTRY-FRESH` | `entry/testdata/ENTRY-FRESH.golden` 第 1 行。 | 场景标题改写为生产 daemon 描述。见 entry_fresh_test.go 的 TestEntryFreshInstall。 |
| `ENTRY-RESUMECHECK` | `entry/testdata/ENTRY-RESUMECHECK.golden` 第 1, 4, 10, 12, 17–18, 20–22, 27–29, 31–33, 36, 38, 40, 43, 47–64, 75–77 行。 | 历史种子正文、完成附行和分片内容改变，重启中断提示缺失，并引入了额外的原生建聊天交互。见 entry_recovery_test.go 的 TestEntryResumeCheckedAgainstHistory、seedResumePosts。 |
| `F-RND-9` | `chats/testdata/F-RND-9.golden` 第 111, 266, 287 行。 | 三条 fake model 答案的 token 指向了不同请求。见 quoted_messages_test.go 的 TestQuotedMessages，复核请求与回答绑定。 |
| `FORMULA` | `turns/testdata/FORMULA.golden` 第 1, 25, 32–33, 40–41, 46, 66, 73, 76, 84, 91, 94, 96, 101, 104, 111, 114 行。 | 冷启动多一轮，导致通知、请求 token 和图片所在回合移动。见 formula_test.go 的 TestFormulaRenderedAsCodeAndImage。 |
| `GOAL-ARTIFACTS` | `commands/testdata/GOAL-ARTIFACTS.golden` 第 19, 21–28, 36–56, 58, 62–69, 78–115, 132–136, 139, 141–145, 167, 169, 172–173, 175–181, 186–187 行。 | 现有 R9 已登记 goal 专属产物。移植夹具还省略普通首答、fork、独立的排程回合及该回合上传。见 goal_cmds_test.go 的 TestGoalArtifactsUnavailable。 |
| `GROUP-CMDS` | `chats/testdata/GROUP-CMDS.golden` 第 84, 89 行。 | 两条状态行同时移除 Goal status 和 Native turn。见 ../../internal/core/engine/commands.go 的 workStatus。 |
| `INT-NOTICE` | `crash/testdata/INT-NOTICE.golden` 第 45–49, 51, 71, 78, 100, 120, 127, 149, 169, 176, 179 行。 | 完成通知由排序摘要变为完整消息，空闲任务与两个中断任务的 token 顺序改变。见 interrupt_notice_test.go 的 TestInterruptionNoticeText 及 ../harness/golden.go 的 renderChat。 |
| `MODEL-SHOWN` | `commands/testdata/MODEL-SHOWN.golden` 第 106 行。 | 状态显示 high，但该轮实测以 low 发送。见 model_shown_test.go 的 TestModelShownIsTheModelRun 与 ../../internal/core/engine/modelcmds.go 的 modelStatusText。 |
| `PARK` | `lifecycle/testdata/PARK.golden` 第 1, 21, 27, 33, 39, 45, 51, 56–64, 66, 86, 93, 96, 102–111, 115, 118–119, 122, 124, 129, 149, 156, 159, 165–174, 178, 181–182, 184–185, 187, 191, 193, 197, 199, 203, 206–207, 209, 214, 234, 241, 244, 250, 253 行。 | 控制聊天 park 与冻结侧工作聊天 park 使用不同入口，夹具标题和请求有改写，park 回复与完成通知呈现也改变。见 breaker_test.go 的 TestParkedChat_NoPollingAndWake 和 ../../internal/core/engine/commands.go 的 cmdPark、cmdParkLabel。 |
| `R-20-33` | `turns/testdata/R-20-33.golden` 第 74–75, 77, 83, 87 行。 | goal 专属确认消失后，后续消息标题和收据链接的归一化编号相对冻结记录偏移。见 ../harness/golden.go 的 renderMessage，核对收据是否仍链接原请求。 |
| `R-5b` | `faults/testdata/R-5b.golden` 第 124 行。 | 同一行保留 Delivery 状态，但同时移除 Goal status 和 Native turn。见 ../../internal/core/engine/commands.go 的 workStatus。 |
| `SEND-FILE` | `chats/testdata/SEND-FILE.golden` 第 49, 60, 69, 72, 75, 78, 87, 90 行。 | 出站根目录增加账户键，附件与 Drive 路径格式改变，上传目录随机后缀未归一化。见 ../../internal/channel/teams/files.go 的 uploadTarget、../harness/normalize.go 的 genericRules 和 send_file_test.go 的 TestSendFileCommand。 |
| `SILENCE` | `turns/testdata/SILENCE.golden` 第 93–94, 96, 102, 106 行。 | goal 专属确认消失后，后续消息标题和收据链接的归一化编号相对冻结记录偏移。见 ../harness/golden.go 的 renderMessage，核对收据是否仍链接原请求。 |
| `TAKEOVER-BATCH` | `sharedhome/testdata/TAKEOVER-BATCH.golden` 第 1, 36, 77, 84 行。 | 场景标题和故障后请求文案被改写。见 lease_recovery_test.go 的 TestBatchHostDefersToInteractive。 |
| `TAKEOVER-CRASH-MID` | `sharedhome/testdata/TAKEOVER-CRASH-MID.golden` 第 1, 11, 14, 24, 36, 46, 53–54, 77, 84 行。 | 场景标题、工作目录及接管后请求文案被改写。见 lease_recovery_test.go 的 TestCrashMidTakeover。 |
| `TAKEOVER-THAW-EARLY` | `sharedhome/testdata/TAKEOVER-THAW-EARLY.golden` 第 1, 33, 74, 81 行。 | 场景标题与挂起期间请求文案被改写。见 lease_recovery_test.go 的 TestOwnerThawedBeforeStaleKeepsTheState。 |

### G5 核对结果

核对 46 个场景后，登记 232 个冻结行，依据与完整行内容见 [APPROVED-DIFFS.md](../baseline/APPROVED-DIFFS.md)。其中 35 个场景仍有未获批准的差分，已在上表列出定位。这里沿用 M25c 的运行统计。
