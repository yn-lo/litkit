package lint

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// FixReport 一次自动修正的统计。
type FixReport struct {
	Applied map[string]int `json:"applied"` // 规则 ID → 修正行数
}

// Total 返回修正总行数。
func (r FixReport) Total() int {
	n := 0
	for _, c := range r.Applied {
		n += c
	}
	return n
}

// 修正用正则（集中管理）。
var (
	// ellipsisHold 三点省略号的临时占位符（私有区字符），避免 R3.1 误转省略号首点。
	ellipsisHold    = "\uFFF0"
	halfWidthCnRe   = regexp.MustCompile(`[\x{4e00}-\x{9fff}][,.;:?!]`) // 中文后半角标点（R3.1）
	boldContentRe   = regexp.MustCompile(`\*\*([^*]+)\*\*`)             // 加粗标记（R1.4）
	citePunctMoveRe = regexp.MustCompile(`([。，,.])\s*(\[@[^\]]+\])`)    // 标点后紧跟引用（R6.1）

	// R3.5 中文语境半角括号：整对内含汉字、或汉字紧邻单侧括号时转全角。
	fixParenCnRe = regexp.MustCompile(`\(([^()]*[\x{4e00}-\x{9fff}][^()]*)\)`) // 括号内含汉字
	fixParenLRe  = regexp.MustCompile(`([\x{4e00}-\x{9fff}])\(`)               // 汉字紧邻左半角括号
	fixParenRRe  = regexp.MustCompile(`\)([\x{4e00}-\x{9fff}])`)               // 右半角括号紧邻汉字

	// R3.3 数字范围子模式
	fixPctRangeRe     = regexp.MustCompile(`(\d+(?:\.\d+)?)\s*[-–]\s*(\d+(?:\.\d+)?)%`)                                // 10-16% → 10%～16%
	fixUnitRangeRe    = regexp.MustCompile(`(\d+(?:\.\d+)?)\s*([a-zA-Z℃°]+)\s*[～~]\s*(\d+(?:\.\d+)?)\s*([a-zA-Z℃°]+)`) // 10kg～15kg → 10～15kg
	fixYearRangeRe    = regexp.MustCompile(`(\d{4})年\s*[～~]\s*(\d{4})年`)                                               // 1988年～1998年 → 1988—1998年
	fixHourRangeRe    = regexp.MustCompile(`(\d+(?:\.\d+)?)\s*—\s*(\d+(?:\.\d+)?)\s*(小时|分钟|天|周)`)                      // 24—48小时 → 24～48小时
	fixSlashUnitRe    = regexp.MustCompile(`(\d+(?:\.\d+)?\s*)([a-zA-Z℃°]+)\s*/\s*([a-zA-Z℃°]+)\s*/\s*([a-zA-Z℃°]+)`)  // 5 mg/kg/d → 5 mg/(kg·d)
	protectedInlineRe = regexp.MustCompile("[`]+|\\]\\(|[a-zA-Z][a-zA-Z0-9+.-]*://[^\\s<>\\[\\]]+|</?[A-Za-z][A-Za-z0-9:-]*(?:\\s+[^<>\\n]*)?/?>|<!--[^\\n]*?-->")
	linkDefinitionRe  = regexp.MustCompile(`^\s{0,3}\[[^\]]+\]:`)
)

// fixR31 中文后半角标点转全角（R3.1）。
// 三点省略号 `...` 先用占位符保护（交由 R3.6 整体转换），避免把省略号首点误转成句号。
func fixR31(line string, _ *ManuscriptSpec) (string, bool) {
	changed := false
	line = ellipsisRe.ReplaceAllString(line, ellipsisHold) // `...` → 占位符
	out := halfWidthCnRe.ReplaceAllStringFunc(line, func(m string) string {
		changed = true
		r := []rune(m)
		switch r[1] {
		case ',':
			r[1] = '，'
		case '.':
			r[1] = '。'
		case ';':
			r[1] = '；'
		case ':':
			r[1] = '：'
		case '?':
			r[1] = '？'
		case '!':
			r[1] = '！'
		}
		return string(r)
	})
	out = strings.ReplaceAll(out, ellipsisHold, "...") // 恢复省略号
	return out, changed
}

// fixR35 中文语境半角括号转全角（R3.5）：整对内含汉字、或汉字紧邻单侧括号。
// 纯英文/数字括注与两侧均非汉字的内容不动；幂等（全角括号不再次匹配）。
func fixR35(line string, _ *ManuscriptSpec) (string, bool) {
	changed := false
	apply := func(re *regexp.Regexp, repl string) {
		before := line
		line = re.ReplaceAllString(line, repl)
		if line != before {
			changed = true
		}
	}
	apply(fixParenCnRe, "（${1}）")
	apply(fixParenLRe, "${1}（")
	apply(fixParenRRe, "）${1}")
	return line, changed
}

