package core

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"litkit/internal/model"
)

// fakeStore 手稿流水线的内存存储替身：UpsertPaper 模拟入库（无 citeKey 时生成一个）。
type fakeStore struct {
	papers map[string]model.Paper // citeKey → paper
	next   int
}

func newFakeStore() *fakeStore {
	return &fakeStore{papers: make(map[string]model.Paper)}
}

func (f *fakeStore) GetByCiteKey(citeKey string) (*model.Paper, error) {
	p, ok := f.papers[citeKey]
	if !ok {
		return nil, nil
	}
	cp := p
	return &cp, nil
}

func (f *fakeStore) UpsertPaper(p model.Paper) (string, bool, error) {
	if p.CiteKey == "" {
		f.next++
		p.CiteKey = fmt.Sprintf("auto%d", f.next)
	}
	f.papers[p.CiteKey] = p
	return p.CiteKey, true, nil
}

// mustPaper 构造带稳定 ID 的论文（ID 由 ComputeID 生成）。
func mustPaper(citeKey, title string, year int, authors []model.Author, doi string) model.Paper {
	p := model.Paper{Abstract: "sample", CiteKey: citeKey, Title: title, Authors: authors, Year: year, DOI: doi, DocType: model.DocTypeArticle}
	p.ID = p.ComputeID()
	return p
}

var (
	pOne = mustPaper("a1", "Attention Is All You Need", 2017, []model.Author{{Given: "Ashish", Family: "Vaswani"}}, "10.1/one")
	pTwo = mustPaper("a2", "Deep Learning", 2015, []model.Author{{Given: "Yoshua", Family: "Bengio"}}, "10.2/two")
)

// process 解析并渲染手稿，返回正式样式结果。
func process(t *testing.T, store PaperStore, fetcher Fetcher, src, styleName string) *ManuscriptResult {
	t.Helper()
	resolved, err := ResolveManuscript(context.Background(), store, fetcher, src)
	if err != nil {
		t.Fatalf("ResolveManuscript err = %v", err)
	}
	res, err := FormatManuscript(resolved, mustStyle(t, "zh", styleName))
	if err != nil {
		t.Fatalf("FormatManuscript err = %v", err)
	}
	return res
}

func TestFormatManuscript_GB7714(t *testing.T) {
	store := newFakeStore()
	store.papers["a1"] = pOne
	store.papers["a2"] = pTwo

	res := process(t, store, nil, "前文 [@a1] 与 [@a2] 后文。", "gb7714-2025")
	if res.Text != "前文 [1] 与 [2] 后文。" {
		t.Errorf("Text = %q，期望 %q", res.Text, "前文 [1] 与 [2] 后文。")
	}
	if len(res.Papers) != 2 || res.Papers[0].CiteKey != "a1" || res.Papers[1].CiteKey != "a2" {
		t.Errorf("Papers 顺序错误：%+v", res.Papers)
	}
	if res.CitationMap["a1"] != "[1]" || res.CitationMap["a2"] != "[2]" {
		t.Errorf("CitationMap = %v，期望 {a1:[1] a2:[2]}", res.CitationMap)
	}
	if len(res.Unresolved) != 0 {
		t.Errorf("Unresolved 应为空：%v", res.Unresolved)
	}
	if len(res.Bibliography) != 2 {
		t.Errorf("Bibliography 应有 2 条，实际 %d", len(res.Bibliography))
	}
}

func TestFormatManuscript_DuplicateToken(t *testing.T) {
	store := newFakeStore()
	store.papers["a1"] = pOne

	res := process(t, store, nil, "[@a1] 与 [@a1]", "gb7714-2025")
	if res.Text != "[1] 与 [1]" {
		t.Errorf("Text = %q，期望 %q", res.Text, "[1] 与 [1]")
	}
	if len(res.Papers) != 1 {
		t.Errorf("Papers 应去重为 1 篇，实际 %d 篇", len(res.Papers))
	}
	if res.CitationMap["a1"] != "[1]" {
		t.Errorf("CitationMap = %v，期望 {a1:[1]}", res.CitationMap)
	}
}

