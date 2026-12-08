# M25b 移植状态

M25 已登记 39 个冻结场景。M25b 的范围是余下的 123 个，其中 8 个旧迁移场景按 owner 裁定撤销。
本次 strict 清点登记 **112/154** 个适用的冻结场景。UX 登记 **74/74** 项。
离线容器已取得 **6 通过、119 失败** 的场景结果。以下使用每个场景最近一次的结果。

## 移植变化

- cxp fake app-server 调用改由 fake model 独立核对。模型流、Graph 请求和消息作为事件屏障。
- 冻结 golden 保持 SHA-256 校验。差分只移除内部调用诊断，H5、R9 已批准的可见变更按具体行登记。
- 根据 owner 裁定从 strict 清单撤销 8 个旧迁移场景。goal 执行改为未开放回复、零模型调用和零 goal 产物。
- Pi 模型、任务记录和会话使用原生设置及 Pi v3 JSONL。多主机场景使用 Teams lease 和 Graph 请求来判断接管。
- 补充引用现有安装、终端、设置、provider、代理和 Questions 场景。strict 检查这些源测试声明。

## 容器结果

每行记录最近一次离线容器运行中的一个失败证据。可见差分使用已校验的 golden。缺少前置条件的场景可能还有未执行的断言。

通过场景 `COEXISTENCE`、`LINKS`、`RUN-DEFAULT-PI`、`TERMINAL-CTRL-A`、`TERMINAL-QUIT`、`WAKE-SYNTAX`。

