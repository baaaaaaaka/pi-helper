# H6

## 职责和接口

H6 检查共享 Pi 回合、托管更新、单轮收件箱、状态、附件、分页、群聊、
接管和跨机器委派。场景使用生产 CLI、假 Graph 和假模型。

## 不变量

- 共享输入绑定目标回合，显式排队独立执行，每个完成的回合发布一次最终答案。
- 分页和接管检查续页、同步状态、答复顺序与投递次数。
- 冻结样本按 SHA-256 校验，差异按 UX 条目登记。

## 测试

```sh
cases=$(awk '/^Test/ {print}' /tmp/pih-research/e2e-run1-group6.txt | paste -sd'|')
./scripts/e2e-container.sh /tmp/pih-research/H6/run -run "^($cases)$" -v -parallel 1
PIH_CXP_BASELINE_REPO=/home/baka/project/codex-helper go test -race -count=1 ./e2e/scenarios/...
./scripts/check.sh
```
