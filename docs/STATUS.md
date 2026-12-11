# pih 状态（每小时更新，最新在上）

## 2026-12-11 10:33
- **正式版 `v0.0.1` 已发布**（Latest，非预发布），从已验证的 `v0.0.1-rc.10`（提交 `53afbad`）原样提升：
  - Release run 48698232110 全绿，升级矩阵从 `rc.1`/`rc.3`/`rc.5`/`rc.6`/`rc.7`/`rc.8`/`rc.9`/`rc.10` 升级到 `v0.0.1` 全部通过。
  - GitHub `releases/latest`、API `/releases/latest`、静态更新索引 `update-index.json` 均指向 `v0.0.1`。
  - README 一行安装命令（不带 `--version`）实测通过，直接装到 `pih version v0.0.1`。
  - 发布说明已按 cxp 四段格式补写。

## 2026-12-11 10:15
- **v0.0.1-rc.10 已发布**（提交 `53afbad`，CI run 48693912797、Release run 48695475669 均全绿，升级矩阵覆盖 rc.1/3/5/6/7/8/9），本机 helper 已升级到 rc.10（pid 2529893）。
- **B4（s011 3 条消息丢失）根因查清并修复**：6 条连续 POST 在 ~9.5 分钟窗口内均精确在 60 s 超时，原因是 HTTP/2 无心跳探测（死连接留在池里直到内核 TCP RTO 断开）且 daemon 缺少类似 cxp 的持续 Graph 代理恢复。已启用 HTTP/2 心跳探测（15s/10s）并新增 `daemon_graph.go` 自动代理栈恢复。
- **B3（非服务方式运行 `helper restart now` 不自启）修复并实测通过**：主入口在未受服务托管且非测试接缝时收到退出码 75 自动原地重启（Unix `syscall.Exec`）。本机对运行中的 rc.10 发送 `helper restart now`，同 PID 自动重启并在 18 s 内发回「✅ Helper restart completed」。
- 待用户确认：在 pih 托管的 pi 里验证 Ctrl+Shift+C 复制到系统剪贴板；确认后把 rc.10（`53afbad`）原样提升为正式版 `v0.0.1`。

## 2026-12-10 16:31
- 模型网关仍故障，执行者无法启动；F13（fork 后同值重复改名）由 owner 自己修：根因是测试在重启前没等标题写回 store。修复后本机负载 50/50，全量离线 E2E 183 全过。
- 在新提交上的 6 次 CI：已完成 2 次全部成功，其余运行中。

## 2026-12-10 14:51
- 随机失败第二批 3 个已修（F12）。在新提交上跑 6 次 CI：5 次成功，1 次失败在 fork 子 chat 标题被同值重复设置（产品时序问题，F13 待修）。
- 模型网关目前对所有模型返回错误（外部故障），执行者暂时无法启动；网关恢复后继续 F13，然后再连续跑 CI 验证。本机 E2E 4 核压力轮进行中，目前 270 次 0 失败。

## 2026-12-10 13:05
- CI 提速：原生检查最慢 job 从约 17–20 分钟降到约 7 分钟（engine/store/asr 测试并行化、asr 不再真等超时，三包合计降 69%；CI 分片并行）。release 不再重跑 CI。当前瓶颈是 E2E 场景分片不均（最慢一片 11 分钟），稍后按耗时均衡。
- 随机失败：第一批 3 个已修（F11）；在新提交上重复 6 次 CI 又发现 3 个（静默提示依赖墙钟、并行化后测试间共享注入、重启场景 CPU 预算余量不足），F12 在修。修完后再连续跑 CI，直到同一提交多次运行 0 次随机失败。

## 2026-12-10 11:06
- 随机失败测量：同一提交跑 6 次 CI，2 次成功、4 次失败，发现 4 个随机失败点（终端挂起测试、Windows 两个测试、macOS 上 asr/engine 包超时）。F11 在逐个复现修复，并全仓排查依赖墙钟的测试。
- 提速：CI 改为分片并行（V2 已合并，release 不再重跑 CI）；V1 在把 engine/store 测试并行化、asr 改用注入时钟。
- 全部完成后在新提交上再连续跑 5 次 CI，要求 0 次随机失败。

