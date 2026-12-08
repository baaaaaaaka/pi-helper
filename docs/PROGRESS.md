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
- [ ] 替换表：e2e/baseline/REPLACEMENTS.md
- [ ] W1 各模块的冻结接口（api.go），以及每个模块的任务文件 tasks/<ID>.md
- [ ] 建 worktree，派发 W1
