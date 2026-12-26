// metadata.go 实现按标识符反查论文元数据（FR-REF-02），适配层职责。
//
// 反查源：
//   - doi → CrossRef /works/{doi}（摘要缺失时回落 OpenAlex 补齐）
//   - pmid → NCBI eutils efetch（XML，含摘要与卷期页）
//   - arxiv → arXiv API（Atom XML）
//   - title → CrossRef works 检索（核对候选标题，歧义视为未命中）
//
// 平台端点、请求构造、响应解析与撤稿判定全部收敛在适配层；
// 服务层 core 仅通过 MetadataFetcher 调用，新增反查源不修改核心层。
//
// 未命中（404 / 空结果）返回 (nil, nil)；网络或解析错误返回 error。
// 说明：本文件注释不构成 package doc（package doc 见各包 doc/主文件）。

package sources

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"litkit/internal/model"
	"litkit/internal/util/httpclient"
	"litkit/internal/util/textutil"
)

// MetadataFetcher 按标识符反查论文元数据。
type MetadataFetcher struct {
	client   *httpclient.Client
	Registry *Registry // CLI 反查与检索共用凭据和限速器

	CrossrefBase string // 测试可覆盖
	EutilsBase   string
	ArxivBase    string
	OpenAlexBase string // 摘要兜底（Crossref 常缺摘要）
}

// NewMetadataFetcher 创建反查器。
func NewMetadataFetcher(client *httpclient.Client) *MetadataFetcher {
	return &MetadataFetcher{
		client:       client,
		CrossrefBase: "https://api.crossref.org",
		EutilsBase:   "https://eutils.ncbi.nlm.nih.gov",
		ArxivBase:    "https://export.arxiv.org",
		OpenAlexBase: "https://api.openalex.org",
	}
}

// Fetch 按 idType（doi|pmid|arxiv|title）与 identifier 反查论文。
//
// 未命中返回 (nil, nil)；网络/解析错误返回 error；未知 idType 返回错误。
func (f *MetadataFetcher) Fetch(ctx context.Context, idType, identifier string) (paper *model.Paper, err error) {
	defer func() {
		if paper != nil {
			paper.SetFieldSources()
		}
	}()
	identifier = strings.TrimSpace(identifier)
	if identifier == "" {
		return nil, nil
	}
	switch idType {
	case "doi":
		return f.fetchDOI(ctx, model.NormalizeDOI(identifier))
	case "pmid":
		return f.fetchPMID(ctx, identifier)
	case "arxiv":
		return f.fetchArxiv(ctx, identifier)
	case "title":
		return f.fetchTitle(ctx, identifier)
	default:
		return nil, fmt.Errorf("metadata: 未知 id_type %q（可选 doi|pmid|arxiv|title）", idType)
	}
}

// get 执行 GET 请求并返回响应体。
//
// 404 视为未命中返回 (nil, nil)；其余非 200 返回 HTTP 错误。
func (f *MetadataFetcher) get(ctx context.Context, idType, u string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, fmt.Errorf("metadata %s: %w", idType, err)
	}
	req.Header.Set("User-Agent", defaultUserAgent)
	send := f.client.Do
	if f.Registry != nil {
		src, _ := f.Registry.Get(idType)
		adapter, ok := src.(interface {
			Do(context.Context, *http.Request) (*http.Response, error)
		})
		if !ok {
			return nil, fmt.Errorf("metadata: 缺少 %s 适配器", idType)
		}
		send = adapter.Do
	}
	resp, err := send(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("metadata %s: %w", idType, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("metadata %s: HTTP %d", idType, resp.StatusCode)
	}
	data, err := httpclient.ReadAllLimit(resp, maxResponseBytes)
	if err != nil {
		return nil, fmt.Errorf("metadata %s: 读取响应: %w", idType, err)
	}
	return data, nil
}

func (f *MetadataFetcher) fetchDOI(ctx context.Context, doi string) (*model.Paper, error) {
	u := f.CrossrefBase + "/works/" + url.PathEscape(doi)
	data, err := f.get(ctx, "crossref", u)
	if err != nil || data == nil {
		return nil, err
	}
	p, _, err := ParseCrossrefWork(data)
	if err != nil {
		return nil, fmt.Errorf("metadata doi: 解析 CrossRef 响应: %w", err)
	}
	if !strings.EqualFold(p.DOI, doi) {
		return nil, nil
	}
	f.fillAbstract(ctx, &p)
	return &p, nil
}

// fillAbstract 摘要兜底：Crossref 部分出版商不上传摘要，而摘要工作流（入库/引用评分）必需，
// 故 DOI 路径在摘要为空时回落 OpenAlex 查一次（按 DOI 直接取作品，无需搜索）。
// 补齐失败仍返回元数据，入库策略由调用方决定。
func (f *MetadataFetcher) fillAbstract(ctx context.Context, p *model.Paper) {
	if p == nil || p.HasAbstract() || p.DOI == "" || f.OpenAlexBase == "" {
		return
	}
	data, err := f.get(ctx, "openalex", f.OpenAlexBase+"/works/https://doi.org/"+url.PathEscape(p.DOI))
	if err != nil || data == nil {
		return
	}
	if ap, aerr := ParseOpenAlexWork(data); aerr == nil && strings.EqualFold(ap.DOI, p.DOI) && ap.HasAbstract() && ap.DocType != "" && p.DocType != "" && !p.VersionConflict(ap) {
		p.Abstract = ap.Abstract
		p.AbstractSource = "openalex"
	}
}

