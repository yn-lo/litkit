// Package lint 实现撰写约束（harness）基础设施：.litkit 目录生成、
// manuscript-spec.yaml 解析。
//
// 对应 PRD FR-LINT；架构约束：服务层，仅被入口层调用。
package lint

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"os"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// 论文类型常量（FR-LINT：preset 阈值切换，规则代码零差异）。
const (
	PaperTypeReview      = "review"      // 综述
	PaperTypeEmpirical   = "empirical"   // 四段式实证
	PaperTypeQualitative = "qualitative" // 质性研究（主题呈现，问答式叙事规范）
	PaperTypeBook        = "book"        // 书籍（医学书稿编校细则，yueshu.md）
	PaperTypeProposal    = "proposal"    // 学术标书（课题申请书）
)

// 引用模式常量（citation_mode）：inline=正文内联引用（默认）；endnote=正文不内联、文末参考文献。
const (
	CitationModeInline  = "inline"
	CitationModeEndnote = "endnote"
)

// 撰写语言常量（C1 中文优先，zh 为默认）。
const (
	LangZH = "zh"
	LangEN = "en"
)

// SpecVersion 是初始化模板版本，旧项目未写入版本时按 1 处理。
const SpecVersion = 2

// AbstractPolicy 区分草稿、终稿的摘要要求与写作建议。
type AbstractPolicy struct {
	Draft      string `yaml:"draft"`
	Final      string `yaml:"final"`
	Structured bool   `yaml:"structured"` // 写作指导，结构按期刊决定
}

// 规则等级适用于自动检查与人工复核。
const (
	LevelWarning = "warning"
	LevelError   = "error"
	LevelOff     = "off"
)

var subtypes = map[string][]string{
	PaperTypeReview:      {"narrative", "scoping", "systematic", "meta_analysis"},
	PaperTypeEmpirical:   {"cross_sectional", "cohort", "case_control", "randomized_trial"},
	PaperTypeQualitative: {"phenomenology", "grounded_theory", "thematic_analysis"},
}

// ManuscriptSpec 撰写规范配置（.litkit/<type>/manuscript-spec.yaml）。
// 用户可手动修改；AI 直接读取此文件，无需额外步骤。
type ManuscriptSpec struct {
	Version     int               `yaml:"spec_version"`
	Subtype     string            `yaml:"subtype"`
	Abstract    AbstractPolicy    `yaml:"abstract"`
	RuleLevels  map[string]string `yaml:"rule_levels"`
	Writing     map[string]string `yaml:"writing"` // 仅给写作者的偏好
	Extensions  map[string]any    `yaml:"extensions"`
	BoastPreset string            `yaml:"boast_preset"`
	BoastExempt []string          `yaml:"boast_exempt"`
	PaperType   string            `yaml:"paper_type"` // review | empirical | qualitative | book | proposal
	Lang        string            `yaml:"lang"`       // zh | en
	Journal     string            `yaml:"journal"`    // 目标期刊（写入留档；当前无规则读取）
	Sections    []string          `yaml:"sections"`   // 当前论文类型的章节清单
	// CitationMode 引用模式：inline（默认，正文内联引用）| endnote（正文不内联，文末参考文献）。
	CitationMode string `yaml:"citation_mode"`
	// SectionLimits 每节字数区间（R10.2）：键为 section 名，值为 [min, max]；
	// 未配置的节不查字数。yaml 形式：section_limits: { "中文摘要": [200, 400] }。
	SectionLimits map[string][2]int `yaml:"section_limits"`
	WordCount     WordCounts        `yaml:"word_counts"`
	Citation      CitationSpec      `yaml:"citation"`
	Heading       HeadingLimits     `yaml:"heading"`
	BoastWords    []string          `yaml:"boast_words,omitempty"` // 自定义词表，显式列表覆盖内置词表
	// BookTopLevel 书籍文件顶层标题级别（仅 book 生效）：auto|book|chapter|section。
	// auto（默认）自动兼容整本书/单章/单节文件；book 强制首标题为书名。
	BookTopLevel string `yaml:"book_top_level"`
	// StyleExemptTerms R4.5 术语黑名单豁免词（学科术语/固定搭配），空=不豁免。
	StyleExemptTerms []string `yaml:"style_exempt_terms"`
	// ForbiddenTerms R7.3 自定义正文禁用字词（词组或单个字符/符号均可）。
	// 每条可带自定义违规提示 note；命中时 verify 在 AI 汇报中展示 note（空=默认提示）。
	ForbiddenTerms []ForbiddenTerm `yaml:"forbidden_terms"`
	// RepeatMinLen R4.10 重复句段检测最小长度：正文连续字串 ≥ 该值且出现 ≥2 次判潜在冗余。
	// 0/缺省=10。调小（如 5）扫描更激进，术语反复出现会多报；调大减少干扰。
	RepeatMinLen int `yaml:"repeat_min_len"`
	// PDecimals R2.1 P 值最少小数位：只补零，不截断或四舍五入实际数值；
	// 比较运算符始终保持原样。0/缺省=3，合法范围 1~4。
	PDecimals int `yaml:"p_decimals"`
	// SkipRules 永久跳过的规则 ID（等效每次 verify --skip），空=全部启用。
	SkipRules []string `yaml:"skip_rules"`
}

