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
