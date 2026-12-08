# SSH 代理

首次配置选择直接连接或 SSH 代理。SSH 代理用 OpenSSH 建立隧道，主机可以是 SSH 配置中的别名。保存的 profile 名形如 `user@host`。

运行 `pih init` 可在交互终端中添加 profile。向导会先验证隧道，再保存配置。如果有多个 profile，运行命令时可传入所选名字。

| 终端命令 | 行为 |
| --- | --- |
| `pih run --` | 按当前连接设置启动托管 Pi |
| `pih run -- pi --version` | 通过同一入口传递参数给托管 Pi |
| `pih run -- curl https://example.com` | 运行 curl，并在 SSH 模式下为子进程设置代理环境 |
| `pih run <profile> -- curl https://example.com` | 此次明确使用指定 SSH profile |
| `pih proxy doctor` | 检查配置能否读取并查找 `ssh` |
| `pih proxy list` | 列出已保存的代理实例记录 |
| `pih proxy reset` | 清除已保存的连接选择及 profile，供重新设置 |

把 `<profile>` 换成实际 profile 名。自定义子命令需要支持代理环境变量。SSH 模式下，pih 为子进程设置 `HTTP_PROXY`、`HTTPS_PROXY`、`ALL_PROXY` 及小写等价项，回环地址加入 `NO_PROXY`。SSH 隧道启动失败会返回错误。

空配置时，`pih proxy list` 输出：

```text
No proxy instances.
```

如果 `reset` 因实例记录仍在而失败，可先运行 `pih proxy prune` 清理符合条件的失效记录。