// PValueDecimals 返回 R2.1 P 值保留小数位；未配置（0/缺省）时用默认 3。
func (s *ManuscriptSpec) PValueDecimals() int {
	if s.PDecimals <= 0 {
		return defaultPValueDecimals
	}
	return s.PDecimals
}

// ForbiddenTerm 一条自定义正文禁用字词（R7.3）。
type ForbiddenTerm struct {
	Term string `yaml:"term"` // 词组或单个字符/符号，正文子串命中即违规
	Note string `yaml:"note"` // 自定义违规提示；空=使用默认文案
}

// WordCounts 字数阈值 [min, max]。
type WordCounts struct {
	Total     []int `yaml:"total"`
	Abstract  []int `yaml:"abstract"`
	Paragraph []int `yaml:"paragraph"`
}

// CitationSpec 引用阈值与样式。
type CitationSpec struct {
	Count []int  `yaml:"count"`
	Style string `yaml:"style"` // gb7714-2025 | apa | ieee
	// RunLimit 连续引用聚集上限（R5.3）：连续 RunLimit+1 个引用连串违规；0/缺省=3。
	RunLimit int `yaml:"run_limit"`
	// MaxAgeYears 引用时效硬判定跨度（R5.8 第二档）：文献年份早于当前年-跨度视为跨度过大；0/缺省=10。
	MaxAgeYears int `yaml:"max_age_years"`
	// WarnAgeYears 引用时效软提示跨度（R5.8 第一档，两档汇总）：文献年份早于当前年-跨度即提示；0/缺省=5。
	WarnAgeYears int `yaml:"warn_age_years"`
	// SelfCitationAuthors 作者本人署名（R5.9 自引判定），空=不启用自引检查。
	SelfCitationAuthors []string `yaml:"self_citation_authors"`
	// SelfCitationMaxRatio 自引比例上限（R5.9），0/缺省=0.15。
	SelfCitationMaxRatio float64 `yaml:"self_citation_max_ratio"`
}

// CiteRunLimit 返回 R5.3 连续引用上限。
func (c CitationSpec) CiteRunLimit() int {
	if c.RunLimit > 0 {
		return c.RunLimit
	}
	return maxCiteRun
}

// MaxAge 返回引用时效硬判定跨度（R5.8）；未配置时用默认 10 年。
func (c CitationSpec) MaxAge() int {
	if c.MaxAgeYears <= 0 {
		return defaultMaxAgeYears
	}
	return c.MaxAgeYears
}

// WarnAge 返回引用时效软提示跨度（R5.8）；未配置时用默认 5 年。
func (c CitationSpec) WarnAge() int {
	if c.WarnAgeYears <= 0 {
		return defaultWarnAgeYears
	}
	return c.WarnAgeYears
}

// SelfCiteRatio 返回自引比例上限（R5.9）；未配置时用默认 0.15。
func (c CitationSpec) SelfCiteRatio() float64 {
	if c.SelfCitationMaxRatio <= 0 {
		return defaultSelfCiteRatio
	}
	return c.SelfCitationMaxRatio
}

