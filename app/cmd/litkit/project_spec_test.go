package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"litkit/internal/config"
	"litkit/internal/lint"
	"litkit/internal/model"
)

func TestProjectSpecCLI(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.Config{WorkDir: dir}
	run := func(args ...string) error {
		cmd := newRootCmd(&deps{cfg: cfg})
		cmd.SetArgs(args)
		return cmd.Execute()
	}
	if err := run("init", "--type", "book", "--lang", "en"); err == nil {
		t.Fatal("unsupported")
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) > 0 {
		t.Errorf("partial init: %v %v", files, err)
	}
	if err := run("init", "--type", "review", "--lang", "zh", "--study-facts", "--subtype", "scoping"); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, ".litkit", "study-facts.yaml")
	if b, err := os.ReadFile(p); err != nil || !strings.Contains(string(b), "is_retrospective: null") {
		t.Fatal("new study must leave research design undecided")
	}
	if err := os.WriteFile(p, []byte("custom"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"show", "validate", "diff"} {
		if err := run("spec", name); err != nil {
			t.Fatal(err)
		}
	}
	file := lint.SpecPath(dir, "review", "zh")
	if err := os.WriteFile(file, []byte("custom"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := run("init", "--refresh", "--force", "--dry-run"); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{p, file} {
		if b, err := os.ReadFile(f); err != nil || string(b) != "custom" {
			t.Fatalf("dry run wrote %s", f)
		}
	}
	if err := run("init", "--refresh", "--force"); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(p); err != nil || string(b) != "custom" {
		t.Fatal("overwrote facts")
	}
}

func TestProjectStylePriority(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.Config{WorkDir: dir}
	if _, err := lint.InitPaperType(dir, "empirical", "zh", false); err != nil {
		t.Fatal(err)
	}
	path := lint.SpecPath(dir, "empirical", "zh")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ configured, flag, want string }{
		{"apa", "", "apa"}, {"apa", "ieee", "ieee"}, {"nonexistent", "", ""}, {"nonexistent", "apa", "apa"},
	} {
		if err := os.WriteFile(path, []byte(strings.Replace(string(b), "style: gb7714-2025", "style: "+tc.configured, 1)), 0600); err != nil {
			t.Fatal(err)
		}
		deps := &deps{cfg: cfg}
		for _, cmd := range []*cobra.Command{newManuscriptCmd(deps), newExportCmd(deps)} {
			_, st, err := projectStyle(cmd, cfg, tc.flag)
			if tc.want == "" && err == nil || tc.want != "" && (err != nil || st.Name != tc.want) {
				t.Errorf("%s style %v: %v", cmd.Name(), tc, err)
			}
		}
	}
}

func TestWorkflowCLI(t *testing.T) {
	dir := t.TempDir()
	st := newTestStoreCmd(t)
	cfg := &config.Config{WorkDir: dir}
	key, _, err := st.UpsertPaper(model.Paper{Title: "Sample", Abstract: "Study", DOI: "10.1/x"})
	if err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) error {
		cmd := newRootCmd(&deps{cfg: cfg, store: st})
		cmd.SetArgs(args)
		return cmd.Execute()
	}
	put := func(name, body string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	a := put("a.md", "## 引言\n\n## 资料与方法\n\n|结果|[@"+key+"]|")
	b := put("b.md", "## 结果\n\n## 讨论\n\n## 结论")
	if err := run("verify", a, b, "--aggregate", "--no-md", "--rule", "R1.5,R5.6"); err != nil {
		t.Errorf("aggregate: %v", err)
	}
	if refs, err := st.GetRefsByManuscript("a.md"); err != nil || len(refs) != 1 {
		t.Errorf("local indexing: %+v %v", refs, err)
	}
	put("a.md", "正文。\n\n|列|[@MISSING]|")
	if err := run("verify", a, "--no-md", "--rule", "R5.6"); exitCodeOf(err) != 1 {
		t.Errorf("table: %v", err)
	}
	if refs, err := st.GetRefsByManuscript("a.md"); err != nil || len(refs) != 0 {
		t.Errorf("stale refs: %+v %v", refs, err)
	}
	put("a.md", "# 参考文献\n\n[1] Smith")
	if err := run("verify", a, "--no-md", "--rule", "R5.6"); err != nil {
		t.Error(err)
	}
	put("a.md", "正文 [@"+key+"]。\n# 参考文献\n[1] Smith")
	if err := run("manuscript", a, "--strict"); err == nil {
		t.Error("duplicate references")
	}
}

func TestWorkflowSummaryExport(t *testing.T) {
	st := newTestStoreCmd(t)
	p := model.Paper{Title: "Test", DOI: "10.1/test", Abstract: "sample", Year: 2021, Authors: []model.Author{{Family: "Smith"}}}
	key, _, err := st.UpsertPaper(p)
	if err != nil {
		t.Fatal(err)
	}
	p.CiteKey = key
	path := filepath.Join(t.TempDir(), "summary.json")
	for _, title := range []string{"Test", "Different"} {
		p.Title = title
		data, err := json.Marshal([]model.PaperSummary{p.Summarize()})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		ps, _, err := exportPapers(&deps{store: st}, []string{path}, "", false)
		if title == "Test" && (err != nil || len(ps) != 1 || ps[0].DOI != p.DOI) {
			t.Errorf("missing DOI %v %v", ps, err)
		}
		if title != "Test" && err == nil {
			t.Error("accepted wrong project key")
		}
	}
}

func TestExplicitSelectionScope(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "draft.md")
	if err := os.WriteFile(p, []byte("[待引证]"), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := newRootCmd(&deps{cfg: &config.Config{WorkDir: dir}, store: newTestStoreCmd(t)})
	cmd.SetArgs([]string{"verify", p, "--rule", "R5.2", "--strict", "--no-md"})
	out := captureStdout(t, func() {
		if err := cmd.Execute(); exitCodeOf(err) != 1 {
			t.Errorf("expected review, got %v", err)
		}
	})
	for _, want := range []string{"scope", "builtin", "draft", "skipped", "R5.2", "final", "manual_review"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %s in %s", want, out)
		}
	}
}

func TestScoringWarningsNeedReview(t *testing.T) {
	for _, item := range []lint.CitationRelevanceItem{{LowScore: true}, {LowConsensus: true}} {
		r := lint.Report{Passed: true, ExitHint: "pass", CitationRefs: &lint.CitationRelevanceReport{Enabled: true, Scored: 1, Total: 1, Results: []lint.CitationRelevanceItem{item}}}
		checkCoverage(&r, true)
		if r.Passed || r.ExitHint != "manual_review" || len(r.ManualChecklist) == 0 {
			t.Error(r)
		}
	}
}
