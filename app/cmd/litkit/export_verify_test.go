package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"litkit/internal/config"
	"litkit/internal/model"
)

// TestReadPapersFile 仅接受 []Paper 或 {"papers":[...]}；
// 单个 Paper 对象须报错，不能静默导出 0 条（未知字段反序列化会得到空 wrapper）。
func TestReadPapersFile(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		name    string
		content string
		wantN   int
		wantErr bool
	}{
		{"裸数组", `[{"title":"A"},{"title":"B"}]`, 2, false},
		{"包装对象", `{"papers":[{"title":"A"}]}`, 1, false},
		{"包装空数组", `{"papers":[]}`, 0, false},
		{"单个对象", `{"title":"A"}`, 0, true},
		{"非 JSON", `not json`, 0, true},
	}
	for _, tc := range cases {
		p := filepath.Join(dir, "papers.json")
		if err := os.WriteFile(p, []byte(tc.content), 0o600); err != nil {
			t.Fatalf("write fixture: %v", err)
		}
		got, err := readPapersFile(&deps{}, p)
		if tc.wantErr {
			if err == nil {
				t.Errorf("%s: 应报错，got %d 条", tc.name, len(got))
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: 不应报错：%v", tc.name, err)
			continue
		}
		if len(got) != tc.wantN {
			t.Errorf("%s: got %d 条 want %d", tc.name, len(got), tc.wantN)
		}
	}
}

// 同一份记录可按不区分大小写的键去重。
func TestDedupPapers(t *testing.T) {
	ps := []model.Paper{
		{CiteKey: "a", Title: "A"},
		{CiteKey: "a", Title: "A"},
		{CiteKey: "A", Title: "A"},
		{CiteKey: "b", Title: "B"},
		{CiteKey: "", Title: "NoKey1"},
		{CiteKey: "   ", Title: "NoKey2"},
		{CiteKey: "", Title: "NoKey3"},
	}
	got, err := dedupPapers(ps)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 5 {
		t.Fatalf("去重后应为 5 篇（citeKey 不区分大小写，空 citeKey 不去重），got %d", len(got))
	}
	if got[0].Title != "A" {
		t.Errorf("应保留首次出现的 A（got %q）", got[0].Title)
	}
	if got[1].Title != "B" {
		t.Errorf("重复 citeKey=a 的第二条应被丢弃：%+v", got)
	}
}

func TestExportPapers_PropagatesStoreError(t *testing.T) {
	want := errors.New("database unavailable")
	d := &deps{storeErr: want}
	if _, _, err := exportPapers(d, nil, "", true); !errors.Is(err, want) {
		t.Fatalf("export 应传播存储初始化错误，got %v", err)
	}
}

// TestValidateRuleIDs 未知规则 ID 应报错（report 问题3）。
func TestValidateRuleIDs(t *testing.T) {
	if err := validateRuleIDs("R9.9"); err == nil {
		t.Fatal("未知规则 R9.9 应报错")
	}
	if err := validateRuleIDs("R3.3,R1.3"); err != nil {
		t.Fatalf("合法规则不应报错：%v", err)
	}
	if err := validateRuleIDs(""); err != nil {
		t.Fatalf("空 --rule 不应报错：%v", err)
	}
}

// TestExitCodeOfUsageErrors cobra 的参数/子命令错误应映射为退出码 2。
func TestExitCodeOfUsageErrors(t *testing.T) {
	cases := []error{
		errors.New("accepts 1 arg(s), received 0"),
		errors.New(`unknown command "foo" for "litkit styles"`),
		errors.New("unknown flag: --x"),
		errors.New("flag needs an argument: --style"),
	}
	for _, err := range cases {
		if got := exitCodeOf(err); got != 2 {
			t.Errorf("exitCodeOf(%q) = %d, want 2", err, got)
		}
	}
	if got := exitCodeOf(errors.New("network down")); got != 1 {
		t.Errorf("普通运行错误 exitCodeOf = %d, want 1", got)
	}
}

