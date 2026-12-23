// search.go 实现跨源并发检索编排（FR-SEARCH-01/02/03/06）。
//
// 职责：
//   - 并发扇出到 registry 中所有（或指定）源（FR-SEARCH-01）
//   - 单源失败隔离：归入 SearchResult.Errors，不中断整体
//   - 三级去重：DOI > 归一化标题 > ID（FR-SEARCH-02）
//   - 无摘要过滤：默认丢弃 Abstract 空串的论文（FR-SEARCH-03）
//   - 结果入库：去重后的论文 upsert 进本地文献库（FR-LIB-01/06），
//     带摘要的论文自动分配 cite_key 并回填到输出；入库失败不阻断检索
//   - 探索模式：NoStore 时不写库（不分配 citeKey），供 AI 试检索词

package core

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"litkit/internal/model"
	"litkit/internal/sources"
	"litkit/internal/storage"
	"litkit/internal/util/textutil"
)

// SearchOptions 跨源检索参数（服务层视角，对应 api.md §1.2）。
//
// 与 sources.SearchOptions 不同：core.SearchOptions 面向跨源编排，
// 包含源过滤与无摘要策略；sources.SearchOptions 是单源适配参数。
type SearchOptions struct {
	// Sources 指定源名列表；空表示 registry 中全部源。
	Sources []string `json:"sources,omitempty"`
	// MaxResults 每源最大条数；0 应用默认值 5。
	MaxResults int `json:"maxResults,omitempty"`
	// Year 年份过滤；0 表示不过滤。
	Year int `json:"year,omitempty"`
	// Since 起始年份（含）范围过滤；0 表示不过滤。与 Year 互斥，Year 优先。
	Since int `json:"since,omitempty"`
	// Mode 检索等级："" 或 "tiab"（默认，题目+摘要+关键词，源支持时）；"full"（全文）。
	Mode string `json:"mode,omitempty"`
	// KeepNoAbstract 保留无摘要论文（默认过滤，FR-SEARCH-03）。
	KeepNoAbstract  bool `json:"keepNoAbstract,omitempty"`
	AllowNoAbstract bool `json:"allowNoAbstract,omitempty"` // 同时保留并允许无摘要入库
	// Exclude 排除词列表：标题或摘要命中任一排除词（大小写不敏感）的论文被剔除，
	// 且在入库之前执行（先排除后入库）。
	Exclude []string `json:"exclude,omitempty"`
	// NoStore 探索模式：只检索不入库，返回的论文不分配 citeKey。
	// 用于 AI 拿不准检索词时先试跑，避免弱相关文献污染文献库。
	NoStore bool `json:"noStore,omitempty"`
}

// applyDefaults 填充默认值。
func (o *SearchOptions) applyDefaults(defaultMax int) {
	if o.MaxResults <= 0 {
		o.MaxResults = defaultMax
	}
}

// Searcher 跨源检索编排器。
//
// 持有源注册表与可选文献库；并发安全（每次 Search 调用独立）。
type Searcher struct {
	registry          *sources.Registry
	store             *storage.Store
	defaultMaxResults int
	searchTimeoutMS   int // 整体检索超时；0 表示不限（沿用调用方 ctx）
}

// NewSearcher 创建检索器。
//   - registry：源注册表（必填，nil 时 Search 直接返回空结果）
//   - store：可选本地文献库；nil 表示检索结果不入库
//   - defaultMaxResults：每源默认检索条数（≤0 时用 5 兜底）
//   - searchTimeoutMS：整体检索超时（ms）；≤0 表示不限
func NewSearcher(registry *sources.Registry, store *storage.Store, defaultMaxResults, searchTimeoutMS int) *Searcher {
	if defaultMaxResults <= 0 {
		defaultMaxResults = 5
	}
	return &Searcher{registry: registry, store: store, defaultMaxResults: defaultMaxResults, searchTimeoutMS: searchTimeoutMS}
}

