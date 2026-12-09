# R2 公式资产

Teams owner 调用 `New(Config)` 创建渲染器，登录验证后调用 `Warm` 预热，再交给 Teams 渲染。
`Close` 取消后台获取，等待渲染完成，并释放 Node 和字体引用。

- release 二进制嵌入 renderer、npm 锁文件和字体许可证。
- 私有 Node 执行与其配套的 npm。npm 和资产管理器使用 daemon 配置的代理。
- Teams 在每批公式结束后回收 Node 进程。依赖未就绪或渲染失败时保留 TeX。
- 字体只在公式需要外部字形时获取，并验证大小、SHA-256 和字符覆盖。
- daemon 按错误类别和现有的诊断间隔限频。日志省略公式正文和进程输出。

`go test -race -count=1 ./internal/math/... ./internal/channel/teams/...` 验证安装布局、冷缓存、
私有 Node、按需字体、hostedContents 和保留的 cxp 测试。
发布布局测试的 Node 替身分别响应 `--check-runtime` 依赖探测和读取公式的渲染请求。