func TestStrictCitationScope(t *testing.T) {
	dir := t.TempDir()
	d := &deps{cfg: &config.Config{WorkDir: dir}, store: newTestStoreCmd(t)}
	path := filepath.Join(dir, "draft.md")
	for _, input := range []string{"正文\n    续行[@BAD]。", "## 参考文献\n[1] 资料\n## 附录\n附录[@BAD]。", "测试\n引用[@BAD。"} {
		if err := os.WriteFile(path, []byte(input), 0600); err != nil {
			t.Fatal(err)
		}
		for _, args := range [][]string{{"verify", path, "--no-md", "--mode", "final", "--rule", "R5.1,R5.6", "--strict"}, {"manuscript", path, "--strict"}} {
			cmd := newRootCmd(d)
			cmd.SetArgs(args)
			var err error
			raw := captureStdout(t, func() { err = cmd.Execute() })
			if exitCodeOf(err) != 1 {
				t.Errorf("%q %s: %v %s", input, args[0], err, raw)
			}
			if args[0] == "manuscript" && (!strings.Contains(raw, `"unresolvedDetails"`) || !strings.Contains(raw, `"line":`) || !strings.Contains(raw, `"reason":`)) {
				t.Errorf("缺少定位 %s", raw)
			}
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "outputs")); !os.IsNotExist(err) {
		t.Fatal("严格排版不应生成文件")
	}
}

func TestExportConflictAndAbstractDisclosure(t *testing.T) {
	dir := t.TempDir()
	d := &deps{cfg: &config.Config{WorkDir: dir}, store: newTestStoreCmd(t)}
	path := filepath.Join(dir, "papers.json")
	if err := os.WriteFile(path, []byte(`[{"citeKey":"Abc","title":"A","doi":"10.1/a"},{"citeKey":"aBC","title":"B","doi":"10.1/b"}]`), 0600); err != nil {
		t.Fatal(err)
	}
	if ps, err := readPapersFile(d, path); err == nil && len(ps) != 2 {
		t.Fatalf("静默丢失异文: %v", ps)
	}
	key, _, err := d.store.UpsertPaper(model.Paper{Title: "Study", Abstract: "AI summary", AbstractSource: "ai"})
	if err != nil {
		t.Fatal(err)
	}
	md := filepath.Join(dir, "draft.md")
	if err := os.WriteFile(md, []byte("[@"+key+"]"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"manuscript", md, "--strict"}, {"export", "--all", "-f", "ris"}, {"export", "--all", "-f", "bibtex"}} {
		cmd := newRootCmd(d)
		cmd.SetArgs(args)
		raw := captureStdout(t, func() { err = cmd.Execute() })
		if err != nil || !strings.Contains(raw, `"omittedAbstracts"`) || !strings.Contains(raw, `"source": "ai"`) || (args[0] == "export" && strings.Contains(raw, "AI summary")) {
			t.Errorf("%v: %v %s", args, err, raw)
		}
	}
}

func TestRestoreRefusesExistingLink(t *testing.T) {
	dir := t.TempDir()
	d := &deps{cfg: &config.Config{WorkDir: dir}, store: newTestStoreCmd(t)}
	path := filepath.Join(dir, "draft.md")
	if err := os.WriteFile(path, []byte("内容"), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := newManuscriptCmd(d)
	cmd.SetArgs([]string{path})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	outputs, err := filepath.Glob(filepath.Join(dir, "outputs", "*.md"))
	if err != nil || len(outputs) != 1 {
		t.Fatalf("outputs: %v %v", outputs, err)
	}
	target := filepath.Join(dir, "other.md")
	if err := os.Symlink(target, defaultDraftPath(outputs[0])); err != nil {
		t.Skip(err)
	}
	restore := newRestoreCmd()
	restore.SetArgs(outputs)
	if err := restore.Execute(); err == nil {
		t.Error("覆盖了已有链接")
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Error("还原结果误写入其他位置")
	}
}

func TestExportRejectsDifferentSummaryProvenance(t *testing.T) {
	d := &deps{store: newTestStoreCmd(t)}
	p := model.Paper{Title: "Study", Abstract: "Example", AbstractSource: "original", DocType: "article"}
	key, _, err := d.store.UpsertPaper(p)
	if err != nil {
		t.Fatal(err)
	}
	p.CiteKey = key
	p.AbstractSource = "ai"
	if _, err := completeSummary(d, p, ""); err == nil {
		t.Fatal("未检查标记为合成的摘要")
	}
}
