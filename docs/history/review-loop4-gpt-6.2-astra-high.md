**现稿仍未满足全部要求。P0 可以冻结合同，P1 可以继续；暂不能进入 P2。** 主要障碍是托管会话仍可能取消错请求、记错输入归属，已有会话也有可丢失历史的写入路径。

本轮仅做只读源码核验，未运行探针，未修改文件，未操作 cxp、codex-helper 或 Teams 进程。pi 基线为 `1.8.0 / 7bfd08b`，cxp 取自本地 `origin/main / 91d1f011`。下文 A、P、U 分别指 [ARCHITECTURE.md](/home/baka/project/pi_harness/261207_try_pi_harness/docs/ARCHITECTURE.md)、[PLAN.md](/home/baka/project/pi_harness/261207_try_pi_harness/docs/PLAN.md)、[UX-DIFF.md](/home/baka/project/pi_harness/261207_try_pi_harness/docs/UX-DIFF.md)。`UX-Rn` 指 UX 合同第二轮条目。

### 第 3 轮逐项复核

| 上轮项 | 本轮结论 |
|---|---|
| B1 | **部分解决。** P1-16 已覆盖选择器改删和 `/fork` 先写。按会话 ID 加锁仍漏掉尚无 ID 的同一个空文件。A:121、133；P:169。 |
| B2、B3 | **B2 部分解决**，交出后崩溃不再自动重发；正文匹配仍不能证明归属。**B3 未解决**，源码明确允许在取 steer 前等待或结束。A:169、179、185。 |
| M1、M2 | **M1 未解决**，宿主收到普通 `message_end` 时写盘尚未发生。**M2 部分解决**，已恢复批准的 `models.json`，S1 已前置本机服务；正式请求和 Linux 浏览器的验收仍低于合同。A:199、329、338；P:168、172。 |
| M3、M4、M5 | **M3 设计已补**，远端问答和定向取消已有 mailbox 路径，双机验收仍缺。**M4 只解决设置落盘**，画面仍会切换。**M5 的原问题在设计上已解决**，截止点避开未完成的工具调用，并保留真实父路径。A:217、233、255–263。 |
| M6、M7、M8、m1 | **M6** 已保护启动时保存的拒绝，保存的允许仍可能被改写。**M7** 已把 provider key 放到共享 home，接管探针仍只验 Graph。**M8** 已有按需订阅和 CPU 门槛，测量口径还需收紧。**m1 已解决**，P0 已要求冻结逐条积压输入。A:150、184、239；P:142、156、167。 |

可直接保留的移植有源码依据。cxp 确实用硬链接逐代仲裁、用待机机的单调时钟判断停跳，跨机接管时隔离旧 WAL。CLI mailbox 每批取 128 项，结果写入和请求删除在同一事务。162 份场景 golden 和 11 份 Teams golden 数量正确，ASR 工作流也确实覆盖六平台、模型和音频版 ffmpeg。对应 R0、R1、R5。依据为 cxp `internal/core/lease/lease.go:13,28,39`、`internal/cli/teams_exchange_sqlite.go:75,107`、`.github/workflows/llama-asr-assets.yml:6`，以及 P:85。

### blocker

| # | 问题与依据 | 具体修改建议 | 要求 |
|---|---|---|---|
| B1 | **交出 steer 后仍有取消空档。** 在 pih 的 `turn_end` 处理器之后，pi 还会等待其他处理器和 `finishTurn`，随后才取队列，甚至可直接结束。此时 Teams 输入已离开 pih 队列，`abort()` 会中止整个活动 run。A:184–191；P:156；pi `core/extensions/runner.ts:1059`、`core/agent-session.ts:977,2665`、`packages/agent/src/agent-loop.ts:295–304`。 | 把定向撤回保留到具体输入被消费的边界。P1-5 在 **Teams 已入 pi 队列、尚未取走** 时用后续处理器暂停，再取消该输入。假模型须看到 TUI 请求正常完成，Teams 请求零次，后续输入各一次。 | R0、R2；F1 |
| B2 | **输入仍可能被记到另一个请求名下。** TUI 可先提交同文并停在异步预处理，此时 pi 仍报告空闲、队列为空。Teams 随后交出同文，TUI 的消息先落盘，A:179 的观察区间内并没有“第二次同文输入”。另外，`prompt()` 在 settled 回调中可以先返回、稍后执行，返回时没看到 `agent_start` 也不能判为 `handled`。A:173–180；P:155；pi `core/agent-session.ts:1171,1575,2202,2227,2273`。 | 删除按正文和全局事件推断归属的规则。在实际接纳本次调用时关联消息对象和落盘 ID，单独记录明确的 `handled` 结果；无法证明时保留 `unknown`。P1-4 增加 **TUI 先进入预处理** 的反向时序，同时要求普通成功输入必须得到确定映射。 | R0、R2；F1 |
| B3 | **同一个空文件可以得到两把写锁。** 锁名包含会话 ID，但用户指定的空 JSONL 没有 ID。两个打开者都可先读到空文件，各自生成 ID，随后以 `w` 打开同一路径；后者可截断前者刚写入的历史。A:121、134–135；P:154；pi `core/session-manager.ts:1054–1064,1081,1147`。 | 对显式文件先按规范化目标路径仲裁，包括空文件和未创建文件。两端打开都复用这次仲裁。P1-3 让两个进程同时打开同一个预建空文件，并验证首条用户消息仍在、最终只有一个有效会话头。 | R0、R1、R5；E7 |
| B4 | **正式推理可能把 key 发到批准范围外。** `secret get` 检查磁盘上的 `baseUrl`，但 pi 取凭据后仍可替换本次请求的 URL。A:338 又允许正式请求跟随重定向，P:168 甚至允许鉴权头未剥离时仅报告风险。U:374 已明确要求禁止重定向。pi `core/model-runtime.ts:685,694`、`packages/ai/src/types.ts:174`。 | 保留批准的 `!pih secret get` 产物，在 provider 包的实际请求出口校验最终 origin 并禁止重定向。P1-15 同时测试运行时 URL 覆盖和 30x，要求第二个接收端收到零请求；删除“报告即可通过”和 S1 残留的旧网关描述。 | R0、R4；B4、UX-R1 |

