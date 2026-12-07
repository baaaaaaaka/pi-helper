# pi-helper 调研报告 v1（待 review）

（作者：Devin。以下是交给用户的第一版报告原文。）

## 0. 结论先行

1. cxp 的用户体验大部分值得照搬，尤其是 Teams 的交互：control chat 加每个会话一个 work chat、编号导航、park/unpark、ACK 和通知的语义、steer 与 queue 的区分、本地 TUI 和 Teams 共用一个会话。
2. 后端的大部分复杂度是"演进出来的补丁"，不该照搬：巨大 JSON State 整库重写；12 种所有权概念；拿"进程活着"当健康；18 个各有策略的 SQLite 文件；双后端兼容层；层层叠加的自更新协议。
3. 2026-11-04 的重写说明了失败模式：一天内删掉 internal/teams（15.2 万行非测试代码）并切成默认实现，之后约 566 个 commit 大量在"恢复 v0.1.20 的行为"，后来专门写了 BEHAVIOR-CATALOG 分 A–H 批补缺口。根因是行为合同没有先固化。
4. pi 和 Codex 的差异会实质改变设计：pi 没有审批机制（审批 broker/AAA 可以不要）；pi 原生支持 steer 和 followUp；pi 的 session entry 有稳定 id；pi 有扩展系统。新问题：pi session 文件没有写锁，一个 RPC 进程只服务一个会话，需要 Node 22.19+。
5. 推进顺序：先产出 UX 行为目录让用户逐条拍板，再定后端不变量和规模预算，然后按纵向切片实现，每片自带端到端场景。

## 1. 来龙去脉（时间线）
- 2026-02 代理包装器（ssh -D + 本地 HTTP CONNECT，代理不健康就杀目标进程）、自动装 codex 与私有 Node、历史 TUI、yolo/cloudgate（后改为标准审批 broker 与 AAA）。
- 03–04 安装与升级加固。
- 05-02 起 Teams helper（Graph 委托用户身份；Azure Bot/频道写入被禁），一个月内堆上 workflow 卡片、dashboard、reload/升级恢复、WSL 接管、beacon、429 压测、降空闲 CPU、ASR、热路径迁 SQLite。
- 06–08 第三方模型（11 月删）、跨机器委派、预览缓存、本地 transcript 镜像（问题主要来源）、所有权与恢复多轮修补；docs/archive 下 20 份 checklist。
- 09-26 rc55 卡死事故：generation 每 4.3s 重建，CPU 88%，心跳新鲜；库 3.3GB 其中 2.8GB 空闲页；设计复审 P-01…P-20。
- 10 月 长期执行 HOLD；11-03 复盘：96h 主线程 1 万多次工具调用、约 15.8 亿 input token，完整追平签收为 0。
- 11-03/04 删 beacon、删 internal/teams（含测试约 39.5 万行），新写 internal/core + internal/channel，当天切为默认。
- 11-05~11-21 按行为目录 A–H 批补齐 v0.1.20 行为；shadow/fidelity；全部状态改原生 SQLite；TUI 共享 app-server、questions、park policy、读凭据回退、重试证据、TUI 静默更新等。

## 2. 问题与根因
- 存储：巨大 State 整库重写；JSON/SQLite 双后端 + projection 可信性机制；数据卫生缺失（12GB 附件、11731 个测试 scope 目录、0644 备份、54 个运行时版本）；事后迁移成本巨大。
- 所有权与恢复：约 12 种所有权概念；纯标注写入被执行级 fence 拦住导致事故；启动路径混进可选工作；状态缺出口。
- 健康与监督：心跳新鲜即健康；重启权威重叠；时间常量冲突。
- Graph 吞吐：轮询按 chat 线性增长（后改活动扫描+冷热分层）；积压回放 0.176 msg/s；限流作用域后来才区分。
- transcript 镜像：Codex rollout 无稳定逐记录 id，只能靠 offset/窗口 hash/source proof/quarantine。
- 外部副作用不确定：结果未知 POST 绝不盲目重放，只用隐藏 marker 回读对账；chat-create 非幂等，307/308 会隐式重发。
- 安装/升级/Windows：168 个 Windows commit；自更新演化成 boot.sqlite + 试运行握手 + nonce loopback + 迁移转发器。
- 测试/CI：依赖墙钟导致大量放宽预算；测试钩子收敛为唯一 CXP_TEST_ONLY_SEAM；兼容表 bot 提交 main 1045 次。
- 流程：按工种拆分反复中转；行为合同未固定；fixture 没走真实初始化；候选持续变化。

