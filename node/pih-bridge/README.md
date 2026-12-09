# pih-bridge

Pi 的全局扩展包。将此目录作为本地 Pi 包安装，由 Pi 的全局设置加载。
入口为 `src/index.ts`，包清单指定 Pi 扩展路径。

- 用 Pi 自身的信任存储解析当前项目，包括父目录上的决定。没有保存
  的决定时返回允许。桥接不会写入信任决定，效果取决于 Pi 的扩展顺序。
- 为持久化会话添加 `pih.bridge` 条目。包含 Pi 会话 ID 和
  `direct` 或 `launcher` 来源，供读取会话的组件识别。
- `/update [版本]` 调用 `pih --upgrade-pi`，由 pih 更新托管版本。
  在受管宿主中先结束命令接纳，daemon 可完成排空，随后显示子进程的结果。
- 直接运行的 Pi 由 Pi 自己管理。托管启动器负责启用写屏障和锁，
  并直接传递信任值。禁用扩展时由启动器单独注入守卫。

在一次性禁网容器里按 [pi-launcher](../pi-launcher/README.md) 设置
测试环境，然后运行 `node --test node/pi-launcher/test/{trust,bridge-update}.test.ts`。
