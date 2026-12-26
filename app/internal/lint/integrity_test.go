package lint

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"litkit/internal/model"
	"litkit/internal/storage"
)

// fakeResolver 测试用撤稿解析器：按 DOI 查表返回预置状态。
type fakeResolver struct {
	byDOI map[string]RetractionStatus
	err   error
	calls *int
}

func (f fakeResolver) Resolve(_ context.Context, doi string) (RetractionStatus, error) {
	if f.calls != nil {
		*f.calls++
	}
	if f.err != nil {
		return RetractionStatus{}, f.err
	}
	return f.byDOI[doi], nil
}

func TestRunFilesWithStore_RetractionFiltersAvoidNetwork(t *testing.T) {
	s := newTestStore(t)
	key, _, err := s.UpsertPaper(model.Paper{Title: "Retracted", DOI: "10.1/retracted", Abstract: "abstract"})
	if err != nil {
		t.Fatal(err)
	}
	src := mustParse(t, "本文引用[@"+key+"]。\n")
	for _, tc := range []struct {
		name string
		opts Options
		want int
	}{
		{"punctuation_only", Options{Lang: "zh", Mode: ModeDraft, OnlyCategories: []Category{CatPunctuation}}, 0},
		{"skip_citation", Options{Lang: "zh", Mode: ModeDraft, SkipCategories: []Category{CatCitation}}, 0},
		{"chapter", Options{Lang: "zh", Mode: ModeChapter}, 0},
		{"explicit_rule", Options{Lang: "zh", Mode: ModeDraft, Only: []string{ruleRetracted}}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			resolver := fakeResolver{calls: &calls, byDOI: map[string]RetractionStatus{"10.1/retracted": {Retracted: true}}}
			report, err := RunFilesWithStore([]string{src.Path}, DefaultSpec(), tc.opts, s, resolver)
			if err != nil {
				t.Fatal(err)
			}
			if calls != tc.want || len(violationsOf(report.Files[0], ruleRetracted)) != tc.want {
				t.Fatalf("撤稿筛选应控制实际请求和报告: calls=%d, report=%+v", calls, report)
			}
		})
	}
}

// ---- R5.7 撤稿校验 ----

func TestCheckRetractions_ReportsRetracted(t *testing.T) {
	s := newTestStore(t)
	key, _, err := s.UpsertPaper(model.Paper{Title: "Retracted", DOI: "10.1/retracted", Authors: []model.Author{{Family: "A"}}})
	if err != nil {
		t.Fatalf("UpsertPaper: %v", err)
	}
	resolver := fakeResolver{byDOI: map[string]RetractionStatus{
		"10.1/retracted": {Retracted: true, RetractionDOI: "10.1/decl", Source: "retraction-watch"},
	}}
	src := mustParse(t, "本文引用[@"+key+"]。\n")
	v, summary, err := checkRetractions(t.Context(), []*Source{src}, s, resolver)
	if err != nil {
		t.Fatal(err)
	}
	if summary.Checked != 1 || summary.Unknown != 0 {
		t.Fatalf("撤稿检查统计不符: %+v", summary)
	}
	if len(v) != 1 {
		t.Fatalf("已撤稿应报 1 条 R5.7，got %d: %+v", len(v), v)
	}
	if v[0].v.RuleID != ruleRetracted {
		t.Errorf("RuleID 应为 %s，got %s", ruleRetracted, v[0].v.RuleID)
	}
}

// TestCheckRetractions_DedupAcrossFiles 同一被撤稿文献在多文件多次引用 → 仅首次出现处报一条。
func TestCheckRetractions_DedupAcrossFiles(t *testing.T) {
	s := newTestStore(t)
	key, _, err := s.UpsertPaper(model.Paper{Title: "Retracted", DOI: "10.1/retracted"})
	if err != nil {
		t.Fatalf("UpsertPaper: %v", err)
	}
	resolver := fakeResolver{byDOI: map[string]RetractionStatus{"10.1/retracted": {Retracted: true, RetractionDOI: "10.1/decl"}}}
	// 两个文件都引用同一篇被撤稿文献
	file1 := mustParse(t, "第一章引用[@"+key+"]。\n")
	file2 := mustParse(t, "第二章再次引用[@"+key+"]。\n")
	v, summary, err := checkRetractions(t.Context(), []*Source{file1, file2}, s, resolver)
	if err != nil {
		t.Fatal(err)
	}
	if summary.Checked != 1 {
		t.Fatalf("同一 DOI 应只查询一次: %+v", summary)
	}
	if len(v) != 1 {
		t.Fatalf("同一撤稿文献跨文件应只报 1 条，got %d: %+v", len(v), v)
	}
	if v[0].file != 0 {
		t.Errorf("应在首次出现文件(file=0)归属，got file=%d", v[0].file)
	}
}