func TestFormatManuscript_Unresolved(t *testing.T) {
	res := process(t, newFakeStore(), nil, "见 [@zzz]。", "gb7714-2025")
	if len(res.Unresolved) != 1 || res.Unresolved[0] != "zzz" {
		t.Errorf("Unresolved = %v，期望 [zzz]", res.Unresolved)
	}
	if res.Text != "见 [@zzz]。" {
		t.Errorf("Text = %q，期望保留原占位符不动", res.Text)
	}
	if len(res.Papers) != 0 || len(res.CitationMap) != 0 {
		t.Errorf("Papers/CitationMap 应为空：%v %v", res.Papers, res.CitationMap)
	}
}

func TestFormatManuscript_APAInline(t *testing.T) {
	store := newFakeStore()
	store.papers["v3"] = mustPaper("v3", "Attention", 2017, []model.Author{{Family: "Vaswani"}, {Family: "Shazeer"}, {Family: "Parmar"}}, "10.3/v3")
	store.papers["v2"] = mustPaper("v2", "Neural", 2017, []model.Author{{Family: "Vaswani"}, {Family: "Shazeer"}}, "10.4/v2")

	res := process(t, store, nil, "[@v3] 与 [@v2]", "apa")
	want := "(Vaswani et al., 2017) 与 (Vaswani & Shazeer, 2017)"
	if res.Text != want {
		t.Errorf("Text = %q，期望 %q", res.Text, want)
	}
}

func TestFormatManuscript_CaseInsensitiveCiteKey(t *testing.T) {
	store := newFakeStore()
	store.papers["ABC"] = mustPaper("ABC", "Alpha", 2020, []model.Author{{Family: "A"}}, "10.5/alpha")

	res := process(t, store, nil, "[@abc]", "gb7714-2025")
	if res.Text != "[1]" {
		t.Errorf("Text = %q，期望 %q", res.Text, "[1]")
	}
	if len(res.Unresolved) != 0 {
		t.Errorf("Unresolved = %v，期望空", res.Unresolved)
	}
}

func TestFormatPreview(t *testing.T) {
	store := newFakeStore()
	store.papers["a1"] = pOne // 有 DOI
	store.papers["a2"] = mustPaper("a2", "No DOI Paper", 2019, []model.Author{{Family: "Smith"}}, "")

	resolved, err := ResolveManuscript(context.Background(), store, nil, "前文 [@a1] 与 [@a2]。")
	if err != nil {
		t.Fatalf("ResolveManuscript err = %v", err)
	}
	res := FormatPreview(resolved)
	want := "前文 [@doi:10.1/one — Attention Is All You Need] 与 [@No DOI Paper]。"
	if res.Text != want {
		t.Errorf("Text = %q，期望 %q", res.Text, want)
	}
	if res.CitationMap["a1"] != "[@doi:10.1/one — Attention Is All You Need]" {
		t.Errorf("CitationMap[a1] = %q", res.CitationMap["a1"])
	}
	if len(res.Bibliography) != 2 {
		t.Errorf("preview 核对清单应有 2 条，实际 %d", len(res.Bibliography))
	}
}

func TestWriteManuscriptOutputs_AllStylesGetReferenceList(t *testing.T) {
	store := newFakeStore()
	store.papers["a1"] = pOne
	resolved, err := ResolveManuscript(context.Background(), store, nil, "[@a1]")
	if err != nil {
		t.Fatalf("ResolveManuscript err = %v", err)
	}
	res := FormatPreview(resolved)
	ts := "20260805_120000"
	files, err := WriteManuscriptOutputs(t.TempDir(), "manuscript", ts, res, "参考文献")
	if err != nil {
		t.Fatalf("WriteManuscriptOutputs err = %v", err)
	}
	path, ok := files[ManuscriptFormatted]
	if !ok {
		t.Fatalf("应生成 %s", ManuscriptFormatted)
	}
	b, _ := os.ReadFile(path)
	content := string(b)
	if !strings.Contains(content, "参考文献") {
		t.Errorf("preview 模式 formatted.md 也应含参考文献列表")
	}
	if !strings.Contains(content, "[1]") {
		t.Errorf("preview 模式 formatted.md 应含编号引用")
	}
	refsFile := filepath.Join(filepath.Dir(path), "manuscript_"+ts+".txt")
	if _, err := os.Stat(refsFile); err == nil {
		t.Errorf("references.txt 不应生成")
	}
}

