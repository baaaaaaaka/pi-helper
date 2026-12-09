# 历史 TUI

运行 `pih` 浏览本机 Pi 会话。也可以运行 `pih tui` 或 `pih history tui`。历史来自 Pi 的会话文件，默认位于 `~/.pi/agent/sessions`。设置 `PI_CODING_AGENT_DIR` 可选择另一套 Pi 数据目录。索引缓存可从会话文件重建。

| 按键 | 操作 |
| --- | --- |
| 方向键上、下，或 `j`、`k` | 在项目或会话列表中选择 |
| `Tab`、方向键左或右 | 在项目、会话和预览之间移动 |
| `PgUp`、`PgDn`、`Home`、`End` | 在预览中翻页或跳到开头、结尾 |
| `/` 后输入文字，再按 Enter | 搜索当前面板 |
| `n`、`N` | 在预览中跳到下一个、上一个匹配项 |
| `Ctrl+O` | 展开或折叠所选会话的子会话 |
| `r` 或 `Ctrl+R` | 刷新 |
| `?` | 查看会话标记说明 |
| `q`、Esc 或 `Ctrl+C` | 退出历史 TUI |

绿色实心点表示 Teams 发起的活动会话，蓝色实心点表示本机或后台运行，黄色实心点表示正在等待回答，灰色空心点表示关联 Teams 但当前空闲。终端使用无色显示时，对应标记为 `T`、`R`、`?` 和 `I`。

## 打开或创建会话

选中已有会话，按 Enter 接入。如果 TUI 提示本机 daemon 不可用，在另一终端运行 `pih daemon run`，再回到列表接入。已经在运行的本机 Teams 服务也可提供接入。要新建会话，在项目目录运行 `pi` 或 `pih run --`。原生终端接入支持 Linux（含 WSL）和 macOS。

在接入的 Pi 终端按 `Ctrl+Alt+Q` 断开接入。从历史 TUI 打开时会返回列表。关闭接入终端后，托管会话可以继续运行。同一会话只接受一个终端的键盘输入，新的接入会替换旧的接入。关联同一会话的 Teams 工作聊天也可以提交任务。另一台主机上的会话请按 [共享主目录](shared-home.md) 中的方式接入。

需要脚本读取历史时，运行 `pih history list`。输出为 JSON，空目录时为 `null`。可用 `pih open <session-id>` 或 `pih history open <session-id>` 接入已有会话。用列表中的 Pi 会话 ID 替换占位值。要关闭 TUI 的定时刷新，运行 `pih history tui --refresh-interval 0`。
