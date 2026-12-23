package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"litkit/internal/config"
	"litkit/internal/core"
	"litkit/internal/lint"
	"litkit/internal/model"
	"litkit/internal/storage"
)

// TestWriteManuscriptArtifacts_PandocMissing 覆盖 FR-REF-11：Pandoc 缺失时
// 仅跳过 docx，md/bib/ris 仍正常生成且不报错。
func TestWriteManuscriptArtifacts_PandocMissing(t *testing.T) {
	old := lookPath
	lookPath = func(string) (string, error) { return "", errors.New("not found") }
	t.Cleanup(func() { lookPath = old })

	res := &core.ManuscriptResult{Text: "body", Papers: []model.Paper{{Title: "T"}}}
	files, err := writeManuscriptArtifacts(t.TempDir(), "draft", "20260101_000000", res, "参考文献", true)
	if err != nil {
		t.Fatalf("Pandoc 缺失不应报错: %v", err)
	}
	if _, ok := files["formatted.docx"]; ok {
		t.Fatal("Pandoc 缺失时不应生成 docx")
	}
	for _, name := range []string{core.ManuscriptFormatted, core.ManuscriptBib, core.ManuscriptRIS} {
		if _, ok := files[name]; !ok {
			t.Errorf("Pandoc 缺失时仍应生成 %s", name)
		}
	}
}

func round2ScoringFixture(t *testing.T) (*config.Config, *storage.Store, string, string) {
	t.Helper()
	dir := t.TempDir()
	st, err := storage.Open(storage.DBPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	key, _, err := st.UpsertPaper(model.Paper{Title: "Study", DOI: "10.1/probe", Abstract: "Evidence"})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": `{"score":0.6,"rationale":"fixture"}`}}}})
	}))
	t.Cleanup(srv.Close)
	vm := core.VerifierModels{PromptVersion: "v1", ConsensusThreshold: 0.9, Models: []core.ModelConfig{{ID: "round2", Enabled: true}}, Scoring: core.ScoringConfig{MinModels: 1, AgreementRatio: 0.67, LowScoreThreshold: 0.8, MediumScoreThreshold: 0.9}}
	b, err := json.Marshal(vm)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".litkit", "verifier_models.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "doc.md")
	return &config.Config{WorkDir: dir, LLMTimeoutMS: 1000, LLMAPIKey: "test-placeholder", LLMBaseURL: srv.URL}, st, path, key
}

// TestUnverifiedNumbers Layer 0 数字集合规则：只列出摘要中找不到的数字。
func TestUnverifiedNumbers(t *testing.T) {
	got := unverifiedNumbers(
		"The trial enrolled 500 patients in 2020.",
		"We enrolled 500 patients with hypertension.")
	if len(got) != 1 || got[0] != "2020" {
		t.Fatalf("应仅剩摘要中不存在的 2020，got %v", got)
	}
	if extra := unverifiedNumbers("We enrolled 500 patients.", "Enrolled 500 patients."); len(extra) != 0 {
		t.Fatalf("数字一致时不应报告，got %v", extra)
	}
}

func TestRelevanceConfiguredConsensusThreshold(t *testing.T) {
	vm := &core.VerifierModels{Scoring: core.DefaultScoringConfig(), ConsensusThreshold: 0.9}
	result := &core.ScoreResult{MeanScore: 0.6, Consensus: 0.8, PerModel: []core.ModelScore{{ModelID: "mock"}}}
	if got := buildRelevanceItem("doc.md", 1, "AAA", "Claim", result, vm); !got.LowConsensus || got.LowScore {
		t.Fatalf("configured consensus threshold ignored: %+v", got)
	}
}

