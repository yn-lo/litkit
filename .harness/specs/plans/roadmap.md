# 开发计划 — litkit

---
last_updated: 2026-12-26
status: active
owner: litkit-core
---

## 下一轮交付顺序

以[需求审查](review-2026-12-26.md)的反例先写失败测试，再改实现。发布条件见 [PRD 第 9 节](../requirements/PRD.md)。以下按依赖和潜在损失排序，历史里程碑的“完成”只表示功能已落地。

| 顺序 | 交付目标 | 退出条件 |
|---|---|---|
| 1 | 保护原稿、项目文件和凭据 | 报告第 1 至 3 项通过。修稿不改定量含义或引文归属，不删除来源不明的 PDF，错误输出无敏感值 |
| 2 | 保护文献身份、原文和版本 | 第 4 至 6、10 至 11 项通过。同题异文、预印本、稀疏记录与跨项目短键在查询、入库、排版和交换时不串用 |
| 3 | 让失败与漏检可见 | 第 7 至 9 项通过。检索失败不报空，引用损坏不写严格成稿，零规则执行不通过，参数错误返回正确退出码。单章检查与整稿核验范围明确 |
| 4 | 改善查证与交接 | 逐源记录检索范围，补本地标识符查询、标书文末核查和模型复核提示。用代表性样例验证再考虑新通道、中文索引或评分校准 |

## M1 项目骨架

**范围**：工程初始化、类型与工具链、CLI 框架、配置、数据模型。

| 任务 | 对应 FR |
|---|---|
| Go ≥ 1.26 工程初始化（go.mod / golangci-lint / go test / goreleaser） | NFR-MAINT-01 |
| CLI 框架（cobra 子命令骨架，`--help` 自描述） | FR-IFACE-01 |
| config 模块（.env 发现、密钥读取、LITKIT_ 前缀） | FR-CONFIG-01/02/03 |
| models：Paper / Author / SearchResult | C6 数据模型纯净 |
| utils：网络（超时/重试）、日志、文本工具 | NFR-PERF-03 |

**产出**：可运行 `litkit --help`；CI 门禁（gofmt/golangci-lint/go vet/go test/coverage）就绪。

**验收**以 `litkit --help` 查看命令，`litkit sources` 与实际注册表一致。

## M2 检索与本地文献库

**范围**：PaperSource 抽象、首批源适配、跨源检索与去重、结果入库（SQLite 文献库）。

