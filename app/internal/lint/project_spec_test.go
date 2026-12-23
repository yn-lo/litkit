package lint

import (
	"os"
	"strings"
	"testing"
)

func TestProjectSpec(t *testing.T) {
	dir := t.TempDir()
	if _, err := InitPaperType(dir, "empirical", "zh", false); err != nil {
		t.Fatal(err)
	}
	p := SpecPath(dir, "empirical", "zh")
	base, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"misspelled: true", "---\npaper_type: book", "extensions: {lab: test}"} {
		if err := os.WriteFile(p, []byte(strings.Replace(string(base), "extensions: {}", "", 1)+"\n"+suffix+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		_, err := LoadSpec(p)
		if (err == nil) != strings.HasPrefix(suffix, "extensions:") {
			t.Errorf("%s: %v", suffix, err)
		}
	}
	if hits := violationsOf(runContent(t, "本研究采用稳健标准误。关键变量无统计学显著性。", DefaultSpec(), zhDraft()), "R7.2"); len(hits) != 0 {
		t.Error(hits)
	}
	s := SpecForType("proposal", "zh")
	body := "# 项目\n\n# 立项依据\n\n很短。\n\n# 研究基础\n\n内容。\n\n# 经费预算\n\n内容。\n"
	rep := runContentWithSpec(t, body, s, proposalDraft())
	if len(violationsOf(rep, "R10.2")) == 0 || len(violationsOf(rep, "R1.5")) != 0 {
		t.Errorf("draft: %+v", rep.Violations)
	}
	opts := proposalDraft()
	opts.Mode = ModeFinal
	if len(violationsOf(runContentWithSpec(t, body, s, opts), "R1.5")) != 1 {
		t.Error("final needs abstract")
	}
}

func TestSpecLevelsAndEndnotes(t *testing.T) {
	s := DefaultSpec()
	path := t.TempDir() + "/draft.md"
	if err := os.WriteFile(path, []byte("本研究首次证实。"), 0600); err != nil {
		t.Fatal(err)
	}
	opts := zhDraft()
	opts.Only = []string{"R7.2"}
	for level, want := range map[string]string{"warning": "manual_review", "off": "pass", "error": "fix_and_rerun"} {
		s.RuleLevels = map[string]string{"R7.2": level}
		r, err := RunFiles([]string{path}, s, opts)
		if err != nil || r.ExitHint != want {
			t.Errorf("%s: %v %v", level, r, err)
		}
	}
	s = SpecForType("proposal", "zh")
	s.Citation.Count = []int{2, 3}
	body := "# 立项依据\n\n正文。\n\n# 主要参考文献\n\n[1] 第一篇\n2. 第二篇\n"
	if v := violationsOf(runContentWithSpec(t, body, s, Options{Lang: "zh", Mode: ModeFinal, PaperType: "proposal"}), "R5.3"); len(v) != 0 {
		t.Error(v)
	}
	if v := violationsOf(runContentWithSpec(t, strings.Replace(body, "正文", "正文[@abc]", 1), s, proposalDraft()), "R10.3"); len(v) == 0 {
		t.Error("inline citeKey in endnote")
	}
}

func TestSpecVersionAndPresetRoundTrip(t *testing.T) {
	d := t.TempDir()
	p := d + "/spec.yaml"
	s := DefaultSpec()
	if err := WriteSpec(p, s); err != nil {
		t.Fatal(err)
	}
	got, err := LoadSpec(p)
	if err != nil || len(got.BoastWordList()) != len(s.BoastWordList()) {
		t.Errorf("lost default terms: %v", err)
	}
	s.BoastWords = []string{}
	if err := WriteSpec(p, s); err != nil {
		t.Fatal(err)
	}
	got, err = LoadSpec(p)
	if err != nil || len(got.BoastWordList()) != 0 {
		t.Errorf("reactivated disabled preset: %v", err)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = decodeSpec([]byte(strings.Replace(string(b), "spec_version: 2", "spec_version: 0", 1))); err == nil {
		t.Error("accepted invalid version")
	}
}

func TestWorkflowProtectedText(t *testing.T) {
	if len(markdownTextForCheck(nil)) != 0 {
		t.Error("invented empty line")
	}
	text := "P<0.05，见 [待引证] 且 P>0.5。"
	if got := markdownTextForCheck([]string{text})[0]; got != text {
		t.Error(got)
	}
	front := "---\ntitle: \"**标题**\"\n---\n"
	tail := "\n|**甲**|p=.01|\n# 参考文献\n[1] **引用**。"
	input := front + "group=0.5，CRP=0.5，测得p=.05。" + tail
	if out, _ := ApplyFixes(input, DefaultSpec(), FixableRules()); out != strings.Replace(input, "p=.05", "P=0.050", 1) {
		t.Errorf("changed protected content: %s", out)
	}
}
