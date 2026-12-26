package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"litkit/internal/config"
	"litkit/internal/lint"
)

func newFixTestCmd() *cobra.Command {
	return newFixCmd(&config.Config{})
}

func TestFilterFixRules(t *testing.T) {
	rules := lint.FixableRules()
	if len(rules) == 0 {
		t.Fatal("FixableRules 不应为空")
	}
	// --rule 仅保留指定规则
	got := filterFixRules(rules, []string{"R3.1"}, nil, nil)
	if len(got) != 1 || got[0].ID != "R3.1" {
		t.Errorf("--rule R3.1 应仅保留 R3.1，got %+v", got)
	}
	// --skip 排除指定规则
	got = filterFixRules(rules, nil, []string{"R3.1"}, nil)
	for _, r := range got {
		if r.ID == "R3.1" {
			t.Error("--skip R3.1 应排除 R3.1")
		}
	}
}

func TestFixCmd_rewritesFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "doc.md")
	content := "# 方法：设计\n\n正文,内容。他说\"你好\"。\n"
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	cmd := newFixTestCmd()
	cmd.SetArgs([]string{p})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("fix 命令执行失败: %v", err)
	}
	got, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	for _, want := range []string{"# 方法设计", "正文，内容", "他说“你好”"} {
		if !strings.Contains(string(got), want) {
			t.Errorf("文件应含 %q，got %q", want, string(got))
		}
	}
}

// TestFixCmd_skipsRulesNotMatchingSpecLang 英文规范下不得执行 zh 专属规则（R3.3 会把
// 英文数字范围改成全角波浪线形式）。
func TestFixCmd_skipsRulesNotMatchingSpecLang(t *testing.T) {
	dir := t.TempDir()
	if _, err := lint.InitPaperType(dir, lint.PaperTypeEmpirical, lint.LangEN, false); err != nil {
		t.Fatalf("InitPaperType: %v", err)
	}
	p := filepath.Join(dir, "en.md")
	content := "# Title\n\nIncluded 10-16% of patients.\n"
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	cmd := newFixCmd(&config.Config{WorkDir: dir})
	cmd.SetArgs([]string{p})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("fix 命令执行失败: %v", err)
	}
	got, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if strings.Contains(string(got), "～") || string(got) != content {
		t.Errorf("英文规范不应执行 R3.3，got %q", string(got))
	}
}

func TestFixCmd_usesConfiguredLanguageWithoutSpec(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "en.md")
	content := "# Title\n\nIncluded 10-16% of patients.\n"
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := newFixCmd(&config.Config{WorkDir: dir, Lang: lint.LangEN})
	cmd.SetArgs([]string{"--rule", "R3.3", p})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("fix 命令执行失败: %v", err)
	}
	got, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != content {
		t.Fatalf("英文配置不得应用中文 R3.3: got %q", string(got))
	}
}

func TestFixCmd_explicitLanguageAndType(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "en.md")
	content := "# Title\n\nIncluded 10-16% of patients; P=0.3.\n"
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := newFixCmd(&config.Config{WorkDir: dir, Lang: lint.LangZH})
	cmd.SetArgs([]string{"--lang", "en", "--type", "empirical", "--rule", "R2.1,R3.3", p})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("fix 命令执行失败: %v", err)
	}
	got, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), "10-16%") || !strings.Contains(string(got), "P=0.300") {
		t.Fatalf("显式英文/实证规范筛选错误: got %q", string(got))
	}
}

func TestFixCmd_rejectsUnknownRule(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "doc.md")
	content := "# 方法设计\n\n正文,内容。\n"
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := newFixTestCmd()
	cmd.SetArgs([]string{"--rule", "R99.9", p})
	if err := cmd.Execute(); err == nil {
		t.Fatal("未知规则应明确报错")
	}
	got, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != content {
		t.Fatalf("参数错误不应修改文件: got %q", string(got))
	}
}

// TestFixCmd_respectsSpecSkipRules fix 必须与 verify 一样应用 spec 的 skip_rules。
func TestFixCmd_respectsSpecSkipRules(t *testing.T) {
	dir := t.TempDir()
	spec := lint.SpecForType(lint.PaperTypeEmpirical, lint.LangZH)
	spec.SkipRules = []string{"R3.1"}
	if err := lint.WriteSpec(lint.SpecPath(dir, lint.PaperTypeEmpirical, lint.LangZH), spec); err != nil {
		t.Fatalf("WriteSpec: %v", err)
	}
	p := filepath.Join(dir, "doc.md")
	content := "# 方法设计\n\n正文,内容。\n"
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	cmd := newFixCmd(&config.Config{WorkDir: dir})
	cmd.SetArgs([]string{p})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("fix 命令执行失败: %v", err)
	}
	got, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(got) != content {
		t.Errorf("spec.skip_rules 中的 R3.1 不应被修复，got %q", string(got))
	}
}

