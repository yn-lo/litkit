package lint

import (
	"context"
	"fmt"
	"strings"
	"time"

	"litkit/internal/storage"
	"litkit/internal/util/textutil"
)

// verify 报告的 exitHint 取值（JSON 契约，多处复用）。
const (
	exitPass         = "pass"
	exitFixAndRerun  = "fix_and_rerun"
	exitManualReview = "manual_review"
)

// Options 一次多文件验证的聚合配置。
type Options struct {
	Aggregate      bool       // 多个章节合并为一篇稿件
	Lang           string     // "zh" / "en"
	Mode           Mode       // chapter / draft / final
	PaperType      string     // review / empirical / qualitative / book / proposal（空=不过滤类型）
	Only           []string   // --rule 仅运行指定规则（空=全部）
	Skip           []string   // --skip 跳过指定规则
	OnlyCategories []Category // --check 仅运行指定检查类别（空=全部）
	SkipCategories []Category // --skip-check 跳过指定检查类别
}

// VerificationScope 说明本次实际执行的规则和显式请求未执行的原因。
type VerificationScope struct {
	Mode      Mode              `json:"mode"`
	Lang      string            `json:"lang"`
	PaperType string            `json:"paperType"`
	Spec      string            `json:"spec,omitempty"`
	Aggregate bool              `json:"aggregate"`
	Partial   bool              `json:"partial"`
	Rules     []string          `json:"rules"`
	Skipped   map[string]string `json:"skipped,omitempty"`
}

// Endnote 标记没有内联句柄、需要作者核对的文末条目。
type Endnote struct {
	File string `json:"file"`
	Line int    `json:"line"`
}

// Report 多文件验证汇总。
type Report struct {
	Scope              VerificationScope        `json:"scope"`
	Endnotes           []Endnote                `json:"endnotes,omitempty"`
	Files              []FileReport             `json:"files"`
	Passed             bool                     `json:"passed"`
	ExitHint           string                   `json:"exitHint"` // "pass" / "fix_and_rerun" / "manual_review"
	ManualChecklist    []string                 `json:"manualChecklist,omitempty"`
	CitationRefs       *CitationRelevanceReport `json:"citationRefs,omitempty"`       // 引用评分报告（可选）
	Recency            *RecencySummary          `json:"recency,omitempty"`            // 引用时效分档统计（R5.8）
	PendingIdentifiers int                      `json:"pendingIdentifiers,omitempty"` // 需 manuscript 反查的唯一占位符数
	Retractions        *RetractionSummary       `json:"retractions,omitempty"`        // 撤稿检查状态（R5.7）
	// FixHint 存在可自动修正的违规时的下一步动作建议（如 "litkit fix chapter1.md"）。
	// 避免 AI 看到 R3.1/R3.2 类违规就逐行手改标点。
	FixHint string `json:"fixHint,omitempty"`
	// ReportPath 人类可读 Markdown 报告的落盘路径（默认 outputs/verify-report.md；
	// --no-md 时不生成；写盘失败时省略）。JSON 契约仍以本结构为准。
	ReportPath string `json:"reportPath,omitempty"`
}

// RecencySummary 被引文献时效分档统计（R5.8）。
//
// 均为"距今超过 N 年"计数，枚举全部成功解析出年份的被引文献（按 citeKey 去重）。
// Within5 + Over5 = Total；Over5 ⊇ Over10。
type RecencySummary struct {
	Total       int     `json:"total"`          // 已解析出年份的被引文献总数
	Within5     int     `json:"within5"`        // 距今 ≤ warn_age_years（默认 5）篇数
	Over5       int     `json:"over5"`          // 距今 > warn_age_years（默认 5）篇数
	Over10      int     `json:"over10"`         // 距今 > max_age_years（默认 10）篇数
	RecentRatio float64 `json:"recentRatio"`    // Within5 / Total（近 5 年文献占比）
	Note        string  `json:"note,omitempty"` // 仅报告非建议替换：时效为信息提示，经典/奠基文献可保留
}

