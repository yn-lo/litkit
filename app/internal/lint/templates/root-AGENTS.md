# litkit 项目使用地图

## 文件索引

执行 `litkit spec show`。有多份规范时指定 `--type review --lang zh` 等组合。工具只在当前项目查找配置，切换目录后请确认工作目录。不要输出 `.env` 中的密钥。

已注册类型可用 `ls .litkit/` 查看。empirical、review、qualitative 支持中文和英文，book、proposal 目前仅支持中文。

| 要确认的事 | 去哪里看 |
|---|---|
| 写作类型、章节、字数、题录样式、规则等级 | `.litkit/<type-lang>/manuscript-spec.yaml` |
| 研究设计、样本、伦理、统计结果来源 | 可选的 `.litkit/study-facts.yaml` 和用户材料 |
| 文献原始元数据 | `litkit lib get <citeKey>` |
| 引用评分的模型选择 | `.litkit/verifier_models.json`，默认关闭 |

## 规则如何使用

1. 事实须可追溯。不得编造数据、引语、文献或伦理审批。缺依据时标明待核事项。
2. 有具体期刊或申报要求时，先核对项目字段。若要求冲突，指出差异并按已确认的要求更新配置。`journal` 只记录名称。
3. 默认草稿版，摘要默认不写，用户或项目要求优先。`writing` 和 `abstract.structured` 指导写作。摘要是否必需由 `abstract.draft` 与 `abstract.final` 决定。查看 `citation_mode`。内联引用用 `[@citeKey]`，标书等 `endnote` 模式在文末列编号条目。
4. 全文获取、无摘要入库、模型评分、正式排版和研究事实文件按需启用。具体选项见 `litkit <命令> --help`。

## 按任务阅读

| 任务 | `.agents/skills/` 中的入口 |
|---|---|
| 检索、入库、核验、排版与还原 | `litkit/SKILL.md` |
| 论证与语言打磨 | `academic-style/SKILL.md` |
| 分篇章写作、图表和研究类型 | `manuscript-format/SKILL.md`，按需读取 references |
| 逐句核对证据、补引与处理分歧 | `citation-audit/SKILL.md` |
| 观察性研究方案及知情同意书 | `observational-study/SKILL.md` |

## 最短工作流

```bash
litkit spec validate
litkit search "nursing education" -n 3
litkit verify manuscript/*.md --aggregate --mode draft
```

先提出问题，再检索支持、反对和不确定证据，据此调整论断。默认检索摘要，不能从摘要推断未报告的信息。模型评分只辅助排查。

局部核验可加 `--check citation`。校对时加 `manuscript --preview`，另存 `.preview.md` 格式的校对稿。

核验后读 JSON 的 `exitHint`。`fix_and_rerun` 表示有错误，`manual_review` 表示需复核。同稿各章按顺序用 `--aggregate`，独立稿件分开检查。先用 `litkit fix draft.md --dry-run` 预览，写回可选 `--backup`。提交前执行 `litkit verify manuscript/*.md --aggregate --mode final --strict`，核对未解决项。仅在需要产物时执行 `litkit manuscript draft.md --strict`。

## 更改与升级

- 修改 YAML 字段后运行 `litkit spec validate` 和 `litkit spec diff`。自定义备注放在 `extensions`。
- 升级前用 `litkit init --refresh --dry-run` 检查清单。普通刷新保留用户修改过的模板。根 AGENTS.md 和 .gitignore 的受管区块会更新，请把个人约定写在区块外。
