package sources

import (
	"context"
	"encoding/xml"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"litkit/internal/model"
	"litkit/internal/util/httpclient"
	"litkit/internal/util/ratelimit"
)

const sourcePubmed = "pubmed"

// PubmedSource PubMed 适配器（FR-SRC-03）。
//
// 端点：NCBI EUtils（esearch.fcgi + efetch.fcgi）。
// 限速：无 key 3 req/s（保守取 2 RPS, burst 3，NFR-PERF-04）。
// 年份过滤走服务端 mindate/maxdate（PubMed 原生支持）。
type PubmedSource struct {
	BaseSource
	ESearchURL string // 默认 https://eutils.ncbi.nlm.nih.gov/entrez/eutils/esearch.fcgi
	EFetchURL  string // 默认 https://eutils.ncbi.nlm.nih.gov/entrez/eutils/efetch.fcgi
}

// NewPubmedSource 创建 PubMed 适配器（apiKey 为空表示匿名，3 req/s）。
func NewPubmedSource(httpClient *httpclient.Client, limiter *ratelimit.Limiter, apiKey string) *PubmedSource {
	base := NewBaseSource(sourcePubmed, httpClient, limiter)
	base.apiKey = apiKey
	return &PubmedSource{
		BaseSource: base,
		ESearchURL: "https://eutils.ncbi.nlm.nih.gov/entrez/eutils/esearch.fcgi",
		EFetchURL:  "https://eutils.ncbi.nlm.nih.gov/entrez/eutils/efetch.fcgi",
	}
}

// eSearchResult EUtils esearch 响应结构。
type eSearchResult struct {
	XMLName  xml.Name `xml:"eSearchResult"`
	Count    *int     `xml:"Count"`
	Error    *string  `xml:"ERROR"`
	Problems *struct {
		Body string `xml:",innerxml"`
	} `xml:"ErrorList"`
	IDList *struct {
		IDs []string `xml:"Id"`
	} `xml:"IdList"`
}

// pubmedArticleSet EUtils efetch 响应结构（PubmedArticleSet）。
// 同时收录 PubmedArticle 与 PubmedBookArticle，避免书籍/章节条目被静默丢弃。
type pubmedArticleSet struct {
	XMLName            xml.Name            `xml:"PubmedArticleSet"`
	Error              *string             `xml:"ERROR"`
	PubmedArticles     []pubmedArticle     `xml:"PubmedArticle"`
	PubmedBookArticles []pubmedBookArticle `xml:"PubmedBookArticle"`
}

// pubmedAuthor 作者节点（Article 与 BookDocument 共用）。
type pubmedAuthor struct {
	CollectiveName string `xml:"CollectiveName"`
	Initials       string `xml:"Initials"`
	ForeName       string `xml:"ForeName"`
	LastName       string `xml:"LastName"`
}

// pubmedBookArticle 书籍/章节条目（结构较 PubmedArticle 简化，仅取引用所需字段）。
type pubmedBookArticle struct {
	BookDocument struct {
		PMID         string `xml:"PMID"`
		ArticleTitle struct {
			Inner string `xml:",innerxml"`
		} `xml:"ArticleTitle"`
		Abstract struct {
			Texts []pubmedAbstractText `xml:"AbstractText"`
		} `xml:"Abstract"`
		AuthorList struct {
			Authors []pubmedAuthor `xml:"Author"`
		} `xml:"AuthorList"`
		Book struct {
			BookTitle string `xml:"BookTitle"`
			PubDate   struct {
				Year string `xml:"Year"`
			} `xml:"PubDate"`
		} `xml:"Book"`
	} `xml:"BookDocument"`
}

// pubmedAbstractText AbstractText 段：Label 属性 + 混合内容。
// Value 用 innerxml 而非 chardata——PubMed 标题/摘要内嵌 <sup>/<sub>/<italic> 等
// 标签，chardata 会丢弃子元素内文本（10<sup>3</sup> 变 10），破坏科学内容。
type pubmedAbstractText struct {
	Label string `xml:"Label,attr"`
	Value string `xml:",innerxml"`
}

