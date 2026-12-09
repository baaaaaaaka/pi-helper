# pi-launcher

M10 为直接运行的 Pi 协调会话写权。通过 Pi 的参数解析和会话选择
确定目标，然后调用原生 `main()`。全局识别包见
[pih-bridge](../pih-bridge/README.md)。

## 接口

```sh
node node/pi-launcher/src/main.ts [PI OPTIONS]
```

要求 Node ≥22.19、Pi 1.8.0。设置 `PIH_PI_ENTRY` 为 Pi npm 包的
`dist/index.js`。支持 Pi 的 `--agent-dir` 和 `--session-dir`。
可设 `PIH_OPEN_BIN` 指定转接命令的可执行文件，默认为 `pih`。
Linux 和 macOS 检查本机持有者的进程身份与启动入口。`PIH_HOST_ENTRY` 可指定
自定义的 pih-host 入口路径。转接命令接收 `open <绝对会话路径>`。

## 不变量

- 打开、修补、迁移、改名和删除遵循 M09 写屏障。新会话先保留
  路径，首次发布转为 ID 锁。相同物理会话使用同一个租约目录。
- `-c` 和 `-r` 的选择只解析一次，`--name` 在取得写权后生效。
  原生选择器里的未授权改名和删除显示失败，保留原文件。
- 守卫始终注入。切换失败保留原锁，成功后释放旧锁。跨目录时
  Pi 先关闭原运行时，再以目标会话重启并重新解析保存的信任。
- 直接进入会话或替换会话时，信任由 Pi 的存储决定，未决定时允许。
  安装、更新和其他原生子命令由 Pi 处理。

启动器使用 Pi 1.8.0 npm 包的原生选择器和会话辅助函数。升级 Pi 时
应重跑 P1 探针。使用自定义会话根或直接传入外部文件路径时，
同一个文件使用同一写锁。
显式选择根目录之外的文件时，写屏障只登记该文件。项目目录中的其他文件可正常写入。

## 测试

按 [pih-host](../pih-host/README.md) 的方式在禁网的一次性容器中
设置 Node、Pi、fake 模型和可写的 `TMPDIR`。另外构建 Linux PTY 辅助程序。

```sh
go build -o "$TMPDIR/pih-fakemodel" ./node/pih-host/test/fakemodel
go build -o "$TMPDIR/pih-pty" ./node/pi-launcher/test/pty
export PIH_FAKE_MODEL="$TMPDIR/pih-fakemodel" PIH_TEST_PTY="$TMPDIR/pih-pty"
node --test node/pi-launcher/test/*.test.ts
go test -race -count=1 ./node/pi-launcher/...
./scripts/check.sh
```

`test/attach.test.ts` 等宿主完成监听并输出 `PIH_HOST_READY` 后，
才检查会话转接和 provider origin 约束。