| 任务 | 对应 FR |
|---|---|
| internal/sources/source.go：PaperSource 接口 + 降级公共逻辑 | FR-SRC-01 |
| internal/util/ratelimit：每源令牌桶（x/time/rate）+ 429/503 指数退避重试 | NFR-PERF-04、NFR-REL-01/04 |
| internal/sources/registry.go：源注册表 | FR-SRC-18 |
| 源适配：arXiv、PubMed、OpenAlex | FR-SRC-02/03/06 |
| 源适配 bioRxiv、medRxiv 近期批次，Semantic Scholar、Crossref、DOAJ | FR-SRC-04/05/20/21 |
| core/search 并发检索、单源失败隔离、文献身份核对、无摘要过滤 | FR-SEARCH-01/02/03/06 |
| internal/storage：SQLite 文献库（schema/*.sql、dedup upsert、cite_key、paper_refs） | FR-LIB-01/02/03/06/07 |
| core/search 入库回填 cite_key；`litkit search` / `litkit lib` / `litkit sources` | FR-LIB-01/06、FR-SEARCH-03/04 |

**产出**：`litkit search "关键词"` 返回跨源去重结果并自动入库；`litkit lib list` 可查看引用标识。

**验收**按[平台矩阵](../reference/platform-matrix.md)逐源核对。离线验证失败隔离、限速间隔、重试预算和已知文献召回。触网抽查单独记录网络条件与实际结果。

## M3 元数据与引用（已完成）

**范围**：占位符解析、元数据反查、引用渲染、手稿流水线。

| 任务 | 对应 FR |
|---|---|
| core/metadata：doi/pmid/arxiv/title → Paper | FR-REF-01/02 |
| 引用渲染：CSL 引擎（citeproc-js/goja；内置 GB/T 7714—2025 / APA / IEEE + 用户 .csl） | FR-REF-03/04/07 |
| BibTeX / RIS 生成 | FR-REF-05/06 |
| core/manuscript：`[@citeKey]` 占位符解析、citation_map、unresolved | FR-REF-08/09 |
| Pandoc docx 可选转换与降级 | FR-REF-11 |
| `litkit metadata` / `litkit manuscript` / `litkit export` | FR-REF-10 |
| core/library：SQLite 入库（含摘要）、增删查 | FR-LIB-01/02/03 |

**产出**：`litkit manuscript draft.md --lang zh` 产出 formatted.md + refs.bib + refs.ris。

**验收**：GB/T 7714 中英文混排样例通过；未解析占位符出现在 unresolved。

## M4 撰写约束（lint / harness）

**范围**：.litkit 模板、事前指导（AGENTS.md 导航和项目规范）、verify 命令。

| 任务 | 对应 FR |
|---|---|
| internal/lint：ManuscriptSpec 解析/校验、`.litkit/` 生成、写作要求与偏好（spec YAML 字段） | FR-LINT-01/07/10 |
| templates/：manuscript-spec.yaml（含写作要求与偏好）、verifier_models.json、AGENTS.md（使用地图）、skills/（litkit / academic-style / manuscript-format / citation-audit / observational-study） | FR-LINT-01/06/10 |
| `litkit init`：--type review/empirical/qualitative/book/proposal（preset 阈值）、--lang zh/en、--journal NAME（目标期刊）、--force | FR-LINT-01/09 |
| 中文规则与措辞复核提示 | FR-LINT-02/04 |
| 英文规则与人工语法复核边界 | FR-LINT-03/04 |
| `litkit verify` 按语言、类型和模式过滤规则，报告实际检查范围与 exitHint | FR-LINT-05、FR-IFACE-03 |

> 已落地（M4 一期前段）：internal/lint 服务层 + `.litkit/` 基础设施 + skills 分发 + init 全参数。
> 已落地（M4 一期后段）：verify 规则函数注册表（A/S/M 分类执行，规则单套按 langs x types 过滤）；
> 纯函数 lint.Run() 无 IO，CLI 薄壳；模式递增 chapter→draft→final；Markdown 分段排除代码块/参考文献/表格。
>
> 用 `litkit rules` 查询规则，人工检查项见 `verify` 的 `manualChecklist`。
> `manuscript-spec.yaml` 顶部保留十条写作规定，字段定义生效配置。`AGENTS.md` 仅作导航。
> `litkit init --refresh --dry-run` 预览模板更新，去掉 `--dry-run` 执行刷新。

**产出**：`litkit init` 在宿主项目生成 `.litkit/` + `.agents/skills/`（事前指导）；`litkit verify` 输出三要素 issues（事后兜底）。

**验收**：zh/en 模式各自违规样例全部被检出；违规项含 rule_id/problem/suggestion；改 spec yaml 阈值后立即生效（无同步步骤）。

## M6 发布（已完成）

**范围**：打包、CI 门禁完善、文档与示例。

| 任务 | 对应 FR |
|---|---|
| 打包发布（goreleaser 跨平台单一二进制） | — |
| CI：gofmt / golangci-lint / go vet / go test / coverage | NFR-MAINT-02/03 |
| 文档核对（断链检查）、.env.example | FR-CONFIG-03 |
| 示例与快速开始完善 | — |
| 开源发布（Apache-2.0、README/CONTRIBUTING） | C11 |

> 已落地：app/.goreleaser.yml（linux/darwin/windows × amd64/arm64，版本经 ldflags 注入
> internal/buildinfo，snapshot 构建验证通过）；CI 部署 .github/workflows/ci.yml（替换
> registration/link 两个占位为 .harness/constraints/sync 检查器，docs job 补 setup-go）；
> sync 检查器（CLI/api.md 清单一致 + AGENTS.md/.harness 断链检查，已并入本地 gate 第 7 项），
> README / LICENSE（Apache-2.0）/ CONTRIBUTING。

**产出**：可安装、CI 全绿、文档一致。

**验收**：`goreleaser build --snapshot` 产出 6 平台二进制且版本注入正确；sync 检查器全绿。

## M7 本地库中文检索与二期源（二期）

**范围**按中文样本漏检和库规模实测决定是否启用 FTS5。Zenodo、IEEE/ACM 仅为候选。优先解决现有 DOI、PMID、arXiv ID 的本地查询。

| 任务 | 对应 FR |
|---|---|
| 本地库 FTS5 中文分词（trigram） | FR-LIB-04 |
| 二期源适配：Zenodo、IEEE/ACM | FR-SRC-07/08 |

**产出**：`litkit lib search` 中文词法命中。

**验收**：中文文献按关键词/标题/作者命中（FR-LIB-04）；本地库万级规模检索 < 1s。

## M8 LLM 引用相关性评分（三期，一期 core 已落地）

**范围**：FR-LINT-08 落地——LLM 对文稿中引用文献的句子与该文献内容的相关性评分。

| 任务 | 对应 FR | 状态 |
|---|---|---|
| 评分服务抽象：Scorer 接口 + ScorerEngine（多模型扇出 + 增量缓存 + 优雅降级） | FR-LINT-08 | ✅ 已完成 |
| 文稿引用句抽取（ExtractCiteSentences，锚点前后找句末标点，支持中/英/全角句点） | FR-LINT-08 | ✅ 已完成 |
| Layer 0 数字集合规则（CheckNumericConsistency，免费确定性检查） | FR-LINT-08 | ✅ 已完成 |
| citation_scores 表（SQLite 缓存，主键自然失效） | FR-LINT-08 | ✅ 已完成 |
| paper_refs 表 + store 接口（引用标记全量扫描入库，按手稿维度 rebuild） | FR-LIB-07 | ✅ 已完成 |
| `litkit verify --report citation-refs` 输出引用评分报告 | FR-LINT-04/05 | ✅ 已完成 |
| 配置项落地：verifier_models.json（模型清单/阈值/提示词版本，不含 API key） | FR-LINT-07 | ✅ 已完成 |
| 多模型组合 POC：开源模型（本地推理）vs API 模型选型与阈值标定 | FR-LINT-08 | ⏳ 待做 |
| 人工标注集阈值校准 | FR-LINT-08 | ⏳ 待做 |

**产出**：`litkit verify --report citation-refs` 输出引用句-文献相关性评分与建议。

**验收**按人工标注分开报告误报、漏报、分歧与未出分。相同输入命中缓存，句子、摘要、模型或提示版本变化后重评。得分不能替代原文核对。

## 历史里程碑对应关系

| 里程碑 | PRD 覆盖 | 依赖 | 阶段 |
|---|---|---|---|
| M1 骨架 | 接口/配置/模型 | 无 | 一期 |
| M2 检索 | FR-SRC / FR-SEARCH / FR-LIB | M1 | 一期 |
| M3 引用 | FR-REF / FR-LIB | M2 | 一期 |
| M4 lint | FR-LINT（除 08） | M1 | 一期 |
| M6 发布 | NFR | M3/M4 | 一期 |
| M7 本地库中文检索与二期源 | FR-LIB-04、FR-SRC-07/08 | M2/M3 | 二期 |
| M8 引用评分与阈值校准 | FR-LINT-08 | M4 | 评分已可选，校准待验证 |
