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
| `ACTIVE-WRITER` | internal/core/piagent/run.go `Adapter.Run` 与 internal/core/engine/runner.go `failureRetry` | 原生 Pi 写入期间未给出单次只读排队说明，释放写权后未执行已排队的 Teams 请求。 |
| `ACTIVE-WRITER-RESUME` | internal/core/piagent/run.go `Adapter.Run` 与 internal/core/engine/runner.go `failureRetry` | 原生 Pi 写入期间未给出单次只读排队说明，释放写权后未执行已排队的 Teams 请求。 |
| `AUTH-SCOPES` | internal/cli/teams.go `newTeamsAuthConfigCmd` | 配置保存后输出 `Not ready`，status 报具体范围错误，前台 `teams run` 拒绝启动。离线场景实际从 `daemon run` 启动；本地 daemon 保留运行且不访问 Graph，场景因此等不到退出。另有冻结输出差分。 |
| `B-5` | node/pih-control/src/submission.ts `Submissions` 与 internal/core/piagent/run.go `awaitRun` | Pi 在两次模型请求之间处理工具调用，Teams 没有收到中间文本。合并 POST、429 与宕机回读依赖这些文本。 |
| `CAP-CONTINUE` | internal/core/engine/runner.go `failureRetry` 与 internal/core/piagent/run.go `awaitRun` | 529 后的原生运行结束没有进入要求的续上阶段，未收到后续 provider 调用。 |
| `CAP-WINDOW` | internal/core/engine/runner.go `failureRetry` 与 internal/core/piagent/run.go `awaitRun` | 529 后的原生运行结束没有进入要求的续上阶段，未收到后续 provider 调用。 |
| `CATCHUP-CRASH` | internal/core/engine/mirror.go `mirrorRead`、internal/core/engine/announce.go `announcePass` | 中断后验证了回读和逐条去重。追平期间另有 1 次 owner mention；上限为 0。两次宕机后观察到 2 条格式有效且去重的投递不确定通知，符合上限 4 条。 |
| `CHILD-GUARD` | internal/app/hostprocess.go `hostPool.spawn`、internal/cli/teams_stop.go `teamsStop` | CLI 对带 `PIH_TEAMS_CHILD` 标记的 stop、pause、服务控制和 upgrade 拒绝执行。离线 Pi 宿主未注入 `PIH_TEAMS_CHILD` 和 `PIH_CLI_PATH`，工具执行路径仍可触发停用。宿主环境注入位于 internal/app。 |
| `CLI-READONLY` | internal/cli/teams.go `newTeamsDoctorCmd` | 离线行为断言全通过。`doctor --live` 读取 /me 和控制聊天消息；无 Graph 写入，停止后状态目录内容不变。冻结 transcript 仍多出第二次问答的完成通知。 |
| `CMD-DEFAULT` | internal/core/engine/defaults.go `defaultModelSet`、`newChatThread` | 全局 selector 或 thinking 默认值与原生 Pi 配置不一致。新 Work 实际使用的模型及 thinking level 见结果。 |
| `CMD-DEFAULT-CONFIG` | internal/core/engine/defaults.go `defaultModelSet`、`newChatThread` | 全局 selector 或 thinking 默认值与原生 Pi 配置不一致。新 Work 实际使用的模型及 thinking level 见结果。 |
| `CMD-FORK` | internal/core/engine/fork.go `forkPrepare` 与 internal/core/engine/import.go `importFinish` | 子聊天已创建，但导入完成标记缺失，或前置历史没有完整出现，后续请求受阻。 |
| `CMD-MODEL` | internal/core/engine/modelcmds.go `modelAndEffort` | 把 fake/quick:low 整体作为模型查找并报未知，未切换配置。 |
| `CMD-SKILLS` | internal/core/engine/commands_ext.go `cmdSkills` | 真实 Teams 运行答复 Skills are not available，未走订阅、安装和手工修改保护。 |
| `CMD-STATS` | internal/core/engine/stats.go `usageOf` | 原生会话已有 assistant usage，统计仍通过 Codex usage cache 读取，Work 和 Control 报无 usage。 |
| `CODEX-CONFIG` | node/pih-host/src/host.ts `createHost`、`makeRuntime` | 用原生 APPEND_SYSTEM.md 验证改动：首次与进行中的请求有旧指令，下个新请求仍用旧指令。 |
| `CODEX-UPGRADE` | internal/core/engine/upgrade.go `cmdCodexUpdate` | 外部安装的 Pi 已被拒绝升级，但答复仍建议 Codex 专属参数 `--codex-path`，与 I2 不符。 |
| `CONTROL-RECREATE` | internal/cli/teams.go `newTeamsCmd` | 确认、mailbox 请求及新 Control 切换通过。旧聊天含带 mention 的新链接，场景仍未通过链接内容断言（真实链接转义了 chat ID），且冻结 CLI 记录仍有差分。 |
| `CTL-QA-VOICE` | internal/core/engine/annotations.go `labelVoice`、internal/core/engine/runner.go `voiceFailure` | 语音消息未进入预期模型调用，部分场景有原始回执但缺少转录文本和语音问答。 |
| `DASH-ORDER` | internal/core/engine/stats.go `usageOf` | 原生会话已有 assistant usage，统计仍通过 Codex usage cache 读取，Work 和 Control 报无 usage。 |
| `DELEG-RESTART` | internal/cli/teams.go `newTeamsCmd` | `--machine-registry` 启动仍失败。需要 internal/app 向引擎提供注册器、委派解码器和 worker，CLI 当前无可用装配接口。 |
| `DELEG-RT` | internal/cli/teams.go `newTeamsCmd` | `--machine-registry` 启动仍失败。需要 internal/app 向引擎提供注册器、委派解码器和 worker，CLI 当前无可用装配接口。 |
| `EDIT-GENERATED-TITLE` | internal/core/piagent/run.go `Adapter.Run` | 普通答复已发布，但没有消费生成标题请求。标题的持久化、手工改名及恢复窗口无法进入。 |
| `EDIT-TITLE-HELD` | internal/core/piagent/run.go `Adapter.Run` | 普通答复已发布，但没有消费生成标题请求。标题的持久化、手工改名及恢复窗口无法进入。 |
| `EDIT-TITLE-RESTART` | internal/core/piagent/run.go `Adapter.Run` | 普通答复已发布，但没有消费生成标题请求。标题的持久化、手工改名及恢复窗口无法进入。 |
| `EDIT-UNREAD` | internal/core/engine/mirror.go `mirrorRead`、internal/core/engine/notify.go `notifyLoop` | 在线通知及未读编辑断言通过。冻结记录里的探测会话新增通知和本地完成通知未单独发出。 |
| `EDIT-VOICE` | internal/core/engine/annotations.go `labelVoice`、internal/core/engine/runner.go `voiceFailure` | 语音消息未进入预期模型调用，部分场景有原始回执但缺少转录文本和语音问答。 |
| `ENTRY-OLDANSWER` | internal/core/engine/sender.go `reportUnknown`、internal/core/engine/receive.go `classify` | 两次重启保留同一 Graph 消息 ID，只有 1 次最终 POST 和 1 次模型调用。首次恢复已投递的答案期间仍发出了 Delivery unconfirmed。 |
| `ENTRY-WATCHDOG-LEGACY` | internal/service/local_linux.go `serveLocal`、internal/cli/selfupdate.go `activeExecutable` | 离线行为断言全通过。同一监督器完成 v9.9.0 → v9.9.1 → v9.9.0，Teams 保持停止且无 Graph 请求。冻结 transcript 仍有标题、原生聊天与 stop 输出差分。 |
| `ENTRY-WATCHDOG-RUNTIME` | internal/service/local_linux.go `serveLocal`、internal/cli/selfupdate.go `activeExecutable` | 离线行为断言全通过。同一监督器在 owner 模式完成 v9.9.0 → v9.9.1 → v9.9.0。冻结 transcript 仍有标题和原生 Control 就绪消息差分。 |
| `F-MIR-8` | internal/core/engine/mirror.go `renderMirrorMode`、internal/core/engine/transcript/pi_tracker.go `Tracker.ReadPi` | 本地 Pi JSONL 里的 citation canary 和 citation_entries 传到了 Teams。 |
| `F-TRN-14` | internal/core/engine/envelope.go `codexInput` | 提交给 Pi 的提示还引用 `cxp skill` 和 `cxp delegate`，应使用 pih 对应名称。 |
| `FORK-CRASH` | internal/core/engine/fork.go `forkPrepare` 与 internal/core/engine/import.go `importFinish` | 子聊天已创建，但导入完成标记缺失，或前置历史没有完整出现，后续请求受阻。 |
| `FORK-CTL` | internal/core/engine/fork.go `forkPrepare` 与 internal/core/engine/import.go `importFinish` | 子聊天已创建，但导入完成标记缺失，或前置历史没有完整出现，后续请求受阻。 |
| `FORK-RUNNING` | internal/core/engine/fork.go `forkPrepare` 与 internal/core/engine/import.go `importFinish` | 子聊天已创建，但导入完成标记缺失，或前置历史没有完整出现，后续请求受阻。 |
| `GRAPH-OUTAGE` | internal/core/engine/mirror.go `mirrorRead`、internal/core/engine/notify.go `notifyLoop` | Graph 故障前，探测会话回答已镜像，预期的独立完成通知未到。测试因此未进入后续恢复断言。 |
| `INBOX` | internal/cli/teams.go `newTeamsCmd` | `--machine-registry` 启动仍失败。机器 inbox 和注册须由 internal/app 组装到运行中的引擎。 |
| `INSTALL-ENTRYPOINTS` | 仓库根目录 `install.sh`、`install.ps1` 安装入口 | 合并树没有这两个入口，无法验证冻结安装脚本的行为。 |
| `MIR-BAD-RECORDS` | internal/core/engine/transcript/pi_tracker.go `Tracker.ReadPi` | 带大图、工具记录和未知记录的 Pi JSONL 之后，下一条有效回答未镜像。 |
| `MIR-REWRITE` | internal/core/engine/rename.go `autoName` | 原生文件替换后未重建聊天或重复旧记录，但完成通知的聊天标题改成了替换记录的请求标题。 |
| `MODEL-SWITCH-BUSY` | internal/core/engine/receive.go `ackHeld`、internal/core/engine/silence.go `textQueuedAck` | 忙碌时后续请求未得到冻结的排队确认，模型切换流程因前置条件缺失而终止。 |
| `MOVED-HOME` | internal/core/engine/takeover.go `supersededBy`、`standDown` 与 internal/app/hosts.go `hostPool.acquire` | 复制或迁移后的新节点取得 Teams 权限，未继续回答原会话，或旧节点未发布预期退让与已处理提示。 |
| `MOVED-LIVE-BOTH` | internal/core/engine/takeover.go `supersededBy`、`standDown` 与 internal/app/hosts.go `hostPool.acquire` | 复制或迁移后的新节点取得 Teams 权限，未继续回答原会话，或旧节点未发布预期退让与已处理提示。 |
| `MOVED-LIVE-STOPPED` | internal/core/engine/takeover.go `supersededBy`、`standDown` 与 internal/app/hosts.go `hostPool.acquire` | 复制或迁移后的新节点取得 Teams 权限，未继续回答原会话，或旧节点未发布预期退让与已处理提示。 |
| `NO-WINDOW` | internal/core/engine/mirror.go `mirrorLoop` | 冻结场景没有新聊天追平通知，合并树在相同测试路径发出了这条通知。 |
| `PAUSE-ALIAS` | internal/cli/teams_stop.go `teamsStopDescription` | 离线行为断言全通过，包括隐藏 alias、停用原因、恢复和重复调用。冻结 transcript 仍有差分。 |
| `PI-UPDATE-ENTRYPOINTS` | node/pi-launcher/src/main.ts `launch` | 原生 Pi 的更新动作未调用 pih --upgrade-pi，违反 R7。 |
| `PUBLISH-HISTORY-CLI` | internal/cli/teams.go `newTeamsCmd` | 确认、选择器、首次发布、重复发布和 force 入口已接通。历史计数断言仍失败：Draft the schema 出现三次。另有冻结 transcript 差分。 |
| `R-37-out` | internal/core/engine/outbound.go `manifestBlocks` | 文件清单场景有模型调用，答案和附件没有作为冻结 final 发出。 |
| `R-4-paging` | internal/channel/teams/receive.go `messagesURL`、internal/channel/teams/adapter.go `pageSize` | 两条请求均按顺序各执行一次，nextLink 已实测。冻结夹具放入 30 条系统事件，移植为跨越生产 50 条页边界放入 50 条，golden 的系统事件数和消息编号因此变化。暂列为生产分页配置差异，功能缺陷待裁定。 |
| `REMOTE-TERMINAL` | internal/app/hosts.go `hostPool.terminal` | 共享会话的另一台主机打开终端得到通用 host exited，未得到拥有端与 SSH 提示。 |
| `RETRY-CMDS` | internal/core/engine/runner.go `failureRetry` | 重试答复直接暴露 provider 400 错误包装，冻结文案只含诊断正文。 |
| `RETRY-STATUS` | internal/core/engine/runner.go `progressRecord`、internal/core/piagent/run.go `awaitRun` | 原生 529 重试的分窗口状态、脱敏诊断和最终结果未满足冻结约束。 |
| `RUN-INTERVAL` | internal/cli/teams.go `newTeamsCmd` | `teams run --interval` 仍拒绝参数。internal/app 当前只接受引擎默认值和测试接缝，缺少生产轮询间隔输入。 |
| `RUN-ONCE` | internal/cli/teams.go `newTeamsCmd` | `teams run --once` 仍拒绝参数。需要 daemon/engine 提供首轮回读、mailbox 和出站 drain 完成信号后退出。 |
| `SEND-FILE-CLI` | internal/cli/teams.go `newTeamsCmd` | 确认、路径校验和在线两次发送通过。离线排队后需要 `run --once` 处理，因缺少单轮运行入口而未发送第三份附件。 |
| `SERVICE-STANDBY` | internal/app/teams.go `teamsRuntime.run`、internal/core/piagent/run.go `Adapter.Run` | 开关移除后待机节点取得 Teams lease，但未继续原 Work 的等待请求。 |
| `SETUP-ERR` | internal/core/piagent/agent.go `notStarted`、internal/core/engine/runner.go `failureRetry` | 主机启动失败未回报可操作的 Node 诊断和明确的重试提示。 |
| `SHARED-INPUT` | node/pih-control/src/submission.ts `Submissions` | 共享 Pi 会话没有按预期镜像 TUI 入站，或跟进请求额外进入 provider 调用。 |
| `SHARED-LOCAL-FIRST` | node/pih-control/src/submission.ts `Submissions` | 共享 Pi 会话没有按预期镜像 TUI 入站，或跟进请求额外进入 provider 调用。 |
| `SHARED-NEW-TUI` | node/pih-control/src/submission.ts `Submissions` | 共享 Pi 会话没有按预期镜像 TUI 入站，或跟进请求额外进入 provider 调用。 |
| `SHUTDOWN` | internal/cli/teams_stop.go `teamsStopDescription` | 离线行为断言全通过，包括停用原因和恢复后恰好一次答复。冻结 transcript 仍有差分。 |
| `SHUTDOWN-FORMS` | internal/cli/teams_stop.go `teamsStopDescription` | 离线行为断言全通过，包括斜杠命令和停用原因。冻结 transcript 仍有差分。 |
| `SKILLS-PUSH` | internal/core/engine/commands_ext.go `cmdSkills` | 真实 Teams 运行答复 Skills are not available，未走订阅、安装和手工修改保护。 |
| `STANDBY-LOCKED` | internal/app/teams.go `teamsRuntime.run`、internal/app/hosts.go `hostPool.acquire` | B 取得 Teams lease，仍没有执行原会话的等候请求，旧 owner 仅冻结或还占用会话。 |
| `STANDBY-TAKEOVER` | internal/app/teams.go `teamsRuntime.run`、internal/app/hosts.go `hostPool.acquire` | B 取得 Teams lease，仍没有执行原会话的等候请求，旧 owner 仅冻结或还占用会话。 |
| `STATS-RESETS` | internal/core/engine/stats.go `usageOf` | 原生 assistant usage 跨重启与会话变更后未计入预期的用量统计。 |
| `STATUS-SOURCE` | internal/cli/teams_status.go `teamsStatus` | 控制聊天链接及停止后 SQLite 计数可读。现有 live 快照缺少 Sessions、Outbox 和 Helper update，运行中状态与停止后的字段仍不一致。 |
| `STATUS-VERSIONS` | internal/cli/teams_status.go `teamsStatus` | 待启用版本和停止后的最近轮询断言通过。场景先启动 dev 二进制，再安装相同字节的 v9.9.0，首次断言要求运行版本和安装版本相等。CLI 显示运行 dev、安装 v9.9.0。 |
| `STOP-RESTART` | internal/cli/daemon.go `runTeams` | 前台 `teams run` 已在获取本机 daemon 锁前拒绝，并提示 `pih teams start`。B 接管后没有完成 held 请求，场景仍失败。 |
| `STOP-SHARED` | internal/cli/teams_stop.go `teamsStopDescription`、internal/app/teams.go `teamsRuntime.run` | 状态使用冻结 cxp 模板（命令带反引号），此场景断言中的命令省略反引号。B 接管后 held 请求超时。 |
| `STOP-START` | internal/cli/teams_stop.go `teamsStopDescription` | 离线行为断言全通过，包括停用原因、恢复和重复调用。冻结 transcript 仍有差分。 |
| `TAKEOVER-LEFTOVER` | internal/core/engine/takeover.go `announceTakeover` | 接管后缺少一次带新主机名的 control 提示。 |
| `TERMINAL-EXTENSION-QUESTIONS` | node/pih-host/src/host.ts `startInteractive` | 第三方对话可由 Pi 终端回答，无 Teams 等待 TUI 输入通用说明。 |
| `TERMINAL-NO-BRIDGE` | internal/core/piagent/run.go `Adapter.Run` 与 internal/core/engine/runner.go `failureRetry` | 原生 Pi 写入期间未给出单次只读排队说明，释放写权后未执行已排队的 Teams 请求。 |
| `TURN-PROGRESS-BATCH-CRASH` | node/pih-control/src/submission.ts `Submissions` 与 internal/core/piagent/run.go `awaitRun` | Pi 在两次模型请求之间处理工具调用，Teams 没有收到中间文本。合并 POST、429 与宕机回读依赖这些文本。 |
| `TURN-PROGRESS-INTEGRITY` | node/pih-control/src/submission.ts `Submissions` 与 internal/core/piagent/run.go `awaitRun` | Pi 在两次模型请求之间处理工具调用，Teams 没有收到中间文本。合并 POST、429 与宕机回读依赖这些文本。 |
| `TURN-UNPHASED` | node/pih-control/src/submission.ts `Submissions` 与 internal/core/piagent/run.go `awaitRun` | Pi 在两次模型请求之间处理工具调用，Teams 没有收到中间文本。合并 POST、429 与宕机回读依赖这些文本。 |
| `VOICE` | internal/core/engine/annotations.go `labelVoice`、internal/core/engine/runner.go `voiceFailure` | 语音消息未进入预期模型调用，部分场景有原始回执但缺少转录文本和语音问答。 |
| `WEBHOOK-CTL` | internal/core/engine/webhook.go `cmdWebhook` | 命令被拒为 Workflow webhooks are not available，未返回 setup 与 test 指令。 |
| `WORK-RECREATE` | internal/cli/teams.go `newTeamsCmd` | 确认、选择器、聊天重建和会话继续通过。旧聊天链接原始 ID 断言和新聊天历史计数仍失败，且有冻结 transcript 差分。 |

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
