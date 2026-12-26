package lint

import (
	"bytes"
	"fmt"
	"os"
	"regexp"
	"strings"

	"litkit/internal/util/textutil"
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
	refLines  []int // 编号文献条目的原始行号，1 起
}

var refEntry = regexp.MustCompile(`^(?:\[\d+\]|\d+[.、)])`)

// ParseSource 从文件路径解析 Source（无 spec，全部行参与分段）。
// 分段逻辑：
//   - 代码块：匹配的反引号/波浪号围栏及缩进代码行排除
//   - 参考文献：从参考文献标题行到下一个同级或更高级标题之前排除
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

	citeLines, codeLines, refs := textutil.CitationLines(lines)
	src := &Source{Path: path, Lines: lines, citeLines: citeLines}
	inAbstract := false
	for i, ln := range lines {
		lineNo := i + 1
		trimmed := strings.TrimSpace(ln)
		if codeLines[i] {
			continue
		}
		if refs[i] {
			src.HasRefs = true
			if refEntry.MatchString(trimmed) {
				src.RefCount++
				src.refLines = append(src.refLines, lineNo)
			}
			continue
		}
		if isHeading(trimmed) {
			_, _, text := headingLevel(trimmed)
			inAbstract = isAbstractHeading(text)
		} else if coverEnd > 0 && lineNo < coverEnd && !inAbstract {
			// 封面区（首个 section 标题之前）：标题行保留，非摘要正文排除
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
		out.Body = s.citeLines
		out.bodyIdx = make([]int, len(out.Body))
		for i := range out.bodyIdx {
			out.bodyIdx[i] = i + 1
		}
	} else {
		out.Body = markdownTextForCheck(s.Body)
	}
	return &out
}
