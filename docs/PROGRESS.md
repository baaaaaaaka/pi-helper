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
