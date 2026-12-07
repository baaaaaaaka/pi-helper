# pih 模块拆解与并行执行方案（owner：Devin）

依据：`UX-DIFF.md`（UX 合同）、`ARCHITECTURE.md` v11、`PLAN.md`。
执行者：gpt-6.2-sol，reasoning effort `xhigh`，通过 `cxp run -- codex exec` 调用。验收：Devin。

## 0. 环境事实（2026-12-07）
- Go 1.26.3；本机 Node 18.20.4。pi 需要 Node ≥22.19，所以 P1 要先用资产管理器准备私有 Node。
- cxp 源码：`/home/baka/project/codex-helper`，基准为 `origin/main` `91d1f011`（= v0.1.24 + 兼容表更新）。
- pi 源码：`/tmp/pi-src`（1.8.0，`7bfd08b`）。
- 机器：32 核，62 GB 内存，可用磁盘 220 GB。

## 1. 执行规则
- 一个模块 = 一个 worktree + 一个分支 + 一个执行者。执行者只改本模块的目录和本模块的测试。
- 每个模块交付三样东西：公开接口（Go interface 或 TS 类型）、单元测试、模块级黑盒测试，以及模块 README（≤60 行：职责、接口、不变量、测试方法）。
- 接口在 wave 开始前由 owner 冻结在 `internal/<pkg>/api.go`（Go）或 `node/<pkg>/src/api.ts`（TS）。执行者不得修改冻结的接口；确实需要改时，先停下来报告。
- 从 cxp 移植：保留原测试，移植后必须通过。改动只限于 Codex → pi 的边界，以及删除 legacy 迁移代码。
- 代码风格：见仓库根目录 `AGENTS.md`。验收时按 §4 检查。

## 2. 模块清单与依赖

| ID | 模块 | 目录 | 来源 | 依赖 | 模块级验收 |
|---|---|---|---|---|---|
| M00 | 仓库骨架、CI、lint、测试接缝 `PIH_TEST_ONLY_SEAM`、预算测量工具 | 根目录、`internal/testseam`、`tools/bench` | 新 + cxp seam | — | `go vet`、`gofmt`、depguard 依赖方向检查、seam 单测 |
| M01 | 业务库 store（schema、单写者、owner fence、写入次数测试） | `internal/core/store` | 移植 cxp core/store 的模式，表按 ARCH §6 新写 | M00 | 基于模型的测试；同值写零次；10 万行下的查询计划 |
| M02 | owner lease + 会话写权 + 停用开关 | `internal/core/lease`、`sessionlease` | 原样移植 cxp core/lease 及测试 | M00 | cxp 测试全部通过；路径锁/ID 锁；双客户端 NFS 实验台 |
| M03 | CLI mailbox / 跨主机收件箱 | `internal/core/exchange` | 原样移植 cxp teams exchange | M01 | cxp 测试 + 双主机"执行后未回执"用例 |
| M04 | channel 接口、Caps、错误分类、机器人风格假 channel、合同测试套件 | `internal/channel`、`channeltest` | 移植 cxp channel | M00 | 合同测试在假 channel 上通过 |
| M05 | Teams 适配器 + 渲染器 + Workflow 卡片 + 公式图片 | `internal/channel/teams` | 原样移植 cxp | M04 | cxp 11 份渲染 golden、`v0120_parity_test` 全部通过（只做 Codex→Pi 替换）；合同测试通过 |
| M06 | 消息目录（全部文案，逐字取自 cxp） + 命令语法表 | `internal/core/catalog`、`commands` | 移植 cxp cmdtable/parse/文案常量 | M00 | 每条文案与 cxp 原文的差异只来自替换表；命令语法测试移植 |
| M07 | 引擎 loop（receiver/admission/commands/sender/resolver/notifier/maintenance/updater） | `internal/core/engine` | 移植 cxp core/engine，去掉 legacy、改 agent 边界 | M01 M04 M06 M08(接口) | cxp engine 单测移植后通过；用 fake agent 跑 |
| M08 | agent 边界接口 + JSONL 增量读取 + 内部会话标识 + 镜像对账 | `internal/agent`、`internal/agent/session` | 机制移植 cxp transcript reader | M00 | L-LINE 线性读取；重写/截断/分支；10 万文件发现预算 |
| M09 | pih-host（SDK + InteractiveMode + 虚拟终端 + 单一提交入口 + 回合边界钩子 + 写屏障） | `node/pih-host`、`node/pih-control` | 新写 | M08(协议) | P1-1/2/4/5/6/16 探针 |
| M10 | pi 启动器 + 守卫扩展 + pih-bridge | `node/pi-launcher`、`node/pih-bridge` | 新写 | M09 | P1-3/9/16 探针 |
| M11 | 本机服务：hostctl（状态机、槽位、回收）、接入代理、vtclient | `internal/local`、`e2e/vtclient` | 新写 | M02 M09 | P1-2/7；R8 终端矩阵 |
| M12 | 代理栈（ssh -D + CONNECT，按 host 路由） | `internal/proxy` | 原样移植 cxp | M00 | cxp proxy 测试 + 按 host 路由用例 |
| M13 | 资产管理器 + 私有 Node + pi 版本目录 + `pi update` 统一路径 | `internal/assets`、`internal/update` | 移植 cxp asr download/managedinstall 机制 | M12 | P1-11；断点续传、校验、回滚 |
| M14 | ASR（llama-server、ffmpeg、发布工作流） | `internal/asr`、`.github/workflows/llama-asr-assets.yml` | 原样移植 cxp | M13 | cxp asr 测试；六平台夜测工作流 |
| M15 | 公式渲染（批处理 Node 子进程、字体） | `internal/math`、`node/pih-math` | 原样移植 cxp mathnode/mathjs | M13 | cxp 公式测试与 golden |
| M16 | provider 包 + secrets + models.json 三方合并 + 出站拦截器 | `internal/provider`、`internal/secrets`、`node/pih-control/egress` | 新写 | M13 | P1-15 |
| M17 | 历史目录索引 + 历史 TUI + 彩色标记 | `internal/history`、`internal/tui` | 移植 cxp tui/codexhistory 机制 | M08 M11 | B-LAT-1/2；cxp TUI 测试；缓存损坏/超预算 |
| M18 | 服务管理（systemd/local-supervisor/launchd/计划任务/WSL 回退）+ pih 自更新 | `internal/service`、`internal/update` | 原样移植 cxp | M00 | cxp 服务测试；伪 systemctl/launchctl/schtasks |
| M19 | CLI 与首次运行（setup、doctor、teams setup、R6/R10） | `internal/cli`、`internal/setup` | 移植 cxp cli 的结构 | 全部 | expect 风格终端脚本 |
| M20 | E2E 框架：fake Graph（移植）、fake 模型服务、golden 差分工具、全局不变量、行为目录 strict 检查 | `e2e/` | 移植 cxp internal/e2e | M00 | 差分工具先在 cxp 基准上验证零差异 |
| M21 | 性能与规模：fixture 生成器（L-INDEX/L-BIG/L-LINE/L-LIVE/L-GRAPH）、预算测量、夜间基准 | `tools/bench`、`e2e/perf` | 新写，参考 cxp testperf | M00 | PLAN §3 全部预算有自动化测量 |
| M22 | 跨机器委派与机器注册 | `internal/delegate` | 原样移植 cxp | M07 | cxp 委派测试 |