// HasSelfCite 是否启用自引检查（配置了作者署名时）。
func (c CitationSpec) HasSelfCite() bool {
	return len(c.SelfCitationAuthors) > 0
}

// HeadingLimits 标题层级、长度与编号要求。
type HeadingLimits struct {
	MaxLevel  int `yaml:"max_level"`
	MaxLength int `yaml:"max_length"`
	// RequireNumbering 标题是否必须带数字编号（1 / 1.1 / 1.1.1）。
	// 指针语义：yaml 未指定时默认 true（全类型强制编号），显式 false 可关闭。
	RequireNumbering *bool `yaml:"require_numbering"`
}

// NumberingRequired 返回是否强制标题编号（未配置时默认 true）。
func (h *HeadingLimits) NumberingRequired() bool {
	if h.RequireNumbering == nil {
		return true
	}
	return *h.RequireNumbering
}

// DefaultSpec 返回默认撰写规范（empirical/zh，从 embed 模板读取）。
func DefaultSpec() *ManuscriptSpec {
	return SpecForType(PaperTypeEmpirical, LangZH)
}

// SpecForType 按论文类型与语言返回预设撰写规范（从 embed 模板读取）。
// 模板文件由 //go:embed 编译时嵌入，运行时不会失败。
func SpecForType(paperType, lang string) *ManuscriptSpec {
	spec, err := LoadDefaultSpec(paperType, lang)
	if err != nil {
		panic(fmt.Sprintf("lint: embed 模板缺失（编译时错误）: %v", err))
	}
	return spec
}

// LoadSpec 从 yaml 文件加载撰写规范；调用方按明确的类型/语言处理缺失文件。
func LoadSpec(path string) (*ManuscriptSpec, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("lint: read spec %s: %w", path, err)
	}
	spec, err := decodeSpec(data)
	if err != nil {
		return nil, fmt.Errorf("lint: invalid spec %s: %w", path, err)
	}
	return spec, nil
}

func decodeSpec(data []byte) (*ManuscriptSpec, error) {
	s := ManuscriptSpec{Version: 1}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&s); err != nil {
		return nil, err
	}
	if err := dec.Decode(new(yaml.Node)); err != io.EOF {
		return nil, fmt.Errorf("spec 仅允许一个 YAML 文档")
	}
	if err := s.Validate(); err != nil {
		return nil, err
	}
	return &s, nil
}

func (s *ManuscriptSpec) validatePolicy() error {
	if s.Version < 1 || s.Version > SpecVersion {
		return fmt.Errorf("不支持 spec_version %d", s.Version)
	}
	if s.Subtype != "" && !slices.Contains(subtypes[s.PaperType], s.Subtype) {
		return fmt.Errorf("%s 不支持 subtype %q，可用 %v", s.PaperType, s.Subtype, subtypes[s.PaperType])
	}
	for _, v := range []string{s.Abstract.Draft, s.Abstract.Final} {
		if v != "" && v != "optional" && v != "required" {
			return fmt.Errorf("abstract.draft/final 仅允许 optional 或 required")
		}
	}
	seen := map[string]bool{}
	for _, sec := range s.Sections {
		key := strings.ToLower(strings.TrimSpace(sec))
		if key == "" || seen[key] {
			return fmt.Errorf("sections 含空白或重复章节 %q", sec)
		}
		if isAbstractHeading(key) && (s.Abstract.Draft == "optional" || s.Abstract.Final == "optional") {
			return fmt.Errorf("可选摘要请从 sections 移除，改用 abstract 控制")
		}
		seen[key] = true
	}
	return s.validateLevels()
}

