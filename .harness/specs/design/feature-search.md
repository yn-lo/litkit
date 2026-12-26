# 功能设计：检索与文献平台连接

---
last_updated: 2026-12-26
status: active
owner: litkit-core
---

对应 [PRD](../requirements/PRD.md) 的 FR-SRC、FR-SEARCH 与 FR-LIB。以下为目标设计，当前能力见[平台矩阵](../reference/platform-matrix.md)，未达标行为见[审查记录](../plans/review-2026-12-26.md)。

## 目标

单次调用并发跨多个免费公开学术平台检索（**英文为主、免费为主、摘要为主**），输出精简元数据 + 摘要（FR-IFACE-02），结果去重合并、年份倒序，自动入库本地文献库。新源可插拔。医学预印本通道可接入但默认不启用，仅在选题/查新等场景由用户或 AI 显式开启。

## 范围

### 包含
- `PaperSource` 接口 + 源注册表
- 当前默认组合为 PubMed（医学主力）、OpenAlex、Semantic Scholar、Crossref、DOAJ、arXiv。以无个人 key 可完成基础检索为准，按缺失的目标文献评估增减。
- 保留默认关闭的 `biorxiv`、`medrxiv` 近期批次检索。优先评估 Europe PMC 预印本索引，验证关键词、年份、摘要过滤及窗口外召回增量后再接入（FR-SRC-04）。
- 跨源并发检索、单源失败隔离、同一版本去重，异文或不同版本不混拼
- 每源令牌桶限速，429/503 有界退避。拒绝、超时和 HTTP 200 中的业务错误须可区分。
- 检索结果去重后 upsert 进本地文献库（FR-LIB-01），回填 cite_key（FR-LIB-06）；无独立缓存层
- 探索模式 `--no-store`：只检索不入库（不分配 citeKey，无需工作目录），供 AI 试检索词
- 结果默认年份倒序（FR-SEARCH-10）：最新在前，year=0 排末尾
- PaperSummary 保留五个核心字段和必要的来源、文类及正式版线索，`--full` 输出完整 Paper（FR-IFACE-02）
- skills 使用提示（FR-SRC-22）：在选题/查新/补充前沿进展场景，AI 显式 `-s <预印本源>` 开启预印本，并说明预印本未经同行评议、仅作前沿补充

### 范围限制
- 二期源（Zenodo、IEEE/ACM）本期不实现
- 移除源（CORE、OpenAIRE、HAL、BASE、SSRN/CiteSeerX、dblp）不实现；Europe PMC 仅作为医学预印本索引按 FR-SRC-04 可选接入，不作为常规全文/文献源
- 专用医学预印本源出厂默认关闭。arXiv 及聚合源仍可返回预印本，按条目标识版本与正式版关联。
- 不依赖付费数据库。凭据仅用于可选提速或额外额度。
- 无摘要源不默认参与。Crossref 与 DOAJ 允许部分记录缺摘要，Crossref 兼做元数据反查。
- 中文医学数据库（知网/万方/维普）不做；检索以英文为主，中文仅保留 Crossref/DOAJ 补充
- 远程语义重排（`search --mode semantic`）：不实现（全库均不引入 embedding，见 PRD 非目标）
- Google Scholar 不实现；Sci-Hub 不作为检索源（仅作显式 fetch 的可选兜底）
- 检索流程不做 PDF 下载与全文抽取（全文获取由 `litkit fetch` 单独提供）

## 分层设计

### internal/model（叶子层）
`Paper` 数据载体（含 Abstract/DOI/PMID/ArXivID/DocType/CiteKey），`SearchResult`、`SourceError`。

### internal/sources（适配层）
- `source.go`：`PaperSource` 接口 + 降级/限速公共逻辑（源基类）
- `registry.go`：源注册表（FR-SRC-18）
- 每源一文件：`arxiv.go`、`pubmed.go`、`crossref.go`、`openalex.go` 等

### internal/core（服务层）
`search.go`：并发检索编排、去重、结果入库（FR-LIB-01）。

### internal/storage（叶子层）
SQLite 文献库：upsert/去重/引用标记；schema 以 `.sql` 文件管理（见 feature-cache.md）。

