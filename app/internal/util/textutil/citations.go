package textutil

import (
	"regexp"
	"strings"
)

// CitationRE 匹配单行占位符，第一组为括号内去掉 @ 的文本。
var CitationRE = regexp.MustCompile(`\[@([^\[\]\r\n]*)\]`)

// Identifier 区分现场反查标识符与本地 citeKey。
func Identifier(token string) (string, string, bool) {
	typ, id, ok := strings.Cut(strings.TrimSpace(token), ":")
	typ = strings.ToLower(typ)
	switch typ {
	case "doi", "pmid", "arxiv", "title":
		return typ, strings.TrimSpace(id), ok
	}
	return "", "", false
}

// CitationTokens 拆分本地引用组。反查标识符占据余下部分，保留标题等字段中的逗号。
func CitationTokens(inner string) []string {
	var tokens []string
	for {
		inner = strings.TrimSpace(inner)
		if _, _, ok := Identifier(inner); ok {
			return append(tokens, inner)
		}
		first, rest, more := strings.Cut(inner, ",")
		if first = strings.TrimSpace(first); first != "" {
			tokens = append(tokens, first)
		}
		if !more {
			return tokens
		}
		inner = rest
	}
}

// CiteKeys 仅返回无需反查的本地引用。
func CiteKeys(inner string) []string {
	tokens := CitationTokens(inner)
	if n := len(tokens); n > 0 {
		if _, _, ok := Identifier(tokens[n-1]); ok {
			return tokens[:n-1]
		}
	}
	return tokens
}

// MalformedCitation 只检查占位符结构，保留反查题名中的逗号。
func MalformedCitation(inner string) bool {
	for {
		inner = strings.TrimSpace(inner)
		if _, id, ok := Identifier(inner); ok {
			return id == ""
		}
		token, rest, more := strings.Cut(inner, ",")
		if strings.TrimSpace(token) == "" {
			return true
		}
		if !more {
			return false
		}
		inner = rest
	}
}