type pubmedArticle struct {
	MedlineCitation struct {
		PMID    string `xml:"PMID"`
		Article struct {
			Title struct {
				Inner string `xml:",innerxml"` // innerxml 不能与元素名同用，借包装字段取混合内容
			} `xml:"ArticleTitle"`
			Abstract struct {
				Texts []pubmedAbstractText `xml:"AbstractText"`
			} `xml:"Abstract"`
			Authors []pubmedAuthor `xml:"AuthorList>Author"`
			Types   []string       `xml:"PublicationTypeList>PublicationType"`
			Journal struct {
				Title string `xml:"Title"`
				Issue struct {
					Volume  string `xml:"Volume"`
					Issue   string `xml:"Issue"`
					PubDate struct {
						Year        string `xml:"Year"`
						Month       string `xml:"Month"`
						Day         string `xml:"Day"`
						MedlineDate string `xml:"MedlineDate"`
					} `xml:"PubDate"`
				} `xml:"JournalIssue"`
			} `xml:"Journal"`
			Pagination struct {
				MedlinePgn string `xml:"MedlinePgn"`
			} `xml:"Pagination"`
		} `xml:"Article"`
	} `xml:"MedlineCitation"`
	PubmedData struct {
		ArticleIDs []struct {
			IDType string `xml:"IdType,attr"`
			Value  string `xml:",chardata"`
		} `xml:"ArticleIdList>ArticleId"`
	} `xml:"PubmedData"`
}

// PubMed 混合内容转平文用的标签与上下标映射。
var (
	// 只移除已知标签，不能把 P<0.05 和 CI>1 之间的内容当成 XML。
	supTagRe    = regexp.MustCompile(`(?is)<(?:jats:)?sup(?:\s+[^<>]*)?>(.*?)</(?:jats:)?sup>`)
	subTagRe    = regexp.MustCompile(`(?is)<(?:jats:)?sub(?:\s+[^<>]*)?>(.*?)</(?:jats:)?sub>`)
	blockTagRe  = regexp.MustCompile(`(?i)</?(?:jats:)?(?:p|br|sec|title|abstract|list|list-item|div|break)(?:\s+[^<>]*)?/?>`)
	inlineTagRe = regexp.MustCompile(`(?i)</?(?:jats:)?(?:b|i|u|em|strong|italic|bold|underline|span|xref|sc|roman|named-content|ext-link)(?:\s+[^<>]*)?>`)

	supMap = map[rune]rune{'0': '⁰', '1': '¹', '2': '²', '3': '³', '4': '⁴', '5': '⁵', '6': '⁶', '7': '⁷', '8': '⁸', '9': '⁹', '+': '⁺', '-': '⁻', '−': '⁻', 'n': 'ⁿ'}
	subMap = map[rune]rune{'0': '₀', '1': '₁', '2': '₂', '3': '₃', '4': '₄', '5': '₅', '6': '₆', '7': '₇', '8': '₈', '9': '₉', '+': '₊', '-': '₋', '−': '₋'}
)

// scriptToUnicode 上下标内容整体转 Unicode 上下标字符；含不可映射字符时保留公式边界。
func scriptToUnicode(s string, m map[rune]rune, prefix string) string {
	s = html.UnescapeString(strings.TrimSpace(s))
	out := make([]rune, 0, len(s))
	for _, r := range s {
		mapped, ok := m[r]
		if !ok {
			return prefix + "(" + s + ")"
		}
		out = append(out, mapped)
	}
	return string(out)
}

