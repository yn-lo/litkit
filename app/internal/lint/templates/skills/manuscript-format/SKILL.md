---
name: manuscript-format
description: 规划或检查中英文学术文稿的章节、标题、摘要、图表和前后一致性。按实证、质性、综述、书稿、标书选择对应指南。
---

# 文稿结构

先读 `.litkit/<type-lang>/manuscript-spec.yaml` 顶部十条写作规定。章节名称和顺序按 `sections`，编号与长度按 `heading`，字数按 `word_counts` 和 `section_limits`。写作建议按研究设计、稿约及项目 `writing` 偏好调整。下表只选当前类型，写单节时只看对应小节。

| 类型 | 重点 |
|---|---|
| [实证 empirical](references/empirical.md) | 研究问题、测量和结局一一核对。方法交代规则，结果报告产出，讨论解释意义 |
| [质性 qualitative](references/qualitative.md) | 交代取样与编码，用有来源的引语支撑主题，保留反例 |
| [综述 review](references/review.md) | 说明检索与取舍，围绕主题综合共识、分歧和证据局限 |
| [书稿 book](references/book.md) | 按全书、章或节确定标题起点。每章可独立阅读 |
| 标书 proposal | 直接读 `.litkit/proposal-zh/manuscript-spec.yaml`。按申报单位模板核实必填项，区分研究基础、计划和预期成果 |
| [观察性研究方案或知情同意书](../observational-study/SKILL.md) | 先核对项目事实表，按对应文种写作 |

## 按 subtype 选择叙事重点

- empirical 的 cohort、case_control、cross_sectional、randomized_trial 分别关注随访与失访、病例和对照来源、抽样与测量时点、分配及各组流转。
- review 的 narrative、scoping、systematic、meta_analysis 分别突出论证脉络、证据分布、可复现筛选与评价、效应合并及异质性。未实施的步骤勿写成已完成。
- qualitative 的 phenomenology、grounded_theory、thematic_analysis 分别关注经验意义、概念形成与比较、主题生成与具体引语。仅使用可追溯的匿名材料。

## 跨章节检查

- **标题**点明对象和核心问题，必要时标明设计，避免过度承诺。按 `abstract.draft`、`abstract.final` 判断是否需要摘要，按 `abstract.structured` 确定结构。论文摘要能独立说明目的、方法、主要发现和结论，不引用文献或图表编号，首次出现的缩写给出全称。
- **数据**在摘要、正文、图表中使用同一口径。核对样本量、失访、分母、事件数、单位和时点。不同分析集分别说明，术语及中英文对应统一。
- **图表**在正文先引后放。同一结果优先用表，趋势或关系本身有意义时用图。默认黑白、三线表。制作或检查时再读[图表指南](references/figures-tables.md)。
- **结论**只概括证据支持的判断，不引入新资料。措辞与取舍见[学术表达](../academic-style/SKILL.md)，验证与交付见[写作流程](../litkit/references/manuscript-writing.md)。
