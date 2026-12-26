# litkit 工作指南

**动笔前先读当前类型的 `.litkit/<type-lang>/manuscript-spec.yaml`。** 顶部十条规定适用于起草和修订。用 `litkit spec show` 查生效字段，`litkit spec validate` 检查配置，`litkit spec diff` 对照内置模板。只查文献时无需读写作规范。

## 文件索引

按当前任务选择一项。技能位于 `.agents/skills/`，只需查阅相关章节，不必通读所有文件。

| 任务 | 从这里开始 |
|---|---|
| 检索、入库、按 citeKey 查摘要 | [文献检索](../.agents/skills/litkit/references/literature-search.md) |
| 起草、补引、校对或投稿 | [撰写与交付](../.agents/skills/litkit/references/manuscript-writing.md) |
| 安排章节、制作图表 | [manuscript-format](../.agents/skills/manuscript-format/SKILL.md) 中选对应类型或图表指南 |
| 取舍统计细节、消除自辩、审读全文 | [academic-style](../.agents/skills/academic-style/SKILL.md) |
| 逐句核对引文是否支持论断 | [citation-audit](../.agents/skills/citation-audit/SKILL.md) |
| 验证、修复、引用评分 | [litkit](../.agents/skills/litkit/SKILL.md) |
| 观察性研究方案、知情同意书 | [observational-study](../.agents/skills/observational-study/SKILL.md)，先核对事实表 |

## 确认文稿类型

`ls .litkit/` 查看已有类型。用 `litkit init --type empirical --lang zh` 追加类型，按需替换参数。

| 类型 | 语言 | 写作时先确认 |
|---|---|---|
| 实证 `empirical` | zh / en | 研究问题、测量、主要发现与结论一致 |
| 质性 `qualitative` | zh / en | 按主题呈现，引语标角色和编号 |
| 综述 `review` | zh / en | 按问题综合证据，保留分歧 |
| 书稿 `book` | zh | 文件从整书、章还是节开始，按章编号图表 |
| 标书 `proposal` | zh | 按申报要求核对章节与字数，`citation_mode: endnote` 时仅在文末列编号文献 |

## 常用操作

- **检索**用 `litkit search "<关键词>"`。加 `--record query.json` 留存检索条件与结果，检查 `errors` 和 `warnings`。结果不足时放宽年份或用 `--mode full`。选题、查新或追踪前沿可显式加 `-s biorxiv,medrxiv`。预印本未经同行评议，仅作前沿补充。
- **查库**用 `litkit lib search "<DOI 或关键词>"`。同题时核对版本与摘要来源，删除条目前检查已引用的原稿。
- **默认草稿版**只写 `manuscript/*.md`。按 `abstract.draft`、`abstract.final` 确定摘要要求，按 `sections` 安排章节。内联引用写 `[@citeKey]`，只用库中真实文献。用户明确要求时才生成校对版 `.preview.md` 或投稿版。
- **写后必验**用 `litkit verify manuscript/*.md --type empirical --lang zh`，参数与当前文稿一致。单章用 `--mode chapter`，同稿多章按顺序加 `--aggregate`。核对 `scope.rules` 和 `exitHint`，`--check citation,word_counts` 只对选定范围有效。用 `litkit fix draft.md --dry-run` 预览，人工确认 `review` 中的引用归属。投稿前加 `--mode final --strict` 完整复验。
- **按需交付**投稿版用 `litkit manuscript draft.md --strict`。按 `unresolvedDetails` 定位未解决的引用，核对 `warnings` 与交换文件省略的摘要 `omittedAbstracts`。
- **升级后**用 `litkit init --refresh --dry-run` 预览，去掉 `--dry-run` 更新受管模板。默认跳过自定义文件，保留 `.env` 与 `.litkit/verifier_models.json`。密钥仅走环境变量。
