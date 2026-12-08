# pih 状态（每小时更新，最新在上）

## 2026-12-09 01:36
- CI 第 3 轮：Windows、Ubuntu 原生检查通过；6 平台交叉编译通过；macOS 失败（安装测试的 /private/var 路径别名；engine 包在 macOS Intel runner 上 10 分钟超时）。
- ASR 资产：linux-x64/arm64、macos-x64/arm64、windows-arm64 构建成功；windows-x64 在 LLVM 22 下有一个 ggml 编译诊断变成错误。
- 进行中：P3 修复以上问题。

## 2026-12-09 00:45
- CI 第 2 轮：Windows 原生检查通过；6 平台交叉编译通过；Linux 离线集成失败于 egress 测试对 file: URL 的处理；Ubuntu 有一个代理栈测试偶发；macOS job 被取消（原因待查）。
- ASR 资产构建：linux-x64/arm64、macos-x64、windows-arm64、media 通过；windows-x64 因 MSVC STL 与 clang 版本不匹配失败；macos-arm64 被取消。
- 进行中：P2 修复以上问题；修好后重跑 CI 与 ASR 发布。

## 2026-12-09 00:03
- 全部提交统一为 baaaaaaaka <204809183+baaaaaaaka@users.noreply.github.com>（254 个；树逐字节一致，本地标签 pre-author-rewrite3），已 force-push 到 main。
- 离线 E2E 176/176；go test -race ./... 全量通过；Node 测试通过；R8 终端矩阵、双主机 NFS、安装旅程通过；PLAN §3 全部性能预算达标。
- 进行中：P1 修复原生 CI（Windows/Ubuntu/macOS）失败；ASR 资产在 GitHub 上构建并发布（llama-asr-assets，publish=true）。
- 汇报方式：本文件每小时更新并推送；不再为汇报结束工作回合。