### major

| # | 问题与依据 | 具体修改建议 | 要求 |
|---|---|---|---|
| M1 | **持有写锁也可能丢掉旧历史。** pi 打开旧格式时会迁移，先以 `w` 截断原文件，再逐条重写。中途磁盘写满或宿主退出，唯一原件可能只剩前半段。P1-3 验的是未持锁者零写入。A:122；P:73、154；pi `core/session-manager.ts:1112,1144–1153`。 | 仅对需要迁移的旧文件，在持锁时通过同目录临时副本完成迁移，成功后原子替换。把磁盘写满和中途终止放到迁移写入期间，验收原版或新版至少一份完整可读。 | R0；E1、E4 |
| M2 | **final 仍可能指向上一条 entry。** `AgentSession` 先通知扩展和宿主，再调用 `appendMessage`；普通 assistant 写入后没有补发通用的 `entry_appended`。A:199 的“落盘后立即读叶”没有对应的宿主订阅事件。P:157；pi `core/agent-session.ts:1233–1258`。 | 直接取 `SessionManager.appendMessage()` 成功返回的 ID；该接口也给出原消息对象。settled 时核对 run 结局。P1-6 加入第三方扩展追加 entry，断言发出的正文、entry ID 和提醒次数。pi `core/session-manager.ts:1243–1252`。 | R0、R1；F1、H5 |
| M3 | **托管 fullscreen 的退路违反 Q1。** `/settings` 先停旧 renderer、启动新 renderer，随后才调用设置写入。包装 `SettingsManager` 能保护磁盘设置，无法阻止切屏。“下一个空闲点重建”会让运行中的窗口持续处于 regular。A:216–218；P:153、188；pi `modes/interactive/interactive-mode.ts:1072,1098,5433`。 | 在实际模式切换入口固定托管 renderer。P1-2 从忙碌窗口操作 `/settings`，检查整个过程中未退出全屏且用户设置值保持原值；删除空闲重建这条退路。 | R2、R5；F3、UX-R8 |
| M4 | **原生 Linux 的浏览器登录被降成了打印测试。** P1-15 只要求打印网址和码，无法证明浏览器经过选定代理。pi 还区分 `auth_url` 和 `device_code`；前者可以通过浏览器回调完成，未必有设备码。U:146；A:339–341；P:168；pi `cli/auth-login.ts:171–192`，cxp `internal/cli/app_auth.go:993–1007`。 | 沿用 pi 对两类登录事件的处理。Linux 探针在仅代理可达的环境完成一次浏览器回调和一次设备码流程，以登录成功和实际出口判定。 | R0、R4；B4、D3 |
| M5 | **已保存的允许仍可能被覆盖成拒绝。** A:239 只规定了“无决定”和“已拒绝”的启动参数。对已有允许，pi 仍可先执行返回 `no, remember:true` 的扩展并改写信任存储。反过来，启动时固定的 override 会被新 cwd 的 runtime 继续使用，守卫重新查库本身不会改变它。P:160；pi `core/project-trust.ts:49,56,67,74`、`main.ts:819–835`。 | 对允许和拒绝都显式传递已解析值，并在目标 cwd 变化时用新目录的值构造 runtime。P1-9 检查切换前后的实际决定和磁盘原值。P1-1 的原生对照使用相同的已解析信任值。 | R2；B6 |
| M6 | **双机探针可通过，而远端工具仍卡住、接管后无法推理。** 设计已补了远端问答、取消和共享 key，但 P1-8 验 mailbox 执行次数，P1-14 到 Graph 收发就结束。两者都没有走到正在等待的 pi 工具或实际模型请求。A:150、225–233；P:159、167。 | 复用现有双机夹具。健康远端会话提问后两端同时回答，验工具只收到一个答案；再定向取消一次。接管后用原 provider 经真实 pi 请求假模型，验 Teams 收到一次 final。 | R0、R2、R5；F1、F5、F6、UX-R1 |
| M7 | **分批追加一个超大 JSONL 行时，读取量可能随块数平方增长。** cxp reader 遇到无换行的尾部会读到 EOF，并返回原检查点。若每次文件增长都从该点重读，64 MiB 图片分多次写入时，会反复读取同一前缀；限制内存不能限制 I/O。A:40、304–309；P:47、61；cxp `internal/core/transcript/reader.go:54–65,96`。 | 保留完整行作为持久检查点，同时在本次进程内记住未完成行已扫描的位置。L-LINE 按块追加同一行，每块触发读取；验总读取量随新增字节线性增长，补上换行后只交付一次。 | R0；UX-R8 |

### minor

| # | 问题与依据 | 具体修改建议 | 要求 |
|---|---|---|---|
| m1 | **“无等待时额外 CPU 为 0”没有可重复的计时判据。** 动态退订本身成立，pi 在最后一个处理器移除后会删除该事件项。P:156；pi `core/extensions/loader.ts:285–298`、`core/agent-session.ts:940`。 | 无等待时断言 pih 的处理器调用次数为零；有等待时保留既定的 CPU 增量上限，并在同一长历史夹具上记录每回合延迟和峰值 RSS。 | R0；UX-R4、UX-R8 |

稳定性：blocker=4 major=7 minor=1