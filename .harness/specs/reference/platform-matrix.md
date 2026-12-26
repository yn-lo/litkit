# 平台能力矩阵 — litkit

---
last_updated: 2026-12-26
status: active
owner: litkit-core
---

按[源注册表](../../../app/internal/sources/registry.go)与适配器整理，已用未设置项目白名单的 `litkit sources` 核对注册与默认状态。此表描述客户端行为。国内实际可达性、即时额度与召回数量未经本次实网测试。

## 已注册的检索源

| 源名 | 出厂启用 | 检索范围及限制 | 年份条件 | 默认要求摘要 |
|---|:---:|---|---|---|
| pubmed | 是 | 普通词走题名、摘要与关键词。原生语法或 full 提交原查询，ESearch 后用 EFetch 取详情 | 出版日期 | 源端加 hasabstract |
| openalex | 是 | tiab 用 title_and_abstract.search，含逗号或 full 用 search | 出版年份或起始日期 | 源端加 has_abstract |
| semantic_scholar | 是 | Graph 关键词查询，两档相同。带 key 遇 403 尝试匿名一次，最终 403 记录为失败 | 年份区间 | 取回后过滤 |
| crossref | 是 | 题录检索，两档相同，兼作 DOI、题名反查与中文补充 | 出版日期 | 源端加 has-abstract |
| doaj | 是 | OA 期刊文章查询，两档相同，可作中文补充 | bibjson.year | 取回后过滤 |
| arxiv | 是 | 预印本。tiab 用 ti、abs，full 用 all | 提交日期 | 取回后过滤 |
| biorxiv | 否 | 医学与生命科学预印本，取近期批次首页后在本地匹配题名或摘要，默认窗口 100 | 取回后过滤 | 取回后过滤 |
| medrxiv | 否 | 同上，仅查近期批次，不能说明历史文献有无命中 | 取回后过滤 | 取回后过滤 |

- 八个适配器均声明 `hasAbstract=true`，个别记录仍可能缺摘要。默认合并后复查摘要。限定年份时按返回的著录年份再过滤，未知年排除。源端已过滤或窗口外的条目不计入 `filteredNoAbstract`。
- `enabled` 表示当前项目未传 `-s` 时的选择，考虑白名单与排除列表。`-s` 覆盖两者。关闭专用医学预印本源后，arXiv 与聚合源仍可能返回预印本。按记录核对类型和关联的 `publishedDoi`，上游可能未标明版本。
- `--mode full` 只改变部分请求的查询字段，`--full` 改变输出详细程度。只有 `fetch` 尝试获取全文。
- 检索支持 PubMed、Semantic Scholar、OpenAlex 的可选 key。[OpenAlex 官方说明](https://help.openalex.org/api/authentication/)区分匿名基础查询和需 key 的能力。`LITKIT_OPENALEX_API_KEY` 用于检索和 DOI 摘要补全。`LITKIT_CONTACT_EMAIL` 仅供 PubMed、Crossref 和 OpenAlex 联系。

## 反查与全文获取

| 任务 | 当前路径 |
|---|---|
| DOI、题名 | Crossref，缺摘要时按 DOI 尝试 OpenAlex。题名只比较返回的候选 |
| PMID、arXiv ID | 分别用 NCBI EFetch、arXiv Atom，匹配返回标识符 |
| 撤稿状态 | 核验按 DOI 查询 Crossref 更新记录，核对 `checked`、`unknown`、`skipped` |
| 显式获取全文 | 库内文献按 DOI 尝试 Unpaywall OA，需邮箱。备用镜像默认关闭 |

## 尚未注册

Europe PMC 预印本索引是查新候选，须先验证能补回近期窗口外的目标研究。Zenodo、IEEE、ACM 按实际需求评估。其他排除项见 [PRD 第 4.1 节](../requirements/PRD.md)。新增或变更适配器时同时核对本表、命令帮助、接口和技能，实网记录单列日期、网络、查询条件、结果及限制。