func TestCheckRetractions_SkipsUnretractedAndNoDOI(t *testing.T) {
	s := newTestStore(t)
	okKey, _, _ := s.UpsertPaper(model.Paper{Title: "Fine", DOI: "10.1/fine"})
	// 无 DOI 论文（获取 citeKey 但无 DOI 无法查撤稿）
	noDOIKey, _, _ := s.UpsertPaper(model.Paper{Title: "NoDOI", Year: 2020})
	resolver := fakeResolver{byDOI: map[string]RetractionStatus{}}
	src := mustParse(t, "引用[@"+okKey+"]与[@"+noDOIKey+"]。\n")
	got, summary, err := checkRetractions(t.Context(), []*Source{src}, s, resolver)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Errorf("未撤稿/无 DOI 不应报 R5.7，got %v", got)
	}
	if summary.Checked != 1 || summary.Skipped != 1 {
		t.Errorf("成功查询与无 DOI 跳过统计应分别为 1: %+v", summary)
	}
}

func TestCheckRetractions_NilStoreNoResolve(t *testing.T) {
	src := mustParse(t, "引用[@k]。\n")
	if got, _, err := checkRetractions(t.Context(), []*Source{src}, nil, fakeResolver{}); err != nil || len(got) != 0 {
		t.Errorf("store 为 nil 应跳过，got %v, err=%v", got, err)
	}
	if got, _, err := checkRetractions(t.Context(), []*Source{src}, newTestStore(t), nil); err != nil || len(got) != 0 {
		t.Errorf("resolver 为 nil 应跳过，got %v, err=%v", got, err)
	}
}

func TestCheckRetractions_NetworkErrorIsUnknown(t *testing.T) {
	s := newTestStore(t)
	key, _, _ := s.UpsertPaper(model.Paper{Title: "X", DOI: "10.1/x"})
	src := mustParse(t, "引用[@"+key+"]。\n")
	got, summary, err := checkRetractions(t.Context(), []*Source{src}, s, fakeResolver{err: errors.New("network unavailable")})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Errorf("查询失败不应判定为已撤稿，got %v", got)
	}
	if summary.Checked != 0 || summary.Unknown != 1 || len(summary.UnknownCiteKeys) != 1 || summary.UnknownCiteKeys[0] != key {
		t.Errorf("网络失败必须记录为 unknown: %+v", summary)
	}
}

type blockingResolver struct{ started chan struct{} }

func (r blockingResolver) Resolve(ctx context.Context, _ string) (RetractionStatus, error) {
	close(r.started)
	<-ctx.Done()
	return RetractionStatus{}, ctx.Err()
}

func TestCheckRetractions_ContextCancellationStopsNetwork(t *testing.T) {
	s := newTestStore(t)
	key, _, _ := s.UpsertPaper(model.Paper{Title: "X", DOI: "10.1/x"})
	src := mustParse(t, "引用[@"+key+"]。\n")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	resolver := blockingResolver{started: make(chan struct{})}
	done := make(chan error, 1)
	go func() {
		_, _, err := checkRetractions(ctx, []*Source{src}, s, resolver)
		done <- err
	}()
	<-resolver.started
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("应传播 context 取消，got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("撤稿查询未响应 context 取消")
	}
}