// TestFixCmd_CRLFAndPreservesLineEndings CRLF 文件应可修复，且保持原行尾风格。
func TestFixCmd_CRLFAndPreservesLineEndings(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "crlf.md")
	content := "# 研究结果。\r\n\r\n正文内容。\r\n"
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	cmd := newFixCmd(&config.Config{WorkDir: dir})
	cmd.SetArgs([]string{p})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("fix 命令执行失败: %v", err)
	}
	got, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if !strings.Contains(string(got), "# 研究结果\r\n") {
		t.Errorf("标题末尾标点应被修复且保留 CRLF，got %q", string(got))
	}
	if strings.Contains(string(got), "# 研究结果。") {
		t.Errorf("标题末尾标点未修复：%q", string(got))
	}
	if strings.Count(strings.ReplaceAll(string(got), "\r\n", ""), "\n") != 0 {
		t.Errorf("不应产生混合行尾：%q", string(got))
	}
}

func TestFixCmd_noChangesSkipsRewrite(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "ok.md")
	content := "# 方法设计\n\n正文内容。\n"
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	cmd := newFixTestCmd()
	cmd.SetArgs([]string{p})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("fix 命令执行失败: %v", err)
	}
	got, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(got) != content {
		t.Errorf("无违规文件不应被改写，got %q", string(got))
	}
}

func TestWorkflowFixMixedEndings(t *testing.T) {
	file := filepath.Join(t.TempDir(), "draft.md")
	src := "\uFEFF---\r\ntitle: \"**Example**\"\n---\r\np=.02。\n# 参考文献\r\n[1] **原文**。\n"
	if err := os.WriteFile(file, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	for _, opt := range []string{"--dry-run", "--backup"} {
		cmd := newFixTestCmd()
		cmd.SetArgs([]string{file, opt})
		if err := cmd.Execute(); err != nil {
			t.Fatal(err)
		}
		want := src
		if opt == "--backup" {
			want = strings.Replace(src, "p=.02", "P=0.020", 1)
			if b, err := os.ReadFile(file + ".bak"); err != nil || string(b) != src {
				t.Fatal("lost backup")
			}
		}
		if b, err := os.ReadFile(file); err != nil || string(b) != want {
			t.Errorf("modified protected bytes: %q", b)
		}
	}
}

func TestFixPreviewAndProjectSelection(t *testing.T) {
	dir := t.TempDir()
	if _, err := lint.InitPaperType(dir, "empirical", "zh", false); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "draft.md")
	input := "# 题目\n正文,内容。\n"
	if err := os.WriteFile(path, []byte(input), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{WorkDir: dir}
	run := func(args ...string) error {
		cmd := newRootCmd(&deps{cfg: cfg})
		cmd.SetArgs(args)
		return cmd.Execute()
	}
	out := captureStdout(t, func() {
		if err := run("fix", path, "--dry-run"); err != nil {
			t.Error(err)
		}
	})
	for _, want := range []string{`"line": 2`, "正文,内容。", "正文，内容。", "empirical-zh"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %s in %s", want, out)
		}
	}
	for _, cmd := range []string{"fix", "verify"} {
		if err := run(cmd, path, "--type", "review"); exitCodeOf(err) != 2 {
			t.Errorf("%s expected selection error, got %v", cmd, err)
		}
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != input {
		t.Fatal("draft changed")
	}
}

func TestFixBackupConflictPreservesDraft(t *testing.T) {
	p := filepath.Join(t.TempDir(), "draft.md")
	files := map[string]string{p: "中文,正文。", p + ".bak": "保留备份。"}
	for file, content := range files {
		if err := os.WriteFile(file, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cmd := newFixTestCmd()
	cmd.SetArgs([]string{p, "--backup"})
	if err := cmd.Execute(); err == nil {
		t.Fatal("accepted existing backup")
	}
	for file, content := range files {
		if got, err := os.ReadFile(file); err != nil || string(got) != content {
			t.Errorf("changed %s", file)
		}
	}
}
