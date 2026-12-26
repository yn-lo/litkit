package lint

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"litkit/internal/util/textutil"
)

// Method 规则执行方式。
type Method string

// 规则执行方式常量。
const (
	MethodA Method = "A" // 全自动
	MethodS Method = "S" // 脚本初筛+人工
)

// Mode 验证模式（递增：chapter < draft < final）。
type Mode string

// 验证模式常量（递增启用规则）。
const (
	ModeChapter Mode = "chapter"
	ModeDraft   Mode = "draft"
	ModeFinal   Mode = "final"
)

// Category 规则检查类别（对应 spec yaml 顶层分组，用于 --check/--skip-check 筛选）。
type Category string

// 检查类别常量。
const (
	CatLanguage    Category = "language"    // 语言合规（R0.x）
	CatStructure   Category = "structure"   // 章节结构（R1.x）
	CatStatistics  Category = "statistics"  // 统计格式（R2.x）
	CatPunctuation Category = "punctuation" // 标点符号（R3.x）
	CatStyle       Category = "style"       // 行文风格（R4.x）
	CatCitation    Category = "citation"    // 引用规范（R5.x, R6.x）
	CatHeading     Category = "heading"     // 标题规范（R7.1）
	CatBoastWords  Category = "boast_words" // 自我夸大/AI痕迹（R7.2）
	CatWordCounts  Category = "word_counts" // 字数统计（R8.x）
	CatTodo        Category = "todo"        // 用户标记（R9.x）
)

// ruleIDHeadingOrder R1.3 标题规范规则的 ID。
const ruleIDHeadingOrder = "R1.3"

// P 值格式（R2.1）：p_decimals 是最少小数位，不用于截断或四舍五入实际数值。
const (
	defaultPValueDecimals = 3 // p_decimals 缺省值（生效位数，1~4 可配）
	maxPValueDecimals     = 4 // p_decimals 允许的最大位数

	// R0.1 英文占比阈值
	enWordRatioLimit = 0.40
	percent          = 100.0

	// 高频规则 ID（goconst）
	ruleR17          = "R1.7"
	ruleR21          = "R2.1"
	rulePlaceholder  = "R5.1"
	ruleDensity      = "R5.3"
	ruleCitePosition = "R6.1"
	ruleEndnote      = "R10.3"
	ruleCiteExists   = "R5.6" // 引用存在性校验（[@citeKey] 须在本地库中）
	ruleRetracted    = "R5.7" // 撤稿状态校验（联网查 Crossref updated-by，R5.7）
	ruleCurrency     = "R5.8" // 引用时效（文献跨度过大）
	ruleSelfCite     = "R5.9" // 自引比例上限

	// 行文质量微规则 ID（final 模式，借鉴 academic-paper writing_quality_check）
	ruleR43  = "R4.3"  // 破折号滥用
	ruleR44  = "R4.4"  // 段长均匀（AI 痕迹）
	ruleR45  = "R4.5"  // AI 高频术语黑名单
	ruleR46  = "R4.6"  // 提纲挈领式开头（AI 痕迹）
	ruleR47  = "R4.7"  // 句长突变缺失（节奏呆板）
	ruleR48  = "R4.8"  // 分号过密
	ruleR49  = "R4.9"  // 摘要禁引用
	ruleR410 = "R4.10" // 重复句段（潜在冗余）

	// 重复句段检测默认最小长度（R4.10），spec.repeat_min_len 可覆盖。
	defaultRepeatMinLen = 10

	// 违规文案中重复片段预览的最大 rune 数（R4.10）。
	snippetMaxRunes = 30

	// 破折号滥用阈值（R4.3）：全文双破折号超过该值违规。
	emDashLimit = 4

	// 段长均匀判定（R4.4）：不少于 minUniformParas 段、相对离差 ≤uniformMaxRelDev、
	// 且最大最小段差 ≤uniformMaxSpread 字，视为机械化等长段落。
	minUniformParas  = 3
	uniformMaxRelDev = 0.30
	uniformMaxSpread = 60

	// 句长突变判定（R4.7）：连续 burstinessRun 句字长极差 ≤burstinessWindow 字 → 节奏呆板。
	burstinessRun    = 5
	burstinessWindow = 6

	// 分号上限（R4.8）：每 1000 字分号数超过该值违规（宜用句号切分）。
	semicolonMaxPer1000 = 2

	// maxCiteRun 连续引用聚集上限：超过（N+1 个连续，中间仅空白）视为引用连串违规（R5.3）。
	// 判定基于"聚集程度"而非物理行——行内分散的多个引用不违规（用户修正：句子级密度 → 聚集检查）。
	maxCiteRun = 3
)

// modeRank 用于比较模式递增。
func modeRank(m Mode) int {
	switch m {
	case ModeChapter:
		return 0
	case ModeDraft:
		return 1
	default:
		return 2 // final
	}
}

// Violation 单条违规。
type Violation struct {
	Level      string `json:"level,omitempty"`
	RuleID     string `json:"ruleId"` // 规则编号（FR-LINT-05 三要素之一）
	Line       int    `json:"line,omitempty"`
	Problem    string `json:"problem"`
	Suggestion string `json:"suggestion"`
	// Fixable 该违规可由 `litkit fix` 自动修正（字符级确定性替换）。
	// 让 AI 优先跑 fix 批量修正，而不是逐处手改标点。
	Fixable bool `json:"fixable,omitempty"`
}

// Rule 一条验证规则。
type Rule struct {
	ID       string
	Name     string
	Category Category // 检查类别（对应 spec yaml 顶层分组）
	Langs    []string // ["zh"] / ["en"] / ["zh","en"]
	Types    []string // 适用论文类型，空=全部（如 ["empirical"] 仅实证）
	Method   Method
	From     Mode                                                // 从该模式起启用
	Check    func(src *Source, spec *ManuscriptSpec) []Violation // nil 表示查库/联网检查，由 RunFilesWithStore 执行
	// Fix 自动修正：对单行应用确定性替换，返回修正后行与是否修改。nil=不可修。
	Fix func(line string, spec *ManuscriptSpec) (string, bool)
}

// 预编译正则（mnd：集中管理，避免规则函数内重复编译）。
var (
	parenNoteRe     = regexp.MustCompile(`（[^）]*）`)                                                                         // 术语括注
	headingNumRe    = regexp.MustCompile(`^(\d+(?:\.\d+)*)`)                                                                // 标题编号
	headingEndRe    = regexp.MustCompile(`[。，、；：！？.,;:?!]+$`)                                                               // 标题末尾标点
	boldRe          = regexp.MustCompile(`\*\*[^*]+\*\*`)                                                                   // 加粗
	pValueRe        = regexp.MustCompile(`\b([Pp])\s*(=|<=|>=|<|>|≤|≥)\s*(0?\.\d+)`)                                        // P 值
	halfWidthRe     = regexp.MustCompile(`[\x{4e00}-\x{9fff}][,.;:?!]`)                                                     // 中文后半角标点
	hanRe           = regexp.MustCompile(`[\x{4e00}-\x{9fff}]`)                                                             // 是否存在汉字
	halfParenRe     = regexp.MustCompile(`\([^()]*[\x{4e00}-\x{9fff}][^()]*\)|[\x{4e00}-\x{9fff}]\(|\)[\x{4e00}-\x{9fff}]`) // 中文语境半角括号（R3.5）
	ellipsisRe      = regexp.MustCompile(`\.\.\.`)                                                                          // 三点省略号（R3.6）
	straightQuoteRe = regexp.MustCompile(`[\x{4e00}-\x{9fff}]"|"[\x{4e00}-\x{9fff}]`)                                       // 中文上下文直引号
	apaPlaceholder  = regexp.MustCompile(`\([A-Z][a-z]+,\s*\d{4}\)`)                                                        // (Author, 2024)
	numCiteRe       = regexp.MustCompile(`\[\d+\]`)                                                                         // [数字]
	citePunctRe     = regexp.MustCompile(`[。，,.]\s*\[@[^\]]+\]`)                                                            // 标点后紧跟引用（违规）
	citeRe          = textutil.CitationRE                                                                                   // 引用占位符 [@citeKey]
	pendingCiteRe   = regexp.MustCompile(`\[待引证\]`)                                                                         // 待引证占位符（R5.2，证据不足待人工补文献）
	todoMarkerRe    = regexp.MustCompile(`\[(?:TODO|TBD)\]`)                                                                // 待办标记（R5.4）
	citeRunRe       = regexp.MustCompile(`(?:\[\@[^\]]+\]\s*){2,}`)                                                         // 连续引用连串（2+ 个，中间仅空白）
	figTableRefRe   = regexp.MustCompile(`(?i)(图|表|table|figure)s?\s*(\d+)`)                                                // 图表引用/题注
	redundantRes    = []*regexp.Regexp{
		regexp.MustCompile(`进行`),
		regexp.MustCompile(`通过.*使`),
		regexp.MustCompile(`对.*进行`),
	}

	// R4.3 破折号滥用：中文双破折号「——」（区别于一字线「—」年份范围，避免与 R3.3 误报）。
	emDashDoubleRe = regexp.MustCompile("——")

	// R4.6 提纲挈领式开头（AI 套路话术）：中英文常见开场陈词。
	// 借鉴 academic-paper writing_quality_check "Throat-Clearing Openers"。
	zhOpenerRe = regexp.MustCompile(`本文将|本文旨在|本文拟|本文主要|针对上述问题|基于以上分析|综上所述|总而言之`)
	enOpenerRe = regexp.MustCompile(`(?i)\bIn this (paper|study|review|letter)s?\b|\bIt is (important|worth) (to )?not(ing|e)\b|\bFirst of all\b|\bIt should be noted that\b|\bWhen it comes to\b|\bIt is worth mentioning\b|\bIn today's (?:rapidly )?evolving\b`)

	// R4.5 AI 高频术语黑名单：AI 文本高频空洞词（借鉴 writing_quality_check）。
	// 默认排除 robust/landscape/paradigm/navigate 等带学科义的词（statistics/ecology/哲学/wayfinding 中为规范术语），
	// 其余明确 AI 腔词全收；用户可经 spec.style_exempt_terms 二次豁免。
	enFlaggedRe = regexp.MustCompile(`(?i)\b(delve|tapestry|pivotal|crucial|foster|showcase|testament|leverage|realm|embark|underscore|multifaceted|nuanced|comprehensive|intricate|cornerstone|synergy|holistic|streamline|cutting-edge|groundbreaking)\b`)
	zhFlaggedRe = regexp.MustCompile(`综上所述|不言而喻|众所周知|显而易见|深入探讨|全面深入|有效提升|显著提升|不断完善|日益增长`)

	// R4.7 切句正则（按句末标点粗分句子，用于句长统计）。
	// ponytail: 粗略切句，小数点/缩写会切错，仅作初筛提示不作精确裁决。
	cnSentRe = regexp.MustCompile(`[。！？；]`)
	enSentRe = regexp.MustCompile(`[.!?]`)

	// book 中文编号体系（yueshu.md 二、标题层次）：第一篇/第一章/第一节/一、/（一）/1./（1）
	bookCNNumRe    = regexp.MustCompile(`^第[一二三四五六七八九十百零]+[篇章节]`)   // 第X篇/第X章/第X节
	bookCNOrderRe  = regexp.MustCompile(`^[一二三四五六七八九十百零]+、`)        // 一、
	bookCNParenRe  = regexp.MustCompile(`^[（(][一二三四五六七八九十百零]+[)）]`) // （一）
	bookNumDotRe   = regexp.MustCompile(`^\d+\.\s`)                 // 1. 六级
	bookNumParenRe = regexp.MustCompile(`^[（(]\d+[)）]`)             // （1）七级
	bookDotNumRe   = regexp.MustCompile(`^\d+(?:\.\d+)+`)           // 1.1.1 点分编号（禁用）
	bookPureNumRe  = regexp.MustCompile(`^\d+[、．.]?\s`)             // 纯数字编号（应改用中文体系）

	// R3.3 数字范围规范（yueshu.md 八、数字）
	rangeHyphenPctRe  = regexp.MustCompile(`\d+(?:\.\d+)?\s*[-–]\s*\d+(?:\.\d+)?%`)                                    // 10-16% → 10%～16%
	rangeUnitBothRe   = regexp.MustCompile(`(\d+(?:\.\d+)?)\s*([a-zA-Z℃°]+)\s*[～~]\s*(\d+(?:\.\d+)?)\s*([a-zA-Z℃°]+)`) // 10kg～15kg → 10～15kg（仅同单位）
	yearRangeWaveRe   = regexp.MustCompile(`\d{4}年\s*[～~]\s*\d{4}年`)                                                   // 1988年～1998年 → 1988—1998年
	hourRangeDashRe   = regexp.MustCompile(`\d+(?:\.\d+)?\s*—\s*\d+(?:\.\d+)?\s*(?:小时|分钟|天|周)`)                        // 24—48小时 → 24～48小时
	doubleSlashUnitRe = regexp.MustCompile(`\d+(?:\.\d+)?\s*[a-zA-Z℃°]+\s*/\s*[a-zA-Z℃°]+\s*/\s*[a-zA-Z℃°]+`)          // 5 mg/kg/d → 5 mg/(kg·d)

	// R3.4 计量单位（yueshu.md 五、计量单位）：数字后的中文单位词 / 英制旧制单位
	cnUnitRe = regexp.MustCompile(`\d+(?:\.\d+)?\s*(?:毫米汞柱|毫米水柱|毫克|微克|纳克|千克|公斤|克|厘米|毫米|千米|公里|米|毫升|升|毫摩尔|摩尔|兆帕|千帕|帕|千瓦|瓦|千伏|伏|毫安|安|兆赫|千赫|赫兹|焦耳|牛顿|摄氏度|华氏度|英寸|磅|英尺|尺|寸|两|钱|卡|石)`)
)