## 3. 波次

| 波次 | 并行模块 | 说明 |
|---|---|---|
| W0（owner 自己做） | M00；冻结各模块 `api.go` / `api.ts`；P0 基准冻结（cxp golden 路径 + sha256 清单、替换表） | 接口冻结后才能开始并行 |
| W1 | M01 M02 M04 M06 M08 M12 M20 M21 | 互相独立的底座与纯移植 |
| W2 | M03 M05 M09 M13 M18 | M09 与 P1 探针一起做：探针转为合同测试 |
| W3 | M07 M10 M11 M14 M15 M16 | |
| W4 | M17 M19 M22；端到端切片 S1–S9 的场景全部打开 | |
| W5 | 全量 E2E、格式差分、性能预算、原生平台、双主机 NFS；修复 | 对应 PLAN P4 |

## 4. 验收清单（owner 对每个模块逐项检查）
1. 冻结接口未被修改；没有越出本模块目录的改动。
2. 单测、模块黑盒测试、移植来的 cxp 测试全部通过，并且用 `-race -count=1` 跑过。
3. 复杂度：单个函数不超过 60 行（`switch` 分派除外）；圈复杂度 ≤15（gocyclo）；嵌套 ≤4 层；单文件 ≤800 行；不出现布尔标志参数切换行为。
4. 没有：全局可变状态、进程内 sleep 重试、事务里做 I/O、JSON 业务状态、吞掉的错误、重复实现 cxp 已有的机制。
5. 每个持久状态都有出口；每个循环和队列都有上界。
6. 性能：模块相关的预算测量通过，并记录前后对比。
7. README 与代码一致。

不满足就退回，并附上具体文件:行和修改要求；同一模块最多退回 3 次，超过时 owner 重新拆分这个模块。

## 5. 执行者提示词模板（要点）
- 角色：pih 的模块执行者，只负责模块 `<ID>`。
- 先读：`AGENTS.md`、本文件 §1 和 §4、`ARCHITECTURE.md` 的相关章节、本模块冻结的接口，以及要移植的 cxp 源码和测试。
- 必须：先移植或写测试，再实现；最小实现；能删就删；每个新增的机制都要说明为什么不能复用已有的。
- 禁止：修改冻结接口；为"以后可能用到"加抽象；超过 §4 第 3 条的复杂度；新增依赖（需要时先报告）；访问网络（依赖由 owner 预先 vendor 好）。
- 交付：改动的文件列表、测试命令与输出、复杂度报告（gocyclo 输出）、偏离和疑问清单。
