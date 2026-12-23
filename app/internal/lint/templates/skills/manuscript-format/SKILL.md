---
name: manuscript-format
description: 学术论文叙事格式（"科研八股文"）总技能，中英文通用（同一类型的八股叙事中英同构）：按文稿类型细分叙事格式见 references/（实证/质性/综述/书稿）。起草/规划/修改论文时，动笔前先读本技能并按类型读对应 reference；硬性阈值以 litkit verify 为准。
---

# 稿件叙事格式（Manuscript Format）

先读项目 `manuscript-spec.yaml` 的字段。以下结构和示例是写作建议，按研究设计、投稿要求和项目配置调整。`subtype` 提供写作方向，章节核验仍以 `sections` 为准。

- empirical 的 cohort、case_control、cross_sectional、randomized_trial 分别关注随访与失访、病例和对照来源、抽样与测量时点、分配及各组流转。
- review 的 narrative、scoping、systematic、meta_analysis 分别突出论证脉络、证据分布、可复现筛选与评价、效应合并及异质性。未实施的步骤勿写成已完成。
- qualitative 的 phenomenology、grounded_theory、thematic_analysis 分别关注经验意义、概念形成与比较、主题生成与具体引语。仅使用可追溯的匿名材料。

## When to Use

- 起草正文、规划章节结构：按文稿类型读 references/ 对应文档搭骨架
- 修订成稿：核对章节齐全、各章完成叙事任务、结果-讨论是否对齐

## When NOT to Use

- 检索/引用/合规验证 → **litkit** 技能（阈值由 `litkit verify` 自动判定）
- 语言风格、段落承重、AI 痕迹判断 → **academic-style** 技能
- 具体阈值数字（字数区间、引用篇数）→ `manuscript-spec.yaml`（唯一事实源）
- 临床研究方案、知情同意书 → **observational-study** 技能

## 类型路由（references/ 按文稿类型，不按语言）

| 文稿类型 | 叙事文档 | 适用场景（章节命名对照） |
|---|---|---|
| 实证 empirical | [references/empirical.md](references/empirical.md) | 原始研究：zh「引言→资料与方法→结果→讨论→结论」/ en「Introduction→Methods→Results→Discussion→Conclusion」 |
| 质性 qualitative | [references/qualitative.md](references/qualitative.md) | 访谈/观察类质性研究（叙述体骨架＋形式自检，含写作工作流、23 条投稿自检、范文库与精炼提纯原则）：zh「引言→方法→结果→讨论→结论」/ en「Introduction→Methods→Results→Discussion→Conclusion」 |
| 综述 review | [references/review.md](references/review.md) | 叙事性综述：zh「引言→文献检索方法→主题分析→讨论与展望→结论」/ en「Introduction→Literature Search Methods→Thematic Analysis→Discussion and Outlook→Conclusion」 |
| 书稿 book | [references/book.md](references/book.md) | 书籍/专著：中文编号体系，章节为自洽论证单元 |
| 标书 proposal | `.litkit/proposal-zh/manuscript-spec.yaml` | 学术标书/课题申请书（中文）：`citation_mode: endnote`，正文不得内联引用 |

## 图表规范（所有类型共享）

图与表的**默认视觉基线是纯黑白线条 + 三线表**（白底黑线黑字，图案/线型/点形状区分数据，字体字号统一）；同一结果优先选一种呈现方式，有互补作用时可同时使用图表；配色、分辨率、图注/表注、统计标注、脱敏与生成工具 → [references/figures-tables.md](references/figures-tables.md)。与各类型文档中的"图表"小节配合使用；目标期刊作者指南优先。

## 实证论文的默认组织方式

全文只讲"一件事"（一条主线），整体呈**沙漏形**：宽（引言）→ 窄（方法+结果）→ 宽（讨论）。

- **引言**：漏斗式——领域背景 → 已有共识 → 核心缺口 → 本研究目的。交代"是什么、为什么做、做什么"
- **方法**：证明可复现。先对象与设计（来源、纳排、抽样），再措施/步骤，再观察指标，最后统计
- **结果**：只陈述"发现了什么"，不解释"为什么"。顺序与方法指标一一对应
- **讨论**：解释"意味着什么"。开头回扣目的 → 逐点对齐结果（一段对应一个结果）→ 机制与意义 → 局限展望
- 讨论需覆盖主要发现，相关结果可以合并讨论

## 章节职责边界（实证/质性研究报告通用）

每节只完成自己的任务，信息不越界：

- **引言**：只立背景与缺口，不预告结果（如"我们发现四个主题"）；自创概念不在引言做完整操作化
- **方法**：只写规则——纳排标准、抽样与终止规则、事件/指标定义、编码路径、统计方法。**不报产出**：
  最终样本量、未入组与失访、事件数、一致性数值、被点名个案属于结果；方法段出现
  "最终 / 共 / 实际 / 共计 / 占××%"或具体个案编号时，先考虑移到结果
- **结果**：只陈述发现，不解释、不引文献、不做因果断言；边界写成本组观察，不写成因果保证
- **讨论**：只解释，不复述结果故事；用编号锚点或趋势概括，不原样搬数值与统计量；
  局限每条对应一个具体结论，不罗列免责声明
- **结论**：只收束 2–3 个主张，不引新数据、新文献、新概念

## 全文一致性（所有类型共享）

- **数字同源、同口径、同处**：样本量、分母、事件数、失访、编号在摘要、方法、表格、结果与讨论中逐字一致
- **术语唯一写法**：同一概念全文只用一种叫法，表格列名与图注同步；项目级术语映射写进 spec 的
  `forbidden_terms`，冲突时以 spec 为准

---

## 摘要（Abstract）

结构式摘要可按「目的 / 方法 / 结果 / 结论」组织。非结构式摘要按期刊要求写成连续段落。

按 abstract.draft 和 abstract.final 决定摘要要求。终稿含摘要时检查 R8.2 字数与 R4.9 引用。

## 标题（Title）

三要素：研究对象 + 处理/干预因素 + 观察指标，可点明研究设计；信息型裸题优先，不用缩略语与商品名，字数限制见 spec.yaml。

> 每章的段落使命、小节顺序、示例标题按类型读 references/ 对应文档。