// CitationRelevanceReport 引用相关性评分汇总。
type CitationRelevanceReport struct {
	Total       int                     `json:"total"` // 引用句与 citeKey 对数
	Scored      int                     `json:"scored"`
	Skipped     int                     `json:"skipped"`
	Unconfirmed int                     `json:"unconfirmed"`
	SkippedAI   int                     `json:"skippedAI,omitempty"`
	Enabled     bool                    `json:"enabled"` // 是否启用 LLM 评分
	Models      []string                `json:"models,omitempty"`
	Results     []CitationRelevanceItem `json:"results,omitempty"`
}

// ModelFailure 单模型评分失败明细（定位解析/网络问题用）。
type ModelFailure struct {
	Model string `json:"model"`
	Error string `json:"error"`
}

// CitationRelevanceItem 单条引用的相关性评分结果。
type CitationRelevanceItem struct {
	Insufficient   bool           `json:"insufficient,omitempty"`
	AbstractSource string         `json:"abstractSource,omitempty"`
	File           string         `json:"file"`
	Line           int            `json:"line"`
	CiteKey        string         `json:"citeKey"`
	Sentence       string         `json:"sentence"`
	MeanScore      float64        `json:"meanScore"`
	Consensus      float64        `json:"consensus"`
	Cached         bool           `json:"cached"`
	LowScore       bool           `json:"lowScore"`         // meanScore < 0.3（无成功模型时不置位）
	LowConsensus   bool           `json:"lowConsensus"`     // consensus < 0.5（无成功模型时不置位）
	ScoredModels   int            `json:"scoredModels"`     // 成功出分的模型数（0=全部失败）
	Failed         []ModelFailure `json:"failed,omitempty"` // 失败模型及原因（全部失败时该条仍保留在 results 中）
	// UnverifiedNumbers 引用句中出现但摘要中找不到的数字（Layer 0 确定性检查，
	// 零网络零成本；仅作证据提示，不等于幻觉结论）。
	UnverifiedNumbers []string `json:"unverifiedNumbers,omitempty"`
}