// numberPatterns R3.3 子模式表（命中任一即违规，每行报一次）。
var numberPatterns = []struct {
	re         *regexp.Regexp
	problem    string
	suggestion string
}{
	{rangeHyphenPctRe, "范围连接符用了连字符且百分号位置不当", "写为 10%～16% 形式（百分号只在范围末）"},
	{rangeUnitBothRe, "单位重复出现在范围两端", "写为 10～15kg 形式（单位只在范围末）"},
	{yearRangeWaveRe, "年份范围使用了波浪线", "年份范围用一字线：1988—1998年"},
	{hourRangeDashRe, "时间跨度使用了一字线", "时间范围用波浪线：24～48小时"},
	{doubleSlashUnitRe, "复合单位分母含多个斜线", "分母用圆括号且只保留一条斜线：5 mg/(kg·d)"},
}

// countWords 统计字数：中文字符（Han）按 1 字计，英文按空格分词计。
// 返回 (总字数, 英文词数)；英文词定义为含至少一个 ASCII 字母的 token。
// 纯标点 token（不含字母或数字）不计字。
func countWords(s string) (total, en int) {
	var sb strings.Builder
	hasLetter := false
	hasAlnum := false
	flush := func() {
		if sb.Len() == 0 {
			return
		}
		if hasAlnum {
			total++
		}
		if hasLetter {
			en++
		}
		sb.Reset()
		hasLetter = false
		hasAlnum = false
	}
	for _, r := range s {
		switch {
		case unicode.Is(unicode.Han, r):
			flush()
			total++
		case unicode.IsSpace(r):
			flush()
		default:
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
				hasLetter = true
			}
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				hasAlnum = true
			}
			sb.WriteRune(r)
		}
	}
	flush()
	return
}

// wordCount 返回字数（countWords 的总数部分）。
func wordCount(s string) int {
	total, _ := countWords(s)
	return total
}

// headingLevel 解析标题行：返回层级、编号、去编号后的标题文字。
// 层级取 markdown # 数与编号深度（如 2.3.1 为 3）的较大者。
func headingLevel(trimmed string) (level int, num string, text string) {
	hashes := 0
	for hashes < len(trimmed) && trimmed[hashes] == '#' {
		hashes++
	}
	rest := strings.TrimSpace(trimmed[hashes:])
	level = hashes
	if m := headingNumRe.FindString(rest); m != "" {
		num = m
		if depth := strings.Count(m, ".") + 1; depth > level {
			level = depth
		}
		rest = strings.TrimSpace(rest[len(m):])
	}
	return level, num, rest
}

// isHeading 判断（已 trim 的）行是否为标题行。
func isHeading(trimmed string) bool { return strings.HasPrefix(trimmed, "#") }

// isMainTitle 判断标题行是否为论文主标题：一级标题且无编号。
// 主标题是全文唯一的一级无编号标题；摘要/章节标题或带编号标题不满足该条件。
// 编号须后接分隔符（空格/点/顿号），避免把 “3D Printing” 这类数字开头的标题误判为编号标题。
func isMainTitle(trimmed string) bool {
	hashes := 0
	for hashes < len(trimmed) && trimmed[hashes] == '#' {
		hashes++
	}
	if hashes != 1 {
		return false
	}
	rest := strings.TrimSpace(trimmed[hashes:])
	if rest == "" {
		return false
	}
	if m := headingNumRe.FindString(rest); m != "" {
		tail := rest[len(m):]
		if tail == "" || tail[0] == ' ' || tail[0] == '\t' ||
			strings.HasPrefix(tail, ".") || strings.HasPrefix(tail, "、") {
			return false
		}
	}
	return true
}

// --- A 类规则 ---

// checkR01 全文中文：Body 英文单词占比（排除术语括注）>40% 违规。
func checkR01(src *Source, _ *ManuscriptSpec) []Violation {
	total, en := 0, 0
	for _, ln := range src.Body {
		t, e := countWords(parenNoteRe.ReplaceAllString(ln, ""))
		total += t
		en += e
	}
	if total == 0 {
		return nil
	}
	ratio := float64(en) / float64(total)
	if ratio > enWordRatioLimit {
		return []Violation{{
			RuleID:     "R0.1",
			Problem:    fmt.Sprintf("英文单词占比 %.0f%% 超过 40%%", ratio*percent),
			Suggestion: "全文应以中文撰写，英文仅限专业术语首次括注",
		}}
	}
	return nil
}

// checkR02 标题中文：标题行英文字母占比 >30% 违规。
func checkR02(src *Source, _ *ManuscriptSpec) []Violation {
	var vs []Violation
	for i, ln := range src.Body {
		t := strings.TrimSpace(ln)
		if !isHeading(t) {
			continue
		}
		letters, han := 0, 0
		for _, r := range t {
			switch {
			case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z'):
				letters++
			case unicode.Is(unicode.Han, r):
				han++
			}
		}
		if denom := letters + han; denom > 0 && float64(letters)/float64(denom) > 0.30 {
			vs = append(vs, Violation{
				RuleID:     "R0.2",
				Line:       src.bodyIdx[i],
				Problem:    "标题英文字母占比超过 30%",
				Suggestion: "标题应以中文为主",
			})
		}
	}
	return vs
}

// checkR11 章节层级：标题层级 > spec.Heading.MaxLevel 违规。
func checkR11(src *Source, spec *ManuscriptSpec) []Violation {
	var vs []Violation
	for i, ln := range src.Body {
		t := strings.TrimSpace(ln)
		if !isHeading(t) {
			continue
		}
		level, _, _ := headingLevel(t)
		if level > spec.Heading.MaxLevel {
			vs = append(vs, Violation{
				RuleID:     "R1.1",
				Line:       src.bodyIdx[i],
				Problem:    fmt.Sprintf("标题层级 %d 超过上限 %d", level, spec.Heading.MaxLevel),
				Suggestion: "降低标题层级",
			})
		}
	}
	return vs
}

// checkR12 标题长度：去编号标题字数 > MaxLength 违规；末尾有标点违规。
func checkR12(src *Source, spec *ManuscriptSpec) []Violation {
	var vs []Violation
	for i, ln := range src.Body {
		t := strings.TrimSpace(ln)
		if !isHeading(t) {
			continue
		}
		_, _, text := headingLevel(t)
		if n := wordCount(text); n > spec.Heading.MaxLength {
			vs = append(vs, Violation{
				RuleID:     "R1.2",
				Line:       src.bodyIdx[i],
				Problem:    fmt.Sprintf("标题字数 %d 超过上限 %d", n, spec.Heading.MaxLength),
				Suggestion: "精简标题",
			})
		}
		if headingEndRe.MatchString(text) {
			vs = append(vs, Violation{
				RuleID:     "R1.2",
				Line:       src.bodyIdx[i],
				Problem:    "标题末尾有标点",
				Suggestion: "删除标题末尾标点",
			})
		}
	}
	return vs
}

// checkR13 标题审查：大标题存在性 + 强制编号（require_numbering）+ 层级对齐 + 顺序排列。
//
// 判定模型：
//   - 第一个标题是论文大标题，必须无编号；首个标题带编号或全文无标题 → 缺大标题
//   - 大标题之后的标题须带编号（require_numbering 开启时），且从 1 开始
//   - 有编号：markdown # 数须与编号深度一致（# 1、## 1.1、### 1.1.1）
//   - 有编号：编号递增、不跳号、层级挂接合法（编号栈）
func checkR13(src *Source, spec *ManuscriptSpec) []Violation {
	return checkHeadingOrder(src, spec, false)
}