## 2026-12-10 05:05
- **v0.0.1-rc.6 已发布**，包含两轮 bug 扫描的全部修复、MIT 许可证、首次语音准备说明。
- rc.5 的 Teams 回归发现从 rc.3 升级后 provider key 无法读取（扫描修复改了 secret 存储格式却没迁移），rc.6 已自动迁移并新增"从 rc.3 数据升级"的 CI 测试。
- rc.6 在本机由 release 安装后 Teams 回归通过：提问与工具、运行中 steer、公式图片、文件附件、fork 后父子 chat。三平台原生 CI 与 Linux 离线集成全绿。

## 2026-12-10 00:28
- 两轮 bug 扫描完成：第 1 轮 87 条、第 2 轮约 90 条（含 1 条 critical：租约心跳损坏时接管会选用旧库并删除最新库），均核实为真实缺陷并修复，跨分区遗留也已处理。cxp 也有同一个租约缺陷。
- Linux 上全部测试通过；Windows 与 macOS 原生 CI 出现扫描修复引入的平台回归（文件锁、短路径与 /private/var 别名、ACL 等），W1 在修。修好后发 rc.4 并在 Teams 回归。

## 2026-12-09 16:29
- ASR 首次准备的一次性说明已补上（R6）。
- bug 扫描第 1 轮：4 个分区共 87 条发现，均核实为真实缺陷；大部分已修复并合并，跨分区遗留项由 S1E 处理中。之后进行第 2 轮扫描，再发 rc.4 并在 Teams 上回归。

## 2026-12-09 15:27
- 真实 Teams 语音实测通过：首次自动准备 ASR（约 2 分钟），转写追加到原语音消息下，Pi 收到转写文本并回答。
- 新增 MIT 许可证。

## 2026-12-09 15:10
- **v0.0.1-rc.3 已发布**（rc.2 的 release 因 CI 失败没有发布，未移动已推送的 tag）。本机已用 release 的 install.sh 安装 rc.3 并重启 Teams 实测，工作正常。
- 实测发现的 9 个问题已全部修复：setup 读取 cxp 代理配置、无进度输出、provider 本地路径与重试、成功后 exit 255、undici 警告、公式渲染、teams setup 清单、模型文案、fork 后 work chat 漏读。
- 待用户：在 work chat 里用 Teams 录音功能发一段真实语音，验证 ASR 转写。

## 2026-12-09 13:15
- v0.0.1-rc.1 已发布（预发布）。README 改为英文默认 + README.zh-CN.md。
- Teams 实测（真实账号、真实模型，与 cxp 共存）：已通过——control chat 就绪与 help、new 创建 work chat、提问与 ACK/工具执行/最终回答/模型附加行、完成通知（@ 提醒、生成标题、链接）、运行中 steer、排队、helper cancel、model/effort list、status、fork 流程本身。cxp 不受影响。
- 实测发现并在修：setup 读取 cxp 代理配置报错（已修）、setup 无进度输出、provider 本地路径、成功后 exit 255、undici 警告（R1 已修并合并）；公式渲染失败回退为 TeX、teams setup 清单命令不存在、模型文案与 R3 不符（R2 在修）；fork 之后父子 work chat 都不再处理新消息（R3 在修，优先级最高）。语音实测等 R3 修好后进行。修完后发 rc.2 并重新实测。

## 2026-12-09 08:22
- CI 全绿（run 48190730907）：macOS、Windows、Ubuntu 原生检查，6 平台交叉编译，Linux 离线集成（176 个 E2E 场景、终端矩阵、安装旅程、性能预算）。
- ASR 资产 r2 已发布并在 7 个平台验证。
- 等待用户批准：发布 pih 的第一个预发布版本（触发 release.yml，产出各平台安装包和 install.sh）；live canary（真实 Teams 账号）。