// 英文模式的文末文献节标题应为 References 而非中文标题。
func TestFormattedHeadingEnglishStyles(t *testing.T) {
	store := newFakeStore()
	store.papers["a1"] = pOne

	for _, name := range []string{"apa", "ieee"} {
		resolved, err := ResolveManuscript(context.Background(), store, nil, "前文 [@a1] 后文。")
		if err != nil {
			t.Fatalf("%s: ResolveManuscript err = %v", name, err)
		}
		res, err := FormatManuscript(resolved, mustStyle(t, "en", name))
		if err != nil {
			t.Fatalf("%s: FormatManuscript err = %v", name, err)
		}
		files, err := WriteManuscriptOutputs(t.TempDir(), "manuscript", "20260924_120000", res, RefListHeading("en"))
		if err != nil {
			t.Fatalf("%s: WriteManuscriptOutputs err = %v", name, err)
		}
		b, _ := os.ReadFile(files[ManuscriptFormatted])
		content := string(b)
		if !strings.Contains(content, "# References") {
			t.Errorf("%s: formatted.md 应含 # References 标题，got:\n%s", name, content)
		}
		if strings.Contains(content, "参考文献") {
			t.Errorf("%s: 英文模式不应出现中文标题“参考文献”", name)
		}
	}
}

func TestWriteManuscriptOutputs_FailureLeavesNoPartialFiles(t *testing.T) {
	outDir := t.TempDir()
	mdPath := filepath.Join(outDir, "draft_stamp.md")
	if err := os.WriteFile(mdPath, []byte("old manuscript"), 0o600); err != nil {
		t.Fatal(err)
	}
	// 预先让第二个目标成为目录：旧实现会先覆盖 md，再在 bib 处失败。
	if err := os.Mkdir(filepath.Join(outDir, "draft_stamp.bib"), 0o700); err != nil {
		t.Fatal(err)
	}
	res := &ManuscriptResult{Text: "body", Papers: []model.Paper{pOne}}
	if _, err := WriteManuscriptOutputs(outDir, "draft", "stamp", res, "参考文献"); err == nil {
		t.Fatal("目标路径不可写时应返回错误")
	}
	for _, name := range []string{"draft_stamp.ris"} {
		if _, err := os.Stat(filepath.Join(outDir, name)); !os.IsNotExist(err) {
			t.Errorf("失败后不应遗留 %s，err=%v", name, err)
		}
	}
	if got, err := os.ReadFile(mdPath); err != nil || string(got) != "old manuscript" {
		t.Fatalf("失败后应保留原 md，got %q, err=%v", got, err)
	}
	entries, err := os.ReadDir(outDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || !entries[0].IsDir() {
		t.Fatalf("失败后不应遗留临时文件：%+v", entries)
	}
}

func TestWritePreviewOutput(t *testing.T) {
	store := newFakeStore()
	store.papers["a1"] = pOne
	store.papers["a2"] = mustPaper("a2", "No DOI Paper", 2019, []model.Author{{Family: "Smith"}}, "")

	resolved, err := ResolveManuscript(context.Background(), store, nil, "前文 [@a1] 与 [@a2]。")
	if err != nil {
		t.Fatalf("ResolveManuscript err = %v", err)
	}
	res := FormatPreview(resolved)
	ts := "20260830_120000"
	p, err := WritePreviewOutput(t.TempDir(), "manuscript", ts, res, "参考文献")
	if err != nil {
		t.Fatalf("WritePreviewOutput err = %v", err)
	}
	if base := filepath.Base(p); base != "manuscript_"+ts+".preview.md" {
		t.Errorf("preview 文件名 = %q，期望 %s", base, "manuscript_"+ts+".preview.md")
	}
	b, _ := os.ReadFile(p)
	content := string(b)
	if !strings.Contains(content, "[@doi:10.1/one") {
		t.Errorf("preview md 正文应含自描述标记，got:\n%s", content)
	}
	if !strings.Contains(content, "参考文献") {
		t.Errorf("preview md 文末应含参考文献列表，got:\n%s", content)
	}
}

// ---- 引用簇（相邻引用由 CSL 合并/排序）----

func TestFormatManuscript_ClusterConsecutive(t *testing.T) {
	store := newFakeStore()
	store.papers["a1"] = pOne
	store.papers["a2"] = pTwo
	store.papers["a3"] = mustPaper("a3", "Paper Three", 2019, []model.Author{{Family: "Wang"}}, "10.3/three")

	res := process(t, store, nil, "[@a1][@a2][@a3]", "gb7714-2025")
	if res.Text != "[1-3]" {
		t.Errorf("Text = %q, want [1-3]", res.Text)
	}
	if res.CitationMap["a1"] != "[1-3]" {
		t.Errorf("CitationMap[a1] = %q, want [1-3]", res.CitationMap["a1"])
	}
}

func TestFormatManuscript_ClusterNonConsecutive(t *testing.T) {
	store := newFakeStore()
	store.papers["a1"] = pOne
	store.papers["a2"] = pTwo
	store.papers["a3"] = mustPaper("a3", "Paper Three", 2019, []model.Author{{Family: "Wang"}}, "10.3/three")

	res := process(t, store, nil, "[@a1] x [@a2] x [@a1][@a3]", "gb7714-2025")
	want := "[1] x [2] x [1,3]"
	if res.Text != want {
		t.Errorf("Text = %q, want %q", res.Text, want)
	}
}

func TestFormatManuscript_ClusterMixed(t *testing.T) {
	store := newFakeStore()
	store.papers["a1"] = pOne
	store.papers["a2"] = pTwo
	store.papers["a3"] = mustPaper("a3", "Paper Three", 2019, []model.Author{{Family: "Wang"}}, "10.3/three")
	store.papers["a4"] = mustPaper("a4", "Paper Four", 2020, []model.Author{{Family: "Li"}}, "10.4/four")
	store.papers["a5"] = mustPaper("a5", "Paper Five", 2021, []model.Author{{Family: "Zhang"}}, "10.5/five")

	res := process(t, store, nil, "[@a1] x [@a2] x [@a1][@a3][@a4][@a5]", "gb7714-2025")
	want := "[1] x [2] x [1,3-5]"
	if res.Text != want {
		t.Errorf("Text = %q, want %q", res.Text, want)
	}
}

func TestFormatManuscript_ClusterSpaceSeparated(t *testing.T) {
	store := newFakeStore()
	store.papers["a1"] = pOne
	store.papers["a2"] = pTwo

	res := process(t, store, nil, "[@a1] [@a2]", "gb7714-2025")
	if res.Text != "[1,2]" {
		t.Errorf("Text = %q, want [1,2]", res.Text)
	}
}

func TestFormatManuscript_ClusterUnresolvedBreaksGroup(t *testing.T) {
	store := newFakeStore()
	store.papers["a1"] = pOne
	store.papers["a2"] = pTwo

	res := process(t, store, nil, "[@a1][@zzz][@a2]", "gb7714-2025")
	want := "[1][@zzz][2]"
	if res.Text != want {
		t.Errorf("Text = %q, want %q", res.Text, want)
	}
}

func TestFormatManuscript_ClusterIEEE(t *testing.T) {
	store := newFakeStore()
	store.papers["a1"] = pOne
	store.papers["a2"] = pTwo
	store.papers["a3"] = mustPaper("a3", "Paper Three", 2019, []model.Author{{Family: "Wang"}}, "10.3/three")

	res := process(t, store, nil, "[@a1][@a2][@a3]", "ieee")
	if res.Text != "[1], [2], [3]" {
		t.Errorf("Text = %q, want %q", res.Text, "[1], [2], [3]")
	}
}

func TestFormatManuscript_ClusterAPA(t *testing.T) {
	store := newFakeStore()
	store.papers["a1"] = pOne
	store.papers["a2"] = pTwo

	res := process(t, store, nil, "[@a1][@a2]", "apa")
	// APA 会按作者字母序重排同一引用簇。
	want := "(Bengio, 2015; Vaswani, 2017)"
	if res.Text != want {
		t.Errorf("Text = %q, want %q", res.Text, want)
	}
}

func TestResolveManuscript_NilStore(t *testing.T) {
	if _, err := ResolveManuscript(context.Background(), nil, nil, "[@a1]"); err == nil {
		t.Fatal("nil store 应返回错误而不是 panic")
	}
}

func TestFormatManuscript_ClusterDuplicateToken(t *testing.T) {
	store := newFakeStore()
	store.papers["a1"] = pOne

	res := process(t, store, nil, "[@a1] [@a1]", "gb7714-2025")
	if res.Text != "[1]" {
		t.Errorf("Text = %q，同一论文的重复引用应去重为 [1]", res.Text)
	}
}

// fakeFetcher 可配置反查结果与错误的 Fetcher 替身。
type fakeFetcher struct {
	paper  *model.Paper
	err    error
	called int
}

func (f *fakeFetcher) Fetch(_ context.Context, idType, identifier string) (*model.Paper, error) {
	f.called++
	if f.err != nil {
		return nil, f.err
	}
	return f.paper, nil
}

// fakeErrStore 在 GetByCiteKey / UpsertPaper 上返回可配置错误的存储替身。
type fakeErrStore struct {
	*fakeStore
	getErr    error
	upsertErr error
}

func (f *fakeErrStore) GetByCiteKey(citeKey string) (*model.Paper, error) {
	if f.getErr != nil {
		return nil, f.getErr
	}
	return f.fakeStore.GetByCiteKey(citeKey)
}

func (f *fakeErrStore) UpsertPaper(p model.Paper) (string, bool, error) {
	if f.upsertErr != nil {
		return "", false, f.upsertErr
	}
	return f.fakeStore.UpsertPaper(p)
}

func TestResolveManuscript_PropagatesRuntimeErrors(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name  string
		store PaperStore
		fetch Fetcher
		src   string
	}{
		{
			name:  "GetByCiteKey 错误",
			store: &fakeErrStore{fakeStore: newFakeStore(), getErr: errors.New("db locked")},
			fetch: nil,
			src:   "[@a1]",
		},
		{
			name:  "Fetch 反查错误",
			store: newFakeStore(),
			fetch: &fakeFetcher{err: errors.New("network down")},
			src:   "[@doi:10.1/x]",
		},
		{
			name:  "UpsertPaper 错误",
			store: &fakeErrStore{fakeStore: newFakeStore(), upsertErr: errors.New("disk full")},
			fetch: &fakeFetcher{paper: &pOne},
			src:   "[@doi:10.1/one]",
		},
	}
	for _, tc := range cases {
		_, err := ResolveManuscript(ctx, tc.store, tc.fetch, tc.src)
		if err == nil {
			t.Errorf("%s: 运行错误应向上返回，而不是记为 Unresolved", tc.name)
		}
	}
}