// stripInlineXML 将 PubMed 标题/摘要的混合 XML 内容转平文：
// sup/sub 内容转 Unicode 上下标保留语义（10<sup>3</sup> → 10³、H<sub>2</sub>O → H₂O、
// CD<sup>4</sup> → CD⁴），其余标签剥离保留内文，实体反转义，空白规范化。
func stripInlineXML(s string) string {
	s = inlineTagRe.ReplaceAllString(s, "")
	s = supTagRe.ReplaceAllStringFunc(s, func(m string) string {
		return scriptToUnicode(supTagRe.FindStringSubmatch(m)[1], supMap, "^")
	})
	s = subTagRe.ReplaceAllStringFunc(s, func(m string) string {
		return scriptToUnicode(subTagRe.FindStringSubmatch(m)[1], subMap, "_")
	})
	s = blockTagRe.ReplaceAllString(s, "\x00")
	parts := strings.Split(s, "\x00")
	out := parts[:0]
	for _, part := range parts {
		if line := collapseSpace(html.UnescapeString(part)); line != "" {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
}

// pubmedTerm 按检索等级构造 PubMed 检索词（FR-SEARCH-12）。
//
//   - tiab（默认）：[Title/Abstract] + [Keyword]，题目+摘要+关键词三字段
//   - full：裸词（NCBI 全字段，含 MeSH 等）
//
// 已含 PubMed 原生语法（引号 / 布尔符 / 字段标签）的检索词原样下发：
// 再套字段标签会改变布尔优先级，把用户的检索式变成另一个查询。
func pubmedTerm(query, mode string) string {
	if mode == modeFull || hasQuerySyntax(query) {
		return query
	}
	return "(" + query + `[Title/Abstract]) OR (` + query + "[Keyword])"
}

// pubmedAbstractFilter PubMed 原生只含带摘要记录的条件（FR-SEARCH-03 服务端下推）。
const pubmedAbstractFilter = " AND hasabstract"

// Search 执行 PubMed 两阶段检索：esearch 取 PMID → efetch 取详情。
func (p *PubmedSource) Search(ctx context.Context, query string, opts SearchOptions) ([]model.Paper, error) {
	ids, err := p.esearch(ctx, query, opts)
	if err != nil {
		return nil, fmt.Errorf("pubmed search: %w", err)
	}
	if len(ids) == 0 {
		return []model.Paper{}, nil
	}
	data, err := p.efetch(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("pubmed search: %w", err)
	}
	papers, err := ParsePubmedEFetch(data)
	if err != nil {
		return nil, fmt.Errorf("pubmed search: %w", err)
	}
	if len(papers) != len(ids) {
		return nil, fmt.Errorf("pubmed search: efetch 详情缺失（请求 %d，收到 %d）", len(ids), len(papers))
	}
	return papers, nil
}

func (p *PubmedSource) esearch(ctx context.Context, query string, opts SearchOptions) ([]string, error) {
	q := url.Values{}
	q.Set("db", sourcePubmed)
	term := pubmedTerm(query, opts.Mode)
	if opts.RequireAbstract {
		term = "(" + term + ")" + pubmedAbstractFilter
	}
	q.Set("term", term)
	q.Set("retmax", strconv.Itoa(ensureMax(opts.MaxResults, defaultMaxResults)))
	q.Set("retmode", "xml")
	if opts.Year != 0 {
		// 按相关性取候选，避免最新入库的跨年卷期占满单年检索的前几条。
		q.Set("sort", "relevance")
		q.Set("datetype", "pdat")
		q.Set("mindate", strconv.Itoa(opts.Year))
		q.Set("maxdate", strconv.Itoa(opts.Year))
	} else if opts.Since != 0 {
		// 最近 N 年范围过滤（FR-SEARCH-13）
		q.Set("datetype", "pdat")
		q.Set("mindate", strconv.Itoa(opts.Since))
		q.Set("maxdate", strconv.Itoa(time.Now().Year()))
	}
	mode := modeTiab
	if opts.Mode == modeFull {
		mode = modeFull
	} else if hasQuerySyntax(query) {
		mode = "native"
		opts.warn("按 PubMed 原生语法检索，未附加题名摘要字段")
	}
	opts.recordQuery(mode, q)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.ESearchURL+"?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", defaultUserAgent)
	resp, err := p.Do(ctx, req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("esearch HTTP %d", resp.StatusCode)
	}
	data, err := httpclient.ReadAllLimit(resp, maxResponseBytes)
	if err != nil {
		return nil, fmt.Errorf("esearch read body: %w", err)
	}
	return parsePubmedESearch(data, opts.Record)
}

func (p *PubmedSource) efetch(ctx context.Context, ids []string) ([]byte, error) {
	q := url.Values{}
	q.Set("db", sourcePubmed)
	q.Set("id", strings.Join(ids, ","))
	q.Set("rettype", "abstract")
	q.Set("retmode", "xml")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.EFetchURL+"?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", defaultUserAgent)
	resp, err := p.Do(ctx, req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("efetch HTTP %d", resp.StatusCode)
	}
	return httpclient.ReadAllLimit(resp, maxResponseBytes)
}

// parsePubmedESearch 解析 esearch 响应，提取 PMID 列表。
func parsePubmedESearch(data []byte, record *model.SourceRecord) ([]string, error) {
	var r eSearchResult
	if err := xml.Unmarshal(data, &r); err != nil {
		return nil, fmt.Errorf("parse esearch: %w", err)
	}
	if r.Error != nil || (r.Problems != nil && strings.TrimSpace(r.Problems.Body) != "") {
		return nil, fmt.Errorf("parse esearch: PubMed API 报错，请核对检索式或稍后重试")
	}
	if r.IDList == nil || (r.Count != nil && (*r.Count < 0 || (*r.Count > 0 && len(r.IDList.IDs) == 0))) {
		return nil, fmt.Errorf("parse esearch: 缺失 IdList 或计数异常")
	}
	if record != nil {
		record.UpstreamTotal = r.Count
	}
	out := make([]string, 0, len(r.IDList.IDs))
	out = append(out, r.IDList.IDs...)
	return out, nil
}

