# J3 Teams 端到端回归

J3 覆盖工作聊天标题、共享 home 接管、Graph 权限、全局默认模型、
原生重连、文件发送和语音。场景入口是 e2e/scenarios 下现有的 Go 测试。
newScenario 使用真实 Pi 和 pihd，连接独立的 fake Graph 与 fake model。

## 接口和不变量

- 标题通过 Pi host 的认证 socket 生成并保存。单个 adapter 最多同时生成
  一个标题。只使用首条未包装任务和当前模型，无工具与独立历史。
  改名或关闭 adapter 会取消待处理请求。重启后不会重放生成。
- 接管检查 Teams owner lease。夹具先用 Pi 的会话切换释放原会话写权，
  保留已落盘的会话和原 owner 的 SQLite。新 owner 必须在已有聊天中
  恰好回答一次。旧 owner 解冻后必须停止访问 Graph 写接口。
- 重连状态包含 Pi 的原生次数和脱敏诊断。流屏障控制第三次故障的释放。
  ASR 夹具用 FIFO 等到原消息的接收回执可见后才返回转写。
- 模型查询复用已加载 Pi 的子进程。每次查询重读设置和已配置的模型。
  关闭 adapter 时回收子进程，查询超时后下次调用重启进程。
- 比对先校验冻结 cxp golden 的 SHA-256。用户可见差异按批准条目登记
  在 e2e/baseline/APPROVED-DIFFS.md，源 golden 由 cxp 仓库提供。

## 测试

运行一次性离线容器，使用 J3 清单指定场景。

    tests=$(awk '/^Test/{print}' /tmp/pih-research/e2e-run2-group3.txt | paste -sd '|')
    ./scripts/e2e-container.sh /tmp/pih-research/J3/run -run "^($tests)$" -parallel=2 -v

运行模块的 race 测试和仓库静态检查。

    export PIH_CXP_BASELINE_REPO=/home/baka/project/codex-helper
    go test -race -count=1 ./internal/core/engine/... ./internal/core/piagent/... \
      ./e2e/fakemodel/... ./e2e/scenarios/... ./e2e/diff/...
    go test -run '^$' -bench BenchmarkTitlePromptBounded -benchmem ./internal/core/piagent
    ./scripts/check.sh

在同样的离线容器内设置 PIH_M07B_REAL=1、PIH_PI_ENTRY、PI_OFFLINE=1
并将 Node 22 加入 PATH。使用 -bench BenchmarkPiModelDiscovery -benchmem
比较单次启动和复用进程的模型查询。