// Search 执行跨源并发检索。
//
// 返回 (*SearchResult, error)：error 仅在 registry 不可用时非 nil；
// 单源失败归入 result.Errors（FR-SEARCH-01）。
// ctx 施加整体超时：超时后未完成的源归入 errors，已完成的结果正常返回。
func (s *Searcher) Search(ctx context.Context, query string, opts SearchOptions) (*model.SearchResult, error) {
	opts.applyDefaults(s.defaultMaxResults)
	opts.KeepNoAbstract = opts.KeepNoAbstract || opts.AllowNoAbstract
	result := model.NewSearchResult()

	if s.registry == nil {
		return result, nil
	}

	// 整体检索超时：调用方 ctx 无 deadline 且配置了超时时，派生子 context
	if s.searchTimeoutMS > 0 {
		if _, ok := ctx.Deadline(); !ok {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, time.Duration(s.searchTimeoutMS)*time.Millisecond)
			defer cancel()
		}
	}

	srcs := s.selectSources(opts.Sources, opts.KeepNoAbstract)
	if len(srcs) == 0 {
		return result, nil
	}

	// 每个协程只写自己的槽位。按注册表顺序合并，先返回的源不获得额外优先权。
	results := make([][]model.Paper, len(srcs))
	errs := make([]error, len(srcs))
	var wg sync.WaitGroup
	for i, src := range srcs {
		wg.Go(func() { results[i], errs[i] = s.searchOne(ctx, src, query, opts) })
	}
	wg.Wait()
	var allPapers []model.Paper
	for i, src := range srcs {
		if errs[i] != nil {
			result.Errors = append(result.Errors, model.SourceError{Source: src.Name(), Error: errs[i].Error()})
			continue
		}
		result.SourceResults[src.Name()] = results[i]
		allPapers = append(allPapers, results[i]...)
	}

	// 三级去重
	merged := dedupPapers(allPapers)
	// 无摘要过滤
	if !opts.KeepNoAbstract {
		before := len(merged)
		merged = filterByAbstract(merged)
		result.FilteredNoAbstract = before - len(merged)
	}
	// 排除筛查（先排除后入库）
	merged = filterExcluded(merged, opts.Exclude)
	// 入库：默认要求摘要（FR-LIB-01）；失败不阻断检索，但必须可见（否则 citeKey 为空却无提示）
	if s.store != nil && !opts.NoStore {
		var perrs []model.SourceError
		merged, perrs = s.persist(merged, opts.AllowNoAbstract)
		result.Errors = append(result.Errors, perrs...)
	}
	// 默认年份倒序（最新在前）；year=0 排末尾（FR-SEARCH-05）
	sortPapersByYearDesc(merged)
	result.Papers = merged
	result.Total = len(merged)
	return result, nil
}

// sortPapersByYearDesc 按年份倒序排列，同年份按标题升序（消除 goroutine
// 完成顺序带来的不确定性）；year=0（未知）排末尾。
//
// 学术写作偏好近年成果，故默认年份倒序。各源原始返回顺序语义不一
// （arXiv 按相关性、PubMed 按日期），跨源混合后无意义，必须显式排序。
func sortPapersByYearDesc(papers []model.Paper) {
	sort.SliceStable(papers, func(i, j int) bool {
		if papers[i].Year != papers[j].Year {
			return papers[i].Year > papers[j].Year
		}
		return papers[i].Title < papers[j].Title
	})
}

// httpStatusRe 匹配错误信息中的 "HTTP <3位码>"。
var httpStatusRe = regexp.MustCompile(`HTTP (\d{3})`)

// ShortError 将完整源错误压缩为 AI 可读的简短原因（FR-IFACE-04）。
//
// 完整错误（含 URL / 内部细节）是调试噪声，默认输出只保留"失败类型"，
// 源名由 SourceError.Source 字段负责。需要细查时用 search --full。
func ShortError(errMsg string) string {
	switch {
	case strings.Contains(errMsg, "context deadline exceeded"),
		strings.Contains(errMsg, "Client.Timeout"):
		return "timeout"
	case strings.Contains(errMsg, "HTTP 429"):
		return "rate limited"
	case strings.Contains(errMsg, "HTTP 403"):
		return "forbidden"
	case httpStatusRe.MatchString(errMsg):
		return "HTTP " + httpStatusRe.FindStringSubmatch(errMsg)[1]
	default:
		return errMsg // 无网络噪声可精简，保留原文
	}
}

