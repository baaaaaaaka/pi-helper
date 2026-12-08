# M16 provider 出站约束

托管宿主和启动器在启动 Pi 前使用 `node --import /path/to/egress-preload.ts`。
传入 `PIH_PI_ENTRY`、`PIH_CONNECT_PROXY`、`PIH_PROVIDER_POLICIES`。
变量分别为 Pi 的公开入口、pih 本机 CONNECT 代理 URL 和 Go `Policies` 的 JSON。
长驻宿主可直接调用 `installEgress` 并在刷新模型前调用 `replacePolicies`。
每个进程只安装一个拦截器。在启动 Pi 后端之前安装。

针对包管理的 provider，每个实际请求检查最终 origin，并在 HTTP 客户端收到
任何 30x 时中止。Fetch 使用请求级 undici dispatcher，Pi 可继续设置进程默认值。
Bedrock 强制选择 AWS HTTP/1.1 handler。实际 http 或 https 请求使用 pih
提供的 agent，并在建立连接前执行相同检查。Codex API 使用其 SSE 传输。
回环直连。其余流量走 CONNECT。代理故障直接返回错误。

`egress-probe.ts` 从 stdin 接受 Go `ProbeModel` JSON。调用者传入
`PIH_PI_ENTRY` 和 `PIH_CONNECT_PROXY`，在隔离环境中以子进程运行。
探针调用 Pi SDK 请求最多 8 个输出 token。密钥只经 stdin 传入。

## 测试

在禁用外网的一次性容器中挂载 Pi 1.8.0 和 Node 22.19+。设置
`PIH_PI_ENTRY`、`PI_OFFLINE=1`、可写的临时目录，并将
`fake-provider.example` 映射到 127.0.0.1，用来检测代理故障时的直连。

```sh
node --test node/pih-control/test/egress.test.ts
```