func TestRunFilesWithStore_UnknownRetractionDoesNotPass(t *testing.T) {
	s := newTestStore(t)
	key, _, _ := s.UpsertPaper(model.Paper{Title: "X", DOI: "10.1/x"})
	path := filepath.Join(t.TempDir(), "doc.md")
	if err := os.WriteFile(path, []byte("正文引用[@"+key+"]。\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	rep, err := RunFilesWithStoreContext(t.Context(), []string{path}, DefaultSpec(),
		Options{Lang: "zh", Mode: ModeDraft, Only: []string{ruleRetracted}}, s, fakeResolver{err: errors.New("offline")})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Passed || rep.ExitHint != exitManualReview {
		t.Fatalf("撤稿状态未知不得表现为通过: %+v", rep)
	}
	if rep.Retractions == nil || rep.Retractions.Unknown != 1 {
		t.Fatalf("报告应包含 unknown 状态: %+v", rep.Retractions)
	}
}

// ---- R5.8 引用时效 + R5.9 自引比例 ----

func TestRunFilesWithStore_InlineCodeSkipsCitationIO(t *testing.T) {
	s := newTestStore(t)
	key, _, _ := s.UpsertPaper(model.Paper{Title: "X", DOI: "10.1/x"})
	path := filepath.Join(t.TempDir(), "doc.md")
	cite := "[" + "@" + key + "]"
	content := "示例 `" + cite + "` 与 `[@missing]`。\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	calls := 0
	resolver := fakeResolver{calls: &calls}
	opts := Options{Lang: "zh", Mode: ModeDraft, Only: []string{ruleCiteExists, ruleRetracted}}
	rep, err := RunFilesWithStoreContext(t.Context(), []string{path}, DefaultSpec(), opts, s, resolver)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 0 || len(rep.Files[0].Violations) != 0 || !rep.Passed {
		t.Fatalf("inline code 中的引用不应查库或联网: calls=%d report=%+v", calls, rep)
	}
}

// makeStoreWith 建库并入库若干论文，返回 citeKey→paper 的关系与全部 key。
func makeStoreWith(t *testing.T, papers []model.Paper) (*storage.Store, []string) {
	t.Helper()
	s := newTestStore(t)
	keys := make([]string, 0, len(papers))
	for _, p := range papers {
		k, _, err := s.UpsertPaper(p)
		if err != nil {
			t.Fatalf("UpsertPaper: %v", err)
		}
		keys = append(keys, k)
	}
	return s, keys
}

func TestCheckCitationHealth_Age(t *testing.T) {
	s, keys := makeStoreWith(t, []model.Paper{
		{Title: "Old", Year: 2000, DOI: "10.1/old"},
		{Title: "Recent", Year: 2021, DOI: "10.1/recent"},
	})
	spec := DefaultSpec()
	spec.Citation.MaxAgeYears = 10 // 截止 baselineYear-10
	src := mustParse(t, "引用[@"+keys[0]+"]与[@"+keys[1]+"]。\n")
	got, _ := checkCitationHealth([]*Source{src}, s, spec, 2026)
	if len(got) != 1 {
		t.Fatalf("应报 1 条 R5.8，got %d: %+v", len(got), got)
	}
	if got[0].v.RuleID != ruleCurrency {
		t.Errorf("RuleID 应为 %s，got %s", ruleCurrency, got[0].v.RuleID)
	}
}

func TestCheckCitationHealth_SelfCite(t *testing.T) {
	s, keys := makeStoreWith(t, []model.Paper{
		{Title: "Mine", Year: 2021, Authors: []model.Author{{Family: "Wang", Given: "Xin"}, {Given: "Xia", Family: "Li"}}},
		{Title: "Other", Year: 2021, Authors: []model.Author{{Family: "Smith"}}},
		{Title: "Other2", Year: 2021, Authors: []model.Author{{Family: "Jones"}}},
	})
	spec := DefaultSpec()
	spec.Citation.MaxAgeYears = 10 // 避免年份干扰 R5.8
	spec.Citation.SelfCitationAuthors = []string{"Wang Xin"}
	src := mustParse(t, "引用[@"+keys[0]+"]、[@"+keys[1]+"]、[@"+keys[2]+"]。\n")
	got, _ := checkCitationHealth([]*Source{src}, s, spec, 2026)
	// 自引 1/3≈33% > 默认 15% → 1 条 R5.9
	found := false
	for _, h := range got {
		if h.v.RuleID == ruleSelfCite {
			found = true
		}
	}
	if !found {
		t.Fatalf("应报 R5.9，got %+v", got)
	}
}

func TestCheckCitationHealth_RecencySummary(t *testing.T) {
	s, keys := makeStoreWith(t, []model.Paper{
		{Title: "New", Year: 2024, DOI: "10.1/new"},   // 距今 2 年 → within5
		{Title: "Mid", Year: 2019, DOI: "10.1/mid"},   // 距今 7 年 → (>5,10] 档
		{Title: "Mid2", Year: 2018, DOI: "10.1/mid2"}, // 距今 8 年 → (>5,10] 档
		{Title: "Old", Year: 2010, DOI: "10.1/old"},   // 距今 16 年 → >10 档
		{Title: "NoYear", DOI: "10.1/noyear"},         // 无年份，不计入
	})
	spec := DefaultSpec()
	spec.Citation.MaxAgeYears = 10
	spec.Citation.WarnAgeYears = 5
	src := mustParse(t, "引用[@"+keys[0]+"]、[@"+keys[1]+"]、[@"+keys[2]+"]、[@"+keys[3]+"]、[@"+keys[4]+"]。\n")
	got, rec := checkCitationHealth([]*Source{src}, s, spec, 2026)
	if rec == nil {
		t.Fatal("应返回时效统计")
	}
	if rec.Total != 4 || rec.Within5 != 1 || rec.Over5 != 3 || rec.Over10 != 1 {
		t.Errorf("分档计数不符：%+v", rec)
	}
	if rec.RecentRatio != 0.25 {
		t.Errorf("近5年占比应为 0.25，got %.2f", rec.RecentRatio)
	}
	// 存在超警告档文献时，须附"仅报告，非建议替换"说明
	if rec.Note == "" {
		t.Error("存在距今超过 5 年文献时，recency 应附带说明（仅报告，非建议替换）")
	}
	// 违规：1 条 >10y 逐篇 + 1 条 5-10y 聚合 = 2 条 R5.8
	r58 := 0
	for _, h := range got {
		if h.v.RuleID == ruleCurrency {
			r58++
		}
	}
	if r58 != 2 {
		t.Errorf("应报 2 条 R5.8（1 逐篇 + 1 聚合），got %d: %+v", r58, got)
	}
}

func TestCheckCitationHealth_NoSelfCiteConfigured(t *testing.T) {
	s, keys := makeStoreWith(t, []model.Paper{
		{Title: "Mine", Year: 2021, Authors: []model.Author{{Family: "Wang"}}},
		{Title: "O2", Year: 2021, Authors: []model.Author{{Family: "Smith"}}},
	})
	spec := DefaultSpec()
	spec.Citation.SelfCitationAuthors = []string{} // 未启用
	src := mustParse(t, "引用[@"+keys[0]+"]、[@"+keys[1]+"]。\n")
	got, _ := checkCitationHealth([]*Source{src}, s, spec, 2026)
	for _, h := range got {
		if h.v.RuleID == ruleSelfCite {
			t.Fatalf("未配置自引作者不应报 R5.9，got %+v", got)
		}
	}
}

// ---- RunFilesWithStore + fake resolver：R5.7→A 提升 exitHint ----

func TestRunFilesWithStore_RetractionPromotesToFix(t *testing.T) {
	s, keys := makeStoreWith(t, []model.Paper{{Title: "Retracted", DOI: "10.1/retracted"}})
	resolver := fakeResolver{byDOI: map[string]RetractionStatus{"10.1/retracted": {Retracted: true}}}
	dir := t.TempDir()
	path := filepath.Join(dir, "doc.md")
	if err := os.WriteFile(path, []byte("正文引用[@"+keys[0]+"]。\n"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	rep, err := RunFilesWithStore([]string{path}, DefaultSpec(), Options{Lang: "zh", Mode: ModeDraft}, s, resolver)
	if err != nil {
		t.Fatalf("RunFilesWithStore: %v", err)
	}
	if rep.ExitHint != "fix_and_rerun" || rep.Passed {
		t.Errorf("撤稿应提升为 fix_and_rerun，got %s passed=%v", rep.ExitHint, rep.Passed)
	}
	_ = keys
}

func TestReviewPendingIdentifiers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "doc.md")
	if err := os.WriteFile(path, []byte("正文[@doi:10.1/x]。"), 0o600); err != nil {
		t.Fatal(err)
	}
	rep, err := RunFilesWithStoreContext(t.Context(), []string{path}, DefaultSpec(), Options{Lang: "zh", Mode: ModeFinal, Only: []string{ruleCiteExists, ruleRetracted}}, newTestStore(t), fakeResolver{})
	if err != nil || rep.Passed || rep.ExitHint != exitManualReview || rep.Retractions == nil || rep.Retractions.Skipped != 1 {
		t.Fatalf("unverified: %+v %v", rep, err)
	}
}

func TestCitationHealthNormalizesKeysAndChecksAuthorIdentity(t *testing.T) {
	s, keys := makeStoreWith(t, []model.Paper{{Title: "One", Year: 2025, Authors: []model.Author{{Family: "Wang", Given: "Xin"}}}})
	src := mustParse(t, "引用[@"+strings.ToUpper(keys[0])+"]和[@"+strings.ToLower(keys[0])+"]。")
	spec := DefaultSpec()
	for author, hits := range map[string]int{"Wang": 0, "Wang Hui": 0, "Wang Xin": 1} {
		spec.Citation.SelfCitationAuthors = []string{author}
		got, rec := checkCitationHealth([]*Source{src}, s, spec, 2026)
		if len(got) != hits || rec.Total != 1 {
			t.Errorf("author %q: %+v %+v", author, got, rec)
		}
	}
}
