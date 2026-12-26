package model

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// Author 论文作者。
type Author struct {
	Given  string `json:"given,omitempty"`
	Family string `json:"family,omitempty"`
}

// DocType 文献类型标识（GB/T 7714-2025 新文献类型，C3）。
const (
	DocTypeArticle        = "article"
	DocTypeJournalArticle = "journal-article"
	DocTypePreprint       = "preprint"
	DocTypeDataset        = "dataset"
	DocTypeBook           = "book"
	DocTypeMonograph      = "monograph"
	DocTypeConference     = "conference"
	DocTypeProceedings    = "proceedings"
	DocTypeReport         = "report"
	DocTypeThesis         = "thesis"
	DocTypePatent         = "patent"
	DocTypeSoftware       = "software"
	DocTypeWebpage        = "webpage"
)

// Paper 论文元数据，摘要工作流的核心载体。
//
// 可选字段用零值（空串 / 0）表示"不可用"，JSON 输出中空串等价于 null 语义。
// Abstract 空串 = 无摘要（检索默认过滤，A6 假设）。
type Paper struct {
	AbstractSource string   `json:"abstractSource,omitempty"` // 来源平台，或手动录入的 original/manual/ai
	AuthorsSource  string   `json:"authorsSource,omitempty"`
	YearSource     string   `json:"yearSource,omitempty"`
	PublishedDOI   string   `json:"publishedDoi,omitempty"` // 上游明确关联的正式发表版本
	ID             string   `json:"id"`                     // 内部稳定唯一 id（hash，ComputeID 生成）
	CiteKey        string   `json:"citeKey,omitempty"`      // 3 字母引用标识，入库时分配（FR-LIB-06）
	Title          string   `json:"title"`
	Authors        []Author `json:"authors"`
	Abstract       string   `json:"abstract"` // 检索默认要求；空串 = 无摘要
	Year           int      `json:"year"`     // 0 表示未知
	Venue          string   `json:"venue"`
	DOI            string   `json:"doi"`
	PMID           string   `json:"pmid"`
	ArXivID        string   `json:"arxivId"`
	URL            string   `json:"url"`
	PdfURL         string   `json:"pdfUrl,omitempty"`      // 全文可用的 PDF 直链（fetch 时写入，FR-FETCH-02）
	Source         string   `json:"source"`                // 来源平台标识
	DocType        string   `json:"docType"`               // 文献类型：article/preprint/dataset/...（GB/T 7714-2025）
	Volume         string   `json:"volume,omitempty"`      // 卷（GB/T 7714 卷）
	Number         string   `json:"number,omitempty"`      // 期（GB/T 7714 期）
	Pages          string   `json:"pages,omitempty"`       // 页码（如 "123-135" 或 "e1234"）
	Citations      int      `json:"citations"`             // 源提供时
	Publisher      string   `json:"publisher,omitempty"`   // 出版社（书籍 [M] 用）
	City           string   `json:"city,omitempty"`        // 出版地（书籍 [M] 用）
	Institution    string   `json:"institution,omitempty"` // 学位授予机构（学位论文 [D] 用）
	AccessDate     string   `json:"accessDate,omitempty"`  // 网页访问日期（网页用）
	Language       string   `json:"language,omitempty"`    // 文献语言（zh-CN/en），CSL 双语样式用
}

// SetFieldSources 在跨源合并前记录非空字段的实际来源，不推断历史记录。
func (p *Paper) SetFieldSources() {
	if p.HasAbstract() && p.AbstractSource == "" {
		p.AbstractSource = p.Source
	}
	if len(p.Authors) > 0 && p.AuthorsSource == "" {
		p.AuthorsSource = p.Source
	}
	if p.Year > 0 && p.YearSource == "" {
		p.YearSource = p.Source
	}
}