func (s *ManuscriptSpec) validateLevels() error {
	for id, level := range s.RuleLevels {
		if !isRegisteredRule(id) || (level != LevelOff && level != LevelWarning && level != LevelError) {
			return fmt.Errorf("rule_levels 配置无效 %s=%s（规则 ID 对应 error|warning|off）", id, level)
		}
		if level != LevelOff && slices.Contains(s.SkipRules, id) {
			return fmt.Errorf("%s 同时配置在 rule_levels 和 skip_rules", id)
		}
	}
	for k, v := range s.Writing {
		if !slices.Contains([]string{"lists", "cross_references", "first_person"}, k) || (v != "allow" && v != "discourage" && v != "prefer") {
			return fmt.Errorf("writing.%s 偏好无效 %q", k, v)
		}
	}
	if s.BoastPreset != "" && s.BoastPreset != "academic-"+s.Lang {
		return fmt.Errorf("boast_preset 应与语言匹配 academic-%s", s.Lang)
	}
	for _, word := range s.BoastWords {
		if strings.TrimSpace(word) == "" {
			return fmt.Errorf("boast_words 不能含空词")
		}
	}
	return nil
}

// DisabledRules 合并旧版 skip_rules 与显式关闭的规则。
func (s *ManuscriptSpec) DisabledRules() []string {
	ids := slices.Clone(s.SkipRules)
	for id, level := range s.RuleLevels {
		if level == LevelOff && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}

// Validate 校验规范字段合法性（信任边界输入校验）。
func (s *ManuscriptSpec) Validate() error {
	switch s.PaperType {
	case PaperTypeReview, PaperTypeEmpirical, PaperTypeQualitative, PaperTypeBook, PaperTypeProposal:
	default:
		return fmt.Errorf("paper_type 必须为 review|empirical|qualitative|book|proposal，got %q", s.PaperType)
	}
	switch s.CitationMode {
	case "", CitationModeInline, CitationModeEndnote:
	default:
		return fmt.Errorf("citation_mode 必须为 inline|endnote（空=inline），got %q", s.CitationMode)
	}
	switch s.Lang {
	case LangZH, LangEN:
	default:
		return fmt.Errorf("lang 必须为 zh|en，got %q", s.Lang)
	}
	if err := validateRange("word_counts.total", s.WordCount.Total); err != nil {
		return err
	}
	if err := validateRange("word_counts.abstract", s.WordCount.Abstract); err != nil {
		return err
	}
	if err := validateRange("word_counts.paragraph", s.WordCount.Paragraph); err != nil {
		return err
	}
	if err := s.validateCitation(); err != nil {
		return err
	}
	if s.Heading.MaxLevel <= 0 {
		return fmt.Errorf("heading.max_level 必须 > 0")
	}
	if s.Heading.MaxLength <= 0 {
		return fmt.Errorf("heading.max_length 必须 > 0")
	}
	if !IsValidBookTopLevel(s.BookTopLevel) {
		return fmt.Errorf("book_top_level 必须为 auto|book|chapter|section（空=auto），got %q", s.BookTopLevel)
	}
	for _, ft := range s.ForbiddenTerms {
		if strings.TrimSpace(ft.Term) == "" {
			return fmt.Errorf("forbidden_terms 存在空 term（R7.3 禁用字词必填 term）")
		}
	}
	for name, r := range s.SectionLimits {
		if r[0] <= 0 || r[1] <= 0 || r[0] >= r[1] {
			return fmt.Errorf("section_limits[%s] 须满足 0 < min < max，got %v", name, r)
		}
	}
	// skip_rules 中的规则 ID 必须已注册
	for _, id := range s.SkipRules {
		if !isRegisteredRule(id) {
			return fmt.Errorf("skip_rules 含未知规则 %q（运行 litkit rules 查看全部规则 ID）", id)
		}
	}
	return s.validatePolicy()
}

// validateCitation 校验 citation 配置块。
func (s *ManuscriptSpec) validateCitation() error {
	if err := validateRange("citation.count", s.Citation.Count); err != nil {
		return err
	}
	if s.Citation.RunLimit < 0 {
		return fmt.Errorf("citation.run_limit 必须 >= 0（0=默认 3），got %d", s.Citation.RunLimit)
	}
	if s.Citation.MaxAgeYears < 0 {
		return fmt.Errorf("citation.max_age_years 必须 >= 0（0=默认 10），got %d", s.Citation.MaxAgeYears)
	}
	if s.Citation.WarnAgeYears < 0 {
		return fmt.Errorf("citation.warn_age_years 必须 >= 0（0=默认 5），got %d", s.Citation.WarnAgeYears)
	}
	if s.Citation.WarnAge() > s.Citation.MaxAge() {
		return fmt.Errorf("citation.warn_age_years 必须 <= max_age_years，got %d > %d", s.Citation.WarnAge(), s.Citation.MaxAge())
	}
	ratio := s.Citation.SelfCitationMaxRatio
	if math.IsNaN(ratio) || math.IsInf(ratio, 0) || ratio < 0 || ratio > 1 {
		return fmt.Errorf("citation.self_citation_max_ratio 必须为 0(=默认 0.15) 或 [0,1]，got %v", ratio)
	}
	if s.RepeatMinLen < 0 {
		return fmt.Errorf("repeat_min_len 必须 >= 0（0=默认 10），got %d", s.RepeatMinLen)
	}
	if s.PDecimals < 0 || s.PDecimals > maxPValueDecimals {
		return fmt.Errorf("p_decimals 必须为 0(=默认%d) 或 1~%d，got %d", defaultPValueDecimals, maxPValueDecimals, s.PDecimals)
	}
	return nil
}

// isRegisteredRule 判断规则 ID 是否在规则注册表中。
func isRegisteredRule(id string) bool {
	for _, r := range AllRules() {
		if r.ID == id {
			return true
		}
	}
	return false
}

// IsValidBookTopLevel 判断书籍文件顶层标题级别是否合法（book_top_level）。
func IsValidBookTopLevel(l string) bool {
	switch l {
	case "", "auto", "book", "chapter", "section":
		return true
	}
	return false
}

func validateRange(name string, r []int) error {
	if len(r) != 2 {
		return fmt.Errorf("%s 必须为 [min, max]，got %v", name, r)
	}
	if r[0] <= 0 || r[1] <= 0 || r[0] >= r[1] {
		return fmt.Errorf("%s 须满足 0 < min < max，got %v", name, r)
	}
	return nil
}

// SectionList 返回当前论文类型的章节清单。
func (s *ManuscriptSpec) SectionList() []string {
	return s.Sections
}

// BoastWordList 保留旧版显式词表，只有选择预设时才加载共享词表。
func (s *ManuscriptSpec) BoastWordList() []string {
	if s.BoastWords != nil || s.BoastPreset == "" {
		return s.BoastWords
	}
	if s.Lang == LangEN {
		return []string{"unparalleled", "unprecedented", "perfect solution", "breakthrough", "first to demonstrate", "lays the foundation", "laid the foundation", "groundbreaking"}
	}
	return []string{"彻底解决", "完美解决", "绝无仅有", "史无前例", "无与伦比", "首次证实", "首次发现", "填补空白", "突破性", "开创性", "颠覆性", "革命性", "奠定", "破局"}
}

// RepeatLen 返回重复句段检测最小长度（R4.10）；未配置（0/缺省）时用默认 10。
func (s *ManuscriptSpec) RepeatLen() int {
	if s.RepeatMinLen <= 0 {
		return defaultRepeatMinLen
	}
	return s.RepeatMinLen
}

// StyleLabel 返回引用样式的 AI 可读标签。
func (s *ManuscriptSpec) StyleLabel() string {
	switch s.Citation.Style {
	case "apa":
		return "APA"
	case "ieee":
		return "IEEE"
	default:
		return "GB/T 7714"
	}
}

// TypeLangDir 返回 .litkit 下的论文类型目录名（如 "empirical-zh"）。
func TypeLangDir(paperType, lang string) string {
	return paperType + "-" + lang
}

// IsValidPaperType 判断是否为已注册论文类型。
func IsValidPaperType(t string) bool {
	switch t {
	case PaperTypeReview, PaperTypeEmpirical, PaperTypeQualitative, PaperTypeBook, PaperTypeProposal:
		return true
	}
	return false
}

// PaperTypesLabel 返回论文类型枚举的展示标签（用于帮助文本与参数错误提示）。
func PaperTypesLabel() string {
	return "review|empirical|qualitative|book|proposal"
}
