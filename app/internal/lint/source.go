package lint

import (
	"bytes"
	"fmt"
	"os"
	"regexp"
	"strings"
)

// Source 表示一个待验证的 Markdown 文件。
type Source struct {
	Path     string
	Lines    []string // 原始行（行号从 1 开始，索引 0 对应第 1 行）
	Body     []string // 正文行（排除代码块/参考文献/表格）
	RefCount int      // 文末编号条目数（endnote）
	HasRefs  bool     // 是否含参考文献段

	// bodyIdx 记录 Body[i] 对应的原始行号（1 起），供规则定位违规行。
	citeLines []string // 含表格及封面，行号与原文对齐
	bodyIdx   []int
}

var refEntry = regexp.MustCompile(`^(?:\[\d+\]|\d+[.、)])\s*\S`)

// isRefsHeading 仅识别规范的参考文献标题及有限别名，避免把
// “References to methods”等普通章节误判为参考文献段。
// 标题可带编号与末尾标点（如 “## 6. 参考文献”），先剥离再比对。
func isRefsHeading(trimmed string) bool {
	if !strings.HasPrefix(trimmed, "#") {
		return false
	}
	_, _, text := headingLevel(trimmed)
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

// ParseSource 从文件路径解析 Source（无 spec，全部行参与分段）。
// 分段逻辑：
//   - 代码块：匹配的反引号/波浪号围栏及缩进代码行排除
//   - 参考文献：从参考文献标题行开始到文件末尾排除
//   - 表格：以 | 开头的连续行排除
//   - 其余为 Body
func ParseSource(path string) (*Source, error) {
	return parseSourceWithSpec(path, nil)
}

// ParseSourceWithSpec 按 spec 分段解析（含封面裁剪与摘要保留），
// 供需要与 verify 保持同一分段口径的调用方（如 citation-refs 行号映射）使用。
func ParseSourceWithSpec(path string, spec *ManuscriptSpec) (*Source, error) {
	return parseSourceWithSpec(path, spec)
}

// isAbstractHeading 判断标题是否为摘要节，覆盖「摘要」「Abstract」「中文摘要」
// 「结构式摘要」等命名变体（R8.2/R4.9 依赖该判定）。
func isAbstractHeading(title string) bool {
	t := strings.ToLower(strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(title), "#")))
	return t == "abstract" || strings.HasSuffix(t, "摘要")
}

// parseSourceWithSpec 从文件路径解析 Source；spec 定义 sections 时，
// 首个 section 标题之前的非标题行（封面/简表字段）不进入 Body，
// 标题行保留（主标题仍受 R1.2 等检查）。摘要节正文始终保留（摘要常置于首个
// section 之前，且 R8.2/R4.9 需要其正文）。
// spec 为 nil 或无 sections 时行为与旧版一致。
func parseSourceWithSpec(path string, spec *ManuscriptSpec) (*Source, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("lint: read source %s: %w", path, err)
	}
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF}) // 去除 UTF-8 BOM
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	lines := strings.Split(text, "\n")

	return sourceFromLines(path, lines, spec), nil
}

func sourceFromLines(path string, lines []string, spec *ManuscriptSpec) *Source {
	// 作用域收口：首个 section 标题行号（1 起），0=无 sections 或未命中
	coverEnd := firstSectionLine(lines, spec)

	src := &Source{Path: path, Lines: lines, citeLines: make([]string, len(lines))}
	codeLines := markdownCodeLines(lines)
	inRefs := false
	inAbstract := false
	for i, ln := range lines {
		lineNo := i + 1
		trimmed := strings.TrimSpace(ln)
		if codeLines[i] {
			continue
		}
		refsHeading := !inRefs && isRefsHeading(trimmed)
		if !inRefs && !refsHeading {
			src.citeLines[i] = ln
		}
		if isHeading(trimmed) {
			_, _, text := headingLevel(trimmed)
			inAbstract = isAbstractHeading(text)
		} else if coverEnd > 0 && lineNo < coverEnd && !inAbstract {
			// 封面区（首个 section 标题之前）：标题行保留，非摘要正文排除
			continue
		}
		// 参考文献标题：自此到文件末尾排除
		if refsHeading {
			inRefs = true
			src.HasRefs = true
			continue
		}
		if inRefs {
			if refEntry.MatchString(trimmed) {
				src.RefCount++
			}
			continue
		}
		// 表格行排除
		if strings.HasPrefix(trimmed, "|") {
			continue
		}
		src.Body = append(src.Body, ln)
		src.bodyIdx = append(src.bodyIdx, lineNo)
	}
	return src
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
		paragraph = trimmed != "" && !isHeading(trimmed)
	}
	return protected
}

// firstSectionLine 返回首个命中 spec.Sections 的标题行号（1 起）；
// spec 为 nil / 无 sections / 无命中时返回 0。
func firstSectionLine(lines []string, spec *ManuscriptSpec) int {
	if spec == nil || len(spec.Sections) == 0 {
		return 0
	}
	for i, ln := range lines {
		t := strings.TrimSpace(ln)
		if !isHeading(t) {
			continue
		}
		if _, _, text := headingLevel(t); text != "" {
			textLower := strings.ToLower(text)
			for _, sec := range spec.Sections {
				if strings.Contains(textLower, strings.ToLower(sec)) {
					return i + 1
				}
			}
		}
	}
	return 0
}

// BodyContent 返回以 \n 连接的正文文本（供 core.ExtractCiteSentences 使用）。
func (s *Source) BodyContent() string {
	return strings.Join(markdownTextForCheck(s.Body), "\n")
}

// BodyLineNumbers 返回 Body 各行对应的原始行号。
func (s *Source) BodyLineNumbers() []int {
	return s.bodyIdx
}

// CitationSource 只用于校验和索引引用，表格中的引用也须可解析。
func (s *Source) CitationSource() *Source {
	out := *s
	if s.citeLines != nil {
		out.Body = markdownTextForCheck(s.citeLines)
		out.bodyIdx = make([]int, len(out.Body))
		for i := range out.bodyIdx {
			out.bodyIdx[i] = i + 1
		}
	} else {
		out.Body = markdownTextForCheck(s.Body)
	}
	return &out
}

// SplitManuscript 保留原始字节。YAML 头部和已有参考文献不参与占位符渲染。
func SplitManuscript(raw string) (prefix, body, refs string) {
	lines := strings.Split(raw, "\n")
	lines[0] = strings.TrimPrefix(lines[0], "\uFEFF")
	protected := markdownCodeLines(lines)
	front := frontMatterLines(lines)
	start, end, pos := 0, len(raw), 0
	for i, ln := range lines {
		if i == 0 && strings.HasPrefix(raw, "\uFEFF") {
			pos = len("\uFEFF")
		}
		if !protected[i] && isRefsHeading(strings.TrimSpace(ln)) {
			end = pos
			break
		}
		pos += len(ln) + 1
		if i+1 == front {
			start = min(pos, len(raw))
		}
	}
	return raw[:start], raw[start:end], raw[end:]
}