func TestResolveManuscript_FetchMissIsUnresolved(t *testing.T) {
	// 反查返回 (nil, nil)（未命中）仍应记入 Unresolved 而不报错
	store := newFakeStore()
	resolved, err := ResolveManuscript(context.Background(), store, &fakeFetcher{}, "[@doi:10.1/none]")
	if err != nil {
		t.Fatalf("未命中不应报错: %v", err)
	}
	if len(resolved.Unresolved) != 1 || resolved.Unresolved[0] != "doi:10.1/none" {
		t.Errorf("Unresolved = %v, want [doi:10.1/none]", resolved.Unresolved)
	}
}

func TestResolveManuscript_CodeSpansStayLiteral(t *testing.T) {
	store := newFakeStore()
	store.papers["a1"] = pOne
	fetcher := &fakeFetcher{paper: &pTwo}
	src := "正文 [@a1]。\n\n行内 `[@doi:10.2/two]`。\n\n```markdown\n[@a1][@doi:10.2/two]\n```\n\n    [@doi:10.2/two]\n"
	resolved, err := ResolveManuscript(context.Background(), store, fetcher, src)
	if err != nil {
		t.Fatal(err)
	}
	if resolved.Source != src {
		t.Fatalf("代码区域不应被改写：\n%s", resolved.Source)
	}
	if len(resolved.Items) != 1 || len(resolved.Papers) != 1 || len(resolved.Unresolved) != 0 {
		t.Fatalf("只应解析正文引用：items=%+v papers=%+v unresolved=%v", resolved.Items, resolved.Papers, resolved.Unresolved)
	}
	if fetcher.called != 0 {
		t.Fatalf("代码区域不应触发反查，calls=%d", fetcher.called)
	}
	if got := FormatPreview(resolved).Text; got != "正文 [@doi:10.1/one — Attention Is All You Need]。\n\n行内 `[@doi:10.2/two]`。\n\n```markdown\n[@a1][@doi:10.2/two]\n```\n\n    [@doi:10.2/two]\n" {
		t.Fatalf("渲染后代码区域应保持原样：\n%s", got)
	}
}

