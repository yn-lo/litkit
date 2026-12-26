---
name: litkit
description: 使用 litkit 初始化论文项目、检索学术文献、管理本地文献库、核验 Markdown 手稿、按 CSL 排版、导出与还原。
---

# litkit

按当前任务选读相关部分。需要更多参数时运行 `litkit <命令> --help`。默认输出 JSON，可加 `--json-errors` 获取结构化错误。

## 新建和检查项目

```bash
litkit init --type empirical --lang zh --subtype cohort --study-facts
litkit spec show
litkit spec validate
litkit spec diff
```

- 仅新建项目或添加类型时运行 init。非交互模式显式传入类型和语言。review、empirical、qualitative 支持 zh/en，book、proposal 当前仅 zh。
- `--subtype` 可选，指导研究设计与叙事。`--study-facts` 按需创建研究事实表，`--journal` 记录期刊名称。`--full` 输出创建清单。
- 多份规范时指定 `--type` 和 `--lang`。核对实际项目规范、研究材料和用户要求。升级前可用 `litkit init --refresh --dry-run` 预览，正常刷新跳过用户修改的模板。`--force` 会覆盖修改过的模板。
- 撰写[观察性研究方案或知情同意书](../observational-study/SKILL.md)及相关论文时，若已有研究事实表，核对项目时间、样本、伦理批件和结果来源。未知字段保持空白。统计结果以用户提供的原始输出为准。

## 检索与入库

```bash
litkit sources
litkit search "nursing education" --no-store
litkit search "护理教育" -s crossref,openalex,doaj -n 3 --record query.json
litkit metadata title "<完整标题>"
litkit lib add --doi <DOI>
litkit lib get <citeKey>
litkit lib search "<关键词>"
```

默认检索近 3 年，`--since 2015` 扩大范围，`-y 2024` 限定著录年份，`--years 0` 不限年份。检查 `warnings` 和 `errors`。退出 3 时部分源失败，仍可能有有效结果。`--record` 保存各源检索式、窗口、过滤和结果。`--no-store` 不分配句柄。题名反查没有唯一完整匹配时返回 null，可改用 DOI、PMID 或 arXiv ID。

默认仅收录带摘要文献。核对 DOI、PMID 和 arXiv ID。手动导入如需用人工概述、AI 摘要或更短作者列表覆盖，可显式加 `--replace-metadata`。`--keep-no-abstract` 只展示，`--allow-no-abstract` 显式允许缺摘要入库。核对全文时可运行 `litkit fetch <citeKey>`，Unpaywall 需要配置联系邮箱，备用镜像默认关闭。检索选项及来源限制见 [文献检索](references/literature-search.md)。

## 撰写与核验

动笔前读 `.litkit/<type-lang>/manuscript-spec.yaml` 顶部十条写作规定。默认写 `manuscript/*.md` 草稿，参考[撰写流程](references/manuscript-writing.md)。根据项目设置决定摘要和引用形式。引用数据、结论及统计量均须可溯源。把证据不足的论断标为 `[待引证]`，终稿前补证、修订或删除。

```bash
litkit rules
litkit verify manuscript/*.md --mode chapter
litkit verify manuscript/*.md --aggregate --mode draft --check citation
litkit verify manuscript/*.md --aggregate --mode final --strict
```

- `--rule` 只检查指定规则，`--skip` 临时跳过。`rule_levels` 设为 error、warning、off，旧版 `skip_rules` 仍有效。`warning` 需要复核，`--strict` 仅完全通过时退出 0。
- 同稿多章按文件顺序使用 `--aggregate`。核对 `scope.spec`、`scope.rules` 和 `scope.skipped`，零规则执行需人工复核。R5.6 同步本地引用索引，含表格引用。
- 阅读 `violations` 与 `exitHint`。可修项按需执行 `litkit fix draft.md --rule R3.1,R3.2`，先用 `--dry-run` 对照逐行修改，核对 `review` 中的引用归属。确认后加 `--backup` 写回，修后复验。报告默认写入 `outputs/verify-report.md`，`--md` 可改路径，不能覆盖输入文稿。`--no-md` 关闭报告。
- `pendingIdentifiers` 表示尚未反查的引用。核对后换成库内句柄。撤稿检查跳过或结果未知时人工核验。
- 仅在用户需要且已配置模型时加 `--report citation-refs`。会向启用的模型发送引用句和摘要。低分或模型分歧大时按文件、行号核对论断。无摘要或 AI 生成摘要不参与评分，分数不能代替[逐句核查](../citation-audit/SKILL.md)。

## 按需生成与还原

```bash
litkit manuscript draft.md --preview --strict
litkit manuscript draft.md --docx --strict
litkit export --keys Kxq,Abc -f text
litkit restore <formatted.md>
```

示例句柄须替换为真实库记录。按键导出加 `--strict` 防止漏项。跨项目使用 `--full` 元数据，先核对同键冲突。BibTeX 和 RIS 仅写原摘要，省略的概述和来源不明摘要见 `omittedAbstracts`。需要逐处引用信息时加 `--clusters`，已有文末列表用 `--keep-references` 保留并人工核对编号。`--preview` 会额外生成校对稿。正式稿默认输出 Markdown、BibTeX、RIS 和还原映射，Word 需要 Pandoc，检查返回的 `files` 确认产物。`--strict` 遇损坏或未解析的引用时不写成稿，按 `unresolvedDetails` 的行列修正。核对 `warnings` 中提示的题名匹配或已有文献表。

手稿与文本导出先用显式 `-s`，再用项目 `citation.style`。内置 gb7714-2025、apa、ieee，可用 `litkit styles export apa` 导出自定义 CSL。还原依赖同批映射及未改动的成稿，保留原始草稿和映射。
