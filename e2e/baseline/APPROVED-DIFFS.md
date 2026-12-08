# M25 批准的行为差异

字面替换见 REPLACEMENTS.md。行为差异限定到清单中的 golden 路径和完整行。
每条规则依次记录 UX 条目 ID、golden 路径、cxp 原文、pih 原文，以 tab 分隔。
原文用双引号括起，换行保留为 `\n`。差分前先校验冻结文件的 SHA-256。

```tsv
H5	internal/e2e/scenarios/turns/testdata/R-1-2-3.golden	"   | <p><strong>🔧 Helper:</strong> model - gpt-5-codex, effort - medium, tier - standard</p>\n"	"   | <p><strong>🔧 Helper:</strong> model - fake/probe</p>\n"
R9	internal/e2e/scenarios/commands/testdata/CMD-GOAL.golden	"   | <p>This chat has no Codex thread yet. Send a first request, then set its goal.</p>\n"	"   | <p><code>helper goal</code> is not available in this helper version yet.</p>\n"
```
