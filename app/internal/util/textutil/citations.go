package textutil

import (
	"iter"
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
		if _, id, ok := Identifier(inner); ok {
			if id == "" {
				return nil
			}
			return append(tokens, inner)
		}
		first, rest, more := strings.Cut(inner, ",")
		if first = strings.TrimSpace(first); first == "" {
			return nil // 损坏的组不能部分进入引用索引或评分。
		}
		tokens = append(tokens, first)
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
func MalformedCitation(inner string) bool { return len(CitationTokens(inner)) == 0 }

// CitationCandidateRE 也捕获未闭合的占位符，供核验和排版报告结构错误。
var CitationCandidateRE = regexp.MustCompile(`\[@([^\[\]\r\n]*)\]?`)

var refsNumber = regexp.MustCompile(`^\d+(?:\.\d+)*`)

// isRefsHeading 仅识别规范的参考文献标题及有限别名，避免把
// “References to methods”等普通章节误判为参考文献段。
// 标题可带编号与末尾标点（如 “## 6. 参考文献”），先剥离再比对。
func isRefsHeading(trimmed string) bool {
	if !strings.HasPrefix(trimmed, "#") {
		return false
	}
	text := refsNumber.ReplaceAllString(strings.TrimSpace(strings.TrimLeft(trimmed, "#")), "")
	title := strings.ToLower(strings.TrimSpace(strings.Trim(text, "：:.、 ")))
	title = strings.NewReplacer("（", "(", "）", ")", " ", "").Replace(title)
	switch title {
	case "参考文献", "主要参考文献", "参考文献(references)", "主要参考文献(references)", "参考资料",
		"references", "reference", "referencelist", "bibliography", "workscited":
		return true
	default:
		return false
	}
}

func frontMatterLines(lines []string) int {
	if len(lines) > 0 && strings.TrimSpace(lines[0]) == "---" {
		for j := 1; j < len(lines); j++ {
			switch strings.TrimSpace(lines[j]) {
			case "---", "...":
				return j + 1
			}
		}
	}
	return 0
}

// markdownCodeLines 为验证和修复提供相同的代码块范围（含围栏行）。
// ponytail: 仅按顶层块分段；嵌套列表/引用的精确范围需升级为 CommonMark 块解析器。
func markdownCodeLines(lines []string) []bool {
	const codeIndentWidth = 4
	protected := make([]bool, len(lines))
	for i, n := 0, frontMatterLines(lines); i < n; i++ {
		protected[i] = true
	}
	var fence byte
	fenceLen := 0
	paragraph := false
	for i, line := range lines {
		if protected[i] {
			continue
		}
		char, length, tail := markdownFence(line)
		if fence != 0 {
			protected[i] = true
			if char == fence && length >= fenceLen && tail == "" {
				fence = 0
			}
			continue
		}
		indent := 0
	indentLoop:
		for _, c := range line {
			switch c {
			case ' ':
				indent++
			case '\t':
				indent += codeIndentWidth - indent%codeIndentWidth
			default:
				break indentLoop
			}
		}
		if indent >= codeIndentWidth && !paragraph {
			protected[i] = true
			continue
		}
		if char != 0 {
			protected[i] = true
			fence, fenceLen = char, length
			paragraph = false
			continue
		}
		// 缩进代码不能中断已开始的段落，跨行代码跨度可含缩进续行。
		trimmed := strings.TrimSpace(line)
		paragraph = trimmed != "" && !strings.HasPrefix(trimmed, "#")
	}
	return protected
}

// markdownFence 识别反引号/波浪号围栏；关闭围栏须同字符、长度不短于开启围栏。
const minFenceLength = 3

func markdownFence(line string) (char byte, length int, tail string) {
	const maxFenceIndent = 3
	indent := len(line) - len(strings.TrimLeft(line, " "))
	if indent > maxFenceIndent {
		return 0, 0, ""
	}
	line = line[indent:]
	if len(line) == 0 || (line[0] != '`' && line[0] != '~') {
		return 0, 0, ""
	}
	for length < len(line) && line[length] == line[0] {
		length++
	}
	if length < minFenceLength {
		return 0, 0, ""
	}
	if line[0] == '`' && strings.Contains(line[length:], "`") {
		return 0, 0, ""
	}
	return line[0], length, strings.TrimSpace(line[length:])
}

// inlineCodeEnd 寻找与开启反引号串等长的关闭串，较长串不提前关闭。
func inlineCodeEnd(line string, start, length int) int {
	delim := strings.Repeat("`", length)
	for pos := start; pos < len(line); {
		offset := strings.Index(line[pos:], delim)
		if offset < 0 {
			break
		}
		i := pos + offset
		end := i + length
		if (i == 0 || line[i-1] != '`') && (end == len(line) || line[end] != '`') {
			return end
		}
		pos = end
	}
	return -1
}

// linkDestinationEnd 保留嵌套括号、转义和可选标题，避免修正 Markdown 链接目标。
func linkDestinationEnd(line string, start int) int {
	depth, quote := 1, byte(0)
	for i := start; i < len(line); i++ {
		c := line[i]
		switch {
		case c == '\\':
			i++
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '(':
			depth++
		case c == ')':
			depth--
			if depth == 0 {
				return i + 1
			}
		}
	}
	return start
}

var (
	protectedInlineRe = regexp.MustCompile("[`]+|\\]\\(|[a-zA-Z][a-zA-Z0-9+.-]*://[^\\s<>\\[\\]]+|</?[A-Za-z][A-Za-z0-9:-]*(?:\\s+[^<>\\n]*)?/?>|<!--[^\\n]*?-->")
	// LinkDefinitionRE 识别 Markdown 链接定义。
	LinkDefinitionRE = regexp.MustCompile(`^\s{0,3}\[[^\]]+\]:`)
)

// InlineMarkdownSpans 返回行内代码、网址、HTML 和链接目标的字节区间。
func InlineMarkdownSpans(line string) iter.Seq2[int, int] {
	return func(yield func(int, int) bool) {
		for scan := 0; scan < len(line); {
			m := protectedInlineRe.FindStringIndex(line[scan:])
			if m == nil {
				break
			}
			start, end := scan+m[0], scan+m[1]
			switch line[start] {
			case '`':
				if closeAt := inlineCodeEnd(line, end, end-start); closeAt >= 0 && !escaped(line, start) {
					end = closeAt
				} else {
					scan = end
					continue
				}
			case ']':
				start++ // 保留标签的右方括号，只保护目标及其括号。
				end = linkDestinationEnd(line, end)
			}

			if !yield(start, end) {
				return
			}
			scan = end
		}
	}
}

func escaped(s string, i int) bool {
	n := 0
	for i > n && s[i-n-1] == '\\' {
		n++
	}
	return n%2 == 1
}

// CitationLines 供核验、索引及排版使用。只遮盖非正文，保持行号与 UTF-8 字节位置。
func CitationLines(lines []string) (text []string, code, refs []bool) {
	code = markdownCodeLines(lines)
	refs = make([]bool, len(lines))
	text = make([]string, len(lines))
	level := 0
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !code[i] && strings.HasPrefix(trimmed, "#") {
			depth := len(trimmed) - len(strings.TrimLeft(trimmed, "#"))
			if depth <= level {
				level = 0
			}
			if level == 0 && isRefsHeading(trimmed) {
				level = depth
			}
		}
		refs[i] = level != 0
		if code[i] || refs[i] || LinkDefinitionRE.MatchString(line) {
			text[i] = strings.Repeat(" ", len(line))
			continue
		}
		text[i] = line
	}
	for i := 0; i < len(lines); {
		if strings.TrimSpace(text[i]) == "" {
			i++
			continue
		}
		end := i + 1
		for end < len(lines) && strings.TrimSpace(text[end]) != "" && !strings.HasPrefix(strings.TrimSpace(text[end]), "#") {
			end++
		}
		maskCitationLiterals(text[i:end])
		i = end
	}
	return text, code, refs
}

func maskCitationLiterals(lines []string) {
	block := strings.Join(lines, "\n")
	buf := []byte(block)
	for start, stop := range InlineMarkdownSpans(block) {
		if block[start] != '`' && block[start] != '<' && block[start] != '(' {
			continue // 保留 doi: 后的 URL。
		}
		for pos := start; pos < stop; pos++ {
			if buf[pos] != '\n' {
				buf[pos] = ' '
			}
		}
	}
	for j := range len(buf) - 1 {
		if buf[j] == '[' && buf[j+1] == '@' && escaped(block, j) {
			buf[j] = ' '
		}
	}
	copy(lines, strings.Split(string(buf), "\n"))
}
