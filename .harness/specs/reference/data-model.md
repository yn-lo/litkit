# 数据模型参考 — litkit

---
last_updated: 2026-10-09
status: active
owner: litkit-core
---

> Paper / PaperSummary / SearchResult / PaperSource 的 Go 类型定义与去重/入库键约定。
> 与接口契约（JSON 形态）见 [`api.md`](api.md)；分层归属见 [`../architecture/boundaries.md`](../architecture/boundaries.md)。
>
> **AI-first 设计**（FR-IFACE-02）：search/lib 默认输出 PaperSummary（8 字段），
> 完整 Paper 落 SQLite 由 citeKey 按需取回；`--full` 输出完整 Paper 供调试。

## 1. Paper（核心载体，最底层）

```go
package model

// Author 作者
type Author struct {
    Given  string `json:"given,omitempty"`
    Family string `json:"family,omitempty"`
}

// Paper 论文元数据（摘要工作流核心载体）
type Paper struct {
    ID        string   `json:"id"`        // 内部稳定唯一 id（hash）
    CiteKey   string   `json:"citeKey,omitempty"` // 3 字母引用标识，入库时分配（FR-LIB-06）
    Title     string   `json:"title"`
    Authors   []Author `json:"authors"`
    Abstract  string   `json:"abstract"`  // 空串表示无摘要，检索默认过滤
    AbstractSource string `json:"abstractSource,omitempty"` // 上游源名或 original/manual/ai
    AuthorsSource string `json:"authorsSource,omitempty"`
    YearSource string `json:"yearSource,omitempty"`
    PublishedDOI string `json:"publishedDoi,omitempty"` // 预印本关联的正式版 DOI
    Year      int      `json:"year"`      // 0 表示未知
    Venue     string   `json:"venue"`
    DOI       string   `json:"doi"`
    PMID      string   `json:"pmid"`
    ArXivID   string   `json:"arxivId"`
    URL       string   `json:"url"`
    Source    string   `json:"source"`    // 来源平台标识
    DocType   string   `json:"docType"`   // 文献类型：article/preprint/dataset/...（GB/T 7714—2025）
    Citations int      `json:"citations"` // 源提供时
}
```

> 约定：可选字段用零值（空串 / 0）表示"不可用"，JSON 输出中空串等价于 null 语义。

## 1b. PaperSummary（AI agent 默认输出，FR-IFACE-02）

```go
// PaperSummary 面向 AI agent 的精简论文视图。
// citeKey 是 AI 与本地文献库之间唯一的握手协议——AI 写 [cite:Kxq] 占位符，
// manuscript 流水线（M3）按 citeKey 从库中取完整 Paper 做引用格式化。
type PaperSummary struct {
    CiteKey     string `json:"citeKey"`              // 引用句柄（写 [@Kxq]）
    Title       string `json:"title"`                // 相关性判断主信号
    FirstAuthor string `json:"firstAuthor"`          // "Family Given" 格式；空串表示未知
    Year        int    `json:"year"`                 // 相关性 + 默认排序依据；0 表示未知
    Venue       string `json:"venue,omitempty"`      // 期刊/会议名（区分顶刊与机构仓储）
    DocType     string `json:"docType,omitempty"`    // article/preprint/...（区分同行评审与预印本）
    Citations   int    `json:"citations,omitempty"`  // 源提供的被引数（证据分量参考）
    Abstract    string `json:"abstract,omitempty"`   // 相关性判断次信号
}
```

字段选择依据：仅保留"判断是否引用 + 写占位符"所需的最小集；venue/docType/citations
是短字段（各几 token）但承担选文信号，比读完整摘要更省上下文。
完整元数据（DOI/PMID/ArXivID/URL/全部作者）落 SQLite，
由 `lib get <citeKey>` 或 `--full` 取回。

## 2. SearchResult / SourceError