// FileReport 单文件验证结果。
type FileReport struct {
	Path       string      `json:"path"`
	Violations []Violation `json:"violations"`
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func categoryIn(list []Category, c Category) bool {
	for _, x := range list {
		if x == c {
			return true
		}
	}
	return false
}

func langOK(rule Rule, lang string) bool {
	for _, l := range rule.Langs {
		if l == lang {
			return true
		}
	}
	return false
}

// typeOK 规则是否适用于指定论文类型。
// Types 为空时适用全部类型；paperType 为空时不过滤（向后兼容）。
func typeOK(rule Rule, paperType string) bool {
	if len(rule.Types) == 0 || paperType == "" {
		return true
	}
	for _, t := range rule.Types {
		if t == paperType {
			return true
		}
	}
	return false
}

// AppliesTo 报告规则是否适用于指定语言与论文类型（空论文类型=不过滤）。
// verify 与 fix 共用同一筛选口径，避免两处规则筛选漂移。
func (r Rule) AppliesTo(lang, paperType string) bool {
	return langOK(r, lang) && typeOK(r, paperType)
}

// 规则执行和范围报告共用一套过滤条件。
func skipReason(rule Rule, opts Options) string {
	switch {
	case len(opts.Only) > 0 && !contains(opts.Only, rule.ID):
		return "未指定此规则"
	case len(opts.OnlyCategories) > 0 && !categoryIn(opts.OnlyCategories, rule.Category):
		return "未指定此类别"
	case contains(opts.Skip, rule.ID) || categoryIn(opts.SkipCategories, rule.Category):
		return "命令行或项目规范已禁用"
	case !rule.AppliesTo(opts.Lang, opts.PaperType):
		return "不适用于当前语言或文种"
	case modeRank(opts.Mode) < modeRank(rule.From):
		return "从 " + string(rule.From) + " 模式启用"
	}
	return ""
}

func unavailableRule(rule Rule, spec *ManuscriptSpec, store *storage.Store, resolver RetractionResolver) string {
	switch {
	case rule.Check == nil && store == nil:
		return "未连接文献库"
	case rule.ID == ruleRetracted && resolver == nil:
		return "撤稿查询不可用"
	case rule.ID == ruleSelfCite && !spec.Citation.HasSelfCite():
		return "未配置自引作者"
	case rule.ID == ruleEndnote && spec.CitationMode != CitationModeEndnote:
		return "仅适用于 endnote"
	case rule.ID == "R10.2" && len(spec.SectionLimits) == 0:
		return "未配置章节字数区间"
	case rule.ID == "R7.3" && len(spec.ForbiddenTerms) == 0:
		return "未配置禁用字词"
	}
	return ""
}

func scopeFor(spec *ManuscriptSpec, opts Options, store *storage.Store, resolver RetractionResolver) VerificationScope {
	sc := VerificationScope{Mode: opts.Mode, Lang: opts.Lang, PaperType: opts.PaperType, Aggregate: opts.Aggregate,
		Partial: opts.Mode != ModeFinal || len(opts.Only)+len(opts.Skip)+len(opts.OnlyCategories)+len(opts.SkipCategories) > 0,
		Rules:   []string{}, Skipped: map[string]string{}}
	for _, rule := range AllRules() {
		reason := skipReason(rule, opts)
		if reason == "" {
			reason = unavailableRule(rule, spec, store, resolver)
		}
		if reason == "" {
			sc.Rules = append(sc.Rules, rule.ID)
		} else if contains(opts.Only, rule.ID) || contains(opts.Skip, rule.ID) || categoryIn(opts.OnlyCategories, rule.Category) || categoryIn(opts.SkipCategories, rule.Category) {
			sc.Skipped[rule.ID] = reason
		}
	}
	return sc
}

// Run 对单个 Source 执行验证（纯函数，无 IO）。
func Run(src *Source, spec *ManuscriptSpec, opts Options) FileReport {
	rep := FileReport{Path: src.Path, Violations: []Violation{}}
	opts.Skip = append(opts.Skip, spec.DisabledRules()...)
	checkSrc := *src
	checkSrc.Body = markdownTextForCheck(src.Body)
	citations := src.CitationSource()
	for _, rule := range AllRules() {
		if rule.Check == nil || skipReason(rule, opts) != "" {
			continue
		}
		view := &checkSrc
		switch rule.ID {
		case rulePlaceholder, "R5.2", ruleDensity, "R5.4", "R9.1", "R10.4", ruleEndnote:
			view = citations
		}
		var hits []Violation
		if rule.ID == ruleIDHeadingOrder && opts.Mode == ModeChapter {
			hits = checkHeadingOrder(view, spec, true)
		} else {
			hits = rule.Check(view, spec)
		}
		if rule.ID == "R1.5" && spec.needsAbstract(opts.Mode) && !hasAbstractHeading(checkSrc.Body) {
			hits = append(hits, Violation{RuleID: rule.ID, Line: 1, Problem: "缺少摘要", Suggestion: "按 abstract 配置补写摘要节"})
		}
		for _, v := range hits {
			v.applyLevel(spec, rule.Method)
			if rule.ID != ruleCitePosition {
				v.Fixable = rule.Fix != nil
			}
			rep.Violations = append(rep.Violations, v)
		}
	}
	return rep
}

func (s *ManuscriptSpec) needsAbstract(mode Mode) bool {
	if mode == ModeFinal {
		return s.Abstract.Final == "required"
	}
	return mode == ModeDraft && s.Abstract.Draft == "required"
}

func hasAbstractHeading(body []string) bool {
	for _, ln := range body {
		if t := strings.TrimSpace(ln); isHeading(t) {
			_, _, title := headingLevel(t)
			if isAbstractHeading(title) {
				return true
			}
		}
	}
	return false
}

func (v *Violation) applyLevel(spec *ManuscriptSpec, method Method) {
	if override := spec.RuleLevels[v.RuleID]; override != "" {
		v.Level = override
	}
	if v.Level == "" {
		v.Level = LevelError
		if method == MethodS {
			v.Level = LevelWarning
		}
	}
}

// RunFiles 对多个文件路径执行验证。
func RunFiles(paths []string, spec *ManuscriptSpec, opts Options) (Report, error) {
	return RunFilesWithStoreContext(context.Background(), paths, spec, opts, nil, nil)
}

// setFixHint 汇总可自动修正的违规，生成 `litkit fix` 建议命令（fixHint 字段）。
// 只列确实含可修违规的文件，避免建议对无可修项的文件跑 fix。
func setFixHint(report *Report, spec *ManuscriptSpec) {
	total := 0
	paths := make([]string, 0, len(report.Files))
	for _, f := range report.Files {
		n := 0
		for _, v := range f.Violations {
			if v.Fixable {
				n++
			}
		}
		if n > 0 {
			total += n
			paths = append(paths, f.Path)
		}
	}
	if total == 0 {
		return
	}
	flags := ""
	if spec != nil {
		flags = fmt.Sprintf(" --lang %s --type %s", spec.Lang, spec.PaperType)
	}
	report.FixHint = fmt.Sprintf("%d 处可自动修正，先预览修改 litkit fix%s --dry-run %s", total, flags, strings.Join(paths, " "))
}

// CheckCiteKeys 校验文件正文中 [@citeKey] 是否存在于本地文献库（引用防伪，R5.6）。
//
// 纯函数 lint.Run 无 IO；此校验在注册表声明筛选元数据，由 RunFilesWithStore 执行。
// store 为 nil 时跳过（无库场景）。返回缺失 / 查询失败的违规。
func CheckCiteKeys(src *Source, store *storage.Store) []Violation {
	if store == nil {
		return nil
	}
	var out []Violation
	checked := map[string]bool{} // 去重：同一 citeKey 只报一次
	for i, ln := range src.Body {
		lineNo := src.bodyIdx[i]
		for _, m := range citeRe.FindAllStringSubmatch(ln, -1) {
			inner := strings.TrimSuffix(strings.TrimPrefix(m[0], "[@"), "]")
			for _, key := range textutil.CiteKeys(inner) {
				dedupKey := strings.ToLower(key)
				if checked[dedupKey] {
					continue
				}
				checked[dedupKey] = true
				p, err := store.GetByCiteKey(key)
				if err != nil {
					out = append(out, Violation{
						RuleID:     ruleCiteExists,
						Line:       lineNo,
						Problem:    "引用的文献 " + key + " 查询失败",
						Suggestion: "检查本地文献库是否可用",
					})
					continue
				}
				if p == nil {
					out = append(out, Violation{
						RuleID:     ruleCiteExists,
						Line:       lineNo,
						Problem:    "引用的文献 " + key + " 不在本地文献库中",
						Suggestion: "用 litkit search 检索该文献并入库，或改用库中真实存在的 citeKey",
					})
				}
			}
		}
	}
	return out
}

// RunFilesWithStore 对文件执行规则验证 + 引用完整性附加校验。
//
// 在纯规则 RunFiles 之上叠加 R5.6 查库 + R5.7 撤稿（联网）+ R5.8 时效 + R5.9 自引；
// 附加检查与纯规则遵循同一规则、类别、语言、类型和模式筛选（见 extraCheckEnabled）。
// store 为 nil 时退化为纯规则验证，resolver 为 nil 时跳过撤稿。
// 追加违规后按 A/S 方法重算 exitHint（R5.6/R5.7 属 A 类，R5.8/R5.9 属 S 类）。
func RunFilesWithStore(paths []string, spec *ManuscriptSpec, opts Options, store *storage.Store, resolver RetractionResolver) (Report, error) {
	return RunFilesWithStoreContext(context.Background(), paths, spec, opts, store, resolver)
}

// RunFilesWithStoreContext 在可取消 context 下执行查库与撤稿网络检查。
func RunFilesWithStoreContext(ctx context.Context, paths []string, spec *ManuscriptSpec, opts Options, store *storage.Store, resolver RetractionResolver) (Report, error) {
	if err := ctx.Err(); err != nil {
		return Report{}, err
	}
	if opts.PaperType == "" {
		opts.PaperType = spec.PaperType
	}
	opts.Skip = append(opts.Skip, spec.DisabledRules()...)
	report := Report{Files: []FileReport{}, Scope: scopeFor(spec, opts, store, resolver), ManualChecklist: []string{
		"数据一致性：核对正文数据与表格/图片是否一致",
		"术语缩写：核对缩写首次出现是否给出全称",
	}}
	var chapters, citations []*Source
	for _, p := range paths {
		src, err := parseSourceWithSpec(p, spec)
		if err != nil {
			return report, err
		}
		if opts.Aggregate {
			chapters = append(chapters, src)
		} else {
			report.Files = append(report.Files, Run(src, spec, opts))
		}
		if store != nil {
			citations = append(citations, src.CitationSource())
		}
		if contains(report.Scope.Rules, ruleEndnote) {
			for _, line := range src.refLines {
				report.Endnotes = append(report.Endnotes, Endnote{File: p, Line: line})
			}
		}
	}
	if len(chapters) > 0 {
		report.Files = runChapters(chapters, spec, opts)
	}
	if len(report.Scope.Rules) == 0 {
		report.ManualChecklist = append(report.ManualChecklist, "没有执行适用规则，请核对模式、文种、规则和项目配置")
	}
	if len(report.Endnotes) > 0 {
		report.ManualChecklist = append(report.ManualChecklist, "文末条目未关联库内句柄，未核验文献身份、撤稿状态和论断对应关系，请逐项对照稿外证据表")
	}
	if store != nil {
		if err := verifyReferences(ctx, &report, citations, store, spec, opts, resolver); err != nil {
			return report, err
		}
	}
	finishReport(&report, spec)
	return report, nil
}

func finishReport(report *Report, spec *ManuscriptSpec) {
	methods := map[string]Method{}
	for _, rule := range AllRules() {
		methods[rule.ID] = rule.Method
	}
	report.ExitHint = exitPass
	if len(report.Scope.Rules) == 0 || len(report.Endnotes) > 0 || report.PendingIdentifiers > 0 || (report.Retractions != nil && report.Retractions.Unknown > 0) {
		report.ExitHint = exitManualReview
	}
	for _, file := range report.Files {
		for i := range file.Violations {
			v := &file.Violations[i]
			v.applyLevel(spec, methods[v.RuleID])
			if v.Level == LevelError {
				report.ExitHint = exitFixAndRerun
			} else if report.ExitHint == exitPass {
				report.ExitHint = exitManualReview
			}
		}
	}
	report.Passed = report.ExitHint == exitPass
	setFixHint(report, spec)
}

func runStoreChecks(ctx context.Context, report *Report, srcs []*Source, store *storage.Store, spec *ManuscriptSpec, opts Options, resolver RetractionResolver) error {
	// 撤稿/时效/自引均跨文件聚合：同一 citeKey 只在首次出现处报一条。
	if resolver != nil && extraCheckEnabled(ruleRetracted, opts) {
		violations, summary, err := checkRetractions(ctx, srcs, store, resolver)
		if err != nil {
			return err
		}
		report.Retractions = &summary
		for _, h := range violations {
			report.Files[h.file].Violations = append(report.Files[h.file].Violations, h.v)
		}
	}
	currencyOn := extraCheckEnabled(ruleCurrency, opts)
	selfCiteOn := extraCheckEnabled(ruleSelfCite, opts)
	if !currencyOn && !selfCiteOn {
		return nil
	}
	health, recency := checkCitationHealth(srcs, store, spec, time.Now().Year())
	for _, h := range health {
		if (h.v.RuleID == ruleCurrency && currencyOn) || (h.v.RuleID == ruleSelfCite && selfCiteOn) {
			report.Files[h.file].Violations = append(report.Files[h.file].Violations, h.v)
		}
	}
	if currencyOn {
		report.Recency = recency
	}
	return nil
}

// extraCheckEnabled 查库/联网检查同样遵循注册表的规则、类别、语言、类型和模式筛选。
func extraCheckEnabled(ruleID string, opts Options) bool {
	for _, rule := range AllRules() {
		if rule.ID == ruleID {
			return skipReason(rule, opts) == ""
		}
	}
	return false
}

func verifyReferences(ctx context.Context, report *Report, srcs []*Source, store *storage.Store, spec *ManuscriptSpec, opts Options, resolver RetractionResolver) error {
	checkKeys := extraCheckEnabled(ruleCiteExists, opts)
	checkPending := checkKeys || extraCheckEnabled(ruleRetracted, opts) || extraCheckEnabled(ruleCurrency, opts) || extraCheckEnabled(ruleSelfCite, opts)
	pending := map[string]bool{}
	for i, src := range srcs {
		if checkPending {
			for _, ln := range src.Body {
				for _, m := range citeRe.FindAllStringSubmatch(ln, -1) {
					for _, token := range textutil.CitationTokens(m[1]) {
						if typ, id, ok := textutil.Identifier(token); ok {
							pending[typ+":"+id] = true
						}
					}
				}
			}
		}
		if checkKeys {
			report.Files[i].Violations = append(report.Files[i].Violations, CheckCiteKeys(src, store)...)
		}
	}
	if err := runStoreChecks(ctx, report, srcs, store, spec, opts, resolver); err != nil {
		return err
	}
	report.PendingIdentifiers = len(pending)
	if len(pending) > 0 {
		report.ManualChecklist = append(report.ManualChecklist, fmt.Sprintf("%d 个反查标识符尚未核验，请用 manuscript 解析并换成库内 citeKey 后重验", len(pending)))
		if report.Retractions != nil {
			report.Retractions.Skipped += len(pending)
		}
	}
	return nil
}

// runChapters 保留章节边界和原文件行号，全稿级提示归在首个文件。
func runChapters(chapters []*Source, spec *ManuscriptSpec, opts Options) []FileReport {
	var full Source
	files := make([]FileReport, len(chapters))
	offsets := make([]int, len(chapters))
	for i, s := range chapters {
		files[i] = FileReport{Path: s.Path, Violations: []Violation{}}
		if i > 0 {
			full.Lines = append(full.Lines, "")
			full.citeLines = append(full.citeLines, "")
			full.Body = append(full.Body, "")
			full.bodyIdx = append(full.bodyIdx, len(full.Lines))
		}
		offsets[i] = len(full.Lines)
		full.Lines = append(full.Lines, s.Lines...)
		full.citeLines = append(full.citeLines, s.citeLines...)
		full.Body = append(full.Body, s.Body...)
		for _, n := range s.bodyIdx {
			full.bodyIdx = append(full.bodyIdx, offsets[i]+n)
		}
		full.HasRefs = full.HasRefs || s.HasRefs
		full.RefCount += s.RefCount
		for _, n := range s.refLines {
			full.refLines = append(full.refLines, offsets[i]+n)
		}
	}
	for _, v := range Run(&full, spec, opts).Violations {
		i := len(files) - 1
		for i > 0 && v.Line <= offsets[i] {
			i--
		}
		v.Line -= offsets[i]
		files[i].Violations = append(files[i].Violations, v)
	}
	return files
}

// IndexCitations 在引用存在性检查启用时同步本地索引，不触发模型请求。
func IndexCitations(spec *ManuscriptSpec, opts Options) bool {
	opts.Skip = append(opts.Skip, spec.DisabledRules()...)
	return extraCheckEnabled(ruleCiteExists, opts)
}
