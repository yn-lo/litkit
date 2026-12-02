package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestExpandPathPatterns(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"a.md", "b.md", "c.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	md := filepath.Join(dir, "*.md")
	got := expandPathPatterns([]string{md, filepath.Join(dir, "c.txt"), filepath.Join(dir, "none*.md")})
	want := []string{
		filepath.Join(dir, "a.md"),
		filepath.Join(dir, "b.md"),
		filepath.Join(dir, "c.txt"),
		filepath.Join(dir, "none*.md"), // 无匹配时原样保留，交给下游报错
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("expandPathPatterns = %v, want %v", got, want)
	}
}