func TestResolveManuscript_RepeatedPrefixedTokenFetchesOnce(t *testing.T) {
	fetcher := &fakeFetcher{paper: &pOne}
	resolved, err := ResolveManuscript(context.Background(), newFakeStore(), fetcher, "[@doi:10.1/one] 与 [@doi:10.1/one]")
	if err != nil {
		t.Fatal(err)
	}
	if fetcher.called != 1 {
		t.Fatalf("相同 token 应复用反查结果，calls=%d", fetcher.called)
	}
	if len(resolved.Papers) != 1 || len(resolved.Items) != 2 {
		t.Fatalf("重复引用应复用同一论文：papers=%d items=%d", len(resolved.Papers), len(resolved.Items))
	}
}

func TestResolveCiteGroups_PrefixedTokenKeepsComma(t *testing.T) {
	res, err := ResolveManuscript(t.Context(), newFakeStore(), nil, "[@title:Smith, J. 2024][@abc,def]")
	if err != nil || len(res.Items) != 3 || res.Items[0].Token != "title:Smith, J. 2024" || res.Items[2].Token != "def" {
		t.Fatalf("tokens: %+v %v", res, err)
	}
}

// 子进程环境过滤必须大小写不敏感（Windows 环境变量名不区分大小写）。
func TestEnvWithoutLitkit_caseInsensitive(t *testing.T) {
	env := []string{"PATH=/bin", "litkit_llm_api_key=secret", "LITKIT_PUBMED_API_KEY=k", "HOME=/root"}
	got := envWithoutLitkit(env)
	for _, kv := range got {
		if strings.HasPrefix(strings.ToUpper(kv), "LITKIT_") {
			t.Errorf("不应保留 litkit 配置：%q", kv)
		}
	}
	if len(got) != 2 {
		t.Errorf("应只保留非 litkit 变量，got %v", got)
	}
}

