# M12 代理栈

本模块通过本机 HTTP 代理提供 CONNECT 和普通 HTTP 转发。SSH 路由使用
OpenSSH 的动态 SOCKS5 转发。栈负责后端健康探测、恢复和连接清理。

## 接口

- `stack.StartContext` 启动代理和 SSH。启动成功后，调用方通过
  `HTTPProxyURL` 获取地址，通过 `Fatal` 接收终止错误，并调用 `Close` 释放资源。
- `localproxy.CompileHostRules` 验证并复制最多 256 条规则。将结果传给
  `stack.Options.Routes` 或 `localproxy.Options.Routes`。
- `config.Store` 在 `config.sqlite` 中保存 SSH profile 和代理实例。
  `config.LoadPathReadOnly` 用于只读调用。`LoadPathReadOnlyNow` 遇锁立即返回。
- `manager.HealthClient` 检查实例身份和 CONNECT 能力。实例的受保护更新
  使用 owner token 与 broker epoch。`proxysupervisor.Render` 生成 systemd、
  launchd 和 Windows 计划任务定义，调用方负责安装和运行。

## 不变量

- 规则从前向后匹配，第一条匹配生效。域名忽略大小写和末尾的点。
  后缀用域名书写，例如 `example.com` 匹配自身及其子域。IP 仅支持精确匹配。
- 未配置规则或未匹配的目标使用 SSH。只有显式的 `DirectRoute` 执行直连。
  SSH 路由拨号失败返回 HTTP 502。已选直连的请求独立于 SSH 恢复。
- SSH 恢复验证成功后替换 SOCKS 后端。本机 HTTP 监听地址保持稳定。
  健康端点 `/_pih_proxy/health` 报告 SSH 后端的可用性。
- 普通 HTTP 转发移除代理认证头。上游截断正文时终止下游响应。
  CONNECT 先转发 HTTP 读取器缓存的隧道字节。TCP 读写方向可独立关闭。
- 健康检查只访问指定回环地址，遇到 HTTP 重定向即结束检查。
- SSH 配置别名的唤醒检查只探测 SSH 端点或首个跳板。能力目标通过 SOCKS 探测。
- SQLite 中的 profile、SSH 参数、实例和恢复预算使用类型化字段。
  同值写入保持行不变。已发布数据库缺失或损坏时返回错误。

## 测试

```sh
go test -race -count=1 ./internal/proxy/...
go test -run '^$' -bench BenchmarkHostRuleSelection -benchmem ./internal/proxy/localproxy
./scripts/check.sh
```

默认测试用临时数据库和回环 TCP。真实 SSH 测试通过 `SSH_TEST_ENABLED=1`
启用，使用一次性容器和临时密钥。设置 `PIH_PROXY_NATIVE_LINT=1` 校验
当前平台的服务定义。