| 场景 | 首个可用失败证据 |
|---|---|
| `AUTH-SCOPES` | &#96;cxp teams auth config&#96; saves the scopes and reports them refused: expected Not ready: unexpected Teams Graph scope(s): Mail.Read, Sites.FullControl.All; set PIH_TEAMS_ALLOW_UNSAFE_SCOPES=1 to override; observed exit 1: Saved Teams auth config: &lt;root&gt;/home/.config/pih/teams-auth.json.sqlite |
| `CANCEL-CMDS` | 可见差分。+   &#124; &lt;p&gt;Received at &lt;a href="https://teams.microsoft.com/l/message/&lt;chat:2&gt;/&lt;msg:24&gt;?context=%7B%22contextType%22%3A%22chat%22%7D"&gt;&lt;event-time&gt;&lt;/a&gt;&lt;/p&gt; |
| `CAP-CONTINUE` | model request 2 not received |
| `CAP-RETRY` | 可见差分。+   &#124; &lt;p&gt;Connection dropped. Pi is reconnecting.&lt;/p&gt; |
| `CLI-READONLY` | &#96;pih teams doctor --live&#96; reads the account and the control chat: expected exit 0; GET /me and GET /chats/{chat}/messages; observed exit 1, []: "Error: channel: rejected: graph GET /v1.0/me: Get \"https://graph.microsoft.com/v1.0/me?$select=id,displayName,userPrincipalName\": proxyconnect tcp: dial tcp 127.0.0.1:9: connect: connection refused\n" |
| `CMD-CLOSE` | 可见差分。-   &#124; &lt;hr/&gt; |
| `CMD-CONTROL-FORMS` | wait: reply containing "usage: continue &lt;number-or-session-id&gt;": expected condition within 30s; observed timed out; last state: last reply: 🔧 Helper: 📁 Workspaces No local Pi workspaces found on this machine. Pi history is stored locally. If you used Pi on another computer, run this helper the… |
| `CMD-DEFAULT` | reply to default contains Source: Pi default: expected Source: Pi default; observed 🔧 Helper: Global defaults (Control chat only) Scope: newly created Teams chats. Does not change: this Control chat or existing Work chats. Global default model Configured selector: default Effective for new chats: fake/probe Provider: Pi Official Source: Pi account default Applies to: newly created Teams chats; existing chats are unchanged. Gl… |
| `CMD-DEFAULT-CONFIG` | reply to default status contains medium: expected medium; observed 🔧 Helper: Global defaults (Control chat only) Scope: newly created Teams chats. Does not change: this Control chat or existing Work chats. Global default model Configured selector: default Effective for new chats: fake/quick Provider: Pi Official Source: Pi account default Applies to: newly created Teams chats; existing chats are unchanged. Global default effo… |
| `CMD-EFFORT` | reply to effort contains Source: Pi default: expected Source: Pi default; observed 🔧 Helper: Current chat effort (Work) Effective for next turn: medium Source: Pi runtime default Applies to: turns that start after a change in this chat; an active task is interrupted and continued with the new settings. Model for this chat: fake/probe Model-advertised default: medium Available: off, minimal, low, medium, high |
| `CMD-FORK` | fork posts history once before the marker: Please answer E2E-CMDFORK-before-1: expected one record before marker; observed 0 |
| `CMD-GOAL` | R9 未开放回复和零模型调用均已断言。可见记录仍与 cxp 的 goal 前置普通轮次及后续消息不同。 |
| `CMD-HELP` | 可见差分。+   &#124; &lt;code&gt;helper stats&lt;/code&gt; or &lt;code&gt;!stats&lt;/code&gt; - show Pi token usage from the linked local history&lt;br&gt; |
| `CMD-MODEL` | Pi request contains E2E-CMDMODEL-default-1: expected E2E-CMDMODEL-default-1; observed User message: Please answer E2E-CMDMODEL-mini-2 Teams helper safety: - You are running inside a Pi turn launched by the Teams helper. - The current Teams request is the &#96;User message&#96; section above. Treat earlier Teams requests in resumed Pi history as completed context, not as work to continue or answer, unless the current user explicitly a… |
| `CMD-MODEL-CTL` | 可见差分。+   &#124; &lt;p&gt;Official Pi models&lt;/p&gt; |
| `CMD-SKILLS` | wait: reply containing "subscription": expected condition within 30s; observed timed out; last state: last reply: 🔧 Helper: Skills are not available in this helper. |
| `CMD-STATS` | the work chat reports native Pi usage by model and cost: expected 2,560 total, 2,400 input, fake/probe, cost; observed 🔧 Helper: STATS: Pi tokens Session: s001 Pi thread: L3NjcmF0Y2gvVGVzdFN0YXRzMjc0NTg5NzczOC8wMDEvaG9tZS8ucGkvYWdlbnQvc2Vzc2lvbnMvLS1zY3JhdGNoLVRlc3RTdGF0czI3NDU4OTc3MzgtMDAxLXdvcmstc3RhdHMtLS8yMDI2LTEyLTA4VDA1LTE2LTE0Ljc0MzEyMjM5NFpfTVpOS0pRWUdXRTNRQk8yTENEVExCTUhFWkwuanNvbmwAMDFhMjU0MTQtYmU0OC03MjQxLThlOTgtNW… |
| `CMD-WORK-FORMS` | 可见差分。+   &#124; &lt;p&gt;s001 (active): idle, 0 queued. Directory: &lt;code&gt;&lt;root&gt;/work/forms&lt;/code&gt;. Auto park: on.&lt;/p&gt; |
| `CODEX-MANAGED` | 可见差分。+   &#124; &lt;p&gt;Answered by the managed Pi E2E-CODEXMANAGED-managed1-1&lt;/p&gt; |
| `CODEX-UPGRADE` | 可见差分。+   &#124; &lt;p&gt;⚠️ Pi CLI update is not available in this helper process: it runs a Pi CLI chosen with &lt;code&gt;--codex-path&lt;/code&gt;. Update that Pi installation directly.&lt;/p&gt; |
| `CONTROL-RECREATE` | refuses teams control --recreate: expected rerun with --yes; observed exit 1: Error: unknown flag: --recreate |
| `CTL-ATTACH` | 可见差分。+   &#124; &lt;p&gt;I could not process 1 Teams attachment(s): Teams-hosted inline content. Supported inputs are plain text plus Teams-hosted inline/reference file attachments that the current Graph scopes can download. For generated files from Pi, use &lt;code&gt;helper file &lt;relative-path&gt;&lt;/code&gt; from the Teams outbound root. Files and images belong in a 💬 Work chat; the 🏠 control chat only handles text commands like &lt;code&gt;projec… |
| `CTL-QA` | 可见差分。+   &#124; &lt;p&gt;ask what does E2E-CTLQA-ask-1 mean?&lt;/p&gt; |
| `CTL-QA-RESTART` | 可见差分。-   &#124; &lt;hr/&gt; |
| `CTL-QA-VOICE` | wait: SUT message containing "E2EANSWER-1 answer for E2E-CTLQAVOICE-voice-1" in &lt;chat&gt; expected condition within 30s; observed timed out; last state: 2 SUT messages in chat |
| `DASH-FLOW` | workspace list omitted all Pi fixtures: 🔧 Helper: 📁 Workspaces No local Pi workspaces found on this machine. Pi history is stored locally. If you used Pi on another computer, run this helper there too. Next: send new &lt;directory&gt; to create a Work chat for a directory. |
| `DASH-ORDER` | wait: the imported session's work chat: expected condition within 30s; observed timed out; last state: 3 chats |
| `DELEG-RESTART` | daemon 拒绝 --machine-registry，未进入委派后的重启阶段。 |
| `DELEG-RT` | daemon 拒绝 --machine-registry，未进入注册及 SDK 委派。 |
| `DELETED-CLI` | &#96;pih teams path mode captured-terminal&#96; is gone: expected non-zero exit, unknown; observed exit 1: Error: daemon configuration (M24) is unavailable in this build |
| `DELETED-CMDS` | 可见差分。+   &#124; &lt;code&gt;helper stats&lt;/code&gt; or &lt;code&gt;!stats&lt;/code&gt; - show Pi token usage from the linked local history&lt;br&gt; |
| `DUP` | 可见差分。-   &#124; &lt;hr/&gt; |
| `EDIT-FREEZE` | 可见差分。+   &#124; &lt;p&gt;Paused at &lt;a href="https://teams.microsoft.com/l/message/&lt;chat:2&gt;/&lt;msg:4&gt;?context=%7B%22contextType%22%3A%22chat%22%7D#pih-freeze%3A1796706755710"&gt;&lt;event-time&gt;&lt;/a&gt;&lt;/p&gt; |
| `EDIT-LABEL` | 可见差分。+   &#124; &lt;p&gt;⏳ Pi is working. Request accepted.&lt;/p&gt; |
| `EDIT-RENAME` | 可见差分。+   &#124; &lt;p&gt;&lt;strong&gt;💬 newbox - Tidy the build E2E-EDITRENAME-a-1&lt;/strong&gt; [active]&lt;br&gt; |
| `EDIT-TITLE` | Pi 的 /name 在终端确认名称，下一轮后 Teams 仍保留首次任务标题。 |
| `EDIT-UNREAD` | wait: caught-up session mirrored: expected condition within 45s; observed timed out; last state: 0 chats |
| `EDIT-VOICE` | Teams 回执先出现。释放 ASR 后，fake model 未收到含语音转录的请求。 |
| `ENTRY-FRESH` | 可见差分。-   &#124; &lt;hr/&gt; |
| `F-MIR-8` | Teams 回答保留代码块示例且不泄露标记。Pi 终端发出的回答没有镜像到工作聊天，无法验证本地镜像的净化。 |
| `F-RND-8` | 可见差分。+   &#124; &lt;p&gt;⏳ Pi is working. Request accepted.&lt;/p&gt; |
| `F-RND-9` | 可见差分。+   &#124; &lt;p&gt;E2EANSWER-&lt;n&gt; answer for E2E-FRND9-reply-2&lt;/p&gt; |
| `F-TRN-14` | F-TRN-14 the prompt matches the expected envelope byte for byte: expected User message + safety + math + outbound directory + manifest instructions; observed differs at byte 922: got "cxp skill and its &#96;cxp delegate&#96; workflow when the task needs another signed-in Teams machine. Put fractions, sums, integrals, matrices, and display math in &lt;m&gt;…", want "pih skill and its &#96;pih delegate&#96; workflow when the task needs another signe… |
| `FORK-CRASH` | wait: parent for the long fork: expected condition within 30s; observed timed out; last state: 1 chats |
| `FORK-CTL` | fork posts history once before the marker: Please answer E2E-FORKCTL-one-1: expected one record before marker; observed 0 |
| `FORK-RUNNING` | fork posts history once before the marker: Please answer E2E-FORKRUNNING-before-2: expected one record before marker; observed 0 |
| `GOAL-ARTIFACTS` | 未开放回复、重启后零模型调用和零上传均已断言。旧场景的普通轮次、fork 及其可见消息仍有差分。 |
| `GRAPH-OUTAGE` | wait: local answer mirrored: Watcher ready: expected condition within 30s; observed timed out; last state: 0 chats |
| `GROUP-CMDS` | 可见差分。+   &#124; &lt;p&gt;s001 (active): idle, 0 queued. Directory: &lt;code&gt;&lt;root&gt;/work/group&lt;/code&gt;. Auto park: on.&lt;/p&gt; |
| `HISTORY-PI` | history lists only native Pi sessions: expected e2500000-0000-4000-8000-000000000001; observed Error: history index (M17) is unavailable in this build |
| `IMPORT-AGAIN` | wait: s001: expected condition within 30s; observed timed out; last state: 1 chats |
| `IMPORT-CRASH` | wait: the import's chat: expected condition within 30s; observed timed out; last state: 1 chats |
| `INSTALL-ENTRYPOINTS` | 工作树缺少冻结的安装入口，无法验证脚本入口。 |
| `INT-NOTICE` | wait: SUT message containing "Pi request interrupted" in &lt;chat&gt; expected condition within 30s; observed timed out; last state: 3 SUT messages in chat |
| `KILL-SWITCH` | 可见差分。-   &#124; &lt;hr/&gt; |
| `MIR-BAD-RECORDS` | wait: local answer mirrored: E2E-MIRBADRECORDS-firstanswer-2: expected condition within 30s; observed timed out; last state: 0 chats |
| `MIR-PROGRESS-CATCHUP` | wait: local answer mirrored: E2E-MIRPROGRESSCATCHUP-liveanswer-1: expected condition within 30s; observed timed out; last state: 0 chats |
| `MIR-REWRITE` | wait: local answer mirrored: Answer two E2E-MIRREWRITE-twoanswer-4: expected condition within 30s; observed timed out; last state: 0 chats |
| `MODEL-SHOWN` | answer footer names the model that received the request: expected model - fake/probe; observed […3 earlier [&lt;event-time&gt; sut] 🔧 Helper: Chat: Work Session: s001 Effective: Pi Official (fake/probe) Selector: default (dynamic Pi account default) Selection: global default Effective eff… [&lt;event-time&gt; user] 🧑‍💻 User: Please answer E2E-MODELSHOWN-work-1 🔧 Helper: ⏳ Pi is working. Request accepted. Recei… |
| `MODEL-SWITCH-BUSY` | wait: queued request acknowledged: expected condition within 30s; observed timed out; last state: waiting for queue receipt |
| `NEW-CRASH` | 可见差分。-   &#124; &lt;hr/&gt; |
| `NEW-MKDIR` | wait: reply containing "📁 Workspaces Reply with a number to open a workspace.": expected condition within 30s; observed timed out; last state: last reply: 🔧 Helper: 📁 Workspaces No local Pi workspaces found on this machine. Pi history is stored locally. If you used Pi on another computer, run this helper the… |
| `NO-WINDOW` | wait: local history watcher ready: expected condition within 30s; observed timed out; last state: no mirrored probe |
| `NOTIFY-BURST` | 可见差分。-   &#124; &lt;hr/&gt; |
| `NOTIFY-NOWH` | 可见差分。-   &#124; &lt;hr/&gt; |
| `NOTIFY-WH` | pih teams workflow enable exited 1 |
| `NOTIFY-WH500` | pih teams workflow enable exited 1 |
| `NOTIFY-WHDOWN` | pih teams workflow enable exited 1 |
| `PARK-CTL` | 可见差分。-   &#124; &lt;hr/&gt; |
| `PARK-POLICY` | existing chat defaults to automatic park: expected on; observed Error: unknown command "park" for "pih teams service" |
| `PAUSE-ALIAS` | pause uses the stop reply: expected exit 0 and restart instruction; observed Error: unknown command "lunch" for "pih teams stop" |
| `PI-UPDATE-ENTRYPOINTS` | Pi's native update action delegates to the pih installer: expected pih --upgrade-pi {version}; observed [] |
| `PUBLISH-HISTORY-CLI` | wait: s001: expected condition within 30s; observed timed out; last state: 1 chats |
| `R-1-2-3` | 可见差分。-   &#124; &lt;hr/&gt; |
| `R-11` | 可见差分。-   &#124; &lt;hr/&gt; |
| `R-12` | 可见差分。-   &#124; &lt;hr/&gt; |
| `R-20-33` | 可见差分。+   &#124; &lt;p&gt;Received at &lt;a href="https://teams.microsoft.com/l/message/&lt;chat:2&gt;/&lt;msg:7&gt;?context=%7B%22contextType%22%3A%22chat%22%7D"&gt;&lt;event-time&gt;&lt;/a&gt;&lt;/p&gt; |
| `R-26` | 可见差分。+   &#124; &lt;p&gt;I cannot accept raw API keys in normal Teams messages. The key was not stored or sent to Pi. Pi here uses its own sign-in; third-party model API keys are not supported.&lt;/p&gt; |
| `R-36` | 可见差分。-   &#124; &lt;hr/&gt; |
| `R-37` | 可见差分。+   &#124; &lt;p&gt;⏳ Pi is working. Request accepted.&lt;/p&gt; |
| `R-37-out` | pih teams workflow enable exited 1 |
| `R-4-29` | R-33/F-TRN-5 interrupted turn A is reported once: expected 1 interruption notice; observed 0 |
| `R-4-paging` | 可见差分。+   &#124; &lt;p&gt;Received at &lt;a href="https://teams.microsoft.com/l/message/&lt;chat:2&gt;/&lt;msg:54&gt;?context=%7B%22contextType%22%3A%22chat%22%7D"&gt;&lt;event-time&gt;&lt;/a&gt;&lt;/p&gt; |
| `R-43` | 可见差分。-   &#124; &lt;hr/&gt; |
| `R-5` | 可见差分。-   &#124; &lt;hr/&gt; |
| `R-5a-crash` | 可见差分。-   &#124; &lt;hr/&gt; |
| `R-5b` | 可见差分。+   &#124; &lt;p&gt;s001 (active): idle, 0 queued. Directory: &lt;code&gt;&lt;root&gt;/work/unconfirmed&lt;/code&gt;. Auto park: on. Delivery: 0 awaiting send, 1 unconfirmed (retained without automatic resend; later messages can continue).&lt;/p&gt; |
| `R-6` | 可见差分。-   &#124; &lt;hr/&gt; |
| `R-7` | 可见差分。+   &#124; &lt;p&gt;🔧 Helper: ⏳ Pi is working. Request accepted.&lt;/p&gt; |
| `R-9-10` | wait: local answer mirrored: Watcher ready: expected condition within 30s; observed timed out; last state: 0 chats |
| `REMOTE-TERMINAL` | remote terminal names the owner and gives the SSH hint: expected ssh host-a; observed host exited unexpectedly |
| `RESTART` | 可见差分。-   &#124; &lt;hr/&gt; |
| `RESTART-DRAIN` | wait: SUT message containing "Pi request interrupted" in &lt;chat&gt; expected condition within 30s; observed timed out; last state: 4 SUT messages in chat |
| `RETRY-CMDS` | wait: SUT message containing "Pi request interrupted" in &lt;chat&gt; expected condition within 30s; observed timed out; last state: 11 SUT messages in chat |
| `RUN-ONCE` | &#96;run --once&#96; exits by itself, with status 0: expected exited, status 0; observed exited=true err=exit status 1 |
| `SEND-FILE` | 可见差分。+   &#124; &lt;p&gt;Teams file upload rejected: the path must stay inside the outbound root. &lt;code&gt;helper file&lt;/code&gt; only reads relative files under the Teams outbound root: &lt;root&gt;/home/.local/state/pih/teams/&lt;hex:1&gt;/core-files/outbound&lt;/p&gt; |
| `SEND-FILE-CLI` | CLI 返回 M24 mailbox 未开放，并拒绝 --session 和 --allow-local-path。上传数为零。 |
| `SETUP-CXP-PROXY` | 配置目录已提供 cxp 代理配置，pih setup 没有提供复用选项。 |
| `SHARED-INPUT` | 队列确认已出现。虚拟终端的追加输入未镜像到 Teams，场景在 2 次模型请求处停止，预期 3 次。 |
| `SHARED-LOCAL-FIRST` | wait: the first terminal prompt creates a Work chat: expected condition within 30s; observed timed out; last state: terminal prompt absent from Teams |
| `SHARED-NEW-TUI` | wait: the first terminal prompt creates a Work chat: expected condition within 30s; observed timed out; last state: terminal prompt absent from Teams |
| `SHUTDOWN` | status names the stop cause and how to restart: expected Stopped on all machines by &#96;shutdown&#96; in the Teams control chat (host-a, &lt;time&gt;). Start again with &#96;pih teams start&#96;.; observed Teams is stopped. |
| `SHUTDOWN-FORMS` | status names the stop cause and how to restart: expected Stopped on all machines by &#96;shutdown&#96; in the Teams control chat (host-a, &lt;time&gt;). Start again with &#96;pih teams start&#96;.; observed Teams is stopped. |
| `SILENCE` | 可见差分。+   &#124; &lt;p&gt;Still working. No new Pi update yet.&lt;/p&gt; |
| `SKILLS-PUSH` | wait: reply containing "Added demo": expected condition within 30s; observed timed out; last state: last reply: 🔧 Helper: Skills are not available in this helper. |
| `STATUS-SOURCE` | status while the helper runs shows its state in full: expected Owner … (live); no Store details note; Running version, Helper update, Sessions 0, Requests, Unsent messages, Workflow cards; observed  &#124;  &#124;  &#124;  &#124;  &#124;  &#124;  &#124; |
| `STOP-START` | pih teams stop names the owner and how to restart: expected owner and restart command; observed Teams is stopped. |
| `TAKEOVER-KILLED` | wait: SUT message containing "E2EANSWER-1 answer for E2E-TAKEOVERKILLED-held-2" in &lt;chat&gt; expected condition within 30s; observed timed out; last state: 4 SUT messages in chat |
| `TAKEOVER-LEFTOVER` | model request 3 not received |
| `TAKEOVER-SAME-HOST` | 可见差分。-   &#124; &lt;hr/&gt; |
| `TAKEOVER-SIMULTANEOUS` | 可见差分。-   &#124; &lt;hr/&gt; |
| `TEAMS-READ` | pih teams read https://teams.microsoft.com/l/message/19:read-test@thread.v2/1796706980281?context=%7B%22contextType%22%3A%22chat%22%7D --json -&gt; exit 1 |
| `TERMINAL-EXTENSION-QUESTIONS` | 第三方弹窗可在 Pi 终端回答。Teams 缺少等待终端输入的通用通知。 |
| `TERMINAL-NO-BRIDGE` | 原生 Pi 持有写权时发起了本地模型请求，Teams 没有提前执行待办。Teams 缺少只读提示，Pi 退出后仍未发出排队请求。 |
| `THROTTLE-CRASH` | 可见差分。-   &#124; &lt;hr/&gt; |
| `VOICE` | model request 1 not received |
| `WEBHOOK-CTL` | reply to helper webhook contains helper webhook setup: expected helper webhook setup; observed 🔧 Helper: ⚠️ Workflow webhooks are not available in this Teams service. |
| `WORK-RECREATE` | wait: s001: expected condition within 30s; observed timed out; last state: 1 chats |
| `WORKFLOW-LIVE` | &#96;teams workflow enable&#96; while running is applied by the running helper: expected exit 0, "applied the change"; observed exit 1: Error: unknown flag: --webhook-url-file |

## strict 缺项

以下场景仍待移植，保留在 strict 冻结清点中。

- `chats` `DUP-EDGE`。
- `commands` `STATS-RESETS`。
- `cost` `IDLE`、`INBOX`。
- `crash` `B-5`、`CATCHUP-CRASH`。
- `edits` `EDIT-GENERATED-TITLE`、`EDIT-TITLE-HELD`、`EDIT-TITLE-RESTART`。
- `entry` `BREAKER-BACKLOG`、`CATCHUP-LIVE`、`ENTRY-OLDANSWER`、`ENTRY-RESUMECHECK`、`ENTRY-WATCHDOG-LEGACY`、`ENTRY-WATCHDOG-RUNTIME`、`RUN-INTERVAL`、`STATUS-VERSIONS`。
- `faults` `SETUP-ERR`。
- `lifecycle` `BREAKER`、`PARK`。
- `sharedhome` `MOVED-HOME`、`MOVED-LIVE-BOTH`、`MOVED-LIVE-STOPPED`、`SERVICE-STANDBY`、`STANDBY-LOCKED`、`STANDBY-TAKEOVER`、`STOP-RESTART`、`STOP-SHARED`、`TAKEOVER-BATCH`、`TAKEOVER-CRASH-MID`、`TAKEOVER-THAW-EARLY`。
- `turns` `ACTIVE-WRITER`、`ACTIVE-WRITER-RESUME`、`CAP-WINDOW`、`CHILD-GUARD`、`CODEX-CONFIG`、`CODEX-LOST`、`FORMULA`、`RETRY-STATUS`、`TURN-PROGRESS-BATCH-CRASH`、`TURN-PROGRESS-INTEGRITY`、`TURN-UNPHASED`。

ENTRY-OLDANSWER、ENTRY-RESUMECHECK、ENTRY-WATCHDOG-LEGACY 也用到了旧版状态。它们超出已批准的撤销范围，仍需决定如何用原生 SQLite 状态保留场景意图。