// 投稿版 + 映射文件应能逐字节还原草稿正文（含引用簇与重复引用）。
func TestWriteManuscriptOutputs_RestoreRoundTrip(t *testing.T) {
	store := newFakeStore()
	store.papers["a1"] = pOne
	store.papers["a2"] = pTwo
	src := "前文 [@a1,a2] 与 [@a1] 后文。"
	resolved, err := ResolveManuscript(context.Background(), store, nil, src)
	if err != nil {
		t.Fatalf("ResolveManuscript err = %v", err)
	}
	res, err := FormatManuscript(resolved, mustStyle(t, "zh", "gb7714-2025"))
	if err != nil {
		t.Fatalf("FormatManuscript err = %v", err)
	}
	files, err := WriteManuscriptOutputs(t.TempDir(), "draft", "20261202_120000", res, "参考文献")
	if err != nil {
		t.Fatalf("WriteManuscriptOutputs err = %v", err)
	}
	formatted, err := os.ReadFile(files[ManuscriptFormatted])
	if err != nil {
		t.Fatal(err)
	}
	mapData, err := os.ReadFile(files[ManuscriptRestore])
	if err != nil {
		t.Fatalf("应生成还原映射：%v", err)
	}
	var m RestoreMap
	if err := json.Unmarshal(mapData, &m); err != nil {
		t.Fatalf("映射 JSON 解析失败：%v", err)
	}
	draft, err := RestoreDraft(formatted, &m)
	if err != nil {
		t.Fatalf("RestoreDraft err = %v", err)
	}
	if string(draft) != src {
		t.Fatalf("还原草稿 = %q，期望 %q", string(draft), src)
	}
}

// 投稿版被改动后，映射的字节偏移失效，必须拒绝还原而不是改错位置。
func TestRestoreDraft_RejectsChangedFormatted(t *testing.T) {
	formatted := "前文 [1] 后文。\n\n# 参考文献\n\n[1] 某文献。"
	m := &RestoreMap{
		Version:   RestoreMapVersion,
		BodyBytes: len("前文 [1] 后文。"),
		Spans:     []RestoreSpan{{Start: len("前文 "), End: len("前文 [1]"), Raw: "[@a1]"}},
	}
	m.FormattedSHA256 = sha256Hex(formatted)
	got, err := RestoreDraft([]byte(formatted), m)
	if err != nil {
		t.Fatalf("未改动时应还原成功：%v", err)
	}
	if string(got) != "前文 [@a1] 后文。" {
		t.Fatalf("还原结果 = %q", string(got))
	}
	if _, err := RestoreDraft([]byte(formatted+"x"), m); err == nil {
		t.Fatal("投稿版改动后应拒绝还原")
	}
}