func checkHeadingOrder(src *Source, spec *ManuscriptSpec, chapter bool) []Violation {
	// book 采用中文编号体系（第一篇/第一章/一、/（一）），与论文点分编号不同，走独立分支
	if spec.PaperType == PaperTypeBook {
		return checkBookHeading(src, spec)
	}
	var vs []Violation
	prev := []int{}
	firstHeading := true  // 尚未处理第一个标题
	firstNumbered := true // 尚未处理第一个编号标题
	requireNum := spec.Heading.NumberingRequired()
	for i, ln := range src.Body {
		t := strings.TrimSpace(ln)
		if !isHeading(t) {
			continue
		}
		hashes := 0
		for hashes < len(t) && t[hashes] == '#' {
			hashes++
		}
		_, num, headingText := headingLevel(t)
		line := src.bodyIdx[i]
		if num == "" {
			// 摘要/Abstract 惯例不编号，不参与编号栈
			if isAbstractHeading(headingText) {
				firstHeading = false
				continue
			}
			if firstHeading {
				// 首个无编号标题 = 大标题，合法，不参与编号栈
				firstHeading = false
				continue
			}
			// 大标题之后的无编号标题：强制编号时违规（不参与顺序栈）
			if requireNum {
				vs = append(vs, Violation{
					RuleID: ruleIDHeadingOrder, Line: line,
					Problem:    "标题未带数字编号",
					Suggestion: "按层级添加编号：# 1、## 1.1、### 1.1.1（编号深度与 # 数对齐）",
				})
			}
			continue
		}
		if firstHeading && !chapter {
			// 首个标题带编号 → 缺大标题
			vs = append(vs, Violation{
				RuleID: ruleIDHeadingOrder, Line: line,
				Problem:    "缺少大标题：首个标题带编号",
				Suggestion: "根据文章内容设计一个合适的大标题置于文首（不编号），章节从 1 开始编号",
			})
		}
		firstHeading = false
		parts := parseHeadingNum(num)
		// 层级对齐：markdown # 数 == 编号深度
		if hashes != len(parts) {
			vs = append(vs, Violation{
				RuleID: ruleIDHeadingOrder, Line: line,
				Problem:    fmt.Sprintf("标题 %s 的 markdown 层级（%d 个 #）与编号深度（%d）不对齐", joinHeadingNum(parts), hashes, len(parts)),
				Suggestion: "编号深度应与 # 数一致：# 1、## 1.1、### 1.1.1",
			})
		}
		if firstNumbered && !chapter {
			if len(parts) > 1 {
				vs = append(vs, Violation{
					RuleID: ruleIDHeadingOrder, Line: line,
					Problem:    fmt.Sprintf("首个编号标题 %s 缺少父级标题", joinHeadingNum(parts)),
					Suggestion: "顶层章节应从单级编号（如 1）开始",
				})
			}
			if parts[0] != 1 {
				vs = append(vs, Violation{
					RuleID: ruleIDHeadingOrder, Line: line,
					Problem:    fmt.Sprintf("顶层章节编号应从 1 开始，got %d", parts[0]),
					Suggestion: "顶层章节编号从 1 开始递增",
				})
			}
		} else if !firstNumbered && !validNextHeading(prev, parts) {
			vs = append(vs, Violation{
				RuleID: ruleIDHeadingOrder, Line: line,
				Problem:    fmt.Sprintf("标题编号 %s 顺序异常（上一编号 %s）", joinHeadingNum(parts), joinHeadingNum(prev)),
				Suggestion: "编号须按层级递增排列：同级顺延、子级在父级下从 1 开始",
			})
		}
		firstNumbered = false
		prev = parts
	}
	if firstHeading {
		// 全文无任何标题
		vs = append(vs, Violation{
			RuleID: ruleIDHeadingOrder, Line: 1,
			Problem:    "缺少大标题：全文未找到任何标题",
			Suggestion: "根据文章内容设计一个合适的大标题置于文首（不编号）",
		})
	}
	return vs
}

// checkBookHeading 书籍标题审查（yueshu.md 二、标题层次）。
//
// 判定模型（book 中文编号体系）：
//   - 首个标题为文件顶层：默认 auto 下可为书名（无编号）或任意合法编号，
//     兼容整本书/单章/单节成文件；book_top_level 可强制指定（book=须书名，chapter=须篇/章级）
//   - 禁用 1.1.1 点分编号；纯数字编号应改用中文体系
//   - 篇/章/节编号同类连续递进（第一章→第二章）
//   - 标题层级（# 数）逐级递进，不可跳级
func checkBookHeading(src *Source, spec *ManuscriptSpec) []Violation {
	var vs []Violation
	firstHeading := true     // 首个标题 = 文件顶层（书名或最高编号标题）
	prevHashes := 0          // 上一标题的 markdown # 数
	topSeq := map[byte]int{} // 篇/章/节 → 上一个数字（同类连续）
	for i, ln := range src.Body {
		t := strings.TrimSpace(ln)
		if !isHeading(t) {
			continue
		}
		hashes := 0
		for hashes < len(t) && t[hashes] == '#' {
			hashes++
		}
		rest := strings.TrimSpace(t[hashes:])
		line := src.bodyIdx[i]
		if firstHeading {
			firstHeading = false
			if rest == "" {
				vs = append(vs, Violation{RuleID: ruleIDHeadingOrder, Line: line,
					Problem: "空标题（# 后无文字）", Suggestion: "删除空标题或补充标题"})
				continue
			}
			if !bookTopLevelOK(rest, spec.BookTopLevel) {
				problem, suggestion := bookTopLevelHint(spec.BookTopLevel)
				vs = append(vs, Violation{RuleID: ruleIDHeadingOrder, Line: line,
					Problem: problem, Suggestion: suggestion})
			}
			prevHashes = hashes
			continue
		}
		// 点分编号（1.1.1）禁用
		if bookDotNumRe.MatchString(rest) {
			vs = append(vs, Violation{RuleID: ruleIDHeadingOrder, Line: line,
				Problem:    "标题使用了点分编号（1.1.1 国际编号方式）",
				Suggestion: "改用中文编号体系：第一篇/第一章/第一节/一、/（一）/1./（1）"})
			continue
		}
		// 未编号 / 纯数字编号
		if !isBookNumbered(rest) {
			problem, suggestion := "标题未带中文编号", "按层级添加中文编号：第一章/第一节/一、/（一）/1./（1）"
			if bookPureNumRe.MatchString(rest) {
				problem, suggestion = "标题使用了纯数字编号", "改用中文编号体系（如 第一章、第一节、一、）"
			}
			vs = append(vs, Violation{RuleID: ruleIDHeadingOrder, Line: line,
				Problem: problem, Suggestion: suggestion})
			continue
		}
		// 层级跳变（# 数只能逐级递进）
		if hashes > prevHashes+1 {
			vs = append(vs, Violation{RuleID: ruleIDHeadingOrder, Line: line,
				Problem:    fmt.Sprintf("标题层级从 %d 跳至 %d", prevHashes, hashes),
				Suggestion: "标题层级应逐级递进，不可跳级"})
		}
		prevHashes = hashes
		// 篇/章/节编号连续（同类各自递进）
		if m := bookCNNumRe.FindString(rest); m != "" {
			kind := m[len(m)-1] // 篇/章/节
			n := cnToInt(m[1 : len(m)-1])
			if prev, ok := topSeq[kind]; ok && n != prev+1 {
				vs = append(vs, Violation{RuleID: ruleIDHeadingOrder, Line: line,
					Problem:    fmt.Sprintf("%s编号不连续（上一%s为 %d，got %d）", string(kind), string(kind), prev, n),
					Suggestion: "编号须连续递进"})
			}
			topSeq[kind] = n
		}
	}
	if firstHeading {
		vs = append(vs, Violation{RuleID: ruleIDHeadingOrder, Line: 1,
			Problem: "缺少标题：全文未找到任何标题", Suggestion: "根据书稿内容补充文件顶层标题（书名或章节标题）"})
	}
	return vs
}

// bookTopLevelOK 判断首个标题是否符合 book_top_level 要求的文件顶层级别。
func bookTopLevelOK(rest, level string) bool {
	switch level {
	case "book":
		return !isBookNumbered(rest) // 整本书单文件：首标题须为书名（无编号）
	case "chapter":
		m := bookCNNumRe.FindString(rest)
		return m != "" && (strings.HasSuffix(m, "章") || strings.HasSuffix(m, "篇"))
	case "section":
		return isBookNumbered(rest) // 节文件：任意合法中文编号
	default: // auto / 空
		return true // 书名或任意合法编号均可
	}
}

// bookTopLevelHint 返回 book_top_level 校验未通过时的违规提示。
func bookTopLevelHint(level string) (problem, suggestion string) {
	switch level {
	case "book":
		return "缺少书名：首个标题带编号", "设计一个不编号的书名置于文首"
	case "chapter":
		return "首个标题不是篇/章级", "文件顶层标题应为 第X篇/第X章（如 第一章 ×××）"
	default: // section
		return "首个标题未带中文编号", "文件顶层标题应为 第X节 或更低级中文编号（第一节/一、/（一））"
	}
}

// isBookNumbered 判断标题文字是否带合法的中文编号（book 七级体系之一）。
func isBookNumbered(rest string) bool {
	return bookCNNumRe.MatchString(rest) || bookCNOrderRe.MatchString(rest) ||
		bookCNParenRe.MatchString(rest) || bookNumDotRe.MatchString(rest) || bookNumParenRe.MatchString(rest)
}

// cnToInt 中文数字转阿拉伯数字（支持 一~九、十、百、零 组合，如 十五=15、一百零二=102）。
func cnToInt(s string) int {
	section, digit := 0, 0
	for _, r := range s {
		switch r {
		case '零':
			digit = 0
		case '一':
			digit = 1
		case '二':
			digit = 2
		case '三':
			digit = 3
		case '四':
			digit = 4
		case '五':
			digit = 5
		case '六':
			digit = 6
		case '七':
			digit = 7
		case '八':
			digit = 8
		case '九':
			digit = 9
		case '十':
			if digit == 0 {
				digit = 1
			}
			section += digit * 10
			digit = 0
		case '百':
			if digit == 0 {
				digit = 1
			}
			section += digit * 100
			digit = 0
		}
	}
	return section + digit
}

// parseHeadingNum 将编号串 "1.2.3" 拆为 []int{1,2,3}。
func parseHeadingNum(s string) []int {
	raw := strings.Split(s, ".")
	out := make([]int, 0, len(raw))
	for _, p := range raw {
		if n, err := strconv.Atoi(p); err == nil {
			out = append(out, n)
		}
	}
	return out
}

// joinHeadingNum 将 []int{1,2} 拼为 "1.2"。
func joinHeadingNum(parts []int) string {
	ss := make([]string, len(parts))
	for i, p := range parts {
		ss[i] = strconv.Itoa(p)
	}
	return strings.Join(ss, ".")
}