// ComputeID 按可用标识符优先级生成稳定内部 ID（sha256 前缀）。
//
// 优先级：DOI > PMID > ArXivID > Title。同源同标识符必然命中同 ID，
// 是缓存键与跨源去重的稳定性基础。
func (p Paper) ComputeID() string {
	var seed string
	switch {
	case p.DOI != "":
		seed = "doi:" + NormalizeDOI(p.DOI)
	case p.PMID != "":
		seed = "pmid:" + p.PMID
	case p.ArXivID != "":
		seed = "arxiv:" + p.ArXivID
	case p.Title != "":
		seed = "title:" + strings.ToLower(strings.TrimSpace(p.Title))
	default:
		seed = "source:" + p.Source
	}
	sum := sha256.Sum256([]byte(seed))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// HasAbstract 报告该论文是否携带摘要（空串视为无摘要）。
func (p Paper) HasAbstract() bool { return strings.TrimSpace(p.Abstract) != "" }

// PaperRef 手稿引用标记（FR-LIB-07）。
// 记录"哪句话引用哪篇文献"——verify 流程全量扫描手稿落此表，
// LLM 评分另以完整句子和摘要生成缓存输入指纹。
type PaperRef struct {
	CiteKey      string `json:"citeKey"`      // 被引论文 cite_key
	SentenceHash string `json:"sentenceHash"` // 引用句 sha256 前缀指纹
	Manuscript   string `json:"manuscript"`   // 手稿文件名（相对 WORK_DIR）
	Sentence     string `json:"sentence"`     // 引用句原文，评分输入
}

// CitationScore LLM 引用相关性评分结果（FR-LINT-08）。
// 主键天然适配"增量缓存"：sentence_hash 为完整句子和摘要的输入指纹→输入变更自动不命中；
// prompt_version 变了（Prompt 升级）→ 自动不命中；model_id 变了 → 自动不命中。
type CitationScore struct {
	CiteKey       string  `json:"citeKey"`
	SentenceHash  string  `json:"sentenceHash"`
	ModelID       string  `json:"modelId"`
	PromptVersion string  `json:"promptVersion"`
	Score         float64 `json:"score"`     // 0.0 ~ 1.0
	Rationale     string  `json:"rationale"` // LLM 评分理由
}

// NormalizeDOI 统一裸 DOI、解析器 URL 和 doi: 前缀。
func NormalizeDOI(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	for _, prefix := range []string{"https://doi.org/", "http://doi.org/", "https://dx.doi.org/", "http://dx.doi.org/", "doi:"} {
		if strings.HasPrefix(s, prefix) {
			return strings.TrimSpace(strings.TrimPrefix(s, prefix))
		}
	}
	return s
}

// NormalizeIdentifiers 清理各入口的文献标识符。
func (p *Paper) NormalizeIdentifiers() {
	p.DOI = NormalizeDOI(p.DOI)
	p.PublishedDOI = NormalizeDOI(p.PublishedDOI)
	p.PMID = strings.TrimSpace(p.PMID)
	p.ArXivID = strings.TrimSpace(p.ArXivID)
}

// CompareIdentifiers 比较已规范化的强标识符。两者同时为真时必须报告冲突。
func (p Paper) CompareIdentifiers(other Paper) (shared, conflict bool) {
	for _, pair := range [][2]string{{p.DOI, other.DOI}, {p.PMID, other.PMID}, {p.ArXivID, other.ArXivID}} {
		if pair[0] == "" || pair[1] == "" {
			continue
		}
		if pair[0] == pair[1] {
			shared = true
		} else {
			conflict = true
		}
	}
	return shared, conflict
}

// AuthorSignature 仅用于缺少共同标识符时的题名回退。
func (p Paper) AuthorSignature() string {
	return strings.ToLower(strings.Join(strings.Fields(p.FirstAuthor()), ""))
}

// CompatibleAuthor 允许为缺失的作者信息补录首位作者。
func (p Paper) CompatibleAuthor(other Paper) bool {
	a, b := p.AuthorSignature(), other.AuthorSignature()
	return a == "" || b == "" || a == b
}

// ConflictingMetadata 避免同一标识符下题名和作者同时变化时静默覆盖。
func (p Paper) ConflictingMetadata(other Paper, sameTitle bool) bool {
	return p.VersionConflict(other) || !sameTitle && p.Title != "" && other.Title != "" && !p.CompatibleAuthor(other)
}

// HasOriginalAbstract 只将明确声明的原文和已接入学术源提供的摘要用于原文交换。
func (p Paper) HasOriginalAbstract() bool {
	switch strings.ToLower(strings.TrimSpace(p.AbstractSource)) {
	case "original", "pubmed", "crossref", "openalex", "semantic_scholar", "doaj", "arxiv", "medrxiv", "biorxiv":
		return p.HasAbstract()
	}
	return false
}

// PreserveAbstract 防止人工概述或 AI 摘要覆盖已知原文，或将已有非 AI 摘要降级为 AI 摘要。
func (p Paper) PreserveAbstract(incoming Paper) bool {
	return p.HasAbstract() && incoming.HasAbstract() && !incoming.HasOriginalAbstract() &&
		(p.HasOriginalAbstract() || (!strings.EqualFold(p.AbstractSource, "ai") && strings.EqualFold(incoming.AbstractSource, "ai")))
}

// workType 统一各源对同类作品的常用名称，保留明确不同的作品类型。
func (p Paper) workType() string {
	switch kind := strings.ToLower(strings.TrimSpace(p.DocType)); kind {
	case DocTypeJournalArticle, "review", "editorial", "letter", "proceedings-article":
		return DocTypeArticle
	case DocTypeMonograph:
		return DocTypeBook
	case "dissertation":
		return DocTypeThesis
	case "other", "unknown":
		return ""
	default:
		return kind
	}
}

// VersionConflict 检查版本差异，包括旧库把关联的期刊 DOI 当主标识的预印本。
func (p Paper) VersionConflict(other Paper) bool {
	preprint := func(a Paper) bool {
		return strings.EqualFold(a.DocType, DocTypePreprint) || a.ArXivID != "" || a.PublishedDOI != "" || a.Source == "arxiv"
	}
	if preprint(p) != preprint(other) {
		return true
	}
	if a, b := p.workType(), other.workType(); a != "" && b != "" && a != b {
		return true
	}
	if p.PublishedDOI != "" && other.PublishedDOI != "" && NormalizeDOI(p.PublishedDOI) != NormalizeDOI(other.PublishedDOI) {
		return true
	}
	if p.DOI != "" && p.DOI == other.PublishedDOI || other.DOI != "" && other.DOI == p.PublishedDOI {
		return true
	}
	a, b := p.arxivVersion(), other.arxivVersion()
	return a != "" && b != "" && a != b
}

func (p Paper) arxivVersion() string {
	if p.ArXivID == "" {
		return ""
	}
	path, _, _ := strings.Cut(p.URL, "?")
	path, _, _ = strings.Cut(path, "#")
	_, v, ok := strings.Cut(path, "/"+p.ArXivID+"v")
	if !ok {
		return ""
	}
	return strings.TrimSuffix(v, ".pdf")
}

// CorroboratesTitle 用于题名相同、没有共同强标识符的候选。题名哈希本身不能证明身份。
func (p Paper) CorroboratesTitle(other Paper) bool {
	if p.VersionConflict(other) || !p.CompatibleAuthor(other) || (p.Year != 0 && other.Year != 0 && p.Year != other.Year) {
		return false
	}
	normalize := func(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }
	for _, pair := range [][2]string{{p.Venue, other.Venue}, {p.Volume, other.Volume}, {p.Number, other.Number}, {p.Pages, other.Pages}} {
		if pair[0] != "" && pair[1] != "" && normalize(pair[0]) != normalize(pair[1]) {
			return false
		}
	}
	if p.HasAbstract() && other.HasAbstract() {
		return normalize(p.Abstract) == normalize(other.Abstract)
	}
	return p.AuthorSignature() != "" && other.AuthorSignature() != "" && p.Year > 0 && p.Year == other.Year && normalize(p.Venue) != "" && normalize(p.Venue) == normalize(other.Venue)
}