// fixR36 中文三点省略号转全角（R3.6）：`...` → 「……」。
// 网址行与纯英文行（无汉字）豁免，避免误改链接/英文内容。
func fixR36(line string, _ *ManuscriptSpec) (string, bool) {
	if strings.Contains(line, "://") || !hanRe.MatchString(line) || !ellipsisRe.MatchString(line) {
		return line, false
	}
	out := strings.ReplaceAll(line, "...", "……")
	return out, out != line
}

// fixR32 中文上下文直引号转弯引号（R3.2，开合交替配对）。
func fixR32(line string, _ *ManuscriptSpec) (string, bool) {
	runes := []rune(line)
	changed, open := false, true
	for i, r := range runes {
		if r != '"' {
			continue
		}
		prevCn := i > 0 && unicode.Is(unicode.Han, runes[i-1])
		nextCn := i < len(runes)-1 && unicode.Is(unicode.Han, runes[i+1])
		if !prevCn && !nextCn {
			continue // 非中文上下文（如英文引号）不动
		}
		if open {
			runes[i] = '“'
		} else {
			runes[i] = '”'
		}
		open, changed = !open, true
	}
	return string(runes), changed
}

// fixR21 P 值格式（R2.1）：大写、前导零与最少小数位。
// 比较运算符和实际数值必须原样保留：不把 =/<=/≤ 折叠为 <，也不四舍五入。
// 大于类比较（>/>=/≥）的小数位沿用作者表达，避免把有意义的边界改写。
func fixR21(line string, spec *ManuscriptSpec) (string, bool) {
	changed := false
	decimals := spec.PValueDecimals()
	out := pValueRe.ReplaceAllStringFunc(line, func(m string) string {
		sub := pValueRe.FindStringSubmatch(m)
		op, num := sub[2], sub[3]
		if strings.HasPrefix(num, ".") {
			num = "0" + num
		}
		if !strings.Contains(op, ">") && !strings.Contains(op, "≥") {
			// p_decimals 是最少位数，只补零；截断或四舍五入都会改变实际数值。
			if got := len(num) - strings.Index(num, ".") - 1; got < decimals {
				num += strings.Repeat("0", decimals-got)
			}
		}
		fixed := "P" + op + num
		if fixed != m {
			changed = true
		}
		return fixed
	})
	return out, changed
}

// fixR14 删除加粗标记保留内容（R1.4）。
func fixR14(line string, _ *ManuscriptSpec) (string, bool) {
	out := boldContentRe.ReplaceAllString(line, "$1")
	return out, out != line
}

// fixR71 删除标题中的冒号（R7.1）。英文主标题允许冒号，与 checkR71 口径一致。
func fixR71(line string, spec *ManuscriptSpec) (string, bool) {
	trimmed := strings.TrimSpace(line)
	if !isHeading(trimmed) || (spec != nil && spec.Lang == LangEN && isMainTitle(trimmed)) {
		return line, false
	}
	out := strings.ReplaceAll(line, "：", "")
	out = strings.ReplaceAll(out, ":", "")
	return out, out != line
}

// fixR12 删除标题末尾标点（R1.2）。
//
// checkR12 以 TrimSpace 后的文本判定，修复也须在右裁剪文本上替换，
// 否则行尾带空白（如 "## 方法。 "）时 verify 报违规而 fix 无法修正。
func fixR12(line string, _ *ManuscriptSpec) (string, bool) {
	trimmed := strings.TrimSpace(line)
	if !isHeading(trimmed) || !headingEndRe.MatchString(trimmed) {
		return line, false
	}
	body := strings.TrimRightFunc(line, unicode.IsSpace)
	out := headingEndRe.ReplaceAllString(body, "") + line[len(body):]
	return out, out != line
}

// fixR61 引用移到标点前（R6.1）："结论。[@a]" → "结论[@a]。"。
func fixR61(line string, _ *ManuscriptSpec) (string, bool) {
	changed := false
	out := citePunctMoveRe.ReplaceAllStringFunc(line, func(m string) string {
		sub := citePunctMoveRe.FindStringSubmatch(m)
		changed = true
		return sub[2] + sub[1]
	})
	return out, changed
}

// fixR33 数字范围格式（R3.3 可修子集）。
func fixR33(line string, _ *ManuscriptSpec) (string, bool) {
	changed := false
	apply := func(re *regexp.Regexp, repl string) {
		before := line
		line = re.ReplaceAllString(line, repl)
		if line != before {
			changed = true
		}
	}
	applyFn := func(re *regexp.Regexp, fn func(string) string) {
		before := line
		line = re.ReplaceAllStringFunc(line, fn)
		if line != before {
			changed = true
		}
	}
	// 替换模板用 ${n} 显式边界：$n 后紧跟汉字时会被 Go 解析为命名组导致替换为空
	apply(fixSlashUnitRe, "${1}${2}/(${3}·${4})") // 先处理复合单位（避免 kg 被误当单位两端）
	apply(fixPctRangeRe, "${1}%～${2}%")
	applyFn(fixUnitRangeRe, func(m string) string {
		sub := fixUnitRangeRe.FindStringSubmatch(m)
		// 仅两端单位相同时才可省略重复单位；不同单位（10mg～1g）语义独立，不可合并
		if sub[2] != sub[4] {
			return m
		}
		return sub[1] + "～" + sub[3] + sub[4]
	})
	apply(fixYearRangeRe, "${1}—${2}年")
	apply(fixHourRangeRe, "${1}～${2}${3}")
	return line, changed
}