```go
// SearchResult 跨源检索结果
type SearchResult struct {
    Total              int                `json:"total"`
    SourceResults      map[string][]Paper `json:"sourceResults"`  // 过滤前命中（每源）
    FilteredNoAbstract int                `json:"filteredNoAbstract,omitempty"` // 因无摘要被剔除数
    Errors             []SourceError      `json:"errors"`
    Papers             []Paper            `json:"papers"` // 去重合并 + 过滤后
}

// SourceError 单源失败记录
type SourceError struct {
    Source string `json:"source"`
    Error  string `json:"error"`
}
```

## 3. 去重键优先级

```
核对 DOI、PMID、arXiv ID 与版本。无共同标识时，归一化题名只用于找候选。
先排除作者、年份、载体、卷期页等冲突，再核对摘要或作者与出版信息。
```

## 4. 入库键与引用标识（internal/storage）

文献库以 SQLite 存储（`WORK_DIR/.litkit/litkit.db`），schema 由 `schema/schema.sql` 统一管理。

```
dedup_key（入库唯一键，FR-LIB-01）：
    DOI（规范化）> PMID > arXiv ID > 本库唯一的 citeKey
cite_key（引用标识，FR-LIB-06）：
    3 至 5 位英文字母，忽略大小写。删除时自动登记到 retired_cite_keys，分配新键时排除。
pdf_stamp（下载凭证，FR-FETCH-04）
    项目库路径、citeKey、DOI、文件路径及下载字节生成的 SHA-256。历史空值不授权使用或删除文件。
```

`paper_refs` 表记录引用标记（FR-LIB-07）：`(cite_key, sentence_hash, manuscript)` 唯一，
同句重复引用幂等；`sentence_hash` 为引用句的 sha256 前缀指纹，行号由核验时的文稿位置计算。

```go
// PaperRef 手稿引用标记
type PaperRef struct {
    CiteKey      string `json:"citeKey"`      // 被引论文 cite_key
    SentenceHash string `json:"sentenceHash"` // 引用句 sha256 前缀指纹
    Manuscript   string `json:"manuscript"`   // 手稿文件名（相对 WORK_DIR）
    Sentence     string `json:"sentence"`     // 引用句原文，评分输入
    Line         int    `json:"line"`         // 在原文中的行号（1 起）
}
```

`citation_scores` 表记录引用评分缓存（FR-LINT-08）：主键 `(cite_key, sentence_hash, model_id, prompt_version)`，
缓存中的 sentence_hash 为完整引用句与摘要共同生成的 SHA-256 输入指纹（与 paper_refs 的句子前缀指纹用途不同）；句子或摘要变化自动不命中，prompt 升级亦失效，不做 TTL。

```go
// CitationScore 引用评分缓存行
type CitationScore struct {
    CiteKey       string  `json:"citeKey"`       // 被引论文 cite_key
    SentenceHash  string  `json:"sentenceHash"`  // 引用句与摘要的缓存输入指纹
    ModelID       string  `json:"modelId"`       // 评分模型标识
    PromptVersion string  `json:"promptVersion"` // 提示词版本（改 prompt 失效）
    Score         float64 `json:"score"`         // 相关性评分 [0, 1]
    Rationale     string  `json:"rationale"`     // 评分理由（可选）
    ScoredAt      string  `json:"scoredAt"`      // 评分时间
}
```

## 5. PaperSource 接口

```go
// PaperSource 学术源统一抽象
type PaperSource interface {
    // Name 源标识（如 "arxiv"、"crossref"）
    Name() string
    // Search 检索（ctx 控制超时与取消）
    Search(ctx context.Context, query string, opts SearchOptions) ([]model.Paper, error)
    // HasAbstract 该源是否提供摘要
    HasAbstract() bool
}

// SearchOptions 检索参数（远程检索仅 keyword 模式）
type SearchOptions struct {
    MaxResults int
    Year       int // 0 表示不过滤
}
```

## 6. 规则

- `internal/model` 不 import 任何上层包（C6 数据模型纯净，由 [`../../constraints/arch/`](../../constraints/arch/) 强制）
- 新增字段必须同步更新 [`api.md`](api.md) 的 JSON 示例与 `litkit sources` 输出
- 文献类型 `DocType` 取值参考 GB/T 7714—2025（article / preprint / dataset / book / chapter / ...）