### 入口层
`litkit search` 子命令。

## 关键规则/约束

- 所有源必须实现 `PaperSource` 接口，禁止绕过注册表（C7）
- 无摘要源需指定源名并显式选择保留无摘要记录（FR-SRC-19）
- 单源失败归入 errors，不中断整体（FR-SEARCH-01）
- 内存与 SQLite 同时核对 DOI、PMID、arXiv ID 和版本。题名、首作者只用于找候选。冲突或缺乏足够证据时不得自动拼接。保护原始摘要与作者信息（FR-SEARCH-02、FR-LIB-08）。
- 区分注册、默认启用和本次查询成功。共享额度不足时单独报告，不以源数量衡量检索成功。
- 每源限速器取合规限速保守值（arXiv ≥3s/次）；`Retry-After` 等待受本次剩余检索预算约束，不得耗尽整体超时并误报 timeout（NFR-REL-05）
- 单源最终失败归入 `errors`。全部源失败退出 1，部分失败退出 3。降级成功另作提示。正常零命中退出 0。入库失败另列（FR-SEARCH-15）。
- 检索字段、分词及布尔语法依适配器而异，避免声称各源语义相同。用 `--record` 保存脱敏的实际查询、窗口、失败、去重和过滤信息（FR-SEARCH-16）。
- 支持时下推摘要条件。不支持时在限速及预算内评估扩大候选窗口，披露截断。`filteredNoAbstract` 仅计合并后本地剔除数。
- 专用医学预印本通道由显式 `-s` 或项目白名单开启。查新需提示未经同行评议，并核对正式版本（FR-SEARCH-14、FR-SRC-22）。
- `biorxiv` / `medrxiv` 无关键词检索端点（只能拉最近批次本地过滤），作为兼容适配器保留且默认关闭；新预印本通道应支持关键词/年份/摘要过滤，避免历史召回缺失
- 无摘要默认过滤。`--keep-no-abstract` 保留展示但不存缺摘要项，`--allow-no-abstract` 允许入库，二者互斥。`--no-store` 优先。
- 默认自动入库；`--no-store` 显式关闭入库（探索模式，返回的 citeKey 为空）
- 新增源不修改核心层（FR-SRC-18）

## 验收清单

以下列出应覆盖的场景，复测时按具体版本记录结果。

- [ ] 每源单元测试：httptest mock，覆盖解析正确性与错误分支
- [ ] 每源触网测试（integration tag）：可达性 + 解析正确性
- [ ] 同文同版本复用句柄，同题异文与不同版本不互相改写。换序和重复入库验证相同约束
- [ ] 单源失败隔离测试：一个源挂掉不影响其他
- [ ] 无摘要过滤测试：无摘要论文默认不出现；`--keep-no-abstract` 时保留（FR-SEARCH-03）
- [ ] 入库测试：检索结果 upsert 进本地库并回填 cite_key；无摘要默认不入库，`--allow-no-abstract` 可放宽（FR-LIB-01/06）
- [ ] 排序测试：结果按年份倒序；year=0 排末尾（FR-SEARCH-10）
- [ ] 精简输出保留可用的版本和摘要性质线索。标题、结构化摘要分段与医学数字往返不失真
- [ ] 核对各源实际请求。区分扩展检索字段、未扩展和降级。两档均不下载全文
- [ ] 时间范围测试：`--since`/`--years` 换算；arXiv/PubMed/OpenAlex 服务端过滤、bioRxiv 本地过滤（拉取窗口 100 篇）（FR-SEARCH-13）
- [ ] 专用医学预印本源默认关闭，分别验证显式指定、白名单与排除配置。检查聚合源预印本类型及正式版关联
- [ ] skills 测试/校验：技能与 root-AGENTS 文案包含「选题时显式开启预印本源」与「预印本未经同行评议」提示（FR-SRC-22）
- [ ] 以真实空集、过滤后空集、HTTP 200 业务错误、403、429、超时、存储失败核对 JSON、记录文件与退出码
- [ ] 限速与重试测试：并发扇出不超每源上限；`Retry-After` 不耗尽整体超时（NFR-PERF-04、NFR-REL-05）