// validNextHeading 判断 parts 是否为 prev 的一个合法后续编号。
func validNextHeading(prev, parts []int) bool {
	// 深入一层：parts == prev + [1]
	if len(parts) == len(prev)+1 && parts[len(prev)] == 1 {
		ok := true
		for i := range prev {
			if parts[i] != prev[i] {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	// 同级续 / 回退到某祖先续：parts == prev[:k-1] + (prev[k-1]+1)
	for k := 1; k <= len(prev); k++ {
		if len(parts) != k {
			continue
		}
		ok := parts[k-1] == prev[k-1]+1
		for j := 0; ok && j < k-1; j++ {
			if parts[j] != prev[j] {
				ok = false
			}
		}
		if ok {
			return true
		}
	}
	return false
}

// checkR15 章节完整性：spec.Sections 每项须出现在某个标题文字中（去编号、忽略大小写）。
//
// 缺口防护：AI 漏写整章时，编号/层级检查均无法发现，需与章节清单显式比对。
func checkR15(src *Source, spec *ManuscriptSpec) []Violation {
	if len(spec.Sections) == 0 {
		return nil
	}
	var headings []string
	for _, ln := range src.Body {
		t := strings.TrimSpace(ln)
		if !isHeading(t) {
			continue
		}
		if _, _, text := headingLevel(t); text != "" {
			headings = append(headings, strings.ToLower(text))
		}
	}
	var vs []Violation
	for _, sec := range spec.Sections {
		secLower := strings.ToLower(sec)
		found := false
		for _, h := range headings {
			if strings.Contains(h, secLower) {
				found = true
				break
			}
		}
		if !found {
			vs = append(vs, Violation{
				RuleID:     "R1.5",
				Line:       1,
				Problem:    "缺少章节：" + sec,
				Suggestion: "按 manuscript-spec.yaml 的 sections 清单补齐该章节",
			})
		}
	}
	return vs
}

// checkR19 章节语义顺序：标题须按 spec.Sections 的顺序出现（R1.5 只查存在性，不查先后）。
//
// 判定模型（与 R1.5 同口径收集标题文字、忽略大小写）：
//   - 将 spec.Sections 每一节在标题流中首次匹配的下标记为 pos[i]（缺失=-1，缺失由 R1.5 报告）
//   - 相邻两节均存在时须严格递增（pos[i-1] < pos[i]），否则报顺序违规
//   - 只报"先后颠倒"，不重复报缺失（R1.5 已覆盖），book 无章节清单自动跳过
func checkR19(src *Source, spec *ManuscriptSpec) []Violation {
	if len(spec.Sections) <= 1 {
		return nil
	}
	// 收集标题（去编号文字）与行号
	type headingHit struct {
		text string
		line int
	}
	var headings []headingHit
	for i, ln := range src.Body {
		t := strings.TrimSpace(ln)
		if !isHeading(t) {
			continue
		}
		if _, _, text := headingLevel(t); text != "" {
			headings = append(headings, headingHit{text: strings.ToLower(text), line: src.bodyIdx[i]})
		}
	}
	// 每节首次匹配下标与行号
	pos := make([]int, len(spec.Sections))
	lines := make([]int, len(spec.Sections))
	for i, sec := range spec.Sections {
		secLower := strings.ToLower(sec)
		pos[i] = -1
		for j, h := range headings {
			if strings.Contains(h.text, secLower) {
				pos[i], lines[i] = j, h.line
				break
			}
		}
	}
	var vs []Violation
	for i := 1; i < len(spec.Sections); i++ {
		if pos[i-1] < 0 || pos[i] < 0 {
			continue // 缺失节由 R1.5 报告
		}
		if pos[i] <= pos[i-1] {
			vs = append(vs, Violation{
				RuleID:     "R1.9",
				Line:       lines[i],
				Problem:    fmt.Sprintf("章节顺序异常：%q 出现在 %q 之前", spec.Sections[i], spec.Sections[i-1]),
				Suggestion: fmt.Sprintf("章节约按 manuscript-spec.yaml 的 sections 顺序排列：%s", strings.Join(spec.Sections, " → ")),
			})
		}
	}
	return vs
}

// checkR16 空章节：编号标题到下一个同级/上级标题之间无任何内容违规。
//
// 分组标题（后紧跟更深层级子标题）由子标题承载内容，不判空；
// 判定基于原始 Lines，章节内的表格/图片行算有内容。
func checkR16(src *Source, _ *ManuscriptSpec) []Violation {
	var vs []Violation
	first := true
	for i, ln := range src.Body {
		t := strings.TrimSpace(ln)
		if !isHeading(t) {
			continue
		}
		curLevel, num, _ := headingLevel(t)
		if first {
			first = false
			if num == "" {
				continue // 大标题豁免
			}
		}
		if num == "" {
			continue // 未编号标题由 R1.3 处理
		}
		start := src.bodyIdx[i]   // 标题行号（1 起）
		end := len(src.Lines) + 1 // 下一标题行号；无则视为文件末尾后一行
		hasChild := false         // 下一标题是否更深层级（子标题）
		for j := i + 1; j < len(src.Body); j++ {
			if isHeading(strings.TrimSpace(src.Body[j])) {
				end = src.bodyIdx[j]
				nextLevel, _, _ := headingLevel(strings.TrimSpace(src.Body[j]))
				if nextLevel > curLevel {
					hasChild = true
				}
				break
			}
		}
		if hasChild {
			continue // 分组标题：内容承载于子标题下
		}
		hasContent := false
		for k := start; k < end-1; k++ { // 0-based：标题行之后到下一标题之前
			if strings.TrimSpace(src.Lines[k]) != "" {
				hasContent = true
				break
			}
		}
		if !hasContent {
			vs = append(vs, Violation{
				RuleID:     "R1.6",
				Line:       start,
				Problem:    "标题下无正文内容",
				Suggestion: "补充该章节正文，或删除空标题",
			})
		}
	}
	return vs
}

// checkR17 空/重复标题：# 后无文字违规；编号或文字重复在第二次出现处违规。
func checkR17(src *Source, _ *ManuscriptSpec) []Violation {
	var vs []Violation
	seenNum := map[string]int{}  // 编号 → 首现行号
	seenText := map[string]int{} // 文字（小写）→ 首现行号
	for i, ln := range src.Body {
		t := strings.TrimSpace(ln)
		if !isHeading(t) {
			continue
		}
		_, num, text := headingLevel(t)
		line := src.bodyIdx[i]
		if num == "" && text == "" {
			vs = append(vs, Violation{
				RuleID:     ruleR17,
				Line:       line,
				Problem:    "空标题（# 后无文字）",
				Suggestion: "删除空标题或补充标题文字",
			})
			continue
		}
		if num != "" {
			if prevLine, dup := seenNum[num]; dup {
				vs = append(vs, Violation{
					RuleID:     ruleR17,
					Line:       line,
					Problem:    fmt.Sprintf("标题编号 %s 重复（首次出现在第 %d 行）", num, prevLine),
					Suggestion: "修正编号，保证唯一且按层级递增",
				})
			} else {
				seenNum[num] = line
			}
		}
		if text != "" {
			key := strings.ToLower(text)
			if prevLine, dup := seenText[key]; dup {
				vs = append(vs, Violation{
					RuleID:     ruleR17,
					Line:       line,
					Problem:    fmt.Sprintf("标题文字“%s”重复（首次出现在第 %d 行）", text, prevLine),
					Suggestion: "修改标题文字，避免重复",
				})
			} else {
				seenText[key] = line
			}
		}
	}
	return vs
}

// figTableKey 归一化图表键：表/table → tableN，图/figure → figureN。
func figTableKey(kind, num string) string {
	switch strings.ToLower(kind) {
	case "表", "table":
		return "table" + num
	default:
		return "figure" + num
	}
}

// nearTableOrImage 判断第 i 行 ±2 行内是否有 markdown 表格行（| 开头）或图片（![）。
func nearTableOrImage(lines []string, i int) bool {
	for j := i - 2; j <= i+2 && j < len(lines); j++ {
		if j < 0 {
			continue
		}
		t := strings.TrimSpace(lines[j])
		if strings.HasPrefix(t, "|") || strings.Contains(t, "![") {
			return true
		}
	}
	return false
}

// figTableRefs 返回正文行中的图表引用匹配（子匹配索引），并排除构词误命中：
// 「代表1种」「发表3篇」中的「表1」「表3」不是图表引用。
func figTableRefs(line string) [][]int {
	all := figTableRefRe.FindAllStringSubmatchIndex(line, -1)
	out := all[:0]
	for _, m := range all {
		if isFigTableRefContext(line, m[0]) {
			out = append(out, m)
		}
	}
	return out
}

// figTableRefContext 判断匹配前的字符是否构成引用语境：
// 行首、非汉字（空格/ASCII/标点），或中文引导词（见/如/于/由/按/示/和/与/及/至/从/据/参/、/，/（/：）。
func isFigTableRefContext(line string, start int) bool {
	if start == 0 {
		return true
	}
	prev := []rune(line[:start])
	r := prev[len(prev)-1]
	if r < '\u4e00' || r > '\u9fff' {
		return true
	}
	return strings.ContainsRune("见如于由按示和与及至从据参、，。；：（(【[", r)
}

// checkR18 图表交叉引用：正文引用图/表 N 但全文找不到题注定义违规。
//
// 题注定义 = 题注行（图N/表N/Figure N/Table N）满足之一：标题行、含图片 ![、
// 或 ±2 行内紧邻表格行（| 开头）。普通行文中的"如表1所示"不算定义。
func checkR18(src *Source, _ *ManuscriptSpec) []Violation {
	defined := map[string]bool{}
	for i, ln := range src.Lines {
		t := strings.TrimSpace(ln)
		for _, m := range figTableRefRe.FindAllStringSubmatch(t, -1) {
			if isHeading(t) || strings.Contains(t, "![") || nearTableOrImage(src.Lines, i) {
				defined[figTableKey(m[1], m[2])] = true
			}
		}
	}
	var vs []Violation
	reported := map[string]bool{}
	for i, ln := range src.Body {
		for _, m := range figTableRefs(ln) {
			kind, num := ln[m[2]:m[3]], ln[m[4]:m[5]]
			key := figTableKey(kind, num)
			if defined[key] || reported[key] {
				continue
			}
			reported[key] = true
			vs = append(vs, Violation{
				RuleID:     "R1.8",
				Line:       src.bodyIdx[i],
				Problem:    fmt.Sprintf("引用了%s%s，但全文未找到对应题注定义", kind, num),
				Suggestion: "补充该图表及题注（题注须紧邻表格或图片），或修正引用编号",
			})
		}
	}
	return vs
}

// bodyRuleViolations 遍历正文行，凡 re 命中即追加一条规则违规（单行匹配类规则通用模板）。
func bodyRuleViolations(src *Source, re *regexp.Regexp, ruleID, problem, suggestion string) []Violation {
	var vs []Violation
	for i, ln := range src.Body {
		if re.MatchString(ln) {
			vs = append(vs, Violation{RuleID: ruleID, Line: src.bodyIdx[i], Problem: problem, Suggestion: suggestion})
		}
	}
	return vs
}

// checkR14 正文禁止加粗：Body 行含 **...** 违规（表格已在解析阶段排除）。
func checkR14(src *Source, _ *ManuscriptSpec) []Violation {
	return bodyRuleViolations(src, boldRe, "R1.4", "正文含加粗", "移除 ** 加粗标记")
}

// checkR21 P 值格式：大写、前导零与最少小数位。
// 不改变比较运算符或实际数值；大于类比较（>/>=/≥）的小数位由作者自定。
func checkR21(src *Source, spec *ManuscriptSpec) []Violation {
	decimals := spec.PValueDecimals()
	var vs []Violation
	for i, ln := range src.Body {
		line := src.bodyIdx[i]
		for _, m := range pValueRe.FindAllStringSubmatch(ln, -1) {
			letter, op, num := m[1], m[2], m[3]
			if letter == "p" {
				vs = append(vs, Violation{
					RuleID:     ruleR21,
					Line:       line,
					Problem:    "P 值应大写",
					Suggestion: "将 p 改为 P",
				})
			}
			if strings.HasPrefix(num, ".") {
				vs = append(vs, Violation{
					RuleID:     ruleR21,
					Line:       line,
					Problem:    "P 值缺少前导零",
					Suggestion: "写为 0.xx 形式",
				})
				continue
			}
			if strings.Contains(op, ">") || strings.Contains(op, "≥") {
				continue // 大于类：保留原语义与小数位，不做折叠/补位
			}
			if got := len(num) - strings.Index(num, ".") - 1; got < decimals {
				vs = append(vs, Violation{
					RuleID:     ruleR21,
					Line:       line,
					Problem:    fmt.Sprintf("P 至少保留 %d 位小数，got %s", decimals, num),
					Suggestion: fmt.Sprintf("补足为 %d 位小数，不改变数值", decimals),
				})
			}
		}
	}
	return vs
}

// checkR31 全半角：中文字符后紧跟半角标点违规。
// 三点省略号 `...` 先剔除（交由 R3.6 整体判定），避免把省略号首点误报为句号。
func checkR31(src *Source, _ *ManuscriptSpec) []Violation {
	var vs []Violation
	for i, ln := range src.Body {
		if halfWidthRe.MatchString(ellipsisRe.ReplaceAllString(ln, "")) {
			vs = append(vs, Violation{RuleID: "R3.1", Line: src.bodyIdx[i], Problem: "中文后使用了半角标点", Suggestion: "改用全角标点"})
		}
	}
	return vs
}

// checkR32 中文引号：中文上下文出现直引号违规。
func checkR32(src *Source, _ *ManuscriptSpec) []Violation {
	return bodyRuleViolations(src, straightQuoteRe, "R3.2", "中文上下文使用了直引号", "改用中文弯引号")
}

// checkR35 中文括号：半角括号内含汉字，或紧邻汉字（中文语境）违规。
// 纯英文/数字括注（如 (SD)、(HR=1.5)，两侧不与汉字邻接）视为可接受的半角用法，不报。
func checkR35(src *Source, _ *ManuscriptSpec) []Violation {
	return bodyRuleViolations(src, halfParenRe, "R3.5",
		"中文语境使用了半角括号",
		"改用全角括号（内容含汉字或紧邻中文时，如（SD））")
}

// checkR36 中文省略号：中文句内三点 `...` 违规，应写全角省略号「……」。
// 网址/含 :// 的行与纯英文行（无汉字）豁免。
func checkR36(src *Source, _ *ManuscriptSpec) []Violation {
	var vs []Violation
	for i, ln := range src.Body {
		if strings.Contains(ln, "://") || !ellipsisRe.MatchString(ln) || !hanRe.MatchString(ln) {
			continue
		}
		vs = append(vs, Violation{
			RuleID:     "R3.6",
			Line:       src.bodyIdx[i],
			Problem:    "中文句内使用了半角三点省略号",
			Suggestion: "改用全角省略号……（连续两个 U+2026）",
		})
	}
	return vs
}

// checkR33 数字范围规范（yueshu.md 八、数字）：范围用波浪线、百分号只在范围末、
// 年份范围用一字线、复合单位分母用圆括号。
// 单位范围仅在两端单位相同时才算"重复"（10kg～15kg）；不同单位范围（10mg～1g）
// 是合法的科学表达，不报（报了也无法自动修，会造成 fix 死循环）。
func checkR33(src *Source, _ *ManuscriptSpec) []Violation {
	var vs []Violation
	for i, ln := range src.Body {
		for _, p := range numberPatterns {
			if p.re == rangeUnitBothRe && !sameUnitRange(ln) {
				continue
			}
			if p.re.MatchString(ln) {
				vs = append(vs, Violation{RuleID: "R3.3", Line: src.bodyIdx[i],
					Problem: p.problem, Suggestion: p.suggestion})
				break
			}
		}
	}
	return vs
}

// sameUnitRange 行内是否存在两端单位相同的数字范围（10kg～15kg）。
func sameUnitRange(ln string) bool {
	for _, m := range rangeUnitBothRe.FindAllStringSubmatch(ln, -1) {
		if m[2] == m[4] {
			return true
		}
	}
	return false
}

// checkR34 计量单位（yueshu.md 五、计量单位）：禁用中文单位词与英制/旧制单位。
// 时间单位例外（5～8天、6小时单独使用用中文）。
func checkR34(src *Source, _ *ManuscriptSpec) []Violation {
	return bodyRuleViolations(src, cnUnitRe, "R3.4",
		"使用了中文计量单位词或英制/旧制单位",
		"改用法定计量单位符号（如 mg、cm、mmHg）；时间单位可用中文（5～8天）")
}

// checkR51 引用占位符：(Author, 2024) 与 [数字] 违规（参考文献段已排除）。
func checkR51(src *Source, spec *ManuscriptSpec) []Violation {
	var vs []Violation
	for i, ln := range src.Body {
		for _, m := range textutil.CitationCandidateRE.FindAllStringSubmatch(ln, -1) {
			if !strings.HasSuffix(m[0], "]") {
				vs = append(vs, Violation{RuleID: rulePlaceholder, Line: src.bodyIdx[i], Problem: "引用占位符未闭合 " + m[0], Suggestion: "在同一行补全 [@citeKey] 或将字面示例放入代码中"})
			} else if textutil.MalformedCitation(m[1]) {
				vs = append(vs, Violation{RuleID: rulePlaceholder, Line: src.bodyIdx[i], Problem: "引用占位符含空项 " + m[0], Suggestion: "补全引用标识符或删除空项"})
			}
		}
		if spec.CitationMode == CitationModeEndnote {
			continue
		}
		if apaPlaceholder.MatchString(ln) || numCiteRe.MatchString(ln) {
			vs = append(vs, Violation{
				RuleID:     rulePlaceholder,
				Line:       src.bodyIdx[i],
				Problem:    "检测到非规范引用占位符",
				Suggestion: "改用 [@citeKey] 占位符",
			})
		}
	}
	return vs
}

// checkR52 待引证占位符：[待引证] 未补齐违规。
//
// 仅 final 模式生效：chapter/draft 阶段 [待引证] 是"证据不足待人工补文献"的合法中间态，
// 写作过程中不得因此判 fail（否则模型会为规避违规而删除论断或改写为不承重的空话）。
// 终稿（final）必须清零，故 From 设为 ModeFinal。
func checkR52(src *Source, _ *ManuscriptSpec) []Violation {
	return bodyRuleViolations(src, pendingCiteRe, "R5.2",
		"待引证占位符未补齐",
		"补充引用后移除标记；文献须来自文献库（litkit search / lib list）")
}

// checkR54 待办标记：[TODO] / [TBD] 违规（作者备忘，任何模式都应清除，故 From 为 ModeDraft）。
func checkR54(src *Source, _ *ManuscriptSpec) []Violation {
	return bodyRuleViolations(src, todoMarkerRe, "R5.4", "含待办标记", "清除标记")
}

// checkR61 引用位置：标点后紧跟 [@xxx] 违规（引用应在标点前）。
func checkR61(src *Source, _ *ManuscriptSpec) []Violation {
	var hits []Violation
	for i, line := range src.Body {
		if !citePunctRe.MatchString(line) {
			continue
		}
		n := src.bodyIdx[i]
		if ambiguousCitation(src.Lines, n-1) {
			hits = append(hits, citationReview(n))
		} else {
			hits = append(hits, Violation{RuleID: ruleCitePosition, Line: n, Problem: "句点后紧跟引用标记", Suggestion: "引用标记应置于标点之前，如 ...发展[@Kxq]。", Fixable: true})
		}
	}
	return hits
}

// checkR71 标题冒号：标题行含 ： 或 : 违规。
// 英文主标题（一级且无编号，如 "Title: Subtitle"）惯例允许冒号，其余标题仍检查。
func checkR71(src *Source, spec *ManuscriptSpec) []Violation {
	var vs []Violation
	for i, ln := range src.Body {
		t := strings.TrimSpace(ln)
		if !isHeading(t) {
			continue
		}
		if spec != nil && spec.Lang == LangEN && isMainTitle(t) {
			continue
		}
		if headingColonRe.MatchString(fixProtectedRE.ReplaceAllString(t, "")) {
			vs = append(vs, Violation{
				RuleID:     "R7.1",
				Line:       src.bodyIdx[i],
				Problem:    "标题含冒号",
				Suggestion: "移除标题中的冒号",
			})
		}
	}
	return vs
}

// checkR72 自我夸大：关键词表扫描违规（词表从 spec 读取，可用户自定义）。
func checkR72(src *Source, spec *ManuscriptSpec) []Violation {
	words := spec.BoastWordList()
	var vs []Violation
	for i, ln := range src.Body {
		lower := strings.ToLower(ln)
		for _, w := range words {
			if strings.Contains(lower, strings.ToLower(w)) && !slices.ContainsFunc(spec.BoastExempt, func(s string) bool { return strings.EqualFold(s, w) }) {
				level, problem, suggestion := LevelError, "含自我夸大词", "改用客观表述"
				if spec.BoastWords == nil && !slices.Contains([]string{"彻底解决", "完美解决", "绝无仅有", "史无前例", "无与伦比", "unparalleled", "perfect solution"}, w) {
					level, problem, suggestion = LevelWarning, "需核对措辞", "确认论断范围与证据相符"
				}
				vs = append(vs, Violation{
					RuleID: "R7.2", Level: level,
					Line:       src.bodyIdx[i],
					Problem:    fmt.Sprintf("%s %q", problem, w),
					Suggestion: suggestion,
				})
				break // 一行报一次
			}
		}
	}
	return vs
}

// checkR73 自定义禁用字词：按 spec.ForbiddenTerms 扫描正文子串命中违规。
// 每条可配自定义违规提示 Note（空=默认文案）。空列表不检查。
func checkR73(src *Source, spec *ManuscriptSpec) []Violation {
	terms := spec.ForbiddenTerms
	var vs []Violation
	for i, ln := range src.Body {
		lower := strings.ToLower(ln)
		for _, ft := range terms {
			if !strings.Contains(lower, strings.ToLower(ft.Term)) {
				continue
			}
			problem := fmt.Sprintf("正文含自定义禁用字词 %q", ft.Term)
			if ft.Note != "" {
				problem = ft.Note
			}
			vs = append(vs, Violation{
				RuleID:     "R7.3",
				Line:       src.bodyIdx[i],
				Problem:    problem,
				Suggestion: "请移除或替换该字词",
			})
			break // 一行报一次
		}
	}
	return vs
}

// checkR91 用户标记：含 【 或 】 违规。
func checkR91(src *Source, _ *ManuscriptSpec) []Violation {
	var vs []Violation
	for i, ln := range src.Body {
		if strings.Contains(ln, "【") || strings.Contains(ln, "】") {
			vs = append(vs, Violation{
				RuleID:     "R9.1",
				Line:       src.bodyIdx[i],
				Problem:    "含用户标记【】",
				Suggestion: "移除【】标记",
			})
		}
	}
	return vs
}

// --- 字数规则（A 类，from:final） ---

// checkR81 全文字数：Body 总字数不在 spec.WordCount.Total 区间违规。
func checkR81(src *Source, spec *ManuscriptSpec) []Violation {
	total := 0
	for _, ln := range src.Body {
		total += wordCount(ln)
	}
	lo, hi := spec.WordCount.Total[0], spec.WordCount.Total[1]
	if total < lo || total > hi {
		return []Violation{{
			RuleID:     "R8.1",
			Problem:    fmt.Sprintf("全文字数 %d 不在 %d-%d 区间", total, lo, hi),
			Suggestion: "调整全文篇幅",
		}}
	}
	return nil
}

// checkR82 摘要字数：摘要/Abstract 标题后段落字数不在 spec.WordCount.Abstract 区间违规。
func checkR82(src *Source, spec *ManuscriptSpec) []Violation {
	idx := -1
	for i, ln := range src.Body {
		t := strings.TrimSpace(ln)
		if !isHeading(t) {
			continue
		}
		title := strings.TrimSpace(strings.TrimLeft(t, "#"))
		if isAbstractHeading(title) {
			idx = i
			break
		}
	}
	if idx < 0 {
		return nil
	}
	words := 0
	for j := idx + 1; j < len(src.Body); j++ {
		if isHeading(strings.TrimSpace(src.Body[j])) {
			break
		}
		words += wordCount(src.Body[j])
	}
	lo, hi := spec.WordCount.Abstract[0], spec.WordCount.Abstract[1]
	if words < lo || words > hi {
		return []Violation{{
			RuleID:     "R8.2",
			Line:       src.bodyIdx[idx],
			Problem:    fmt.Sprintf("摘要字数 %d 不在 %d-%d 区间", words, lo, hi),
			Suggestion: "调整摘要篇幅",
		}}
	}
	return nil
}

// --- S 类规则（初筛输出） ---

// checkR42 句式冗余：匹配冗余句式，命中提示人工确认。
func checkR42(src *Source, _ *ManuscriptSpec) []Violation {
	var vs []Violation
	for i, ln := range src.Body {
		for _, re := range redundantRes {
			if re.MatchString(ln) {
				vs = append(vs, Violation{
					RuleID:     "R4.2",
					Line:       src.bodyIdx[i],
					Problem:    "句式可能冗余",
					Suggestion: "需人工确认是否冗余",
				})
				break
			}
		}
	}
	return vs
}

// paraCount 一段内容段落的起始行号与字数（R4.4 段长均匀用）。
type paraCount struct {
	line  int
	words int
}

// paragraphWordCounts 统计内容段落（跳过空行与标题行）的起始行号与字数。
// 与 R8.3 段长规则同一分段口径：连续非空行为一段。
func paragraphWordCounts(src *Source) []paraCount {
	var out []paraCount
	inPara := false
	var start, words int
	flush := func() {
		if inPara {
			out = append(out, paraCount{line: start, words: words})
		}
		inPara = false
		words = 0
	}
	for i, ln := range src.Body {
		t := strings.TrimSpace(ln)
		if t == "" || isHeading(t) {
			flush()
			continue
		}
		if !inPara {
			inPara = true
			start = src.bodyIdx[i]
		}
		words += wordCount(ln)
	}
	flush()
	return out
}

// checkR43 破折号滥用：全文双破折号「——」超过 emDashLimit 处违规（AI 插入式说明过多）。
func checkR43(src *Source, _ *ManuscriptSpec) []Violation {
	count, line := 0, 0
	for i, ln := range src.Body {
		if n := len(emDashDoubleRe.FindAllStringIndex(ln, -1)); n > 0 {
			count += n
			if line == 0 {
				line = src.bodyIdx[i]
			}
		}
	}
	if count > emDashLimit {
		return []Violation{{
			RuleID:     ruleR43,
			Line:       line,
			Problem:    fmt.Sprintf("全文双破折号 %d 处（超过 %d），插入式说明过多", count, emDashLimit),
			Suggestion: "破折号插入说明应克制；多于数处改用分句或圆括号",
		}}
	}
	return nil
}

// checkR44 段长均匀：内容段字数高度一致（相对离差小且跨度小）→ AI 机械化分段特征。
func checkR44(src *Source, _ *ManuscriptSpec) []Violation {
	counts := paragraphWordCounts(src)
	if len(counts) < minUniformParas {
		return nil
	}
	sum := 0
	for _, c := range counts {
		sum += c.words
	}
	mean := float64(sum) / float64(len(counts))
	maxDev, minN, maxN := 0.0, int(^uint(0)>>1), 0
	for _, c := range counts {
		dev := float64(c.words) - mean
		if dev < 0 {
			dev = -dev
		}
		if dev > maxDev {
			maxDev = dev
		}
		if c.words < minN {
			minN = c.words
		}
		if c.words > maxN {
			maxN = c.words
		}
	}
	if mean > 0 && maxDev/mean <= uniformMaxRelDev && (maxN-minN) <= uniformMaxSpread {
		return []Violation{{
			RuleID:     ruleR44,
			Line:       counts[0].line,
			Problem:    fmt.Sprintf("全文 %d 个段落长度过于均匀，疑为机械化等长分段（AI 痕迹）", len(counts)),
			Suggestion: "按内容自然断段，避免各段字数高度一致",
		}}
	}
	return nil
}

// checkR46 提纲挈领式开头：命中 AI 套路开场陈词（直入论点为佳）。
func checkR46(src *Source, _ *ManuscriptSpec) []Violation {
	var vs []Violation
	for i, ln := range src.Body {
		t := strings.TrimSpace(ln)
		if t == "" || isHeading(t) {
			continue
		}
		if zhOpenerRe.MatchString(t) || enOpenerRe.MatchString(t) {
			vs = append(vs, Violation{
				RuleID:     ruleR46,
				Line:       src.bodyIdx[i],
				Problem:    "疑似提纲挈领式开头（AI 套路话术）",
				Suggestion: "直入论点，去掉开场陈词",
			})
		}
	}
	return vs
}

// checkR45 AI 高频术语：命中默认空洞词表则提示是否为最精确用词（S 类，需人工确认）。
// 按 spec.Lang 分中英词表；spec.StyleExemptTerms 提供豁免词（学科术语/固定搭配）。
func checkR45(src *Source, spec *ManuscriptSpec) []Violation {
	re := enFlaggedRe
	if spec.Lang == LangZH {
		re = zhFlaggedRe
	}
	exempt := map[string]bool{}
	for _, w := range spec.StyleExemptTerms {
		exempt[strings.ToLower(strings.TrimSpace(w))] = true
	}
	var vs []Violation
	for i, ln := range src.Body {
		t := strings.TrimSpace(ln)
		if t == "" || isHeading(t) {
			continue
		}
		for _, m := range re.FindAllString(t, -1) {
			if exempt[strings.ToLower(m)] {
				continue
			}
			vs = append(vs, Violation{
				RuleID:     ruleR45,
				Line:       src.bodyIdx[i],
				Problem:    "疑似 AI 高频空洞词「" + m + "」：是否为最精确用词？",
				Suggestion: "若是学科术语可经 spec.style_exempt_terms 豁免；否则换用更精确的词",
			})
		}
	}
	return vs
}

// checkR47 句长突变缺失：连续 burstinessRun 句字长极差 ≤burstinessWindow → 句子节奏呆板（S 类）。
// 借鉴 writing_quality_check Burstiness：5+ 连续句子邪容在窄字长区间。
func checkR47(src *Source, spec *ManuscriptSpec) []Violation {
	var b strings.Builder
	for _, ln := range src.Body {
		t := strings.TrimSpace(ln)
		if t == "" || isHeading(t) {
			continue
		}
		b.WriteString(t)
	}
	re := enSentRe
	if spec.Lang == LangZH {
		re = cnSentRe
	}
	var lens []int
	for _, s := range re.Split(b.String(), -1) {
		if w := wordCount(strings.TrimSpace(s)); w > 0 {
			lens = append(lens, w)
		}
	}
	if len(lens) < burstinessRun {
		return nil
	}
	bestRun := 0
	for i := 0; i < len(lens); i++ {
		lo, hi, j := lens[i], lens[i], i
		for j < len(lens) {
			if lens[j] < lo {
				lo = lens[j]
			}
			if lens[j] > hi {
				hi = lens[j]
			}
			if hi-lo > burstinessWindow {
				break
			}
			j++
		}
		if j-i > bestRun {
			bestRun = j - i
		}
		i = j - 1 // 已探明的最远边界，跳过中间起点
	}
	if bestRun >= burstinessRun {
		return []Violation{{
			RuleID:     ruleR47,
			Line:       src.bodyIdx[0],
			Problem:    fmt.Sprintf("正文有最长连续 %d 句字长差 ≤%d 字，句子节奏呆板", bestRun, burstinessWindow),
			Suggestion: "穿插短句（≤10 字）或合并冗余长句，让句长有自然起伏",
		}}
	}
	return nil
}

// checkR48 分号过密：每千字分号数超过 semicolonMaxPer1000（S 类）。
// 借鉴 writing_quality_check：AI 常用分号链并列子句，宜用句号切分。
func checkR48(src *Source, spec *ManuscriptSpec) []Violation {
	semi := "；"
	if spec.Lang != LangZH {
		semi = ";"
	}
	words, semiCount := 0, 0
	var firstLine int
	for i, ln := range src.Body {
		if isHeading(strings.TrimSpace(ln)) {
			continue
		}
		words += wordCount(ln)
		if n := strings.Count(ln, semi); n > 0 {
			semiCount += n
			if firstLine == 0 {
				firstLine = src.bodyIdx[i]
			}
		}
	}
	if words > 0 && semiCount*1000 > semicolonMaxPer1000*words {
		return []Violation{{
			RuleID:     ruleR48,
			Line:       firstLine,
			Problem:    fmt.Sprintf("分号 %d 处（约 %.1f/千字，限 %d/千字）", semiCount, float64(semiCount)*1000/float64(words), semicolonMaxPer1000),
			Suggestion: "无紧密并列关系时改用句号切分为独立句子",
		}}
	}
	return nil
}

// checkR49 摘要禁引用：摘要/Abstract 段落内不得含 [@citeKey]（S 类）。
// 借鉴 abstract_writing_guide：摘要不含引用为各刊通例。
func checkR49(src *Source, _ *ManuscriptSpec) []Violation {
	idx := -1
	for i, ln := range src.Body {
		t := strings.TrimSpace(ln)
		if isHeading(t) {
			title := strings.TrimSpace(strings.TrimLeft(t, "#"))
			if isAbstractHeading(title) {
				idx = i
				break
			}
		}
	}
	if idx < 0 {
		return nil
	}
	var vs []Violation
	for j := idx + 1; j < len(src.Body); j++ {
		if isHeading(strings.TrimSpace(src.Body[j])) {
			break
		}
		if citeRe.MatchString(src.Body[j]) {
			vs = append(vs, Violation{
				RuleID:     ruleR49,
				Line:       src.bodyIdx[j],
				Problem:    "摘要中含引用",
				Suggestion: "摘要应无引用，移除引用占位符",
			})
		}
	}
	return vs
}

// repeatCand 一条重复片段候选：首次出现区间 [start,end) 与全部出现区间。
type repeatCand struct {
	start, end int
	occ        [][2]int // 全部出现区间
}

// repeatCandidates 扫描重复片段候选：L-gram 分组两两配对取极大匹配
// （起点左一字不同、不可再左扩），右扩到最长。
// ponytail: 组内两两配对 O(k²)（k=同一 L-gram 出现次数），正常文稿 k 很小；
// 病理重复（同段几十次）退化为 O(n²) 仍可用，实测成瓶颈再换后缀数组。
func repeatCandidates(text []rune, minLen int) []repeatCand {
	groups := map[string][]int{}
	for p := 0; p+minLen <= len(text); p++ {
		key := string(text[p : p+minLen])
		groups[key] = append(groups[key], p)
	}
	bySpan := map[[2]int]int{} // (start,end) → cands 下标（同一片段多次出现合并）
	var cands []repeatCand
	for _, pos := range groups {
		if len(pos) < 2 {
			continue
		}
		for a := 0; a < len(pos); a++ {
			for b := a + 1; b < len(pos); b++ {
				i, j := pos[a], pos[b]
				if i > 0 && j > 0 && text[i-1] == text[j-1] {
					continue // 可左扩：由更左起点的配对报告
				}
				e := 0
				for i+e < len(text) && j+e < len(text) && text[i+e] == text[j+e] {
					e++
				}
				if j-i < e {
					continue // 两次出现相互重叠：单串自身周期重复（如连续同字符排线），非冗余
				}
				sp := [2]int{i, i + e}
				if idx, ok := bySpan[sp]; ok {
					cands[idx].occ = append(cands[idx].occ, [2]int{j, j + e})
					continue
				}
				bySpan[sp] = len(cands)
				cands = append(cands, repeatCand{start: i, end: i + e, occ: [][2]int{{i, i + e}, {j, j + e}}})
			}
		}
	}
	return cands
}

// longestRepeats 最长优先去重：候选每次出现均包含于已保留更长候选的出现内 → 丢弃。
func longestRepeats(cands []repeatCand) []repeatCand {
	sort.Slice(cands, func(a, b int) bool {
		la, lb := cands[a].end-cands[a].start, cands[b].end-cands[b].start
		if la != lb {
			return la > lb
		}
		return cands[a].start < cands[b].start
	})
	inOcc := func(iv [2]int, c *repeatCand) bool {
		for _, o := range c.occ {
			if iv[0] >= o[0] && iv[1] <= o[1] {
				return true
			}
		}
		return false
	}
	var kept []repeatCand
	for _, c := range cands {
		covered := true
		for _, iv := range c.occ {
			ok := false
			for k := range kept {
				if inOcc(iv, &kept[k]) {
					ok = true
					break
				}
			}
			if !ok {
				covered = false
				break
			}
		}
		if !covered {
			kept = append(kept, c)
		}
	}
	return kept
}

// checkR410 重复句段：正文任意连续 ≥spec.repeat_min_len 字片段出现 ≥2 次判潜在冗余（S 类）。
// 只报最长重复段：某片段每次出现均包含于更长重复段的出现内时不单独报，避免同段碎片刷屏。
// 摘要与参考文献不参与：摘要需高度凝练地复述全文结论，与正文的呼应不算冗余；
// 参考文献段由 ParseSource 排除（含编号/别名标题）。
// 违规文案列出各次出现的行号，AI 据此定位（片段不足一行时给行区间）。
func checkR410(src *Source, spec *ManuscriptSpec) []Violation {
	minLen := spec.RepeatLen()
	if minLen < 2 {
		minLen = 2 // 1-gram 分组爆炸且无判冗余意义，钳到 2
	}
	// 拼接正文（去标题/空行、跳过摘要与参考文献），lineOf 记录每个字符位置对应的原始行号
	var text []rune
	var lineOf []int
	inAbstract := false
	for i, ln := range src.Body {
		t := strings.TrimSpace(ln)
		if isHeading(t) {
			_, _, title := headingLevel(t)
			inAbstract = isAbstractHeading(title)
			continue
		}
		if t == "" || inAbstract {
			continue
		}
		for _, r := range t {
			text = append(text, r)
			lineOf = append(lineOf, src.bodyIdx[i])
		}
	}
	if len(text) < 2*minLen {
		return nil
	}
	var vs []Violation
	for _, c := range longestRepeats(repeatCandidates(text, minLen)) {
		snippet := string(text[c.start:c.end])
		if r := []rune(snippet); len(r) > snippetMaxRunes {
			snippet = string(r[:snippetMaxRunes]) + "…"
		}
		vs = append(vs, Violation{
			RuleID:     ruleR410,
			Line:       lineOf[c.start],
			Problem:    fmt.Sprintf("连续 %d 字片段 %q 重复出现 %d 次（%s，潜在冗余）", c.end-c.start, snippet, len(c.occ), occLines(c.occ, lineOf)),
			Suggestion: "删减或改写重复表述，同一论述保留一处",
		})
	}
	return vs
}

// occLineMax 违规文案中列出的出现位置上限（超出只列前若干处，附总数）。
const occLineMax = 5

// occLines 把重复片段的各次出现位置格式化为行号列表，供 AI 直接定位：
// 单个片段未跨行写作 "第 3 行"，跨行写作 "第 3-4 行"，多处用顿号连接；
// 同一行的多次出现只列一次（次数已在问题描述里）。
func occLines(occ [][2]int, lineOf []int) string {
	locs := make([]string, 0, min(len(occ), occLineMax))
	for _, iv := range occ {
		lo, hi := lineOf[iv[0]], lineOf[iv[1]-1]
		loc := strconv.Itoa(lo)
		if lo != hi {
			loc = fmt.Sprintf("%d-%d", lo, hi)
		}
		if len(locs) > 0 && locs[len(locs)-1] == loc {
			continue
		}
		if len(locs) == occLineMax {
			break
		}
		locs = append(locs, loc)
	}
	s := "第 " + strings.Join(locs, "、") + " 行"
	if len(occ) > occLineMax {
		s += fmt.Sprintf(" 等 %d 处", len(occ))
	}
	return s
}

// checkR53 引用密度：引用聚集程度 + 全文引用篇数区间。
//
// 聚集检查：连续 N+1 个引用（中间仅空白）连串出现违规——引用应分散到论述对应处，
// 而非堆叠。基于"聚集"而非物理行：行内被文字隔开的多个引用（一个论点一个引用）不违规。
func checkR53(src *Source, spec *ManuscriptSpec) []Violation {
	var vs []Violation
	limit := spec.Citation.CiteRunLimit()
	seen := map[string]bool{} // citeKey 去重，总数按去重篇数计
	for i, ln := range src.Body {
		for _, m := range citeRunRe.FindAllString(ln, -1) {
			n := len(citeRe.FindAllString(m, -1))
			if n > limit {
				vs = append(vs, Violation{
					RuleID:     ruleDensity,
					Line:       src.bodyIdx[i],
					Problem:    fmt.Sprintf("连续 %d 个引用聚集出现（超过 %d）", n, limit),
					Suggestion: "引用应分散到对应论述处，避免连续堆叠",
				})
				break // 一行报一次
			}
		}
		for _, m := range citeRe.FindAllString(ln, -1) {
			for _, key := range textutil.CiteKeys(m[2 : len(m)-1]) {
				key = strings.ToLower(key) // citeKey 身份大小写不敏感
				seen[key] = true
			}
		}
	}
	total := len(seen)
	if spec.CitationMode == CitationModeEndnote {
		total = src.RefCount
	}
	lo, hi := spec.Citation.Count[0], spec.Citation.Count[1]
	if total < lo || total > hi {
		vs = append(vs, Violation{
			RuleID:     ruleDensity,
			Problem:    fmt.Sprintf("全文引用 %d 篇，不在 %d-%d 区间", total, lo, hi),
			Suggestion: "调整引用数量",
		})
	}
	return vs
}

// checkR83 段长：Body 连续非空行为一段，字数不在 spec.WordCount.Paragraph 区间违规。
func checkR83(src *Source, spec *ManuscriptSpec) []Violation {
	var vs []Violation
	lo, hi := spec.WordCount.Paragraph[0], spec.WordCount.Paragraph[1]
	inPara := false
	paraStart, paraWords := 0, 0
	flush := func() {
		if inPara && (paraWords < lo || paraWords > hi) {
			vs = append(vs, Violation{
				RuleID:     "R8.3",
				Line:       paraStart,
				Problem:    fmt.Sprintf("段落字数 %d 不在 %d-%d 区间", paraWords, lo, hi),
				Suggestion: "调整段落长度",
			})
		}
		inPara = false
		paraWords = 0
	}
	for i, ln := range src.Body {
		t := strings.TrimSpace(ln)
		if t == "" {
			flush()
			continue
		}
		// 标题行不计入段落（R8.3 只检内容段落）
		if isHeading(t) {
			flush()
			continue
		}
		if !inPara {
			inPara = true
			paraStart = src.bodyIdx[i]
		}
		paraWords += wordCount(ln)
	}
	flush()
	return vs
}

// inlineCiteRe 内联引用标记：[1] / [1,2]（非 [@citeKey] 形式的数字引用）。
var inlineCiteRe = regexp.MustCompile(`\[\d+(?:[,，]\s*\d+)*\]`)

// checkR103 在 endnote 模式检查正文内联引用和文末参考文献节。
func checkR103(src *Source, spec *ManuscriptSpec) []Violation {
	if spec.CitationMode != CitationModeEndnote {
		return nil
	}
	var vs []Violation
	for i, ln := range src.Body {
		t := strings.TrimSpace(ln)
		if isHeading(t) {
			continue
		}
		m := inlineCiteRe.FindString(t)
		if m == "" {
			m = citeRe.FindString(t)
		}
		if m == "" {
			m = apaPlaceholder.FindString(t)
		}
		if m != "" {
			vs = append(vs, Violation{
				RuleID:     ruleEndnote,
				Line:       src.bodyIdx[i],
				Problem:    "endnote 模式正文出现内联引用 " + m,
				Suggestion: "删除内联引用标记，文献统一列入文末参考文献节",
			})
		}
	}
	if !src.HasRefs || len(src.refLines) == 0 {
		vs = append(vs, Violation{RuleID: ruleEndnote, Line: 1, Problem: "文末缺少已编号的参考文献", Suggestion: "在文末参考文献节列出从 1 开始的编号条目"})
	}
	seen := map[string]bool{}
	for i, n := range src.refLines {
		raw := strings.TrimSpace(src.Lines[n-1])
		label := refEntry.FindString(raw)
		number, _ := strconv.Atoi(strings.Trim(label, "[].、)"))
		entry := strings.ToLower(strings.Join(strings.Fields(raw[len(label):]), " "))
		if number != i+1 {
			vs = append(vs, Violation{RuleID: ruleEndnote, Line: n, Problem: fmt.Sprintf("参考文献编号 %s 不连续", label), Suggestion: fmt.Sprintf("核对缺项和重复编号，本条应为 %d", i+1)})
		}
		if entry == "" || seen[entry] {
			vs = append(vs, Violation{RuleID: ruleEndnote, Line: n, Problem: "文末参考文献为空或重复", Suggestion: "核对原文和稿外证据表，补全条目或去重后重新编号"})
		}
		seen[entry] = true
	}
	return vs
}

// checkR102 每节字数区间（R10.2）：spec.SectionLimits 配置的节，其正文
// （该节标题到下一标题之间）字数不在 [min, max] 区间违规；未配置的节不查。
func checkR102(src *Source, spec *ManuscriptSpec) []Violation {
	if len(spec.SectionLimits) == 0 {
		return nil
	}
	var vs []Violation
	// 固定匹配顺序：名称更长（更具体）的 section 优先，避免子串重叠时限额不确定
	names := make([]string, 0, len(spec.SectionLimits))
	for name := range spec.SectionLimits {
		names = append(names, name)
	}
	sort.Slice(names, func(a, b int) bool {
		if len(names[a]) != len(names[b]) {
			return len(names[a]) > len(names[b])
		}
		return names[a] < names[b]
	})
	// 定位每个 section 标题在 Body 中的位置，累计到下一个同级或更高级标题的字数
	for i, ln := range src.Body {
		t := strings.TrimSpace(ln)
		if !isHeading(t) {
			continue
		}
		level, _, text := headingLevel(t)
		if text == "" {
			continue
		}
		textLower := strings.ToLower(text)
		var lim [2]int
		var secName string
		for _, name := range names {
			if strings.Contains(textLower, strings.ToLower(name)) {
				lim, secName = spec.SectionLimits[name], name
				break
			}
		}
		if secName == "" {
			continue
		}
		words := 0
		for j := i + 1; j < len(src.Body); j++ {
			tj := strings.TrimSpace(src.Body[j])
			if isHeading(tj) {
				if subLevel, _, _ := headingLevel(tj); subLevel <= level {
					break // 同级或更高标题标志本节结束；子标题内容计入本节
				}
			}
			words += wordCount(src.Body[j])
		}
		if words < lim[0] || words > lim[1] {
			vs = append(vs, Violation{
				RuleID:     "R10.2",
				Line:       src.bodyIdx[i],
				Problem:    fmt.Sprintf("章节 %q 字数 %d 不在 %d-%d 区间", secName, words, lim[0], lim[1]),
				Suggestion: "按 manuscript-spec.yaml 的 section_limits 调整该节篇幅",
			})
		}
	}
	return vs
}

// placeholderRe 全角占位符：〔　〕 / 〔 ）等留白待填标记。
var placeholderRe = regexp.MustCompile(`〔[　\s]*〕`)

// checkR104 占位符提示（R10.4）：正文出现全角占位符〔　〕提示待填写。
// S 类：脚本初筛+人工确认，提示性输出。
func checkR104(src *Source, spec *ManuscriptSpec) []Violation {
	var vs []Violation
	for i, ln := range src.Body {
		if m := placeholderRe.FindString(ln); m != "" {
			vs = append(vs, Violation{
				RuleID:     "R10.4",
				Line:       src.bodyIdx[i],
				Problem:    "存在占位符 " + m + "，内容待填写",
				Suggestion: "填写实际内容后移除占位符；如确需保留请用 --skip R10.4 跳过",
			})
		}
	}
	return vs
}

// AllRules 返回全部已注册规则（按 ID 排序）。
//
// Types 维度：空=全部类型适用；仅特定类型时标注（如 R2.1 P值仅 empirical）。
func AllRules() []Rule {
	rules := []Rule{
		{ID: "R0.1", Name: "全文中文", Category: CatLanguage, Langs: []string{"zh"}, Types: nil, Method: MethodA, From: ModeChapter, Check: checkR01},
		{ID: "R0.2", Name: "标题中文", Category: CatLanguage, Langs: []string{"zh"}, Types: nil, Method: MethodA, From: ModeChapter, Check: checkR02},
		{ID: "R1.1", Name: "章节层级", Category: CatStructure, Langs: []string{"zh", "en"}, Types: nil, Method: MethodA, From: ModeChapter, Check: checkR11},
		{ID: "R1.2", Name: "标题长度", Category: CatHeading, Langs: []string{"zh", "en"}, Types: nil, Method: MethodA, From: ModeChapter, Check: checkR12, Fix: fixR12},
		{ID: ruleIDHeadingOrder, Name: "标题规范", Category: CatHeading, Langs: []string{"zh", "en"}, Types: nil, Method: MethodA, From: ModeChapter, Check: checkR13},
		{ID: "R1.4", Name: "正文禁止加粗", Category: CatStructure, Langs: []string{"zh"}, Types: nil, Method: MethodA, From: ModeDraft, Check: checkR14, Fix: fixR14},
		{ID: "R1.5", Name: "章节完整性", Category: CatStructure, Langs: []string{"zh", "en"}, Types: nil, Method: MethodA, From: ModeDraft, Check: checkR15},
		{ID: "R1.9", Name: "章节顺序", Category: CatStructure, Langs: []string{"zh", "en"}, Types: nil, Method: MethodA, From: ModeChapter, Check: checkR19},
		{ID: "R1.6", Name: "空章节", Category: CatStructure, Langs: []string{"zh", "en"}, Types: nil, Method: MethodA, From: ModeChapter, Check: checkR16},
		{ID: ruleR17, Name: "空/重复标题", Category: CatStructure, Langs: []string{"zh", "en"}, Types: nil, Method: MethodA, From: ModeChapter, Check: checkR17},
		{ID: "R1.8", Name: "图表交叉引用", Category: CatStructure, Langs: []string{"zh", "en"}, Types: nil, Method: MethodA, From: ModeChapter, Check: checkR18},
		{ID: ruleR21, Name: "P值格式", Category: CatStatistics, Langs: []string{"zh", "en"}, Types: []string{PaperTypeEmpirical}, Method: MethodA, From: ModeDraft, Check: checkR21, Fix: fixR21},
		{ID: "R3.1", Name: "全半角", Category: CatPunctuation, Langs: []string{"zh"}, Types: nil, Method: MethodA, From: ModeDraft, Check: checkR31, Fix: fixR31},
		{ID: "R3.2", Name: "中文引号", Category: CatPunctuation, Langs: []string{"zh"}, Types: nil, Method: MethodA, From: ModeDraft, Check: checkR32, Fix: fixR32},
		{ID: "R3.3", Name: "数字范围", Category: CatPunctuation, Langs: []string{"zh"}, Types: nil, Method: MethodA, From: ModeDraft, Check: checkR33, Fix: fixR33},
		{ID: "R3.4", Name: "计量单位", Category: CatPunctuation, Langs: []string{"zh"}, Types: nil, Method: MethodA, From: ModeDraft, Check: checkR34},
		{ID: "R3.5", Name: "中文括号", Category: CatPunctuation, Langs: []string{"zh"}, Types: nil, Method: MethodS, From: ModeDraft, Check: checkR35, Fix: fixR35},
		{ID: "R3.6", Name: "中文省略号", Category: CatPunctuation, Langs: []string{"zh"}, Types: nil, Method: MethodS, From: ModeDraft, Check: checkR36, Fix: fixR36},
		{ID: "R4.2", Name: "句式冗余", Category: CatStyle, Langs: []string{"zh"}, Types: nil, Method: MethodS, From: ModeFinal, Check: checkR42},
		{ID: ruleR43, Name: "破折号滥用", Category: CatStyle, Langs: []string{"zh"}, Types: nil, Method: MethodS, From: ModeFinal, Check: checkR43},
		{ID: ruleR44, Name: "段长均匀", Category: CatStyle, Langs: []string{"zh", "en"}, Types: nil, Method: MethodS, From: ModeFinal, Check: checkR44},
		{ID: ruleR45, Name: "AI高频术语", Category: CatStyle, Langs: []string{"zh", "en"}, Types: nil, Method: MethodS, From: ModeFinal, Check: checkR45},
		{ID: ruleR46, Name: "提纲挈领开头", Category: CatStyle, Langs: []string{"zh", "en"}, Types: nil, Method: MethodS, From: ModeFinal, Check: checkR46},
		{ID: ruleR47, Name: "句长突变", Category: CatStyle, Langs: []string{"zh", "en"}, Types: nil, Method: MethodS, From: ModeFinal, Check: checkR47},
		{ID: ruleR48, Name: "分号过密", Category: CatStyle, Langs: []string{"zh", "en"}, Types: nil, Method: MethodS, From: ModeFinal, Check: checkR48},
		{ID: ruleR49, Name: "摘要禁引用", Category: CatStyle, Langs: []string{"zh", "en"}, Types: nil, Method: MethodS, From: ModeFinal, Check: checkR49},
		{ID: ruleR410, Name: "重复句段", Category: CatStyle, Langs: []string{"zh", "en"}, Types: nil, Method: MethodS, From: ModeFinal, Check: checkR410},
		{ID: rulePlaceholder, Name: "引用占位符", Category: CatCitation, Langs: []string{"zh", "en"}, Types: nil, Method: MethodA, From: ModeDraft, Check: checkR51},
		{ID: "R5.2", Name: "待引证占位符", Category: CatCitation, Langs: []string{"zh", "en"}, Types: nil, Method: MethodA, From: ModeFinal, Check: checkR52},
		{ID: ruleDensity, Name: "引用密度", Category: CatCitation, Langs: []string{"zh", "en"}, Types: nil, Method: MethodS, From: ModeFinal, Check: checkR53},
		{ID: "R5.4", Name: "待办标记", Category: CatCitation, Langs: []string{"zh", "en"}, Types: nil, Method: MethodA, From: ModeDraft, Check: checkR54},
		{ID: ruleCiteExists, Name: "引用存在性", Category: CatCitation, Langs: []string{"zh", "en"}, Method: MethodA, From: ModeDraft},
		{ID: ruleRetracted, Name: "撤稿状态", Category: CatCitation, Langs: []string{"zh", "en"}, Method: MethodA, From: ModeDraft},
		{ID: ruleCurrency, Name: "引用时效", Category: CatCitation, Langs: []string{"zh", "en"}, Method: MethodS, From: ModeDraft},
		{ID: ruleSelfCite, Name: "自引比例", Category: CatCitation, Langs: []string{"zh", "en"}, Method: MethodS, From: ModeDraft},
		{ID: ruleCitePosition, Name: "引用位置", Category: CatCitation, Langs: []string{"zh", "en"}, Types: nil, Method: MethodA, From: ModeDraft, Check: checkR61, Fix: fixR61},
		{ID: "R7.1", Name: "标题冒号", Category: CatHeading, Langs: []string{"zh", "en"}, Types: nil, Method: MethodA, From: ModeChapter, Check: checkR71, Fix: fixR71},
		{ID: "R7.2", Name: "自我夸大", Category: CatBoastWords, Langs: []string{"zh", "en"}, Types: nil, Method: MethodA, From: ModeDraft, Check: checkR72},
		{ID: "R7.3", Name: "自定义禁用字词", Category: CatStyle, Langs: []string{"zh", "en"}, Types: nil, Method: MethodA, From: ModeDraft, Check: checkR73},
		{ID: "R8.1", Name: "全文字数", Category: CatWordCounts, Langs: []string{"zh", "en"}, Types: nil, Method: MethodA, From: ModeFinal, Check: checkR81},
		{ID: "R8.2", Name: "摘要字数", Category: CatWordCounts, Langs: []string{"zh", "en"}, Types: nil, Method: MethodA, From: ModeFinal, Check: checkR82},
		{ID: "R8.3", Name: "段长", Category: CatWordCounts, Langs: []string{"zh", "en"}, Types: nil, Method: MethodS, From: ModeFinal, Check: checkR83},
		{ID: "R9.1", Name: "用户标记", Category: CatTodo, Langs: []string{"zh", "en"}, Types: nil, Method: MethodA, From: ModeChapter, Check: checkR91},
		{ID: "R10.2", Name: "章节字数区间", Category: CatWordCounts, Langs: []string{"zh", "en"}, Types: nil, Method: MethodA, From: ModeChapter, Check: checkR102},
		{ID: ruleEndnote, Name: "引用模式", Category: CatCitation, Langs: []string{"zh", "en"}, Types: nil, Method: MethodA, From: ModeDraft, Check: checkR103},
		{ID: "R10.4", Name: "占位符提示", Category: CatStructure, Langs: []string{"zh", "en"}, Types: nil, Method: MethodS, From: ModeChapter, Check: checkR104},
	}
	sort.Slice(rules, func(i, j int) bool { return rules[i].ID < rules[j].ID })
	return rules
}

// ValidCategories 返回全部合法的检查类别（用于 CLI 校验和帮助文本）。
func ValidCategories() []Category {
	return []Category{CatLanguage, CatStructure, CatStatistics, CatPunctuation, CatStyle, CatCitation, CatHeading, CatBoastWords, CatWordCounts, CatTodo}
}
