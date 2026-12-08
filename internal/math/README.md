# M15 公式资产

`New(Config)` 返回 `teams.MathRenderer`，交给 `teams.Config.Math`。
`Config.Assets` 使用 pih 配置代理后的资产管理器。
Node 由 M13 的 `pi.NodeResolver` 选定并保留引用。Teams 使用该绝对路径运行公式批处理。
批处理的 npm 安装沿用 Teams runtime，调用方可以用 `Config.Npm` 指定安装命令。
服务关闭时调用 `Close`。

- 首次需要 Node 或缺少字体时启动一次后台获取。等待、失败或缺字时，Teams 原样输出 TeX 代码块。
- M13 下载并校验固定大小和 SHA-256。Teams 从已验证的资产读取字体，沿用现有的 cmap、
  字体文件名和许可证校验。只有对应公式需要外部字形时才请求字体。
- 默认每项资产最多等待 2 分钟。失败后，10 分钟后的下一次请求才会重试。
  下载不占用答案路径。Teams 字体本地缓存锁的等待预算为 50 ms。
- `Close` 取消获取，等待当次渲染退出，再释放 Node 和字体引用。

`go test -race -count=1 ./internal/math/...` 使用本地 HTTP 服务器和替代 Node。
`go test -race -count=1 ./internal/channel/teams/...` 验证保留的公式测试与 golden。
