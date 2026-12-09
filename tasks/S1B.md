S1B 修复 bug 扫描第 1 轮的发现（分区 B，清单：/tmp/pih-research/sweep1/out-B.md）。
对清单中的每一条：
1. 先核实：写一个能复现的测试（单元、模块或 E2E，能在 CI 运行）。复现不了的，判为误报，在交付说明里给出证据（代码路径、为什么不会发生），不要改代码。
2. 真实缺陷：最小修复，对照 cxp 原实现；保持冻结 golden 与消息原文不变（只允许替换表与批准差异）。
3. 全部处理完后运行 ./scripts/check.sh、相关包的 go test -race -count=1；涉及 Teams 行为的，在离线容器跑相关 E2E 场景（scripts/e2e-container.sh -run ...）。
另有三个执行者在并行修复其他分区（A 引擎/存储/宿主组装，B Node 宿主与启动器，C CLI/安装/升级/服务，D 代理/资产/ASR/公式/provider/历史 TUI），只改你分区的文件；开始和提交前都 merge master。
交付：逐条结论表（编号、真实/误报、证据、修复与测试）。提交带身份参数（baaaaaaaka noreply）。