func TestVerifyInvalidSpecDoesNotUseDefaults(t *testing.T) {
	dir := t.TempDir()
	if _, err := lint.InitPaperType(dir, "review", "zh", false); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lint.SpecPath(dir, "review", "zh"), []byte("paper_type: [invalid"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadVerifySpec(dir, "review", "zh"); err == nil {
		t.Fatal("invalid spec was silently replaced by defaults")
	}
}

func TestRunCitationRelevance_MissingConfigIsDisabled(t *testing.T) {
	cfg := &config.Config{WorkDir: t.TempDir()}
	got := runCitationRelevance(context.Background(), nil, nil, cfg, lint.DefaultSpec())
	if got == nil || got.Enabled || len(got.Results) != 0 {
		t.Fatalf("缺少评分配置时应安全禁用：%+v", got)
	}
}

func TestRound2_DeletedCitationsClearRefs(t *testing.T) {
	cfg, st, path, key := round2ScoringFixture(t)
	if err := os.WriteFile(path, []byte("结论[@"+key+"]。"), 0o600); err != nil {
		t.Fatal(err)
	}
	first := runCitationRelevance(context.Background(), []string{path}, st, cfg, lint.DefaultSpec())
	if len(first.Results) != 1 {
		t.Fatalf("fixture score: %+v", first)
	}
	if err := os.WriteFile(path, []byte("结论。"), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = runCitationRelevance(context.Background(), []string{path}, st, cfg, lint.DefaultSpec())
	refs, err := st.GetRefsByManuscript("doc.md")
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 0 {
		t.Fatalf("deleted references still in database: %+v", refs)
	}
}

func TestRound2_UnknownRefDoesNotDropValidLaterRef(t *testing.T) {
	cfg, st, path, key := round2ScoringFixture(t)
	missing := "AAA"
	if missing == key {
		missing = "BBB"
	}
	if err := os.WriteFile(path, []byte("未知[@"+missing+"]。已知[@"+key+"]。"), 0o600); err != nil {
		t.Fatal(err)
	}
	got := runCitationRelevance(context.Background(), []string{path}, st, cfg, lint.DefaultSpec())
	if len(got.Results) != 1 {
		t.Fatalf("fixture score: %+v", got)
	}
	refs, err := st.GetRefsByManuscript("doc.md")
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 1 || refs[0].CiteKey != key {
		t.Fatalf("valid reference dropped after missing key: %+v", refs)
	}
}

func TestRound2_CustomScoreThreshold(t *testing.T) {
	cfg, st, path, key := round2ScoringFixture(t)
	if err := os.WriteFile(path, []byte("结论[@"+key+"]。"), 0o600); err != nil {
		t.Fatal(err)
	}
	got := runCitationRelevance(context.Background(), []string{path}, st, cfg, lint.DefaultSpec())
	if len(got.Results) != 1 {
		t.Fatalf("fixture score: %+v", got)
	}
	if !got.Results[0].LowScore {
		t.Fatalf("configured low_score_threshold=0.8 ignored for score 0.6: %+v", got.Results[0])
	}
}

func TestRound2_ExplicitSpecTypeAndLang(t *testing.T) {
	for _, tc := range []struct{ typ, lang string }{{"book", "zh"}, {"empirical", "en"}, {"review", "en"}} {
		spec, err := loadVerifySpec(t.TempDir(), tc.typ, tc.lang)
		if err != nil {
			t.Fatal(err)
		}
		if spec.PaperType != tc.typ || spec.Lang != tc.lang {
			t.Fatalf("explicit %s/%s became %s/%s", tc.typ, tc.lang, spec.PaperType, spec.Lang)
		}
	}
	if _, err := loadVerifySpec(t.TempDir(), "book", "en"); err == nil {
		t.Fatal("missing book/en preset must return an error, not empirical/zh or panic")
	}
}

func TestRound2_SelectedLanguageNotIgnored(t *testing.T) {
	dir := t.TempDir()
	if _, err := lint.InitPaperType(dir, "review", "zh", false); err != nil {
		t.Fatal(err)
	}
	spec, err := loadVerifySpec(dir, "", "en")
	if err != nil {
		t.Fatal(err)
	}
	if spec.Lang != "en" {
		t.Fatalf("requested en but auto-selected %s/%s", spec.PaperType, spec.Lang)
	}
}

func TestReviewRefreshAndLanguage(t *testing.T) {
	dir := t.TempDir()
	if err := initWorkdir(dir, false, "empirical", "en", "MyJournal", initOptions{}); err != nil {
		t.Fatal(err)
	}
	if got := defaultLang(&config.Config{WorkDir: dir}); got != "en" {
		t.Errorf("inferred %s", got)
	}
	if got := defaultLang(&config.Config{WorkDir: dir, Lang: "zh"}); got != "zh" {
		t.Errorf("configured %s", got)
	}
	path := lint.SpecPath(dir, "empirical", "en")
	if err := refreshProject(dir, false, false); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(data), "MyJournal") {
		t.Errorf("journal lost: %v", err)
	}
	if err := os.WriteFile(path, append(data, []byte("\n# local changes\n")...), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := initWorkdir(dir, false, "review", "zh", "", initOptions{}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := refreshProject(dir, false, false); err != nil {
			t.Fatal(err)
		}
		data, err = os.ReadFile(path)
		if err != nil || !strings.Contains(string(data), "# local changes") {
			t.Fatalf("edits lost: %v", err)
		}
	}
}

func TestReserveStamp(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	first, release, err := reserveStamp(dir, "draft", now)
	if err != nil {
		t.Fatal(err)
	}
	second, release2, err := reserveStamp(dir, "draft", now)
	if err != nil {
		t.Fatal(err)
	}
	defer release2()
	if second == first {
		t.Fatal("concurrent batches collide")
	}
	if err := os.WriteFile(filepath.Join(dir, "draft_"+first+".restore.json"), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	release()
	third, release3, err := reserveStamp(dir, "draft", now)
	if err != nil {
		t.Fatal(err)
	}
	defer release3()
	if third == first || third == second {
		t.Fatal("overwrote previous batch")
	}
}

func TestReviewProvenance(t *testing.T) {
	st := newTestStoreCmd(t)
	path := filepath.Join(t.TempDir(), "data.json")
	for _, input := range []string{`{"title":"X","abstract":"AI text","abstractSource":"ai","doi":"10.1/x","authors":["Lee"],"year":2020}`, `{"title":"X","doi":"10.1/x"}`} {
		if err := os.WriteFile(path, []byte(input), 0o600); err != nil {
			t.Fatal(err)
		}
		cmd := newLibAddCmd(&deps{store: st})
		cmd.SetArgs([]string{path, "--allow-no-abstract"})
		if err := cmd.Execute(); err != nil {
			t.Fatal(err)
		}
	}
	got, err := st.GetByDOI("10.1/x")
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(got)
	if err != nil || !strings.Contains(string(data), `"abstractSource":"ai"`) || !strings.Contains(string(data), `"authorsSource":"manual"`) || !strings.Contains(string(data), `"yearSource":"manual"`) {
		t.Fatalf("metadata sources: %s %v", data, err)
	}
}

func TestReviewStrictUnresolved(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "draft.md")
	if err := os.WriteFile(path, []byte("test [@XYZ]"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := newManuscriptCmd(&deps{cfg: &config.Config{WorkDir: dir}, store: newTestStoreCmd(t)})
	cmd.SetArgs([]string{path, "--strict"})
	if err := cmd.Execute(); exitCodeOf(err) != 1 {
		t.Fatalf("strict returned %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "outputs")); !os.IsNotExist(err) {
		t.Fatalf("unexpected outputs: %v", err)
	}
}

func TestReviewAISummarySkipped(t *testing.T) {
	cfg, st, path, key := round2ScoringFixture(t)
	if _, err := st.ImportPapers([]model.Paper{{Title: "Study", DOI: "10.1/probe", Abstract: "Generated", AbstractSource: "ai"}}, true); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("Claim [@"+key+"]."), 0o600); err != nil {
		t.Fatal(err)
	}
	cr := runCitationRelevance(t.Context(), []string{path}, st, cfg, lint.DefaultSpec())
	if len(cr.Results) != 0 {
		t.Fatal("AI generated abstract scored as evidence")
	}
}

func TestReviewSearchRecord(t *testing.T) {
	path := filepath.Join(t.TempDir(), "record.json")
	opts := core.SearchOptions{Sources: []string{"a"}, MaxResults: 2}
	res := model.NewSearchResult()
	res.Errors = append(res.Errors, model.SourceError{Source: "a", Error: "sensitive URL"})
	if err := writeSearchRecord(path, "query", opts, res); err != nil {
		t.Fatal(err)
	}
	if err := writeSearchRecord(path, "other", opts, res); err == nil {
		t.Fatal("overwrote previous search")
	}
	data, err := os.ReadFile(path)
	if err != nil || !json.Valid(data) || !strings.Contains(string(data), "query") || strings.Contains(string(data), "sensitive URL") {
		t.Fatalf("unexpected record %q %v", data, err)
	}
}

func TestLibraryManuscriptRestoreRoundTrip(t *testing.T) {
	dir := t.TempDir()
	d := &deps{cfg: &config.Config{WorkDir: dir, Lang: "en"}, store: newTestStoreCmd(t)}
	input := filepath.Join(dir, "papers.json")
	if err := os.WriteFile(input, []byte(`[{"title":"Editorial","authors":["Li"],"year":2024,"abstract":"A"},{"title":"Editorial","authors":["Wang"],"year":2025,"abstract":"B"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := newLibAddCmd(d)
	cmd.SetArgs([]string{input})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	ps, err := d.store.AllPapers()
	if err != nil || len(ps) != 2 {
		t.Fatalf("library: %v %v", ps, err)
	}
	keys := ps[0].CiteKey + ", " + ps[1].CiteKey
	path := filepath.Join(dir, "draft.md")
	src := "\uFEFF正文\r\n\r\n[@" + keys + " ]\r\n"
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, cmdArgs := range [][]string{{"verify", path, "--rule", "R5.6", "--no-md", "--strict"}, {"manuscript", path, "--strict"}, {"export", "--keys", keys, "-f", "text"}} {
		root := newRootCmd(d)
		root.SetArgs(cmdArgs)
		if err := root.Execute(); err != nil {
			t.Fatal(err)
		}
	}
	files, err := filepath.Glob(filepath.Join(dir, "outputs", "*.md"))
	if err != nil || len(files) != 1 {
		t.Fatalf("files %v %v", files, err)
	}
	md, err := os.ReadFile(files[0])
	if err != nil || !strings.Contains(string(md), "Li") || !strings.Contains(string(md), "Wang") || !strings.Contains(string(md), "# References") {
		t.Fatalf("formatted: %s %v", md, err)
	}
	base := strings.TrimSuffix(files[0], ".md")
	for ext, marker := range map[string]string{".bib": "title = {Editorial}", ".ris": "TY  -"} {
		data, err := os.ReadFile(base + ext)
		if err != nil || strings.Count(string(data), marker) != 2 || !strings.Contains(string(data), "Li") || !strings.Contains(string(data), "Wang") {
			t.Fatalf("export %s: %s %v", ext, data, err)
		}
	}
	restore := newRestoreCmd()
	restore.SetArgs([]string{files[0]})
	if err := restore.Execute(); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(defaultDraftPath(files[0])); err != nil || string(got) != src {
		t.Fatalf("restored %q %v", got, err)
	}
}

func TestVerifyReportProtectsInput(t *testing.T) {
	dir := t.TempDir()
	d := &deps{cfg: &config.Config{WorkDir: dir, Lang: "en"}, store: newTestStoreCmd(t)}
	if err := os.Mkdir(filepath.Join(dir, "outputs"), 0700); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(dir, "outputs", defaultVerifyReportName)
	other := filepath.Join(dir, "other.md")
	for _, path := range []string{src, other} {
		if err := os.WriteFile(path, []byte("draft"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, flags := range [][]string{nil, {"--md", src}, {"--md", other}} {
		cmd := newRootCmd(d)
		cmd.SetArgs(append([]string{"verify", other, src, "--rule", "R5.6"}, flags...))
		var param *paramError
		if err := cmd.Execute(); !errors.As(err, &param) {
			t.Errorf("expected conflict for %v, got %v", flags, err)
		}
		for _, path := range []string{src, other} {
			if b, err := os.ReadFile(path); err != nil || string(b) != "draft" {
				t.Fatalf("overwrote %s", path)
			}
		}
	}
}
