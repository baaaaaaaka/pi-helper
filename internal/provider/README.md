# M16 provider 包

## 职责与接口

- `schema.json` 定义版本 1 的清单。Go 验证 origin、目录摘要、模型引用和默认级别。
  模型目录是带 SHA-256 的模型数组。仓库中的唯一包是 `testdata/package.json`。
- `Manager.Prepare` 取得清单和目录。`Plan.Approval` 返回一次确认所需的数据。
  确认后先调用 `Plan.ImportKey`，必要时由调用方提示输入，再调用 `Manager.Add`。
- 使用 `HTTPSource` 加载 HTTP 清单。Git 来源由调用方提供 `FetchSource`。
  `Options.Transport` 使用调用方选定的 CONNECT 代理。验证先列模型，再调用
  `Options.Generate`。生成适配器见 Node 出站模块 README。
- `Sync` 供手动命令调用。`SyncDue` 供 daemon 调用，按订阅持久保存下次尝试时间。`Status` 读拒绝原因。`Policies` 读已生效的
  origin，供宿主启动使用。`ModelHints` 读取推荐模型、默认级别和代理要求。
  调用方在启动时执行 `Recover`。写入后刷新 Pi 模型表。
- `SecretGet` 是 `pih secret get <name>` 的处理函数。命令入口由 M19 装配。
- `SupportedLevels` 和 `RecordUnsupported` 使用 M01 的 owner 事务。
  服务端拒绝按 provider、模型和包版本记账。距离相同优先选择较高的级别。

## 不变量

初次批准后 origin 集合固定。越界同步停止于探针之前，只写状态提示。
`models.json` 只存命令形式的 key。取 key 前核对 provider 的 baseUrl 及模型覆盖地址。
密钥按配置库路径隔离。首次读取 rc.1–rc.3 的 key 时，先核对已批准的 origin，再从
共享库认领该 key。认领记录先于新库提交，重试可继续导入，并保留已存在的新 key。
旧库及原批准范围保留。若多个配置批准了同名 key，需用原包运行 `pih provider add`
指定正确的 key。无法定位中断发布时，请使用原 Pi agent 目录及其暂存文件。
同步保持已登记的 `models.json` 路径和字段归属。

写入者锁定共享配置库和 models 路径，锁内重读。每个 provider 字段和按 ID 识别的
每个模型字段独立归属。对象字段作为一个值。原地编辑、删除和新增保留。
有用户编辑的已下架模型完整保留。发布使用同目录的原子替换，核对实际被替换
文件的摘要。若发现并发保存，恢复该编辑并重做合并。
待发布行存类型化状态、目标路径和摘要。恢复按原目标路径核对暂存文件和摘要。
首次发布后原地编辑时保留已发布的文件。系统拒绝原子交换时结清失败记录，保留原文件。
更改时会重新排版 JSON，Pi 兼容的行注释不保留。请传入真实模型文件路径。

## U1 升级检查

- `testdata/rc3` 保留 rc.3 的配置、批准、模型和 secret 布局。托管 Pi 场景在 CI 的离线容器中验证原 key。
- Teams 业务库由 schema 15 升到 16，mailbox 由 1 升到 3。旧回执可读，旧绝对会话路径须位于本机 sessions 根内。
- owner lease 编码沿用旧版。新宿主也检查当前挂载路径对应的旧会话锁。跨挂载点的旧锁需在旧宿主退出后切换。
- 历史缓存由 1 升到 2，升级前可读取。已发布的资产和 Pi 安装沿用原路径。Pi settings 更新保留已有字段。

## 测试

```sh
go test -race -count=1 ./internal/provider/... ./internal/secrets/...
./scripts/e2e-container.sh <scratch> -run '^TestUpgradeRC3ManagedPi$'
go test -bench=. -benchmem -run '^$' ./internal/provider
go test -race -count=1 ./internal/proxy/sqlitestate ./internal/proxy/localproxy -run 'TestOpen|TestCONNECTRoutes'
```