// FixableRules 返回可自动修正的规则（Fix 非 nil），按 ID 排序。
// 仅覆盖"字符级、无歧义"规则（全半角/引号/P值/加粗/标题冒号/标题末尾标点/
// 引用位置/数字范围）；语义、结构、数值类规则不可修（Fix 为 nil）。
// Fix 是纯函数、幂等，配合 verify 使用："修完再验"闭环。
func FixableRules() []Rule {
	var out []Rule
	for _, r := range AllRules() {
		if r.Fix != nil {
			out = append(out, r)
		}
	}
	return out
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
	return len(line)
}

// maskInlineMarkdown 用不参与格式规则的标记保护代码、URL、HTML 标签和链接目标。
func maskInlineMarkdown(line string) (string, []string) {
	hold := "\x00"
	for strings.Contains(line, hold) {
		hold += "\x00"
	}
	var b strings.Builder
	var restore []string
	pos := 0
	for scan := 0; scan < len(line); {
		m := protectedInlineRe.FindStringIndex(line[scan:])
		if m == nil {
			break
		}
		start, end := scan+m[0], scan+m[1]
		switch line[start] {
		case '`':
			if closeAt := inlineCodeEnd(line, end, end-start); closeAt >= 0 {
				end = closeAt
			} else {
				scan = end
				continue
			}
		case ']':
			start++ // 保留标签的右方括号，只保护目标及其括号。
			end = linkDestinationEnd(line, end)
		}
		b.WriteString(line[pos:start])
		// 保留换行，使跨行代码跨度受到保护且修复统计仍按原始行计算。
		for i, part := range strings.Split(line[start:end], "\n") {
			if i > 0 {
				b.WriteByte('\n')
			}
			token := hold + strconv.Itoa(len(restore)) + hold
			b.WriteString(token)
			restore = append(restore, token, part)
		}
		pos, scan = end, end
	}
	b.WriteString(line[pos:])
	return b.String(), restore
}

// markdownTextForCheck 用与修复相同的保护范围生成校验文本；受保护内容替换为空白，
// 避免校验把 inline code、URL、HTML 或链接目标中的格式误报为可修违规。
func markdownTextForCheck(body []string) []string {
	if len(body) == 0 {
		return nil
	}
	masked, restore := maskInlineMarkdown(strings.Join(body, "\n"))
	for i := 0; i < len(restore); i += 2 {
		masked = strings.ReplaceAll(masked, restore[i], " ")
	}
	lines := strings.Split(masked, "\n")
	for i, ln := range lines {
		if linkDefinitionRe.MatchString(ln) {
			lines[i] = ""
		}
	}
	return lines
}

// ApplyFixes 对内容逐行应用给定规则的 Fix（按传入顺序），返回修正内容与统计。
// 同一行可被多条规则依次修正；计数按"规则 × 行"。
// spec 供需要配置的规则（如 R2.1 P 值小数位）读取；单行校验为空时传 DefaultSpec()。
// BOM（U+FEFF）在开头时先行剥离再逐行处理（否则 isHeading 等判断失效），修复后原样保留。
func ApplyFixes(content string, spec *ManuscriptSpec, rules []Rule) (string, FixReport) {
	bom := strings.HasPrefix(content, "\uFEFF")
	if bom {
		content = strings.TrimPrefix(content, "\uFEFF")
	}
	lines := strings.Split(content, "\n")
	applied := map[string]int{}
	src := sourceFromLines("", lines, spec)
	protected := make([]bool, len(lines))
	for i := range lines {
		protected[i] = true
	}
	for _, n := range src.bodyIdx {
		protected[n-1] = linkDefinitionRe.MatchString(lines[n-1])
	}
	for start := 0; start < len(lines); {
		if protected[start] {
			start++
			continue
		}
		end := start + 1
		for end < len(lines) && !protected[end] {
			end++
		}
		masked, restore := maskInlineMarkdown(strings.Join(lines[start:end], "\n"))
		block := strings.Split(masked, "\n")
		for i, ln := range block {
			for _, r := range rules {
				if r.Fix == nil {
					continue
				}
				if out, ok := r.Fix(ln, spec); ok {
					ln = out
					applied[r.ID]++
				}
			}
			block[i] = ln
		}
		fixed := strings.Join(block, "\n")
		if len(restore) > 0 {
			fixed = strings.NewReplacer(restore...).Replace(fixed)
		}
		copy(lines[start:end], strings.Split(fixed, "\n"))
		start = end
	}
	out := strings.Join(lines, "\n")
	if bom {
		out = "\uFEFF" + out
	}
	return out, FixReport{Applied: applied}
}