## 2026-12-09 07:51
- 修复 CI 上偶发的测试失败（F9、F10）：根因是 engine 包在 4 核 runner 的 race 模式下接近 10 分钟包期限，不是投递缺陷；相关测试改为虚拟时钟或事件等待，负载复现下各 20–30 轮通过；Linux CI 包超时改为 20 分钟（与 macOS、Windows 一致）。
- ASR r2 已发布并验证（见上一条）。

## 2026-12-09 07:02
- **ASR 资产 r2 已发布**：https://github.com/baaaaaaaka/pi-helper/releases/tag/llama-asr-b9437-r2 。7 个平台在 CI 上用已构建资产转写真实音频全部通过；代码中的 pins 已改为 r2，并与 release 的 SHA256SUMS 逐项核对一致。
- 按用户路径（从已发布 release 和模型镜像下载）在本机验证：Linux x64、Windows x64 原生各 5 种音频格式全部转写正确。
- Windows 修复：长路径下加载器找不到同目录 DLL（0xc0000106），改用 `\\?\` 扩展映像路径启动。
- CI 保持全绿。

## 2026-12-09 06:01
- ASR 资产 r2：7 个平台全部构建成功；用已构建资产转写真实音频的验证中，linux-x64、linux-arm64、macos-x64 通过，macos-arm64 排队中，win-x64 / win-arm64 在启动 llama-server 时报 0xc0000106。P7 在本机（WSL 可直接运行 Windows 程序）复现并修复。修好后发布 r2 并写回 pins。
- CI 保持全绿。

## 2026-12-09 04:53
- CI 保持全绿（macOS / Windows / Ubuntu 原生检查、交叉编译、Linux 离线集成）。
- ASR 资产：7 个平台全部能构建（Windows x64 改用 Clang 20 + MSVC 14.44）。两次构建的产物不逐字节一致，所以按工作流设计以 asset_rev=r2 发布；发布成功后把 r2 的 pins 写回代码，再跑一次"从已发布资产下载并转写真实音频"的验证。

## 2026-12-09 04:11
- **CI 全绿**（run 48142651425）：macOS、Windows、Ubuntu 原生检查，6 平台交叉编译，Linux 离线集成（E2E、终端矩阵、安装旅程、性能预算）全部通过。
- 场景 CPU 预算按参考工作负载校准（参考机器上门槛不变；本机 k≈1.01）；CI 共享热编译缓存，另有冷缓存对照。
- ASR 资产：windows-x64 在 LLVM 22 下编译卡死，已改为 Clang 20 + MSVC 14.44 工具集并加构建超时，重新触发发布（其余 6 个平台此前均已成功）。

## 2026-12-09 03:14
- P4（Node 编译缓存、去掉重复的模型刷新）合并后，CI 中因场景 CPU 预算失败的场景从 29 个降到 14 个（5.06–7.12 s / 预算 5 s）；其余断言全部通过。P5 在做：按参考工作负载换算机器慢速系数（参考机器上门槛不变），CI 共享热编译缓存。
- Windows、Ubuntu 原生检查继续通过；macOS 原生检查运行中（之前几轮被我推送进度文档触发的新 CI 取消，已让 CI 忽略文档类改动）。
- ASR 资产：windows-x64 仍在构建（llama.cpp + Vulkan，耗时长），其余平台已成功。

## 2026-12-09 02:17
- CI 第 4 轮：Windows、Ubuntu 原生检查通过；macOS 运行中。Linux 离线集成里 29 个场景只因场景 CPU 预算失败（GitHub runner 上 5.0–8.95 s，预算 5 s；本机全部通过）。P4 在做 Node 编译缓存等启动开销优化，不放宽预算。
- ASR 资产：除 windows-x64（构建中）外 6 个平台全部构建成功，publish 在全部平台通过后执行。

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
