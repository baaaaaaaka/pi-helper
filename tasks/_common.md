你是 pih 项目模块 {ID} 的执行者。仓库根目录就是当前目录（git worktree，分支 {BRANCH}）。

先读：AGENTS.md、docs/MODULES.md（§1、§4 以及本模块所在行）、docs/ARCHITECTURE.md 的相关章节、docs/PLAN.md §3（预算）。
cxp 源码在 /home/baka/project/codex-helper，一律用 `git -C /home/baka/project/codex-helper show origin/main:<path>` 读取。pi 源码在 /tmp/pi-src。

规则（必须遵守）：
- 只改本模块的目录和本模块的测试。不改 docs/、AGENTS.md、go.mod、go.sum（需要新依赖时停下来报告）。
- 能从 cxp 移植就移植，并且原样带上 cxp 的测试；只删除 legacy、迁移、Codex 专属的部分，改动必须在交付说明里列出。
- 遵守 AGENTS.md 的复杂度上限，交付前运行 `./scripts/check.sh` 并通过。
- 测试：`go test -race -count=1 ./<本模块包>/...` 必须通过；测试不依赖墙钟时间。
- 写好代码后自己通读一遍：能删掉的代码删掉，能合并的重复合并，命名清楚。
- 所有 git 提交和合并都必须带上身份参数（`git -c user.name="baaaaaaaka" -c user.email="204809183+baaaaaaaka@users.noreply.github.com" commit|merge`），不得使用机器的全局 git 身份。
- 完成后在本模块目录写 README.md（≤60 行：职责、接口、不变量、测试方法），然后 git commit（用 `git -c user.name="baaaaaaaka" -c user.email="204809183+baaaaaaaka@users.noreply.github.com" commit`）。

交付（最后输出）：改动文件列表；测试命令和结果摘要；gocyclo 最高的 5 个函数；偏离、删除项和疑问清单。

本模块任务：
