package sources

import (
	"context"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"litkit/internal/model"
	"litkit/internal/util/httpclient"
	"litkit/internal/util/ratelimit"
)

// ArxivSource arXiv 适配器（FR-SRC-02）。
//
// 端点：https://export.arxiv.org/api/query（Atom Feed）。
// 限速：官方 1 req/3s（保守取 0.33 RPS, burst 1，NFR-PERF-04）。
type ArxivSource struct {
	BaseSource
	// BaseURL 可被测试覆盖；默认 https://export.arxiv.org/api/query
	BaseURL string
}

// NewArxivSource 创建 arXiv 适配器。
func NewArxivSource(httpClient *httpclient.Client, limiter *ratelimit.Limiter) *ArxivSource {
	return &ArxivSource{
		BaseSource: NewBaseSource("arxiv", httpClient, limiter),
		BaseURL:    "https://export.arxiv.org/api/query",
	}
}

// atomFeed arXiv Atom Feed 解析结构（仅取必要字段）。
type atomFeed struct {
	XMLName xml.Name    `xml:"feed"`
	Total   *int        `xml:"totalResults"`
	Error   *string     `xml:"error"`
	Entries []atomEntry `xml:"entry"`
}

type atomEntry struct {
	ID        string       `xml:"id"`
	Title     string       `xml:"title"`
	Summary   string       `xml:"summary"`
	Authors   []atomAuthor `xml:"author"`
	Published string       `xml:"published"`
	Links     []atomLink   `xml:"link"`
	DOI       string       `xml:"http://arxiv.org/schemas/atom doi"`
}

type atomAuthor struct {
	Name string `xml:"name"`
}

type atomLink struct {
	Href string `xml:"href,attr"`
	Rel  string `xml:"rel,attr"`
	Type string `xml:"type,attr"`
}