// RetractionInfo 撤稿判定结果。
type RetractionInfo struct {
	Retracted     bool   `json:"retracted"`
	RetractionDOI string `json:"retractionDoi,omitempty"` // 撤稿声明 DOI
	Source        string `json:"source,omitempty"`        // publisher | retraction-watch
	Label         string `json:"label,omitempty"`         // 声明类型（Retraction）
}

// retractionTypes 判定为「已撤稿」的 updated-by 类型。
// Crossref 原论文通过 updated-by 指向撤稿/撤回声明。
var retractionTypes = map[string]bool{
	"retraction":      true,
	"withdrawal":      true,
	"withdraw":        true,
	"is-retracted-by": true, // 关系型直接撤稿链接
}

// CheckRetraction 查询 DOI 是否已被撤稿（R5.7，Crossref updated-by 机制）。
//
// 未命中（404）及无法确认身份时返回错误，由调用方计入 unknown。
func (f *MetadataFetcher) CheckRetraction(ctx context.Context, doi string) (RetractionInfo, error) {
	u := f.CrossrefBase + "/works/" + url.PathEscape(doi)
	data, err := f.get(ctx, "crossref", u)
	if err != nil {
		return RetractionInfo{}, err
	}
	if data == nil {
		return RetractionInfo{}, fmt.Errorf("metadata doi: 未找到撤稿核验记录")
	}
	paper, updates, err := ParseCrossrefWork(data)
	if err != nil {
		return RetractionInfo{}, fmt.Errorf("metadata doi: 解析 CrossRef 响应: %w", err)
	}
	if !strings.EqualFold(strings.TrimSpace(paper.DOI), strings.TrimSpace(doi)) {
		return RetractionInfo{}, fmt.Errorf("metadata doi: 返回记录与待核验 DOI 不符")
	}
	// update-to 从声明指向原论文；只有反向的 updated-by 表示原论文已被更新。
	for _, up := range updates {
		if retractionTypes[strings.ToLower(up.Type)] {
			return RetractionInfo{
				Retracted:     true,
				RetractionDOI: up.DOI,
				Source:        up.Source,
				Label:         up.Label,
			}, nil
		}
	}
	return RetractionInfo{}, nil
}

func (f *MetadataFetcher) fetchTitle(ctx context.Context, title string) (*model.Paper, error) {
	q := url.Values{}
	q.Set("query.bibliographic", title)
	q.Set("rows", "5")
	u := f.CrossrefBase + "/works?" + q.Encode()
	data, err := f.get(ctx, "crossref", u)
	if err != nil || data == nil {
		return nil, err
	}
	papers, err := parseCrossrefSearch(data, nil)
	if err != nil {
		return nil, fmt.Errorf("metadata title: 解析 CrossRef 检索响应: %w", err)
	}
	// 词序或副标题不同可能对应另一篇论文，不能凭关键词重合自动引用。
	p := uniqueTitle(papers, title)
	f.fillAbstract(ctx, p)
	return p, nil
}

func uniqueTitle(papers []model.Paper, title string) *model.Paper {
	want := textutil.NormalizeTitle(title)
	var match *model.Paper
	for i := range papers {
		if want != "" && textutil.NormalizeTitle(papers[i].Title) == want {
			if match != nil {
				return nil
			}
			match = &papers[i]
		}
	}
	return match
}

// fetchPMID 按 PMID 反查：走 efetch（XML）而非 esummary——esummary 响应不含 Abstract，
// 会让反查入库的文献永远无摘要（默认不能入库，也无法参与引用评分）。
func (f *MetadataFetcher) fetchPMID(ctx context.Context, pmid string) (*model.Paper, error) {
	q := url.Values{}
	q.Set("db", sourcePubmed)
	q.Set("id", pmid)
	q.Set("rettype", "abstract")
	q.Set("retmode", "xml")
	u := f.EutilsBase + "/entrez/eutils/efetch.fcgi?" + q.Encode()
	data, err := f.get(ctx, sourcePubmed, u)
	if err != nil || data == nil {
		return nil, err
	}
	papers, err := ParsePubmedEFetch(data)
	if err != nil {
		return nil, fmt.Errorf("metadata pmid: 解析 efetch 响应: %w", err)
	}
	for i := range papers {
		if papers[i].PMID == strings.TrimSpace(pmid) {
			return &papers[i], nil
		}
	}
	return nil, nil
}

func (f *MetadataFetcher) fetchArxiv(ctx context.Context, id string) (*model.Paper, error) {
	q := url.Values{}
	q.Set("id_list", id)
	u := f.ArxivBase + "/api/query?" + q.Encode()
	data, err := f.get(ctx, "arxiv", u)
	if err != nil || data == nil {
		return nil, err
	}
	papers, err := ParseArxivAtom(data)
	if err != nil {
		return nil, fmt.Errorf("metadata arxiv: %w", err)
	}
	for i := range papers {
		requested := arxivIDWithVersion(id)
		if papers[i].ArXivID == ExtractArxivID(id) && (requested == papers[i].ArXivID || requested == arxivIDWithVersion(papers[i].URL)) {
			return &papers[i], nil
		}
	}
	return nil, nil
}
