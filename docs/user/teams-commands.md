# Teams 命令

下列聊天命令直接发到 Teams。控制聊天用 `help` 或 `help advanced` 查看语法。工作聊天用 `helper help` 或 `helper help advanced`。

## 控制聊天

| 消息 | 操作 |
| --- | --- |
| `projects` | 列出有本地 Pi 历史的目录。回复列表中的序号选择项目 |
| `new <directory>` | 为该目录新建工作聊天。选定项目后也可发送 `new` |
| `sessions` | 列出选定项目的本地会话 |
| `continue <number>` | 将列表中指定的本地 Pi 会话关联到工作聊天 |
| `status` | 查看活动的工作聊天 |
| `park <session>`、`resume <session>` | 暂停或恢复读取指定工作聊天 |
| `fork <session>` | 从指定会话派生一个新的工作聊天 |
| `ask <question>` | 在控制聊天提问 |
| `model list`、`model switch <model>` | 列出可用模型，或切换控制聊天的模型 |
| `default model set <model>`、`default effort set <level>` | 设置后续新聊天的默认模型和思考级别 |
| `helper update now`、`helper update prerelease` | 更新 pih 到稳定版或允许预发行版 |
| `pi update now` | 等待当前任务结束后更新托管 Pi |
| `helper restart now` | 等待当前任务结束后重启 Teams 桥接 |
| `shutdown` | 停用同一状态域上的桥接，直到运行 `pih teams start` |

`<directory>` 用实际目录替换。`<number>` 是列表中的序号，`<session>` 可用工作聊天状态上显示的会话标识。`<model>` 使用 `model list` 中的 `provider/id`，思考级别以 `default effort list` 或聊天的 `effort list` 为准。

## 工作聊天

创建后会看到 `💬 Work chat is ready.`。发送普通消息开始任务。任务正在运行时，普通消息会补充当前任务。用 `helper queue <prompt>` 将提示排为独立任务。请求被接收时可看到 `Request accepted.`，随后 Teams 收到进度和最终答案。

| 消息 | 操作 |
| --- | --- |
| `helper status`、`helper stats` | 查看任务状态或按模型统计的用量 |
| `helper cancel running`、`helper cancel queued`、`helper cancel all` | 取消运行中、排队中或全部任务 |
| `helper retry last` | 重试最近可重试的任务 |
| `model list`、`model use <model> [effort]` | 查看可用模型，或用新模型继续该聊天 |
| `effort list`、`effort set <value>` | 查看或设置当前模型的思考级别 |
| `helper file <relative-path>` | 从 Teams 上传目录发送指定文件 |
| `helper close` | 关闭该会话的 Teams 工作聊天入口 |

在群组工作聊天中，其他成员可以用 `@pi <prompt>` 发起任务。群组中的请求回执和最终答案引用原消息。Helper 命令只接受 owner 发出的消息。

## 在终端读取消息或发送文件

| 命令 | 操作 |
| --- | --- |
| `pih teams read "<Teams URL>"` | 读取链接指向的资源。读取聊天消息前文可加 `--before <条数>` |
| `pih teams search "<关键词>"` | 搜索当前登录账号可见的消息，返回摘要和引用。用 `teams read` 查看选中消息 |
| `pih teams fetch "<attachment-ref>" --output report.txt` | 使用读取结果中的附件引用下载文件。目标路径必须可用 |
| `pih teams send-file report.txt --session s001` | 让正在运行的 Teams 桥接向指定工作聊天发送文件 |

发送文件时，文件名是 Teams 上传目录下的相对路径。将 `s001` 换成状态中显示的目标会话标识。
