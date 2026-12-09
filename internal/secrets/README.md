# M16 secrets

`New(path)` 绑定配置目录中的 secrets 文件。`ForConfig(configPath)` 从该路径派生
配置库专用的文件。调用方传入规范化配置库路径。`Put` 按名字写入 key。
`Get` 要求调用方提供授权函数。M16 provider 用它核对当前 Pi 配置与批准的 origin，
并提供 `pih secret get <name>` 的处理函数。

复用 SQLite DELETE journal 和 IMMEDIATE 事务串行化独立进程的写入。
在 Unix 上文件权限为 0600，读取前核对权限。Windows 使用私有配置目录的 ACL。
同值写入不更新行。调用方提供已经创建的私有配置目录。

```sh
go test -race -count=1 ./internal/secrets/...
```
