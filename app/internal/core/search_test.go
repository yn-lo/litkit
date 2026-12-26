package core

import (
	"context"
	"errors"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"litkit/internal/model"
	"litkit/internal/sources"
	"litkit/internal/storage"
)

// ---- 测试用 fake source ----

// fakeSource 计数 + 可注入返回值/错误的 PaperSource 实现。
type fakeSource struct {
	name        string
	papers      []model.Paper
	err         error
	calls       int32
	delay       time.Duration
	hasAbstract bool
}

func (f *fakeSource) Name() string      { return f.name }
func (f *fakeSource) HasAbstract() bool { return f.hasAbstract }
func (f *fakeSource) Search(ctx context.Context, query string, opts sources.SearchOptions) ([]model.Paper, error) {
	atomic.AddInt32(&f.calls, 1)
	if f.delay > 0 {
		select {
		case <-time.After(f.delay):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if f.err != nil {
		return nil, f.err
	}
	// 返回副本，避免被调用方 mutate
	out := make([]model.Paper, len(f.papers))
	copy(out, f.papers)
	return out, nil
}

func (f *fakeSource) Calls() int { return int(atomic.LoadInt32(&f.calls)) }

func newFakeRegistry(srcs ...sources.PaperSource) *sources.Registry {
	r := sources.NewRegistry()
	for _, s := range srcs {
		r.Register(s)
	}
	return r
}

func paperWithAbstract(title, doi, abstract string) model.Paper {
	p := model.Paper{Title: title, DOI: doi, Abstract: abstract, Source: "fake"}
	p.ID = p.ComputeID()
	return p
}

func paperNoAbstract(title, doi string) model.Paper {
	p := model.Paper{Title: title, DOI: doi, Source: "fake"} // 无 Abstract
	p.ID = p.ComputeID()
	return p
}

// ---- SearchOptions ----

func TestSearchOptions_Defaults(t *testing.T) {
	o := SearchOptions{}
	o.applyDefaults(5)
	if o.MaxResults != 5 {
		t.Fatalf("默认 MaxResults 应为 5，got %d", o.MaxResults)
	}
}

// ---- 并发多源 ----

func TestSearch_ConcurrentMultiSource(t *testing.T) {
	srcA := &fakeSource{name: "alpha", hasAbstract: true, papers: []model.Paper{paperWithAbstract("A1", "10.1/a1", "abs-a1")}}
	srcB := &fakeSource{name: "beta", hasAbstract: true, papers: []model.Paper{paperWithAbstract("B1", "10.1/b1", "abs-b1")}}
	reg := newFakeRegistry(srcA, srcB)
	s := NewSearcher(reg, nil, 0, 0)

	res, err := s.Search(context.Background(), "query", SearchOptions{MaxResults: 5})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(res.Papers) != 2 {
		t.Fatalf("应返回 2 篇去重后论文，got %d", len(res.Papers))
	}
	if len(res.SourceResults["alpha"]) != 1 || len(res.SourceResults["beta"]) != 1 {
		t.Fatalf("SourceResults 应分源保留： %+v", res.SourceResults)
	}
	if len(res.Errors) != 0 {
		t.Fatalf("不应有错误： %+v", res.Errors)
	}
	if srcA.Calls() != 1 || srcB.Calls() != 1 {
		t.Fatalf("每源应仅调用 1 次： alpha=%d beta=%d", srcA.Calls(), srcB.Calls())
	}
}

// ---- 单源失败隔离 ----

func TestSearch_SingleSourceFailureIsolation(t *testing.T) {
	srcOK := &fakeSource{name: "ok", hasAbstract: true, papers: []model.Paper{paperWithAbstract("OK", "10.1/ok", "abs")}}
	srcBad := &fakeSource{name: "bad", hasAbstract: true, err: errors.New("upstream 503")}
	reg := newFakeRegistry(srcOK, srcBad)
	s := NewSearcher(reg, nil, 0, 0)

	res, err := s.Search(context.Background(), "q", SearchOptions{MaxResults: 5})
	if err != nil {
		t.Fatalf("单源失败不应导致整体 error： %v", err)
	}
	if len(res.Papers) != 1 {
		t.Fatalf("应仍返回 1 篇可用论文，got %d", len(res.Papers))
	}
	if len(res.Errors) != 1 || res.Errors[0].Source != "bad" {
		t.Fatalf("错误应归入 Errors： %+v", res.Errors)
	}
}

// ---- 三级去重 ----

func TestSearch_DedupByDOI(t *testing.T) {
	// 两个源返回同 DOI（标题可不同），应合并为一条
	srcA := &fakeSource{name: "alpha", hasAbstract: true, papers: []model.Paper{
		paperWithAbstract("Graph Networks A", "10.1/x", "abs-from-alpha"),
	}}
	srcB := &fakeSource{name: "beta", hasAbstract: true, papers: []model.Paper{
		paperWithAbstract("Graph Networks B", "10.1/x", "abs-from-beta"),
	}}
	reg := newFakeRegistry(srcA, srcB)
	s := NewSearcher(reg, nil, 0, 0)

	res, _ := s.Search(context.Background(), "q", SearchOptions{MaxResults: 5})
	if len(res.Papers) != 1 {
		t.Fatalf("同 DOI 应去重为 1 条，got %d", len(res.Papers))
	}
	// 合并后 DOI 必须保留
	if res.Papers[0].DOI != "10.1/x" {
		t.Fatalf("去重后 DOI 应保留，got %q", res.Papers[0].DOI)
	}
}

func TestSearch_DedupByTitleWhenNoDOI(t *testing.T) {
	// 两个源返回同标题、相同摘要（无 DOI），应合并为一条
	srcA := &fakeSource{name: "alpha", hasAbstract: true, papers: []model.Paper{
		{Title: "Same Title", Abstract: "abs-a", Source: "alpha"},
	}}
	srcB := &fakeSource{name: "beta", hasAbstract: true, papers: []model.Paper{
		{Title: "  Same  Title  ", Abstract: "abs-a", Source: "beta"}, // 归一化后应相同
	}}
	reg := newFakeRegistry(srcA, srcB)
	s := NewSearcher(reg, nil, 0, 0)

	res, _ := s.Search(context.Background(), "q", SearchOptions{MaxResults: 5})
	if len(res.Papers) != 1 {
		t.Fatalf("同标题（无 DOI）应去重为 1 条，got %d", len(res.Papers))
	}
}

func TestSearch_DedupByTitleRequiresCompatibleAuthors(t *testing.T) {
	// 同名但第一作者不同（常见「Editorial」类标题）不得合并，否则会互相污染摘要/作者。
	srcA := &fakeSource{name: "alpha", hasAbstract: true, papers: []model.Paper{{
		Title:    "Editorial",
		Abstract: "abs-a",
		Source:   "alpha",
		Authors:  []model.Author{{Family: "Smith", Given: "J"}},
	}}}
	srcB := &fakeSource{name: "beta", hasAbstract: true, papers: []model.Paper{{
		Title:    "Editorial",
		Abstract: "abs-b",
		Source:   "beta",
		Authors:  []model.Author{{Family: "Lee", Given: "K"}},
	}}}
	s := NewSearcher(newFakeRegistry(srcA, srcB), nil, 0, 0)

	res, _ := s.Search(context.Background(), "q", SearchOptions{MaxResults: 5})
	if len(res.Papers) != 2 {
		t.Fatalf("第一作者不同不应合并，got %d 条", len(res.Papers))
	}
}

// ---- 无摘要过滤 ----

func TestSearch_NoAbstractFilteredByDefault(t *testing.T) {
	src := &fakeSource{name: "alpha", hasAbstract: true, papers: []model.Paper{
		paperWithAbstract("Has", "10.1/has", "abs"),
		paperNoAbstract("NoAbs", "10.1/noabs"),
	}}
	reg := newFakeRegistry(src)
	s := NewSearcher(reg, nil, 0, 0)

	res, _ := s.Search(context.Background(), "q", SearchOptions{MaxResults: 5})
	if len(res.Papers) != 1 {
		t.Fatalf("无摘要默认过滤后应剩 1 篇，got %d", len(res.Papers))
	}
	if res.Papers[0].Title != "Has" {
		t.Fatalf("保留的应是有摘要的，got %q", res.Papers[0].Title)
	}
}

func TestSearch_KeepNoAbstractFlag(t *testing.T) {
	src := &fakeSource{name: "alpha", hasAbstract: true, papers: []model.Paper{
		paperWithAbstract("Has", "10.1/has", "abs"),
		paperNoAbstract("NoAbs", "10.1/noabs"),
	}}
	reg := newFakeRegistry(src)
	s := NewSearcher(reg, nil, 0, 0)

	res, _ := s.Search(context.Background(), "q", SearchOptions{MaxResults: 5, KeepNoAbstract: true})
	if len(res.Papers) != 2 {
		t.Fatalf("KeepNoAbstract 应保留全部 2 篇，got %d", len(res.Papers))
	}
}

// ---- 排除检索词（本地召回后筛查，先排除后入库）----

func TestSearch_ExcludeFiltersByTitle(t *testing.T) {
	src := &fakeSource{name: "alpha", hasAbstract: true, papers: []model.Paper{
		paperWithAbstract("Graph Neural Networks", "10.1/a", "A survey of graph learning"),
		paperWithAbstract("Climate Modeling", "10.1/b", "Using transformer for weather"),
	}}
	reg := newFakeRegistry(src)
	s := NewSearcher(reg, nil, 0, 0)

	res, _ := s.Search(context.Background(), "graph", SearchOptions{MaxResults: 5, Exclude: []string{"climate"}})
	if len(res.Papers) != 1 || res.Papers[0].Title != "Graph Neural Networks" {
		t.Fatalf("排除 climate 后应只剩 Graph 篇，got %+v", res.Papers)
	}
}

func TestSearch_ExcludeMatchesAbstract(t *testing.T) {
	src := &fakeSource{name: "alpha", hasAbstract: true, papers: []model.Paper{
		paperWithAbstract("Transformer Survey", "10.1/a", "We review attention mechanism"),
		paperWithAbstract("Molecule Modeling", "10.1/b", "Using transformer embedding for molecules"),
	}}
	reg := newFakeRegistry(src)
	s := NewSearcher(reg, nil, 0, 0)

	res, _ := s.Search(context.Background(), "transformer", SearchOptions{MaxResults: 5, Exclude: []string{"molecule"}})
	if len(res.Papers) != 1 || res.Papers[0].Title != "Transformer Survey" {
		t.Fatalf("摘要含 molecule 的应被排除，got %+v", res.Papers)
	}
}

func TestSearch_ExcludeCaseInsensitive(t *testing.T) {
	src := &fakeSource{name: "alpha", hasAbstract: true, papers: []model.Paper{
		paperWithAbstract("Neural Networks", "10.1/a", "deep learning models"),
		paperWithAbstract("Vision", "10.1/b", "CNN based"),
	}}
	reg := newFakeRegistry(src)
	s := NewSearcher(reg, nil, 0, 0)

	res, _ := s.Search(context.Background(), "net", SearchOptions{MaxResults: 5, Exclude: []string{"DEEP"}})
	if len(res.Papers) != 1 || res.Papers[0].Title != "Vision" {
		t.Fatalf("排除词大小写不敏感，DEEP 应命中 deep，got %+v", res.Papers)
	}
}

func TestSearch_ExcludeMultipleTerms(t *testing.T) {
	src := &fakeSource{name: "alpha", hasAbstract: true, papers: []model.Paper{
		paperWithAbstract("A", "10.1/a", "good abstract"),
		paperWithAbstract("B", "10.1/b", "bad bitcoin text"),
		paperWithAbstract("C", "10.1/c", "bad crypto text"),
	}}
	reg := newFakeRegistry(src)
	s := NewSearcher(reg, nil, 0, 0)

	res, _ := s.Search(context.Background(), "x", SearchOptions{MaxResults: 5, Exclude: []string{"bitcoin", "crypto"}})
	if len(res.Papers) != 1 || res.Papers[0].Title != "A" {
		t.Fatalf("多排除词应同时生效，got %+v", res.Papers)
	}
}

func TestSearch_ExcludeBeforePersist(t *testing.T) {
	src := &fakeSource{name: "alpha", hasAbstract: true, papers: []model.Paper{
		paperWithAbstract("Keep Me", "10.1/keep", "good abstract"),
		paperWithAbstract("Drop Me", "10.1/drop", "mentions bitcoin"),
	}}
	reg := newFakeRegistry(src)
	store, err := storage.Open(filepath.Join(t.TempDir(), "litkit.db"))
	if err != nil {
		t.Fatalf("Open store: %v", err)
	}
	defer func() { _ = store.Close() }()
	s := NewSearcher(reg, store, 0, 0)

	res, _ := s.Search(context.Background(), "me", SearchOptions{MaxResults: 5, Exclude: []string{"bitcoin"}})
	if len(res.Papers) != 1 || res.Papers[0].Title != "Keep Me" {
		t.Fatalf("排除后应只剩 Keep Me，got %+v", res.Papers)
	}
	// 被排除论文必须先于入库被剔除
	st, _ := store.Stats()
	if st.Total != 1 {
		t.Fatalf("被排除论文不应入库（先排除后入库），got %d", st.Total)
	}
}

// ---- 源过滤 ----

func TestSearch_SourcesFilter(t *testing.T) {
	srcA := &fakeSource{name: "alpha", hasAbstract: true, papers: []model.Paper{paperWithAbstract("A", "10.1/a", "abs")}}
	srcB := &fakeSource{name: "beta", hasAbstract: true, papers: []model.Paper{paperWithAbstract("B", "10.1/b", "abs")}}
	reg := newFakeRegistry(srcA, srcB)
	s := NewSearcher(reg, nil, 0, 0)

	res, _ := s.Search(context.Background(), "q", SearchOptions{Sources: []string{"alpha"}, MaxResults: 5})
	if len(res.Papers) != 1 || res.Papers[0].Title != "A" {
		t.Fatalf("源过滤后应仅 alpha 的 A： %+v", res.Papers)
	}
	if srcB.Calls() != 0 {
		t.Fatalf("未指定的源不应被调用，beta calls=%d", srcB.Calls())
	}
}

func TestSearch_SourcesFilter_UnknownIgnored(t *testing.T) {
	srcA := &fakeSource{name: "alpha", hasAbstract: true, papers: []model.Paper{paperWithAbstract("A", "10.1/a", "abs")}}
	reg := newFakeRegistry(srcA)
	s := NewSearcher(reg, nil, 0, 0)

	res, err := s.Search(context.Background(), "q", SearchOptions{Sources: []string{"alpha", "unknown"}, MaxResults: 5})
	if err != nil {
		t.Fatalf("未知源不应导致整体 error： %v", err)
	}
	if len(res.Papers) != 1 {
		t.Fatalf("应仅返回 alpha 的 1 篇，got %d", len(res.Papers))
	}
}

// ---- 检索结果入库 ----

func TestSearch_UpsertsPapersIntoStore(t *testing.T) {
	srcA := &fakeSource{name: "alpha", hasAbstract: true, papers: []model.Paper{paperWithAbstract("A1", "10.1/a1", "abs")}}
	reg := newFakeRegistry(srcA)
	store, err := storage.Open(filepath.Join(t.TempDir(), "litkit.db"))
	if err != nil {
		t.Fatalf("Open store: %v", err)
	}
	defer func() { _ = store.Close() }()
	s := NewSearcher(reg, store, 0, 0)

	res1, _ := s.Search(context.Background(), "query", SearchOptions{MaxResults: 5})
	if len(res1.Papers) != 1 {
		t.Fatalf("应返回 1 篇，got %d", len(res1.Papers))
	}
	if len(res1.Papers[0].CiteKey) != 3 {
		t.Fatalf("入库论文应回填 3 字母 cite_key，got %q", res1.Papers[0].CiteKey)
	}
	// 库中应能查到
	got, err := store.GetByCiteKey(res1.Papers[0].CiteKey)
	if err != nil || got == nil {
		t.Fatalf("库中应能按 cite_key 查到：got=%+v err=%v", got, err)
	}
	// 重复检索（同 DOI）不重复入库
	n, err := store.Stats()
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	if n.Total != 1 {
		t.Fatalf("重复入库应去重为 1 篇，got %d", n.Total)
	}
}

func TestSearch_StoreNil_NoUpsert(t *testing.T) {
	srcA := &fakeSource{name: "alpha", hasAbstract: true, papers: []model.Paper{paperWithAbstract("A1", "10.1/a1", "abs")}}
	reg := newFakeRegistry(srcA)
	s := NewSearcher(reg, nil, 0, 0)
	res, _ := s.Search(context.Background(), "query", SearchOptions{MaxResults: 5})
	if len(res.Papers) != 1 {
		t.Fatalf("store=nil 时应正常返回 1 篇，got %d", len(res.Papers))
	}
	if res.Papers[0].CiteKey != "" {
		t.Fatalf("store=nil 时不应有 cite_key，got %q", res.Papers[0].CiteKey)
	}
}

// TestSearch_NoStoreSkipsPersist：探索模式只返回结果，不写库、不分配 citeKey。
func TestSearch_NoStoreSkipsPersist(t *testing.T) {
	srcA := &fakeSource{name: "alpha", hasAbstract: true, papers: []model.Paper{paperWithAbstract("A1", "10.1/a1", "abs")}}
	reg := newFakeRegistry(srcA)
	store, err := storage.Open(filepath.Join(t.TempDir(), "litkit.db"))
	if err != nil {
		t.Fatalf("Open store: %v", err)
	}
	defer func() { _ = store.Close() }()
	s := NewSearcher(reg, store, 0, 0)

	res, _ := s.Search(context.Background(), "query", SearchOptions{MaxResults: 5, NoStore: true})
	if len(res.Papers) != 1 {
		t.Fatalf("NoStore 时应正常返回 1 篇，got %d", len(res.Papers))
	}
	if res.Papers[0].CiteKey != "" {
		t.Fatalf("NoStore 时不应分配 cite_key，got %q", res.Papers[0].CiteKey)
	}
	st, err := store.Stats()
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	if st.Total != 0 {
		t.Fatalf("NoStore 不应写库，got %d 篇", st.Total)
	}
}

// TestSearch_PersistFailureIsReported：入库失败必须以 storage 错误上报，不能静默留下空 citeKey。
func TestSearch_PersistFailureIsReported(t *testing.T) {
	srcA := &fakeSource{name: "alpha", hasAbstract: true, papers: []model.Paper{paperWithAbstract("A1", "10.1/a1", "abs")}}
	reg := newFakeRegistry(srcA)
	store, err := storage.Open(filepath.Join(t.TempDir(), "litkit.db"))
	if err != nil {
		t.Fatalf("Open store: %v", err)
	}
	_ = store.Close() // 关闭后 UpsertPaper 必失败
	s := NewSearcher(reg, store, 0, 0)

	res, err := s.Search(context.Background(), "query", SearchOptions{MaxResults: 5})
	if err != nil {
		t.Fatalf("入库失败不应中断检索: %v", err)
	}
	if len(res.Errors) == 0 || res.Errors[0].Source != "storage" {
		t.Fatalf("入库失败应上报 Source=storage 的错误，got %+v", res.Errors)
	}
}

func TestSearch_KeepNoAbstract_NoUpsert(t *testing.T) {
	srcA := &fakeSource{name: "alpha", hasAbstract: true, papers: []model.Paper{paperNoAbstract("NoAbs", "10.1/noabs")}}
	reg := newFakeRegistry(srcA)
	store, err := storage.Open(filepath.Join(t.TempDir(), "litkit.db"))
	if err != nil {
		t.Fatalf("Open store: %v", err)
	}
	defer func() { _ = store.Close() }()
	s := NewSearcher(reg, store, 0, 0)

	res, _ := s.Search(context.Background(), "q", SearchOptions{MaxResults: 5, KeepNoAbstract: true})
	if len(res.Papers) != 1 {
		t.Fatalf("KeepNoAbstract 应保留 1 篇，got %d", len(res.Papers))
	}
	st, _ := store.Stats()
	if st.Total != 0 {
		t.Fatalf("无摘要论文不应入库（FR-LIB-01），got %d", st.Total)
	}
	res, err = s.Search(t.Context(), "q", SearchOptions{AllowNoAbstract: true})
	if err != nil || len(res.Papers) != 1 || res.Papers[0].CiteKey == "" {
		t.Fatalf("explicit opt-in failed %+v %v", res, err)
	}
}

// ---- 上下文取消 ----

func TestSearch_ContextCancelIsolatesErrors(t *testing.T) {
	// 慢源 + 取消 ctx：错误归入 Errors，不 panic
	srcSlow := &fakeSource{
		name:        "slow",
		hasAbstract: true,
		delay:       200 * time.Millisecond,
		papers:      []model.Paper{paperWithAbstract("S", "10.1/s", "abs")},
	}
	reg := newFakeRegistry(srcSlow)
	s := NewSearcher(reg, nil, 0, 0)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	res, err := s.Search(ctx, "q", SearchOptions{MaxResults: 5})
	if err != nil {
		t.Fatalf("ctx 取消不应整体 error： %v", err)
	}
	if len(res.Errors) != 1 {
		t.Fatalf("慢源失败应归入 1 条 error，got %d", len(res.Errors))
	}
}

// ---- 空 registry ----

func TestSearch_EmptyRegistry(t *testing.T) {
	reg := sources.NewRegistry()
	s := NewSearcher(reg, nil, 0, 0)
	res, err := s.Search(context.Background(), "q", SearchOptions{MaxResults: 5})
	if err != nil {
		t.Fatalf("空 registry 不应 error： %v", err)
	}
	if res == nil {
		t.Fatal("应返回非 nil 结果")
	}
	if len(res.Papers) != 0 || res.Total != 0 {
		t.Fatalf("空结果应 0 篇，got total=%d papers=%d", res.Total, len(res.Papers))
	}
}

// ---- 默认年份倒序排序（FR-SEARCH-10）----

func TestSearch_SortedByYearDesc(t *testing.T) {
	src := &fakeSource{name: "alpha", hasAbstract: true, papers: []model.Paper{
		{Title: "Old", Abstract: "a", Source: "alpha", Year: 2018},
		{Title: "Newest", Abstract: "a", Source: "alpha", Year: 2024},
		{Title: "Mid", Abstract: "a", Source: "alpha", Year: 2021},
		{Title: "Unknown", Abstract: "a", Source: "alpha", Year: 0},
	}}
	reg := newFakeRegistry(src)
	s := NewSearcher(reg, nil, 0, 0)

	res, _ := s.Search(context.Background(), "q", SearchOptions{MaxResults: 5})
	if len(res.Papers) != 4 {
		t.Fatalf("应返回 4 篇，got %d", len(res.Papers))
	}
	// 期望：2024 > 2021 > 2018 > 0
	years := []int{res.Papers[0].Year, res.Papers[1].Year, res.Papers[2].Year, res.Papers[3].Year}
	want := []int{2024, 2021, 2018, 0}
	for i := range want {
		if years[i] != want[i] {
			t.Fatalf("排序不符，got %v want %v", years, want)
		}
	}
}

// ---- 无摘要源排除（FR-SRC-19）----

func TestSearch_NoAbstractSourceExcluded(t *testing.T) {
	srcOK := &fakeSource{name: "good", hasAbstract: true, papers: []model.Paper{paperWithAbstract("A", "10.1/a", "abs")}}
	srcNoAbs := &fakeSource{name: "noabs", hasAbstract: false, papers: []model.Paper{paperWithAbstract("B", "10.1/b", "abs")}}
	reg := newFakeRegistry(srcOK, srcNoAbs)
	s := NewSearcher(reg, nil, 0, 0)

	res, _ := s.Search(context.Background(), "q", SearchOptions{})
	if len(res.Papers) != 1 || res.Papers[0].Title != "A" {
		t.Fatalf("HasAbstract=false 的源应被排除，got %d papers", len(res.Papers))
	}
	if _, ok := res.SourceResults["noabs"]; ok {
		t.Fatal("noabs 源不应出现在 SourceResults 中")
	}
	res, err := s.Search(t.Context(), "q", SearchOptions{Sources: []string{"noabs"}, KeepNoAbstract: true})
	if err != nil || len(res.Papers) != 1 || srcNoAbs.Calls() != 1 {
		t.Fatalf("explicit source ignored: %+v %v", res, err)
	}
}

// ---- 错误精简（FR-IFACE-04）----

func TestShortError_Timeout(t *testing.T) {
	// arxiv 超时：完整错误含 URL，应精简为 timeout
	got := ShortError(`arxiv search: http do: Get "https://export.arxiv.org/api/query?max_results=10&search_query=all%3Afear": context deadline exceeded (Client.Timeout exceeded while awaiting headers)`)
	if got != "timeout" {
		t.Fatalf("got %q", got)
	}
}

func TestShortError_RateLimited(t *testing.T) {
	got := ShortError("semantic_scholar search: HTTP 429")
	if got != "rate limited" {
		t.Fatalf("got %q", got)
	}
}

func TestShortError_Forbidden(t *testing.T) {
	got := ShortError("source search: HTTP 403")
	if got != "forbidden" {
		t.Fatalf("got %q", got)
	}
}

func TestShortError_OtherHTTPStatus(t *testing.T) {
	got := ShortError("arxiv search: HTTP 500")
	if got != "HTTP 500" {
		t.Fatalf("got %q", got)
	}
}

func TestShortError_FallbackOriginal(t *testing.T) {
	// 非网络类错误保留原文（无 URL 噪声可精简）
	got := ShortError("parse atom: unexpected EOF")
	if got != "parse atom: unexpected EOF" {
		t.Fatalf("got %q", got)
	}
}

// ---- mergePapers 行为 ----

func TestMergePapers_PrefersNonEmptyFields(t *testing.T) {
	a := model.Paper{Title: "T", DOI: "10.1/x", Abstract: "", Year: 2020, Source: "alpha"}
	b := model.Paper{Title: "T", DOI: "10.1/x", Abstract: "filled", Year: 0, Source: "beta"}
	merged := mergePapers(a, b)
	if merged.Abstract != "filled" {
		t.Fatalf("应取非空 Abstract，got %q", merged.Abstract)
	}
	if merged.Year != 2020 {
		t.Fatalf("应取非空 Year，got %d", merged.Year)
	}
}

// TestSearch_RequireAbstractPropagated 默认丢弃无摘要论文时，源应收到 RequireAbstract=true
// （支持的源据此把过滤下推到服务端，避免「先截断后过滤」整流为空）。
func TestSearch_RequireAbstractPropagated(t *testing.T) {
	var got bool
	src := &capturingSource{fakeSource: fakeSource{name: "fake", hasAbstract: true}, onOpts: func(o sources.SearchOptions) { got = o.RequireAbstract }}
	s := NewSearcher(newFakeRegistry(src), nil, 5, 0)
	if _, err := s.Search(context.Background(), "q", SearchOptions{MaxResults: 5}); err != nil {
		t.Fatalf("Search: %v", err)
	}
	if !got {
		t.Error("默认应下发 RequireAbstract=true")
	}
	got = false
	if _, err := s.Search(context.Background(), "q", SearchOptions{MaxResults: 5, KeepNoAbstract: true}); err != nil {
		t.Fatalf("Search: %v", err)
	}
	if got {
		t.Error("--keep-no-abstract 时不应下发 RequireAbstract")
	}
}

// TestSearch_FilteredNoAbstractCounted 无摘要过滤的条数必须可见（否则 total=0 无法归因）。
func TestSearch_FilteredNoAbstractCounted(t *testing.T) {
	src := &fakeSource{name: "fake", hasAbstract: true, papers: []model.Paper{
		paperWithAbstract("with", "10.1/a", "abs"),
		paperNoAbstract("without", "10.1/b"),
	}}
	s := NewSearcher(newFakeRegistry(src), nil, 5, 0)
	res, err := s.Search(context.Background(), "q", SearchOptions{MaxResults: 5})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if res.FilteredNoAbstract != 1 {
		t.Errorf("FilteredNoAbstract 应为 1，got %d", res.FilteredNoAbstract)
	}
	if res.Total != 1 {
		t.Errorf("Total 应为 1，got %d", res.Total)
	}
}

// TestSearch_DefaultDisabledSourceSkipped 默认不参与的源（DefaultEnabled=false）不应被扇出。
func TestSearch_DefaultDisabledSourceSkipped(t *testing.T) {
	on := &fakeSource{name: "on", hasAbstract: true}
	off := &defaultDisabledSource{fakeSource: fakeSource{name: "off", hasAbstract: true}}
	s := NewSearcher(newFakeRegistry(on, off), nil, 5, 0)
	if _, err := s.Search(context.Background(), "q", SearchOptions{MaxResults: 5}); err != nil {
		t.Fatalf("Search: %v", err)
	}
	if off.Calls() != 0 {
		t.Error("默认不参与的源不应被调用")
	}
	if on.Calls() != 1 {
		t.Errorf("默认参与的源应被调用一次，got %d", on.Calls())
	}
	// 显式 -s 仍可使用
	if _, err := s.Search(context.Background(), "q", SearchOptions{MaxResults: 5, Sources: []string{"off"}}); err != nil {
		t.Fatalf("Search: %v", err)
	}
	if off.Calls() != 1 {
		t.Errorf("显式指定后应被调用，got %d", off.Calls())
	}
}

// capturingSource 可在 Search 时捕获下游选项的 fake source。
type capturingSource struct {
	fakeSource
	onOpts func(sources.SearchOptions)
}

func (c *capturingSource) Search(ctx context.Context, query string, opts sources.SearchOptions) ([]model.Paper, error) {
	if c.onOpts != nil {
		c.onOpts(opts)
	}
	return c.fakeSource.Search(ctx, query, opts)
}

// defaultDisabledSource 模拟召回能力受限的源（DefaultEnabled=false）。
type defaultDisabledSource struct{ fakeSource }

func (d *defaultDisabledSource) DefaultEnabled() bool { return false }

func TestReviewStableSourceOrder(t *testing.T) {
	a := &fakeSource{name: "a", hasAbstract: true, papers: []model.Paper{paperWithAbstract("Paper", "10.1/test", "included")}}
	b := &fakeSource{name: "b", hasAbstract: true, papers: []model.Paper{paperWithAbstract("Paper", "10.1/test", "excluded")}}
	s := NewSearcher(newFakeRegistry(a, b), nil, 0, 0)
	for _, d := range []time.Duration{0, 40 * time.Millisecond} {
		a.delay = d
		b.delay = 40*time.Millisecond - d
		res, err := s.Search(t.Context(), "paper", SearchOptions{Exclude: []string{"excluded"}})
		if err != nil || res.Total != 1 || res.Papers[0].Abstract != "included" {
			t.Fatalf("order %v: %+v %v", d, res, err)
		}
	}
}

func TestSearchChecksPublicationYearBeforeDedup(t *testing.T) {
	src := &fakeSource{name: "pubmed", hasAbstract: true, papers: []model.Paper{
		{Title: "Online first", DOI: "10.1/same", Year: 2026, Abstract: "A"},
		{Title: "Published", DOI: "10.1/same", Year: 2024, Abstract: "B"},
		{Title: "Older", Year: 2023, Abstract: "C"},
		{Title: "Unknown", Abstract: "D"},
	}}
	s := NewSearcher(newFakeRegistry(src), nil, 0, 0)
	for _, tc := range []struct{ year, since, total, raw int }{
		{2024, 2025, 1, 1}, {0, 2024, 1, 2}, {0, 0, 3, 4},
	} {
		r, err := s.Search(t.Context(), "education", SearchOptions{Year: tc.year, Since: tc.since})
		if err != nil {
			t.Fatal(err)
		}
		if r.Total != tc.total || len(r.SourceResults[src.name]) != tc.raw || (tc.year != 0 && r.Papers[0].Year != tc.year) {
			t.Errorf("year %d since %d: got %d total, %d by source", tc.year, tc.since, r.Total, len(r.SourceResults[src.name]))
		}
	}
}

func TestWorkflowSearchIdentity(t *testing.T) {
	ps := dedupPapers([]model.Paper{{Title: "Editorial", PMID: "1"}, {Title: "Editorial", PMID: "2"}, {Title: "Editorial", PMID: "1", DOI: "https://doi.org/10.1/X"}, {DOI: "10.1/x", Title: "Updated"}})
	if len(ps) != 2 || ps[0].DOI != "10.1/x" {
		t.Errorf("unexpected identity resolution: %+v", ps)
	}
}

func TestSearchSeparatesWeakIdentityAndVersions(t *testing.T) {
	p := model.Paper{Title: "Editorial", Authors: []model.Author{{Family: "Smith"}}, Year: 2020, Venue: "A", PMID: "123", Abstract: "first"}
	q := p
	q.PMID, q.DOI, q.Year, q.Abstract = "", "10.1/x", 2025, "second"
	pre := q
	pre.DocType = model.DocTypePreprint
	for _, ps := range [][]model.Paper{{q, p, pre}, {pre, p, q}} {
		if got := dedupPapers(ps); len(got) != 3 {
			t.Errorf("merged versions: %+v", got)
		}
	}
}

func TestSearchReturnsPreservedMetadata(t *testing.T) {
	store, err := storage.Open(filepath.Join(t.TempDir(), "litkit.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	p := model.Paper{Title: "Study", Source: "pubmed", Abstract: "original", DOI: "10.1/test", Authors: []model.Author{{Family: "Lee"}, {Family: "Smith"}}}
	key, _, err := store.UpsertPaper(p)
	if err != nil {
		t.Fatal(err)
	}
	p.AbstractSource, p.Abstract, p.Authors = "manual", "summary", p.Authors[:1]
	src := &fakeSource{name: "test", hasAbstract: true, papers: []model.Paper{p}}
	res, err := NewSearcher(newFakeRegistry(src), store, 0, 0).Search(t.Context(), "test", SearchOptions{})
	if err != nil || len(res.Papers) != 1 || res.Papers[0].CiteKey != key || res.Papers[0].Abstract != "original" || len(res.Papers[0].Authors) != 2 {
		t.Errorf("search diverged from library: %+v %v", res.Papers, err)
	}
}