// TestReferenceDocx_fullGridTable 内置模板须为纯黑全网格表格：六向单线边框、表头加粗，
// 且所有样式颜色均为黑色（无彩色/灰度）。防止误用 pandoc 默认模板后表格无线或出现彩色。
func TestReferenceDocx_fullGridTable(t *testing.T) {
	zr, err := zip.NewReader(bytes.NewReader(referenceDocx), int64(len(referenceDocx)))
	if err != nil {
		t.Fatalf("内置 reference.docx 不是合法 zip：%v", err)
	}
	for _, f := range zr.File {
		if f.Name != "word/styles.xml" {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		styles := string(data)
		patterns := map[string]string{
			"表格边框定义":  `<w:tblBorders>`,
			"顶线":      `<w:top[^>]*w:val="single"`,
			"底线":      `<w:bottom[^>]*w:val="single"`,
			"内部横线":    `<w:insideH[^>]*w:val="single"`,
			"内部竖线":    `<w:insideV[^>]*w:val="single"`,
			"黑色边框/文字": `<w:color[^>]*w:val="000000"`,
			"表头加粗":    `<w:b\s*/>`,
		}
		for name, pattern := range patterns {
			if !regexp.MustCompile(pattern).MatchString(styles) {
				t.Errorf("表格样式应含%s（%s）", name, pattern)
			}
		}
		for _, color := range regexp.MustCompile(`<w:color[^>]*>`).FindAllString(styles, -1) {
			if !strings.Contains(color, `w:val="000000"`) || strings.Contains(color, "themeColor") {
				t.Errorf("所有颜色必须为纯黑：%s", color)
			}
		}
		return
	}
	t.Fatal("模板缺少 word/styles.xml")
}

func TestReviewCitations(t *testing.T) {
	s := newFakeStore()
	s.papers["AAA"] = mustPaper("AAA", "Editorial", 2024, []model.Author{{Family: "Li"}}, "")
	s.papers["BBB"] = mustPaper("BBB", "Editorial", 2025, []model.Author{{Family: "Wang"}}, "")
	r := process(t, s, nil, "[@AAA]. [@BBB].", "apa")
	if len(r.Papers) != 2 || len(r.Bibliography) != 2 || !strings.Contains(r.Text, "Wang") {
		t.Errorf("same-title references: %s", r.Text)
	}
	for _, k := range []string{"AAA", "BBB"} {
		s.papers[k] = mustPaper(k, k+" trial", 2024, []model.Author{{Family: "Smith"}}, "")
	}
	r = process(t, s, nil, "[@AAA]. [@BBB]. [@AAA].", "apa")
	if r.Text != "(Smith, 2024a). (Smith, 2024b). (Smith, 2024a)." {
		t.Errorf("disambiguation: %s", r.Text)
	}
	src := "正文[@AAA, BBB ]\r\n\r\n[@BBB]。[@AAA,BBB]。[@AAA,ZZZ]。"
	r = process(t, s, nil, src, "gb7714-2025")
	if !strings.HasPrefix(r.Text, "正文[1,2]\r\n\r\n[2]。") || len(r.Unresolved) != 1 || r.Unresolved[0] != "ZZZ" {
		t.Errorf("groups: %s, %v", r.Text, r.Unresolved)
	}
	r.Restore.FormattedSHA256 = sha256Hex(r.Text)
	if got, err := RestoreDraft([]byte(r.Text), r.Restore); err != nil || string(got) != src {
		t.Errorf("restore %q %v", got, err)
	}
}

func TestReviewStamp(t *testing.T) {
	now := time.Date(2026, 1, 1, 2, 3, 4, 123000000, time.UTC)
	if got := ManuscriptStamp(now); got != "20260101_020304_123" {
		t.Fatal(got)
	}
}

func TestReviewMissingAbstract(t *testing.T) {
	s := newFakeStore()
	f := &fakeFetcher{paper: &model.Paper{Title: "missing"}}
	res, err := ResolveManuscript(t.Context(), s, f, "[@doi:10.1/test]")
	if err != nil || len(s.papers) > 0 || len(res.Unresolved) != 1 {
		t.Fatalf("no abstract: %+v %v", res, err)
	}
}

func TestWorkflowClusters(t *testing.T) {
	st := newFakeStore()
	st.papers["a1"] = pOne
	st.papers["a2"] = pTwo
	res := process(t, st, nil, "[@a1] then [@a1,a2] and [@] [@,]", "gb7714-2025")
	if len(res.Unresolved) != 2 || res.CitationMap["a1"] != "[1]" {
		t.Errorf("clusters %v invalid %v", res.CitationMap, res.Unresolved)
	}
}

func TestCitationScopeAndBrokenMarkers(t *testing.T) {
	store := newFakeStore()
	store.papers["AAA"] = mustPaper("AAA", "Study", 2024, nil, "")
	src := "\uFEFF---\r\ntitle: [@Ignore]\r\n---\r\n段落\r\n    续行[@AAA]。\r\n" +
		"跨行 `示例\n[@Ignore]`，\\[@Ignore]。\n\n    [@Ignore]\n\n|表格[@AAA]|\n" +
		"## 参考文献\n[1] 文献[@Ignore]\n## 附录\n补充[@AAA]。\n损坏[@BAD。\n别处[@XXX]。"
	got := process(t, store, nil, src, "gb7714-2025")
	if len(got.Clusters) != 3 || len(got.Unresolved) != 2 || strings.Contains(got.Text, "[@AAA]") ||
		strings.Count(got.Text, "[@Ignore]") != 5 || !strings.Contains(got.Text, "损坏[@BAD。") {
		t.Fatalf("范围或损坏标记有误: %q %+v", got.Text, got.Unresolved)
	}
	got.Restore.FormattedSHA256 = sha256Hex(got.Text)
	if restored, err := RestoreDraft([]byte(got.Text), got.Restore); err != nil || string(restored) != src {
		t.Errorf("restore %q %v", restored, err)
	}
}

func TestManuscriptReferenceUsesFinalRecord(t *testing.T) {
	st := newTestStore(t)
	p := mustPaper("", "Study", 2024, []model.Author{{Family: "Smith"}, {Family: "Zhao"}}, "10.1/test")
	p.Venue, p.Pages = "Journal", "31-49"
	key, _, err := st.UpsertPaper(p)
	if err != nil {
		t.Fatal(err)
	}
	p.Venue, p.Pages, p.Authors = "", "", p.Authors[:1]
	local, doi := "[@"+key+"]", "[@doi:10.1/test]"
	for _, input := range []string{local + " / " + doi, doi + " / " + local} {
		got := process(t, st, &fakeFetcher{paper: &p}, input, "apa")
		if len(got.Papers) != 1 || !strings.Contains(got.Bibliography[0], "Zhao") ||
			!strings.Contains(got.Bibliography[0], "Journal, 31–49") {
			t.Errorf("%s: %v", input, got.Bibliography)
		}
	}
}

type aliasFetcher map[string]model.Paper

func (f aliasFetcher) Fetch(_ context.Context, kind, _ string) (*model.Paper, error) {
	p := f[kind]
	return &p, nil
}

func TestManuscriptCachedAliasKeepsLatestMetadata(t *testing.T) {
	st := newTestStore(t)
	p := mustPaper("", "Study", 2024, []model.Author{{Family: "Lee"}}, "10.1/alias")
	f := aliasFetcher{"doi": p}
	p.PMID = "445"
	p.Venue = "Journal"
	f["pmid"] = p
	got, err := ResolveManuscript(t.Context(), st, f, "[@doi:10.1/alias] [@pmid:445] [@doi:10.1/alias]")
	if err != nil || len(got.Papers) != 1 || got.Papers[0].Venue != "Journal" {
		t.Fatalf("反查缓存覆盖了最后一次合并: %+v %v", got, err)
	}
}

func TestMalformedGroupsNotIndexed(t *testing.T) {
	text := "正文[@AAA,]。"
	res, err := ResolveManuscript(t.Context(), newFakeStore(), nil, text)
	if err != nil || len(res.UnresolvedDetails) != 1 || res.UnresolvedDetails[0].Reason != "malformed" || len(ExtractCiteSentences(text)) != 0 {
		t.Fatalf("损坏的引用组不应进入索引与评分: %+v %v", res, err)
	}
}