// Search 调用 arXiv API 并解析 Atom Feed。
func (a *ArxivSource) Search(ctx context.Context, query string, opts SearchOptions) ([]model.Paper, error) {
	u, err := a.buildURL(query, opts)
	if err != nil {
		return nil, fmt.Errorf("arxiv search: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, fmt.Errorf("arxiv search: %w", err)
	}
	req.Header.Set("User-Agent", defaultUserAgent)

	resp, err := a.Do(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("arxiv search: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("arxiv search: HTTP %d", resp.StatusCode)
	}
	data, err := httpclient.ReadAllLimit(resp, maxResponseBytes)
	if err != nil {
		return nil, fmt.Errorf("arxiv search: read body: %w", err)
	}
	papers, err := parseAtom(data, opts.Record)
	if err != nil {
		return nil, fmt.Errorf("arxiv search: %w", err)
	}
	papers = opts.FilterYears(papers)
	return papers, nil
}

// buildURL 构造 arXiv API URL。
//
// 检索等级（FR-SEARCH-12）：
//   - tiab（默认）：ti:<q> OR abs:<q>，仅题目+摘要；引号包裹支持多词短语
//   - full：all:<q>，全字段（含全文，误检率较高，作高级选项）
func (a *ArxivSource) buildURL(query string, opts SearchOptions) (string, error) {
	q := url.Values{}
	q.Set("search_query", arxivQueryWithRange(query, opts.Mode, opts.Year, opts.Since))
	q.Set("start", "0")
	q.Set("max_results", strconv.Itoa(ensureMax(opts.MaxResults, defaultMaxResults)))
	q.Set("sortBy", "relevance")
	q.Set("sortOrder", "descending")
	mode := modeTiab
	if opts.Mode == modeFull {
		mode = modeFull
	}
	opts.recordQuery(mode, q)
	return a.BaseURL + "?" + q.Encode(), nil
}

// arxivQueryWithRange 构造检索式，并把年份过滤下推到 API：
// 本地过滤发生在 max_results 截断之后，会把结果误清空。
func arxivQueryWithRange(query, mode string, year, since int) string {
	base := arxivQuery(query, mode)
	switch {
	case year > 0:
		return fmt.Sprintf("(%s) AND submittedDate:[%d01010000 TO %d12312359]", base, year, year)
	case since > 0:
		return fmt.Sprintf("(%s) AND submittedDate:[%d01010000 TO 999912312359]", base, since)
	}
	return base
}

// arxivQuery 构造不含时间范围的检索式。
//
// 检索等级（FR-SEARCH-12）：
//   - tiab（默认）：ti:<term> OR abs:<term>，逐词项 AND 组合；
//     整串当短语（ti:"a b c"）会把多词检索降为 0 命中，故默认拆词
//   - full：all:<query>，原样下发（用户可写原生字段/布尔语法）
//
// 已含引号/布尔语法的检索词不拆，原样下发。
func arxivQuery(query, mode string) string {
	if mode == modeFull {
		return "all:" + query
	}
	if hasQuerySyntax(query) {
		return "ti:" + query + " OR abs:" + query
	}
	terms := searchTerms(query)
	if len(terms) == 1 {
		return `ti:"` + terms[0] + `" OR abs:"` + terms[0] + `"`
	}
	parts := make([]string, 0, len(terms))
	for _, t := range terms {
		parts = append(parts, `(ti:"`+t+`" OR abs:"`+t+`")`)
	}
	return strings.Join(parts, " AND ")
}

// ParseArxivAtom 解析 arXiv Atom Feed 字节为 []Paper。
//
// 纯函数，便于单元测试；同时供 core/metadata 反查复用。
func ParseArxivAtom(data []byte) ([]model.Paper, error) {
	return parseAtom(data, nil)
}
func parseAtom(data []byte, record *model.SourceRecord) ([]model.Paper, error) {
	var feed atomFeed
	if err := xml.Unmarshal(data, &feed); err != nil {
		return nil, fmt.Errorf("parse atom: %w", err)
	}
	if feed.Error != nil {
		return nil, fmt.Errorf("parse atom: API 报错")
	}
	if record != nil {
		record.UpstreamTotal = feed.Total
	}
	papers := make([]model.Paper, 0, len(feed.Entries))
	for _, e := range feed.Entries {
		if strings.Contains(e.ID, "/api/errors") || e.ID == "" || strings.TrimSpace(e.Title) == "" {
			return nil, fmt.Errorf("parse atom: API 报错或条目缺少标识/标题")
		}
		p := model.Paper{
			Title:    strings.TrimSpace(e.Title),
			Abstract: strings.TrimSpace(e.Summary),
			// Atom 声明的是期刊版本的 DOI，不能用作预印本自身标识。
			PublishedDOI: model.NormalizeDOI(e.DOI),
			Venue:        "arXiv",
			Year:         parseYearFromISO(e.Published),
			Authors:      atomAuthorsToModel(e.Authors),
			Source:       "arxiv",
			DocType:      DocTypePreprint,
		}
		p.ArXivID = ExtractArxivID(e.ID)
		p.URL = pickArxivURL(e)
		if strings.HasPrefix(p.PublishedDOI, "10.48550/arxiv.") {
			p.DOI, p.PublishedDOI = p.PublishedDOI, ""
		}
		p.ID = p.ComputeID()
		papers = append(papers, p)
	}
	return papers, nil
}

// arxivIDWithVersion 保留调用方指定的版本。
func arxivIDWithVersion(idURL string) string {
	// 兼容 http(s) 与 abs/pdf 两种路径
	idx := strings.Index(idURL, "/abs/")
	if idx < 0 {
		idx = strings.Index(idURL, "/pdf/")
	}
	if idx >= 0 {
		idURL = idURL[idx+5:]
	}
	return strings.TrimSuffix(strings.TrimSpace(idURL), ".pdf")
}

// ExtractArxivID 返回不含版本后缀的 arXiv ID。
func ExtractArxivID(idURL string) string {
	s := arxivIDWithVersion(idURL)
	// 去除版本号 vN：用 LastIndex 定位最后一个 v，旧式归档名本身可能含 'v'
	// （如 solv-int/9612001v2），且仅当 v 后全为数字时才剥离
	if i := strings.LastIndex(s, "v"); i > 0 {
		rest := s[i+1:]
		if _, err := strconv.Atoi(rest); err == nil {
			s = s[:i]
		}
	}
	return s
}

// pickArxivURL 选择 entry 的 alternate 链接（HTML 页面），缺失回退 id。
func pickArxivURL(e atomEntry) string {
	if arxivIDWithVersion(e.ID) != ExtractArxivID(e.ID) {
		return e.ID
	}
	for _, l := range e.Links {
		if l.Rel == "alternate" {
			return l.Href
		}
	}
	return e.ID
}

// atomAuthorsToModel 将 arXiv 单串姓名拆为 given/family（按首空格切分）。
func atomAuthorsToModel(authors []atomAuthor) []model.Author {
	out := make([]model.Author, 0, len(authors))
	for _, a := range authors {
		if name := strings.TrimSpace(a.Name); name != "" {
			out = append(out, splitAuthorName(name))
		}
	}
	return out
}

// parseYearFromISO 从 ISO8601 日期串提取年份。
func parseYearFromISO(s string) int {
	const minYearLen = 4 // "2024" 至少 4 字符
	if len(s) < minYearLen {
		return 0
	}
	y, err := strconv.Atoi(s[:minYearLen])
	if err != nil {
		return 0
	}
	return y
}

// ensureMax 返回 limit；若 ≤0 用 def。
func ensureMax(limit, def int) int {
	if limit <= 0 {
		return def
	}
	return limit
}
