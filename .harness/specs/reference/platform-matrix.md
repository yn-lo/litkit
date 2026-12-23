# 平台能力矩阵 — litkit（国内可达性视角）

---
last_updated: 2026-11-18
status: active
owner: litkit-core
---

> 检索：支持 / 可选；摘要：可用 / 无 / 部分
> 检索源摘要门槛：无摘要能力的源不纳入默认检索（FR-SRC-19）。
> 与 `litkit sources` 输出保持一致；M2 验收要求与实测一致。

## 已注册检索源

| 平台 | 检索 | 摘要 | 说明 |
|---|:---:|:---:|---|
| arXiv | 支持 | 可用 | 偶发慢；Atom Feed；限速 1 req/3s |
| PubMed | 支持 | 可用 | NCBI EUtils XML；无 key 3 req/s |
| bioRxiv / medRxiv | 支持 | 可用 | REST JSON，默认关闭，须 -s 指定 |
| Semantic Scholar | 支持 | 可用 | 403 自动降级；建议可选 key 提档 |
| OpenAlex | 支持 | 可用 | 覆盖 CORE / OpenAIRE 等聚合数据 |
| Crossref | 支持 | 部分 | 中文关键词可命中注册 DOI 的中文学报/期刊（FR-SRC-20）；免 key |
| DOAJ | 支持 | 可用 | 中文 OA 期刊，多数带中文摘要（FR-SRC-21）；免费公共 API |

## 反查源（非检索，供引用回填）

| 平台 | 用途 |
|---|---|
| CrossRef | DOI / title 元数据反查（FR-REF-02）；另作检索源见上表（FR-SRC-20） |
| PubMed | PMID 元数据反查（eutils efetch，FR-REF-02） |
| arXiv | arXiv ID 元数据反查（Atom API，FR-REF-02） |

## 二期（可选激活）

| 平台 | 检索 | 摘要 | 说明 |
|---|:---:|:---:|---|
| Zenodo | 支持 | 可用 | 机构仓储 |
| IEEE / ACM | key | 部分 | 需订阅 key；检索时剔除无摘要论文 |

## 不作为检索源（不实现）

| 平台 | 说明 |
|---|---|
| CORE / OpenAIRE | 数据被 OpenAlex 完整索引，适配收益低；DOAJ 单列（FR-SRC-21） |
| Unpaywall | 非检索源；仅用于 `litkit fetch` 的 OA PDF 解析（FR-FETCH-02） |
| Europe PMC / PMC | 与 PubMed 数据重合 |
| HAL | 小众机构仓储，与 Zenodo 重合 |
| BASE | 需机构 IP，协议老旧 |
| SSRN / CiteSeerX | 端点不稳定 |
| dblp | 无摘要，当前未注册 |
| Google Scholar | 国内不可达，需代理 |
| Sci-Hub | 法律风险；非检索源，仅在显式配置后作全文获取兜底（FR-FETCH-03） |

## 规则

- 新源接入必须更新本矩阵（检索/摘要/说明三列）
- 矩阵声明与实现不一致 = 文档腐化，违反 NFR-MAINT-04
