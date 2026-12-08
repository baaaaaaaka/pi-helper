# J2 离线场景

## 职责

验证 Teams 重启恢复、watchdog 版本切换、goal 占位、队列回显保护、
effort、忙时模型切换、已移除命令和 fork 用量统计。

## 接口与不变量

- `e2e/scenarios` 通过真实 Pi 和 fake Graph 执行场景。SQLite 恢复夹具
  使用 pih 的表结构和状态转换，Graph 历史保留 cxp 用例的正文及顺序。
- 已发的旧答案只回读一次，保留同一个 Graph ID。会话履历只补发经历史
  核对后的后缀。watchdog 经稳定启动器完成升级及回滚，保留进程 PID。
- goal 占位不会启动模型或上传文件。普通请求仍可取消，fork 的本地
  后续回合只向子聊天上传。统计只计入子会话在 fork 后新增的用量。
- 比较器验证冻结文件的 SHA-256。获批差分按冻结原文、行号和 UX 编号
  登记在 [APPROVED-DIFFS.md](../../baseline/APPROVED-DIFFS.md)。

## 测试

```sh
PIH_CXP_BASELINE_REPO=/home/baka/project/codex-helper go test -race -count=1 ./e2e/...
./scripts/check.sh
./scripts/e2e-container.sh /tmp/pih-research/J2/recheck -run '<J2 测试名正则>' -v
```

真实进程场景在一次性离线容器中执行。
