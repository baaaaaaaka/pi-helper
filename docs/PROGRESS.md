# 进度记录（owner 用）

## 2026-12-07
- 文档定稿：UX-DIFF（全部审批）、ARCHITECTURE v11、PLAN v10、MODULES（23 个模块，W0–W5）。
- 仓库已 git init；Go 模块 `github.com/baaaaaaaka/pi-helper`。go.mod/go.sum 复制自 cxp origin/main，`go mod download` 已完成，依赖在本机模块缓存里。
- 已安装工具：~/go/bin/gocyclo。
- 执行者调用方式（只读评审时使用过，可用）：
  `cxp run -- codex exec -m gpt-6.2-sol -c model_reasoning_effort=xhigh -s workspace-write --skip-git-repo-check -C <worktree> -o <out.md> "$(cat task.md)"`
- 评审脚手架：/tmp/pih-research/loop（REQUIREMENTS.md、TASK.md 模板）。

## W0 待办（owner）
- [x] M00（check.sh、lintlimits、archtest；testseam 待 M20）：Makefile / scripts/check.sh（gofmt、vet、gocyclo -over 15、函数长度与文件长度检查、依赖方向检查）、testseam、README
- [x] 冻结 cxp 基准清单：e2e/baseline/MANIFEST（路径 + sha256，162 + 11 份 golden，源 commit 91d1f011）
- [x] 替换表：e2e/baseline/REPLACEMENTS.md
- [ ] W1 各模块的冻结接口（api.go），以及每个模块的任务文件 tasks/<ID>.md
- [ ] 建 worktree，派发 W1
- [x] tasks/_common.md、tasks/M02.md、M04.md、M06.md、M08.md、M12.md 已写好。待写：M01（store）、M20（e2e 框架）、M21（bench）。
- 派发方法：每个模块 `git worktree add ../wt-<ID> -b mod/<ID>`；任务文本 = _common.md（替换 {ID} {BRANCH}）+ tasks/<ID>.md；
  `cxp run -- codex exec -m gpt-6.2-sol -c model_reasoning_effort=xhigh -s workspace-write --skip-git-repo-check -C ../wt-<ID> -o /tmp/pih-research/work/<ID>.md "$(cat task)"`，后台运行。
- [x] W1 第一批已派发：M02 M04 M06 M08 M12（2026-12-07）。worktree 在 ../wt-<ID>，日志在 /tmp/pih-research/work/<ID>.log，结果在 <ID>.out.md
- [x] W1 第二批已派发：M01 M20 M21
- 2026-12-07：第一次派发因沙箱只读失败；dispatch.sh 改为 cxp run --aaa + --add-dir 主仓库 .git，8 个模块全部重派
- [x] M04 验收通过并合并（check.sh、race 测试通过）
- [x] M12 验收通过并合并
- [x] M01 M06 M08 M21 验收通过并合并（check.sh 与改动包的 race 测试通过）
- [x] M02 M20 验收通过并合并。W1 全部完成（M01 M02 M04 M06 M08 M12 M20 M21）。下一步：W2（M03 M05 M09 M13 M18）
- 开发用 Node 22.21.1：~/.local/share/pih-dev/node/bin（P1/M09/M10 使用；不放进 PATH，由测试显式指定）
- 开发用 pi 1.8.0：~/.local/share/pih-dev/pi-1.8.0（npm --prefix，--ignore-scripts）；包目录 lib/node_modules/@earendil-works/pi-coding-agent
- [x] W2 已派发：M03 M05 M09 M13 M18
- [x] M03、M05 验收通过并合并。M05 是 cxp Teams 包的原样移植，列入 scripts/ported-exempt.txt，不受新代码的复杂度上限约束（原因：重构会冒格式变化的风险）。
- 性能待办（W5）：Teams 长行渲染是超线性的（20 KB 1.48 ms → 200 KB 171.67 ms，规模 10 倍、耗时 116 倍），继承自 cxp，需要在 M21 基准中定位并修复，修复后 golden 必须逐字节不变。
- [x] M09、M13、M18 验收通过并合并。M09 真实 pi 1.8.0 + fake 模型：17/17；原始 SDK 探针 P1-1/4/5/6 通过，P1-2（无公开的整屏重绘）、P1-16（原生 open 会在构造前修补 JSONL）失败，由宿主的 pi 1.8 适配层解决。
  - M09 运行测试需要的环境变量：PIH_PI_ENTRY=<pi>/dist/index.js、PIH_PI_CLI=<pi>/dist/cli.js、PIH_FAKE_MODEL（go build ./node/pih-host/test/fakemodel）、PI_OFFLINE=1、独立的 TMPDIR、Node 22 在 PATH 上。
  - 风险：pi 1.8 适配层用了非公开成员（pi-tui.ts：switchTuiMode/requestRender/shutdown；pi-input.ts：_handlePostAgentRun/_emitAgentSettled）。pi 会自动更新（R7），所以要：①缺少成员时降级而不是抛错（固定全屏失效时允许 regular；续跑失效时保留队列等待下一次输入），②每晚用最新 pi 跑兼容测试。已列入 M09 修正任务（W3 期间）。