// persist 将去重后的论文 upsert 进文献库，并回填 cite_key（FR-LIB-06）。
//
// 入库失败不阻断检索，但以一条聚合的 Source="storage" 错误上报（避免静默丢失 citeKey）。
func (s *Searcher) persist(papers []model.Paper, allowNoAbstract bool) ([]model.Paper, []model.SourceError) {
	failed := 0
	var firstErr error
	for i := range papers {
		if !allowNoAbstract && !papers[i].HasAbstract() {
			continue
		}
		citeKey, _, err := s.store.UpsertPaper(papers[i])
		if err != nil {
			failed++
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		papers[i].CiteKey = citeKey
	}
	if failed == 0 {
		return papers, nil
	}
	return papers, []model.SourceError{{Source: "storage", Error: fmt.Sprintf("%d 篇入库失败: %v", failed, firstErr)}}
}

// selectSources 按 names 过滤；names 为空时返回参与默认检索的源
// （DefaultEnabled()=false 的源需显式指定）。
// 未知名静默忽略（不视为错误）。
// 无摘要源需同时指定源名并显式保留无摘要论文。
func (s *Searcher) selectSources(names []string, keepNoAbstract bool) []sources.PaperSource {
	all := s.registry.List()
	want := map[string]struct{}{}
	if len(names) > 0 {
		for _, n := range names {
			want[strings.ToLower(strings.TrimSpace(n))] = struct{}{}
		}
	}
	out := make([]sources.PaperSource, 0, len(all))
	for _, src := range all {
		if !src.HasAbstract() && (!keepNoAbstract || len(names) == 0) {
			continue // FR-SRC-19
		}
		if len(names) == 0 {
			if !sources.IsDefaultEnabled(src) {
				continue // 召回能力受限的源需显式 -s 指定
			}
			out = append(out, src)
			continue
		}
		if _, ok := want[src.Name()]; ok {
			out = append(out, src)
		}
	}
	return out
}

// searchOne 单源检索（含参数装配）。
func (s *Searcher) searchOne(ctx context.Context, src sources.PaperSource, query string, opts SearchOptions) ([]model.Paper, error) {
	sourceOpts := sources.SearchOptions{
		MaxResults: opts.MaxResults,
		Year:       opts.Year,
		Since:      opts.Since,
		Mode:       opts.Mode,
		// 默认丢弃无摘要论文时，让支持的源在服务端就过滤（FR-SEARCH-03）
		RequireAbstract: !opts.KeepNoAbstract,
	}
	papers, err := src.Search(ctx, query, sourceOpts)
	if err != nil {
		return nil, err
	}
	return sourceOpts.FilterYears(papers), nil
}

// dedupPapers 三级去重：DOI > 归一化标题 > ID（FR-SEARCH-02）。
//
// 合并时调用 mergePapers 取非空字段。
func dedupPapers(papers []model.Paper) []model.Paper {
	type slot struct {
		idx int
	}
	byDOI := make(map[string]slot)
	byTitle := make(map[string]slot)
	byID := make(map[string]slot)
	out := make([]model.Paper, 0, len(papers))

	mergeInto := func(idx int, p model.Paper) {
		out[idx] = mergePapers(out[idx], p)
		// 合并后更新索引键，避免漏掉新出现的更强键
		if p.DOI != "" {
			byDOI[p.DOI] = slot{idx}
		}
		tk := textutil.NormalizeTitle(p.Title)
		if tk != "" {
			byTitle[tk] = slot{idx}
		}
		if p.ID != "" {
			byID[p.ID] = slot{idx}
		}
	}

	for _, p := range papers {
		p.SetFieldSources()
		p.DOI = strings.ToLower(strings.TrimSpace(p.DOI))
		if p.ID == "" {
			p.ID = p.ComputeID()
		}
		// 1. DOI
		if p.DOI != "" {
			if s, ok := byDOI[p.DOI]; ok {
				mergeInto(s.idx, p)
				continue
			}
		}
		// 2. 归一化标题（无 DOI 时）：作者须相容，避免「Editorial」等通用标题
		//    把不同论文合并后互相污染摘要/作者（与 storage 去重口径一致，FR-CACHE-02）
		tk := textutil.NormalizeTitle(p.Title)
		if tk != "" {
			if s, ok := byTitle[tk]; ok && !conflictingDOI(out[s.idx], p) &&
				authorsCompatible(out[s.idx].Authors, p.Authors) {
				mergeInto(s.idx, p)
				continue
			}
		}
		// 3. ID（标题派生的 ID 同样需要作者相容，防止同名不同文合并）
		if p.ID != "" {
			if s, ok := byID[p.ID]; ok && !conflictingDOI(out[s.idx], p) &&
				authorsCompatible(out[s.idx].Authors, p.Authors) {
				mergeInto(s.idx, p)
				continue
			}
		}
		// 新条目
		idx := len(out)
		out = append(out, p)
		if p.DOI != "" {
			byDOI[p.DOI] = slot{idx}
		}
		if tk != "" {
			byTitle[tk] = slot{idx}
		}
		if p.ID != "" {
			byID[p.ID] = slot{idx}
		}
	}
	return out
}

func conflictingDOI(a, b model.Paper) bool {
	return a.DOI != "" && b.DOI != "" && a.DOI != b.DOI
}

// authorsCompatible 判断两篇候选是否可能为同一文献：任一方无第一作者时允许合并
// （便于补齐元数据），双方都有第一作者时签名必须一致。
func authorsCompatible(a, b []model.Author) bool {
	sa, sb := firstAuthorSignature(a), firstAuthorSignature(b)
	return sa == "" || sb == "" || sa == sb
}

// firstAuthorSignature 返回第一作者的归一化签名（Family+Given，忽略大小写与空白）。
func firstAuthorSignature(as []model.Author) string {
	if len(as) == 0 {
		return ""
	}
	return strings.ToLower(strings.Join(strings.Fields(as[0].Family+" "+as[0].Given), ""))
}

// mergePapers 合并两篇同源/异源论文：取非空字段；冲突时保留已有值。
//
// 用于 dedupPapers 中将多源信息汇入一条记录。
//
//nolint:gocyclo // 字段逐一合并，圈复杂度结构性偏高（ponytail: 上限 30，重构不增益可读性）
func mergePapers(existing, incoming model.Paper) model.Paper {
	if !existing.HasAbstract() && incoming.HasAbstract() {
		existing.Abstract = incoming.Abstract
		existing.AbstractSource = incoming.AbstractSource
	}
	if existing.DOI == "" && incoming.DOI != "" {
		existing.DOI = incoming.DOI
	}
	if existing.PMID == "" && incoming.PMID != "" {
		existing.PMID = incoming.PMID
	}
	if existing.ArXivID == "" && incoming.ArXivID != "" {
		existing.ArXivID = incoming.ArXivID
	}
	if existing.URL == "" && incoming.URL != "" {
		existing.URL = incoming.URL
	}
	if existing.Venue == "" && incoming.Venue != "" {
		existing.Venue = incoming.Venue
	}
	if existing.Volume == "" && incoming.Volume != "" {
		existing.Volume = incoming.Volume
	}
	if existing.Number == "" && incoming.Number != "" {
		existing.Number = incoming.Number
	}
	if existing.Pages == "" && incoming.Pages != "" {
		existing.Pages = incoming.Pages
	}
	if existing.Year == 0 && incoming.Year != 0 {
		existing.Year = incoming.Year
		existing.YearSource = incoming.YearSource
	}
	if existing.DocType == "" && incoming.DocType != "" {
		existing.DocType = incoming.DocType
	}
	if existing.Source == "" {
		existing.Source = incoming.Source
	}
	if len(existing.Authors) == 0 && len(incoming.Authors) > 0 {
		existing.Authors = incoming.Authors
		existing.AuthorsSource = incoming.AuthorsSource
	}
	if existing.Citations == 0 && incoming.Citations != 0 {
		existing.Citations = incoming.Citations
	}
	if existing.Publisher == "" && incoming.Publisher != "" {
		existing.Publisher = incoming.Publisher
	}
	if existing.City == "" && incoming.City != "" {
		existing.City = incoming.City
	}
	if existing.Institution == "" && incoming.Institution != "" {
		existing.Institution = incoming.Institution
	}
	if existing.AccessDate == "" && incoming.AccessDate != "" {
		existing.AccessDate = incoming.AccessDate
	}
	if existing.PublishedDOI == "" {
		existing.PublishedDOI = incoming.PublishedDOI
	}
	if existing.Language == "" {
		existing.Language = incoming.Language
	}
	return existing
}

// filterByAbstract 移除无摘要的论文（FR-SEARCH-03）。
func filterByAbstract(papers []model.Paper) []model.Paper {
	out := make([]model.Paper, 0, len(papers))
	for _, p := range papers {
		if p.HasAbstract() {
			out = append(out, p)
		}
	}
	return out
}

// filterExcluded 本地排除筛查：标题或摘要（大小写不敏感）命中任一排除词的论文被剔除。
//
// 源原生布尔语法（arXiv NOT / PubMed NOT）各源不一致，故统一采用本地召回后筛查，
// 匹配标题与摘要两个字段，语义跨源一致。空排除词列表直接原样返回。
func filterExcluded(papers []model.Paper, exclude []string) []model.Paper {
	terms := make([]string, 0, len(exclude))
	for _, e := range exclude {
		if t := strings.ToLower(strings.TrimSpace(e)); t != "" {
			terms = append(terms, t)
		}
	}
	if len(terms) == 0 {
		return papers
	}
	out := make([]model.Paper, 0, len(papers))
	for _, p := range papers {
		haystack := strings.ToLower(p.Title) + "\n" + strings.ToLower(p.Abstract)
		excluded := false
		for _, t := range terms {
			if strings.Contains(haystack, t) {
				excluded = true
				break
			}
		}
		if !excluded {
			out = append(out, p)
		}
	}
	return out
}
