# 批准的字面量替换（UX-DIFF A1–A6、C6、E2、G1）

格式差分时只允许下列替换，其余字面量必须与 cxp 基准逐字一致。

| cxp 原文 | pih | 依据 |
|---|---|---|
| 指代 agent 的 `Codex`（如 `Codex answer`、`Codex finished`、`Codex is reconnecting`、`Codex session`、`Codex Control`） | `Pi` | A2、A3 |
| `codex-helper-outbox:`（隐藏 marker 前缀） | `pih-outbox:` | K1 |
| 本地命令 `cxp …` / `codex-proxy …` | `pih …` | A4 |
| 命令前缀 `cx x`、`codex x` | `pi x` | A5 |
| 群聊唤起 `@codex` | `@pi` | A6 |
| `Model: Codex account default` | `Model: Pi default` | C6 |
| `codex update now` | `pi update now` | G1 |
| `(New Agent)` | `(New Session)` | E2 |

不在表中的差异，必须在 `APPROVED-DIFFS.md` 里按 UX 条目登记（例如 H2 stats 的内容、H5 的附加行、R9 的 goal 回复）。
