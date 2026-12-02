package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestExpandPathPatterns(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"a.md", "b.md", "c.txt", "file1.md", "file[1].md"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got := expandPathPatterns([]string{
		filepath.Join(dir, "*.md"),
		filepath.Join(dir, "c.txt"),
		filepath.Join(dir, "none*.md"),
		filepath.Join(dir, "file[1].md"),
	})
	want := []string{
		filepath.Join(dir, "a.md"),
		filepath.Join(dir, "b.md"),
		filepath.Join(dir, "file1.md"),
		filepath.Join(dir, "file[1].md"),
		filepath.Join(dir, "c.txt"),
		filepath.Join(dir, "none*.md"),   // 无匹配时原样保留，交给下游报错
		filepath.Join(dir, "file[1].md"), // 方括号按字面量处理，不当作字符类
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("expandPathPatterns = %v, want %v", got, want)
	}
}