## 3. 值得借鉴
### 3a 用户体验
安装与首次运行（一行安装、只问是否用代理、缺啥装啥、doctor、Teams 一键 bootstrap）；代理（固定监听端口、后端按 generation 热替换、健康探测合并、不健康就断、恢复预算、Ctrl+P）；历史 TUI（项目/会话两列、[current]、(New Agent)、预览/搜索/子 agent、带代理打开、先显示最近会话）；Teams control chat（🏠 标题、p/s/编号/new/c/st/d/park/r/fork/model/effort/default/restart/update/ask、help 两级）；work chat（空闲开新任务、忙时 steer、helper queue、回执追加在原消息下、进度合并、最终答案只发一次带 mention+MarkUnread、分片 part i/n、cancel/retry/status/stats/rename/close/publish-history）；通知（关键事件才提醒，Workflow 卡片失败回退 mention）；park（48h 自动、冻结提示、r <id>）；输入（引用/附件/图片/语音 ASR、manifest 产物上传、群聊 @codex 门控、重复 prompt 保护、熔断器、沉默提示）；恢复（同会话继续，一条中断提示；升级前 drain）；混用（本地镜像到 work chat；TUI 与 Teams 共用后端）；Questions；多机（每机一个 control chat；跨机器委派）。
### 3b 后端可沿用
channel.Channel 接口 + 写入结果分类（Rejected/Ambiguous/Throttled/AuthRequired/WindowTooLarge）；新 core 骨架（单 SQLite、类型化列、单写连接 + BEGIN IMMEDIATE + generation fence、事务内无 I/O、固定 loop 由事务唤醒）；Outbox；复审 §4 的 18 条原则；唯一测试接缝；行为目录；干扰矩阵。

## 4. 不要照搬
全量 State 接口与 JSON/projection 双后端；18 个 SQLite 文件和 .published seal；**用 hard link 在 NFS 上做 lease（除非用户明确要求"共享 home 只跑一个 helper"，否则状态放在每台主机本地）**；多层重启权威与心跳 watchdog；**可选功能和核心同进程：ASR、数学公式渲染、beacon 曾在 bridge.go 里有约 190 处引用**；命令别名爆炸；Codex 专用部分（审批 broker/AAA、Responses gateway、第三方模型、cloudgate、Desktop App）；兼容表每天提交 main；文档附巨长验证日志。

## 5. pi vs Codex 差异
进程模型（Codex 一个 app-server 多 thread 多客户端；pi RPC 一进程一会话一客户端，SDK 可多会话）→ pi 进程池；写锁（pi JSONL 无锁）→ 会话执行者 lease；审批（pi 无）→ 删 broker，Teams=远程执行需 owner-only 可选容器；提问（pi extension_ui_request）→ 映射 Questions；steer/queue 原生；历史 entry id + get_entries since → cursor=entry id；模型多 provider/thinking level → model 命令显示 provider；代理（pi undici EnvHttpProxyAgent + httpProxy）→ 无需 gateway，NO_PROXY loopback；安装 Node≥22.19、pi.dev 安装器、PI_SELF_UPDATE_COMMAND → 管理 Node（含老 glibc）；测试 → models.json 指向 loopback 脚本化模型端点跑真实 pi；扩展 → 每个 pi 进程加载桥接扩展；统计 → get_session_stats。

## 6. 设计要点
6.1 规模假设：10 万+ session、单文件数百 MB、单行数十 MB、1 万+ work chat、50+ 并发、429 常态、NFS 共享 home、kill -9。硬约束：启动 O(1)、每事件 O(1)、空闲近零、内存/磁盘/队列有上限。
6.2 进程模型（推荐）：pih CLI；pihd daemon（每用户每主机一个）；pi RPC 子进程池；pi-helper 桥接扩展（TS，登记本机会话、执行者 lease 握手、事件推送、注入输入、manifest/ask-user 工具）；TUI 与 Teams 共用会话 = 单一执行者可交接；语言推荐 Go。
6.3 状态：一份业务库（SQLite WAL 单写者类型化列）；一份可删缓存库；凭据单独；核心实体 Machine/Conversation/Inbound/Input-Turn/Outbox/MirrorCursor/Question/Task(due_at)；所有权两种：库 owner lease（本地文件锁+pid+boot-id+generation）和会话执行者 lease。
6.4 不变量：事务内无 I/O；外部操作三分类，结果未知不重放；单一重试权威 + due_at；健康=进度；启动最小化；错误策略表；时钟注入；标题不参与路由。
6.5 Channel：沿用 cxp 接口与 Teams 实测结论（102KiB、24KiB 分片、self-mention、MarkUnread、活动扫描、token bucket、限流作用域、读写凭据分离）。
6.6 代理：沿用；注入 HTTP(S)_PROXY、NO_PROXY loopback；npm/Node/浏览器登录同代理。
6.7 安装升级：管理前缀装 pi、锁版本、管理 Node、`pi auth login --no-browser` + `pi auth check --json`、models.json、扩展与 skills；pih 自更新保留不可变版本目录+原子切换+回滚但不照搬协议层；pi 升级 drain 后切换 + 兼容合同测试。
6.8 历史：跨项目目录、预览、搜索、带代理打开、fork/clone、Teams 关联状态、stats。
6.9 测试：唯一接缝、fake Graph（listing 延迟、预览、编辑、三种 429、Ambiguous、超大窗口）、真实 pi + 脚本化模型端点、行为目录 ↔ golden、规模/崩溃场景、store 模型测试、Docker 隔离。

## 7. 待拍板
语言；共享 home（每主机一个 daemon vs 共享 home 只跑一个）；v1 范围（ASR/委派/Workflow/数学/Questions/共用会话）；Channel；共用会话语义；安全姿态；自动更新策略；命名。

## 8. 推进方式
先行为目录 → 后端不变量与预算 → 测试骨架 → 纵向切片，冻结候选只验证一次。
