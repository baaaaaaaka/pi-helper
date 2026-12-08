# M21 性能和规模工具

`bench` 生成 PLAN §2 的可复现 fixture。`measure` 读取 Linux 进程树的
`/proc` 计数器，并可判定 PLAN §3 的进程预算。

## 生成 fixture

```sh
go run ./tools/bench generate -kind L-INDEX -out /path/to/index
go run ./tools/bench generate -kind L-BIG -out /path/to/big
go run ./tools/bench append-big -out /path/to/big -round 1
go run ./tools/bench init-line -out /path/to/line -seed 21
go run ./tools/bench append-line -out /path/to/line -seed 21
go run ./tools/bench generate -kind L-GRAPH -out /path/to/graph
```

- 输出目录须为新目录。默认种子为 21，相同种子和命令序列产生相同路径和文件字节。
- `L-INDEX` 写入 10 万个 pi v3 会话和 1 万条 `work-chats.jsonl` 绑定。相对会话路径从输出目录起算。
- `L-BIG` 写入 20 个各 500,000,000 字节的会话。由调用者安排递增的追加轮次。
  每轮给前 5 个文件各追加一条 4 KiB 记录。重跑同一轮可补完部分写入。
- `L-LINE` 写入两个会话，分别含 64 MiB 和 64 MiB + 4 字节的 PNG 图片记录。长度按换行前的字节计。
  `generate -kind L-LINE` 一次写完。`init-line` 后可逐次追加最多 1 MiB，直到 `complete=true`。
  每次追加使用同一种子。每个 fixture 由一个写者追加。
- `L-GRAPH` 的 `backlog.jsonl` 含 100 个 chat 的 1 万条输入。正文为 1–60 KB，
  拼接 `parts` 可还原正文。每条有一张卡片或一条 mention。
  `schedule.json` 给出读写配额、每第 500 次写的 429 和 B-THR-1 的时间上限。
  参考时间按 chat FIFO 和轮转计算，每个分片和通知各算一次逻辑写入。
  429 按尝试序号触发。`atMillis` 和 `chatId` 来自参考调度。

## 测量及预算

```sh
go build -o /path/to/measure ./tools/bench/measure
/path/to/measure -pid 1234 -duration 5s
/path/to/measure -pid 1234 -budget idle
```

报告为单行 JSON，格式版本为 1。CPU 百分比以单核为 100%。
每 100 ms 读取一次采样，按实际时间计算平均值，并在 1 s 窗口边界插值。
峰值 RSS 为各采样点的进程树 RSS 之和的最大值。共享页可以重复计入，采样间的 RSS 峰值可能漏测。
I/O 为采样首尾的 `read_bytes`、`write_bytes`、`rchar`、`wchar` 和 `syscw` 差值。
CPU 和 I/O 计入 Linux 归集到父进程的已回收子进程计数。目标需保持存活，
并允许读取整棵树。进程迁出进程树可能漏计。已检测的计数回退会使测量失败。

`-budget idle` 要求至少 10 分钟，检查 B-CPU-1（≤0.2%）和 B-CPU-2（≤10%）。
`-max-rss-bytes` 接受 P1 校准后的 B-MEM-1 门槛。
`-max-write-syscalls` 可限制总体写调用。B-IO-1 和 B-IO-2 的完整判定需要按文件和操作归因。
退出码 0 表示测量完成且所有启用预算通过，未启用预算时报告 `unassessed`。
退出码 1 表示预算失败，退出码 2 表示参数或测量错误。

## 测试

```sh
go test -race -count=1 ./tools/bench/...
go test -run '^$' -bench . -benchmem ./tools/bench/...
./scripts/check.sh
```

测试覆盖同种子哈希、JSONL 父链和分块续写、429 作用域、进程树归集和预算边界。
已知进程负载通过管道同步，用进程 CPU 时间结束忙循环。
