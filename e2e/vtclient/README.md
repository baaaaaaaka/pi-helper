# vtclient

`New` 创建一个可交给 `attach.Session.Relay` 的无头终端。
`Snapshot` 返回可见屏幕、零基光标位置、模式、尺寸和同步帧计数。
`Send` 提交输入，`Resize` 更新尺寸，`Updates` 通知测试读取新快照。

解析器支持 Pi 全屏渲染使用的 UTF-8 文本、光标定位、清屏、备用屏幕、
常用终端模式和能力查询。屏幕和输入缓冲有上限。测试通过快照和事件屏障
等待变化。样式、图像和完整终端仿真属于实际终端矩阵。

```sh
go test -race -count=1 ./e2e/vtclient/...
```

真实宿主测试只在一次性 Linux 容器运行。禁用外网，只读挂载源码、Node 22
和 Pi 1.8.0，设置 `PIH_PI_ENTRY` 指向 Pi 包的 `dist/index.js`。
工作目录为仓库根目录，容器内须有可写的临时目录。

```sh
go test -race -count=1 -v -tags pih_host_integration ./e2e/vtclient/...
```
