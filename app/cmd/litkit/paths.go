// paths.go 提供命令行路径参数的通配符展开。
package main

import (
	"path/filepath"
	"strings"
)

// expandPathPatterns 展开通配符路径（如 manuscript/*.md）。
//
// PowerShell 不展开通配符，会把 manuscript/*.md 原样传给程序；bash/macOS 已由 shell
// 展开，此处再展开一次无副作用。
// 只认 * 和 ?：方括号一律按字面量处理，避免把真实文件名 file[1].md 误当成
// 字符类模式而静默校验到同名展开文件（如 file1.md）。
// 无匹配时原样保留，让下游报出明确的"文件不存在"错误。
func expandPathPatterns(paths []string) []string {
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		if !strings.ContainsAny(p, "*?") {
			out = append(out, p)
			continue
		}
		matches, err := filepath.Glob(p)
		if err != nil || len(matches) == 0 {
			out = append(out, p)
			continue
		}
		out = append(out, matches...)
	}
	return out
}