// ParsePubmedEFetch 解析 efetch 响应（PubmedArticleSet）为 []Paper。
//
// 导出供 core 的 PMID 反查复用：esummary 响应不含摘要，efetch 才带完整摘要与卷期页。
func ParsePubmedEFetch(data []byte) ([]model.Paper, error) {
	var set pubmedArticleSet
	if err := xml.Unmarshal(data, &set); err != nil {
		return nil, fmt.Errorf("parse efetch: %w", err)
	}
	if set.Error != nil {
		return nil, fmt.Errorf("parse efetch: PubMed API 报错")
	}
	papers := make([]model.Paper, 0, len(set.PubmedArticles)+len(set.PubmedBookArticles))
	for _, art := range set.PubmedArticles {
		ma := art.MedlineCitation
		pubDate := ma.Article.Journal.Issue.PubDate
		p := model.Paper{
			Title:    stripInlineXML(ma.Article.Title.Inner),
			Abstract: composePubmedAbstract(ma.Article.Abstract.Texts),
			PMID:     strings.TrimSpace(ma.PMID),
			Year:     pubmedYear(pubDate.Year, pubDate.MedlineDate),
			Venue:    strings.TrimSpace(ma.Article.Journal.Title),
			Authors:  pubmedAuthorsToModel(ma.Article.Authors),
			Source:   sourcePubmed,
			DocType:  DocTypeArticle,
			Volume:   strings.TrimSpace(ma.Article.Journal.Issue.Volume),
			Number:   strings.TrimSpace(ma.Article.Journal.Issue.Issue),
			Pages:    strings.TrimSpace(ma.Article.Pagination.MedlinePgn),
		}
		if p.Title == "" {
			continue
		}
		for _, kind := range ma.Article.Types {
			if strings.EqualFold(strings.TrimSpace(kind), DocTypePreprint) {
				p.DocType = DocTypePreprint
			}
		}
		p.DOI = pubmedPickArticleID(art.PubmedData.ArticleIDs, "doi")
		if p.URL == "" && p.DOI != "" {
			p.URL = "https://doi.org/" + p.DOI
		}
		p.ID = p.ComputeID()
		papers = append(papers, p)
	}
	for _, art := range set.PubmedBookArticles {
		bd := art.BookDocument
		p := model.Paper{
			Title:    stripInlineXML(bd.ArticleTitle.Inner),
			Abstract: composePubmedAbstract(bd.Abstract.Texts),
			PMID:     strings.TrimSpace(bd.PMID),
			Year:     atoiSafe(bd.Book.PubDate.Year),
			Venue:    strings.TrimSpace(bd.Book.BookTitle),
			Authors:  pubmedAuthorsToModel(bd.AuthorList.Authors),
			Source:   sourcePubmed,
			DocType:  model.DocTypeBook,
		}
		if p.Title == "" {
			continue
		}
		p.ID = p.ComputeID()
		papers = append(papers, p)
	}
	return papers, nil
}

// pubmedYear 取出版年：优先 PubDate/Year，回退 MedlineDate 的前 4 位
// （如 "2023 Nov-Dec"），避免非标准日期导致年份为 0。
func pubmedYear(year, medlineDate string) int {
	if y := atoiSafe(year); y > 0 {
		return y
	}
	if m := pubmedYearRe.FindString(strings.TrimSpace(medlineDate)); m != "" {
		y, _ := strconv.Atoi(m)
		return y
	}
	return 0
}

var pubmedYearRe = regexp.MustCompile(`^\d{4}`)

// composePubmedAbstract 合并 AbstractText 多段（带 Label），段内容经 stripInlineXML 转平文。
func composePubmedAbstract(texts []pubmedAbstractText) string {
	if len(texts) == 0 {
		return ""
	}
	parts := make([]string, 0, len(texts))
	for _, t := range texts {
		v := strings.TrimSpace(stripInlineXML(t.Value))
		if v == "" {
			continue
		}
		if t.Label != "" {
			parts = append(parts, t.Label+": "+v)
		} else {
			parts = append(parts, v)
		}
	}
	return strings.Join(parts, "\n")
}

func pubmedAuthorsToModel(authors []pubmedAuthor) []model.Author {
	out := make([]model.Author, 0, len(authors))
	for _, a := range authors {
		name := model.Author{Given: firstNonEmpty(a.ForeName, a.Initials), Family: strings.TrimSpace(a.LastName)}
		if group := strings.TrimSpace(a.CollectiveName); group != "" {
			name = model.Author{Family: group}
		}
		if name.Given != "" || name.Family != "" {
			out = append(out, name)
		}
	}
	return out
}

func pubmedPickArticleID(ids []struct {
	IDType string `xml:"IdType,attr"`
	Value  string `xml:",chardata"`
}, idType string) string {
	for _, id := range ids {
		if id.IDType == idType {
			return strings.TrimSpace(id.Value)
		}
	}
	return ""
}

func atoiSafe(s string) int {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return 0
	}
	return n
}