- [x] W3 已派发：M07a M07b M09fix M10 M11 M14 M15 M16。决定：引擎以 cxp store+engine 原样移植为基础（M01 的新 store 移到 store_m01_old，完成后删除或并入）
- [x] M09fix（降级、默认值、run.sh、compat 测试：31 项，29 通过，0 失败）、M15 验收并合并
- [x] M07b M10 M11 M14 验收并合并。M11 发现 pih-host 协议缺少空闲复核/草稿叶节点保存/受控退出 → 已派发 M09b
- [x] M16 验收并合并（P1-15 非浏览器部分通过：OpenAI 与 Bedrock，越界与 30x 零请求）。M07a 已提交在 mod/M07a，等 M23（skills）合并后再合并
- [x] W4 第一批已派发：M17 M19 M22；M24（pihd 组装）、M25（E2E 场景）等 M07a 合并后派发
- [x] M23 M22 M09b 验收并合并；修正 egress 测试默认 pi 路径。node 全量（run.sh）：35 项，33 通过，0 失败
- [x] M07a（cxp store+engine 原样移植，engine race 测试在 master 上通过，259.7 s）+ M07c（unsupported_levels 并入 cxp store，删除 store_m01_old）、M17（历史 TUI）、M19（CLI 与首次运行）验收并合并。`pih --help` 可用。
- 下一步：派发 M24（pihd 组装）→ M25（E2E 场景移植与格式差分）；同时派发 M26 性能验收（PLAN §3 全部预算）。
- [x] M24（pihd 组装：真实 pi 跑通 bootstrap→final，kill -9 后 final 只发一次）、M26（Teams 长行渲染 180→15 ms，golden 不变；历史缓存收缩修复；B-LAT-1 冷 14.8 ms/热 6.3 ms；B-LAT-2 P95 1.19 ms）验收并合并。已派发 M25（E2E 场景）与 M26b（daemon 级性能）
- [x] M25 合并（部分）：42 个真实场景，3 通过、39 失败；暴露缺陷 → 派发 F1（会话来源改为 pi）、F2（CLI/daemon 接线、H5 附加行、stop/start 原文、前缀裁定）、F3（接管后宿主退出、中断提示、CPU 与读频不变量）、M25b（剩余 123 个场景 + UX 映射）。
- owner 裁定：①cxp golden 里的调用诊断段属于 harness 内部记录，差分排除，改为直接断言 fake 模型请求；②`pi` 前缀对 `cx` 已知短名照 `cx`，未知词照 `codex` 交给 agent；③依赖 cxp 旧版状态迁移的 ENTRY-MIGRATE* 等场景撤销（pih 不做 legacy 迁移）。
- [x] M26b（B-IO-1 业务库空闲 0 写；B-THR-1 1 万积压按比例换算 2h24m47s ≤ 门槛）、F3（接管 EBUSY、中断提示、控制模型场景 CPU、分页读频）、F2（H5、park/workflow/read/path、stop/start 原文、前缀裁定）合并。
- CPU 预算未达标（空闲 0.55%/峰值 14%/mirror tick 42 ms/追加时 998 ms）→ 派发 F4。
- [x] F1 合并（引擎会话来源改为 pi；master 上 engine race 测试通过 269.9 s）
- [x] F4 合并：空闲峰值 14%→5–7%（达标），mirror tick 42→1.3 ms、追加时 998→4.6 ms（单独运行达标）；空闲平均 0.55%→0.33%（未达标，门槛 0.2%）→ 派发 F5
- 注意：合并 F4 时出现冲突，owner 误把带冲突标记的状态提交进 master（12606a0）。已派发 F4merge 在新提交中解决（不改写历史）；F5 待 F4merge 完成后重新派发
- [x] F4merge（解决 owner 误提交的冲突）、M25b/M25c（E2E 移植完成：冻结场景 154/154、UX 条目 74/74 映射）合并。离线全量：167 场景 38 通过、129 失败（83 生产缺陷、46 未登记的批准差异）。
- 已派发 G1（CLI）、G2（运行语义：进度文本、容量续上、写权排队）、G3（引擎其余）、G4（daemon 组装、child guard）、G5（登记批准差异，owner 复核）。F5（空闲 CPU）在 G 轮之后重派。合并一律用 scripts/accept.sh。
- [x] G1–G5 合并（只有 PORT-STATUS.md 冲突，取 master 版本，稍后由全量运行重新生成）。新增 scripts/e2e-container.sh；master 全量 E2E 运行中（/tmp/pih-research/e2e-run1.jsonl）；F5 已重新派发
- master 全量 E2E（run1）：59 通过、115 失败（按场景文件分成 6 组）→ 派发 H1–H6
- [x] H2 H4 H5 合并；H1 H3 有代码冲突，已派执行者在各自分支上合并 master
- [x] H1 H3 H6 合并（执行者先在分支上合并 master）。F5：空闲平均 0.33%→0.222%、空闲峰值 9%（达标）、tick CPU 达标；追加时 1 s 峰值 16%（未达标）。F5 合并中
- master 全量 E2E（run2）：135 通过、40 失败 → 派发 J1–J4；性能 F6
- [x] J1（10/10）、J2（7/10）、J3（10/10）、J4（8/10）合并
- master 全量 E2E（run3）：170 通过、6 失败 → K1
- [x] K1（剩余 6 个场景全部通过）、F6（空闲平均 0.187%、追加峰值 10%，全部 CPU 预算达标；同规模 cxp 空闲 6.375%）合并
- [x] K2 合并（空闲窗口的标签 PATCH 被热轮询饿死 → receiver 让出调度片）。master 全量离线 E2E（run5）：176/176 通过；go test -race ./... 通过；node 测试 pih-host 37（35 通过、0 失败）、launcher+bridge 24/24
- 派发 L1（R8 终端矩阵）、L2（双主机 NFS 实验台）、L3（安装与首次运行端到端）
- 代码质量评审（astra，只读）：11 条意见 → Q1；重大发现：pih/pih tui 入口仍是占位 → Q2。L1 缺 tmux，已构建本地镜像 pih-e2e:tmux 并重派
- [x] L2（双主机内核 NFSv3/v4.2 实验台：cxp owner lease 多主机测试 120 s×2、27 个 generation；mailbox/收件箱/会话写权/kill -9 接管全部通过）、L3（install.sh/install.ps1；离线容器从零安装→首次运行→对话→pi update 1.8.0→1.8.1→重复安装幂等）合并。L3 发现 PATH 上的 pi 未接 M10 启动器 → Q3
- [x] L1（R8 终端矩阵：12 个 TERM×颜色组合，tmux、Ctrl+Z、接管、慢客户端、ESC 分片、CJK/emoji、1 MiB 粘贴、极限尺寸全部通过；B-LAT-3 最慢 796 ms，B-LAT-4 最慢 4.37 ms）、Q1（10 条质量修正）、Q2（pih/pih tui 接入历史 TUI；真实二进制 B-LAT-1 冷 15.4 ms/热 11.6 ms）合并。派发 Q4（逐会话 R5 标记）
- [x] Q3 合并（PATH 上的 pi → pih pi-launch → M10 启动器；安装旅程完整通过，含历史 TUI）
- [x] Q4 合并（R5 逐会话标记；1 万绑定下冷首帧 17.4 ms、热 13.4 ms）。下一步：最终全量验收（go race 全量、node、E2E、安装旅程、终端矩阵、NFS、性能）
- [x] F7 合并：负载下失败的根因是生产缺陷（停用开关写入失败后只唤醒了任务循环，漏唤醒接收与扫描）；engine 测试改为事件驱动等待；32 核满载下 engine race 3 轮全过。21:44 已向用户做第一次状态汇报，之后每小时一次
- [x] F7 合并后 master 上 go test -race ./... 全量通过（单独运行，无其他负载）。6 平台交叉编译 pih 通过；GOOS=windows go vet 通过（formula 场景加 unix 构建约束）。派发 M27（CI 工作流）、M28（用户文档）
- [x] 公开前清理：UX-DIFF 中的内部平台名与对话 ID、skills/service 测试里的内部主机名已替换为示例值。gh 已登录 baaaaaaaka（repo、workflow 权限）；计划：M27 合并后先建**私有**仓库 baaaaaaaka/pi-helper 并推送，跑原生 macOS/Windows CI；公开与 ASR 资产发布前再请用户确认
