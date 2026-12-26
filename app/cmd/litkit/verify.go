package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"litkit/internal/config"
	"litkit/internal/core"
	"litkit/internal/lint"
	"litkit/internal/model"
	"litkit/internal/storage"
	"litkit/internal/util/httpclient"
)

// retractionResolverAdapter 将 core.MetadataFetcher 适配为 lint.RetractionResolver（R5.7）。
type retractionResolverAdapter struct{ f *core.MetadataFetcher }

// Resolve 查询 DOI 撤稿状态。
func (a retractionResolverAdapter) Resolve(ctx context.Context, doi string) (lint.RetractionStatus, error) {
	info, err := a.f.CheckRetraction(ctx, doi)
	if err != nil {
		return lint.RetractionStatus{}, err
	}
	return lint.RetractionStatus{
		Retracted:     info.Retracted,
		RetractionDOI: info.RetractionDOI,
		Source:        info.Source,
		Label:         info.Label,
	}, nil
}

// newVerifyCmd 构造 verify 子命令（FR-LINT-05 事后验证；R5.6 引用防伪查库；
// R5.7 撤稿校验（联网）；R5.8 时效；R5.9 自引；FR-LINT-08 引用评分）。
//
// 退出码（verify 专用语义）：
//   - 0 全部通过（exitHint=pass）或仅 S 类需人工（exitHint=manual_review）
//   - 1 有 A 类违规（exitHint=fix_and_rerun），AI 应自动修复后重跑
func newVerifyCmd(d *deps) *cobra.Command {
	cfg := d.cfg
	cmd := &cobra.Command{
		Use:   "verify <file.md> [file2.md ...] [--type review|empirical|qualitative|book|proposal] [--lang zh|en]",
		Short: "验证文稿合规性（A/S 规则 + 引用吻合度评分）",
		Long: `litkit verify —— 事后合规验证

对 Markdown 文稿执行规则检查，输出 JSON 报告。
规则按模式递增启用：chapter（结构）→ draft（+数据/标点/引用）→ final（+字数/行文）。

使用 --check 可仅运行指定检查类别（逗号分隔），如 --check citation,word_counts。
可用类别：language, structure, statistics, punctuation, style, citation, heading, boast_words, word_counts, todo

使用 --report citation-refs 可额外输出引用相关性评分（需在 .litkit/verifier_models.json 启用模型并配置凭据）。

退出码：0=通过或仅需人工复核；1=有 error 级违规需修复。--strict 下人工复核也退出 1。
AI 应读取 JSON 中 exitHint 字段决定下一步动作。`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireWorkDir(cfg); err != nil {
				return err
			}
			args = expandPathPatterns(args)
			lang, _ := cmd.Flags().GetString("lang")
			modeStr, _ := cmd.Flags().GetString("mode")
			paperType, _ := cmd.Flags().GetString("type")
			ruleFlag, _ := cmd.Flags().GetString("rule")
			skipFlag, _ := cmd.Flags().GetString("skip")
			checkFlag, _ := cmd.Flags().GetString("check")
			skipCheckFlag, _ := cmd.Flags().GetString("skip-check")
			reportFlag, _ := cmd.Flags().GetString("report")
			noMD, _ := cmd.Flags().GetBool("no-md")
			mdPath, _ := cmd.Flags().GetString("md")

			mode := lint.Mode(modeStr)
			if err := validateVerifyOptions(mode, lang, paperType, reportFlag, cmd.Flags().Changed("lang")); err != nil {
				return err
			}

			mdPath, err := verifyReportPath(cfg.WorkDir, mdPath, noMD, args)
			if err != nil {
				return err
			}

			// 加载阈值配置
			spec, err := loadVerifySpec(cfg.WorkDir, paperType, lang)
			if err != nil {
				return err
			}

			onlyCats, err := parseCategories(checkFlag)
			if err != nil {
				return &paramError{msg: fmt.Sprintf("verify: %v", err)}
			}
			skipCats, err := parseCategories(skipCheckFlag)
			if err != nil {
				return &paramError{msg: fmt.Sprintf("verify: %v", err)}
			}

			aggregate, _ := cmd.Flags().GetBool("aggregate")
			opts := lint.Options{
				Aggregate:      aggregate,
				Lang:           spec.Lang,
				Mode:           mode,
				PaperType:      spec.PaperType,
				Only:           splitCSV(ruleFlag),
				Skip:           splitCSV(skipFlag),
				OnlyCategories: onlyCats,
				SkipCategories: skipCats,
			}
			// 校验 --rule / --skip 指定的规则 ID 均存在（避免未知规则静默"全部通过"/"未跳过"）
			if err := validateRuleIDs(ruleFlag); err != nil {
				return &paramError{msg: "verify: " + err.Error()}
			}
			if err := validateRuleIDs(skipFlag); err != nil {
				return &paramError{msg: "verify: " + err.Error()}
			}

			// 参数校验全部通过后才打开文献库（避免无效调用产生建库副作用）。
			store, fetcher := d.Store(), d.fetcher
			if d.storeErr != nil {
				return d.storeErr
			}
			var retraction lint.RetractionResolver
			if fetcher != nil {
				retraction = retractionResolverAdapter{f: fetcher}
			}
			report, err := lint.RunFilesWithStoreContext(cmd.Context(), args, spec, opts, store, retraction)
			if err != nil {
				return fmt.Errorf("verify: %w", err)
			}

			strict, _ := cmd.Flags().GetBool("strict")
			if reportFlag == "citation-refs" && store != nil {
				report.CitationRefs = runCitationRelevance(cmd.Context(), args, store, cfg, spec)
			} else if store != nil && lint.IndexCitations(spec, opts) {
				indexReferences(cmd.Context(), args, store, cfg, spec, nil, nil)
			}
			report.Scope.Spec = specOrigin(cfg.WorkDir, spec)
			checkCoverage(&report, strict)

			maybeWriteVerifyReport(mdPath, &report, spec, mode)

			out, _ := json.MarshalIndent(report, "", "  ")
			fmt.Println(string(out))

			if report.ExitHint == "fix_and_rerun" || (strict && !report.Passed) {
				return &exitError{code: 1}
			}
			return nil
		},
	}
	cmd.Flags().String("lang", configuredLang(cfg), "写作语言 zh|en（优先 LITKIT_LANG，其次项目规范）")
	cmd.Flags().String("mode", "draft", "验证模式 chapter|draft|final（递增启用规则）")
	cmd.Flags().String("type", "", fmt.Sprintf("论文类型 %s（空=从已有 spec 自动检测）", lint.PaperTypesLabel()))
	cmd.Flags().String("rule", "", "仅运行指定规则（逗号分隔，如 R2.1,R7.1）")
	cmd.Flags().String("skip", "", "跳过指定规则（逗号分隔）")
	cmd.Flags().String("check", "", "仅运行指定检查类别（逗号分隔，如 citation,word_counts）")
	cmd.Flags().String("skip-check", "", "跳过指定检查类别（逗号分隔）")
	cmd.Flags().String("report", "json", "报告格式：json（默认）| citation-refs（引用评分）")
	cmd.Flags().String("md", "", "人类可读报告输出路径（默认 WORK_DIR/outputs/verify-report.md，不能覆盖输入文稿）")
	cmd.Flags().Bool("strict", false, "仅 pass 返回 0，需人工核验也返回 1")
	cmd.Flags().Bool("aggregate", false, "按输入顺序将多份章节作为一篇稿件核验，保留文件行号")
	cmd.Flags().Bool("no-md", false, "不生成人类可读 Markdown 报告")
	return cmd
}

// defaultVerifyReportName verify 人类可读报告的默认文件名。
const defaultVerifyReportName = "verify-report.md"

// verifyReportPerm 报告文件权限（与其余生成文件一致）。
const verifyReportPerm = 0o600

// verifyReportPath 在核验前排除路径别名、硬链接等指向输入文稿的情况。
func verifyReportPath(dir, path string, disabled bool, inputs []string) (string, error) {
	if disabled {
		return "", nil
	}
	if path == "" {
		path = filepath.Join(dir, "outputs", defaultVerifyReportName)
	}
	if report, err := os.Stat(path); err == nil {
		for _, src := range inputs {
			if input, err := os.Stat(src); err == nil && os.SameFile(input, report) {
				return "", &paramError{msg: "verify: 报告会覆盖输入文稿 " + src + "，请改用其他 --md 路径或 --no-md"}
			}
		}
	}
	return path, nil
}

// maybeWriteVerifyReport 生成人类可读报告；写盘失败仅提示，不改变验证结论与退出码。
func maybeWriteVerifyReport(mdPath string, rep *lint.Report, spec *lint.ManuscriptSpec, mode lint.Mode) {
	if mdPath == "" {
		return
	}
	path, err := writeVerifyMarkdown(rep, spec, mode, mdPath, time.Now())
	if err != nil {
		fmt.Fprintf(os.Stderr, "litkit: 生成 Markdown 报告失败: %v\n", err)
		return
	}
	rep.ReportPath = path
}

// writeVerifyMarkdown 将验证结果渲染为 Markdown 并覆盖写入。
func writeVerifyMarkdown(rep *lint.Report, spec *lint.ManuscriptSpec, mode lint.Mode, path string, now time.Time) (string, error) {
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, outDirPerm); err != nil {
			return "", fmt.Errorf("verify: 创建报告目录 %s: %w", dir, err)
		}
	}
	content := lint.RenderMarkdown(rep, spec, lint.ReportMeta{
		Generated: now,
		Mode:      mode,
		Lang:      spec.Lang,
		PaperType: spec.PaperType,
	})
	if err := writeFileAtomic(path, []byte(content), verifyReportPerm); err != nil {
		return "", fmt.Errorf("verify: 写入报告 %s: %w", path, err)
	}
	return path, nil
}

// runCitationRelevance 对文稿执行引用相关性评分（FR-LINT-08）。
//
// 在规则验证后额外执行，不产生 lint Violation，以独立报告形式输出。
func runCitationRelevance(ctx context.Context, paths []string, store *storage.Store, cfg *config.Config, spec *lint.ManuscriptSpec) *lint.CitationRelevanceReport {
	engine, vm := loadScoringEngine(store, cfg)
	return indexReferences(ctx, paths, store, cfg, spec, engine, vm)
}

func loadScoringEngine(store *storage.Store, cfg *config.Config) (*core.ScorerEngine, *core.VerifierModels) {
	// 加载 verifier_models.json
	vmPath := filepath.Join(cfg.WorkDir, ".litkit", "verifier_models.json")
	vm, err := core.LoadVerifierModels(vmPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "litkit: 加载 verifier_models.json 失败: %v（跳过引用评分）\n", err)
		return nil, nil
	}
	if vm == nil {
		return nil, nil
	}

	timeout := time.Duration(cfg.LLMTimeoutMS) * time.Millisecond
	proxy, perr := httpclient.ParseProxyURL(cfg.ProxyURL)
	if perr != nil {
		fmt.Fprintln(os.Stderr, "litkit: 代理配置无效，已停用网络请求")
	}
	engine := core.NewScorerEngine(store, vm, cfg.LLMCredentials, timeout, proxy)
	if engine.IsDisabled() {
		return nil, nil
	}

	return engine, vm
}

func indexReferences(ctx context.Context, paths []string, store *storage.Store, cfg *config.Config, spec *lint.ManuscriptSpec, engine *core.ScorerEngine, vm *core.VerifierModels) *lint.CitationRelevanceReport {
	cr := &lint.CitationRelevanceReport{}
	if engine != nil {
		cr.Enabled = true
		cr.Models = engine.EnabledModels()
	}

	for _, p := range paths {
		// 与 verify 使用同一分段口径（封面裁剪/摘要保留），保证行号一致
		src, err := lint.ParseSourceWithSpec(p, spec)
		if err != nil {
			fmt.Fprintf(os.Stderr, "litkit: 解析 %s 失败: %v（跳过引用评分）\n", p, err)
			continue
		}

		// 提取引用句
		refs := core.ExtractCiteSentences(strings.Join(src.Lines, "\n"))
		cr.Total += len(refs)
		// 先解析有效引用，再事务内替换；空集合也必须清掉旧关系。
		rel := relativePath(p, cfg.WorkDir)
		refModels := make([]model.PaperRef, 0, len(refs))
		papers := make(map[string]*model.Paper)
		lookupFailed := false
		for _, r := range refs {
			paper, err := store.GetByCiteKey(r.CiteKey)
			if err != nil {
				fmt.Fprintf(os.Stderr, "litkit: 查询引用 %s 失败: %v（保留旧引用关系）\n", r.CiteKey, err)
				lookupFailed = true
				break
			}
			if paper == nil {
				if engine != nil {
					fmt.Fprintf(os.Stderr, "litkit: %s 引用 %s 未入库，跳过该引用\n", rel, r.CiteKey)
				}
				continue
			}
			papers[r.CiteKey] = paper
			refModels = append(refModels, model.PaperRef{
				CiteKey:      paper.CiteKey,
				SentenceHash: r.SentenceHash,
				Manuscript:   rel,
				Sentence:     r.Sentence,
			})
		}
		if lookupFailed {
			continue
		}
		if err := store.ReplaceRefsByManuscript(rel, refModels); err != nil {
			fmt.Fprintf(os.Stderr, "litkit: 重建 %s 引用关系失败: %v（跳过引用评分）\n", rel, err)
			continue
		}

		if engine != nil {
			scoreReferences(ctx, engine, vm, rel, refs, papers, cr)
		}
	}
	cr.Unconfirmed = cr.Total - cr.Scored - cr.Skipped
	return cr
}

// relativePath 将路径规范化为相对工作目录的路径。
// 先转为绝对路径，避免不同 cwd / 相对路径写法在同一手稿上产生多个引用关系键。
func relativePath(path, workDir string) string {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	if workDir == "" {
		return path
	}
	if abs, err := filepath.Abs(workDir); err == nil {
		workDir = abs
	}
	rel, err := filepath.Rel(workDir, path)
	if err != nil {
		return path
	}
	return rel
}

// buildRelevanceItem 由多模型评分结果构造报告条目。
//
// 保留失败明细：全部模型失败时该条仍在 results 中（不再静默消失），便于排查解析/限流问题；
// 且无成功模型时不置低分/低一致率标记，避免把"没评上"误报成"评分低"。
func buildRelevanceItem(rel string, line int, citeKey, sentence string, result *core.ScoreResult, vm *core.VerifierModels) lint.CitationRelevanceItem {
	item := lint.CitationRelevanceItem{
		File:         rel,
		Line:         line,
		CiteKey:      citeKey,
		Sentence:     sentence,
		MeanScore:    result.MeanScore,
		Consensus:    result.Consensus,
		Cached:       result.Cached,
		ScoredModels: scoredModelCount(result),
	}
	for _, ms := range result.PerModel {
		if ms.Failed {
			item.Failed = append(item.Failed, lint.ModelFailure{Model: ms.ModelID, Error: ms.Error})
		}
	}
	item.Insufficient = result.Insufficient || item.ScoredModels == 0
	if !item.Insufficient {
		item.LowScore = result.MeanScore < vm.Scoring.LowScoreThreshold
		item.LowConsensus = result.Consensus < vm.ConsensusThreshold
	}
	return item
}

// unverifiedNumbers 返回引用句中不在摘要出现的数字（Layer 0 数字集合规则，
// 确定性检查；引用句中的年份等也会列出，供人工判读）。
func unverifiedNumbers(sentence, abstract string) []string {
	issues := core.CheckNumericConsistency(sentence, abstract)
	if len(issues) == 0 {
		return nil
	}
	out := make([]string, 0, len(issues))
	for _, iss := range issues {
		out = append(out, iss.Number)
	}
	return out
}

// scoredModelCount 统计成功出分的模型数（0=全部模型失败）。
func scoredModelCount(r *core.ScoreResult) int {
	n := 0
	for _, ms := range r.PerModel {
		if !ms.Failed {
			n++
		}
	}
	return n
}

// selectSpec 只推断未指定的维度，多份匹配时不能猜测项目要求。
func selectSpec(dir, typ, lang string) (string, string, error) {
	if (typ != "" && !lint.IsValidPaperType(typ)) || (lang != "" && lang != lint.LangZH && lang != lint.LangEN) {
		return "", "", &paramError{msg: "无效 --type 或 --lang"}
	}
	types, err := lint.ListPaperTypes(dir)
	if err != nil {
		return "", "", err
	}
	var match string
	for _, name := range types {
		t, l, ok := strings.Cut(name, "-")
		if !ok || (typ != "" && t != typ) || (lang != "" && l != lang) {
			continue
		}
		if match != "" {
			return "", "", &paramError{msg: "匹配多份规范，请指定 --type 和 --lang"}
		}
		match = name
	}
	if match != "" {
		typ, lang, _ = strings.Cut(match, "-")
	} else if len(types) > 0 || fileExists(lint.ManifestPath(dir)) {
		return "", "", &paramError{msg: "找不到匹配的项目规范，请核对 --type/--lang 或使用 litkit init 添加规范"}
	}
	return typ, lang, nil
}

func specOrigin(dir string, spec *lint.ManuscriptSpec) string {
	path := lint.SpecPath(dir, spec.PaperType, spec.Lang)
	if fileExists(path) {
		return path
	}
	return "builtin"
}

// loadVerifySpec 仅无项目规范的独立文稿可以使用内置预设。
func loadVerifySpec(workDir, paperType, lang string) (*lint.ManuscriptSpec, error) {
	paperType, lang, err := selectSpec(workDir, paperType, lang)
	if err != nil {
		return nil, err
	}
	if paperType == "" {
		paperType = lint.PaperTypeEmpirical
	}
	if lang == "" {
		lang = lint.LangZH
	}
	p := lint.SpecPath(workDir, paperType, lang)
	spec, err := lint.LoadSpec(p)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		// 不存在时使用匹配预设；不支持的组合返回错误，不能调用会 panic 的 SpecForType。
		return lint.LoadDefaultSpec(paperType, lang)
	}
	if spec.PaperType != paperType || spec.Lang != lang {
		return nil, fmt.Errorf("litkit: %s 类型/语言与选择 %s/%s 不一致", p, paperType, lang)
	}
	if _, err := resolveStyle(&config.Config{WorkDir: workDir}, lang, specStyleRef(workDir, spec.Citation.Style)); err != nil {
		return nil, fmt.Errorf("%s citation.style: %w", p, err)
	}
	return spec, nil
}

// validateRuleIDs 校验 --rule 中的规则 ID 均存在于已注册规则中。
func validateRuleIDs(ruleFlag string) error {
	valid := map[string]bool{}
	for _, r := range lint.AllRules() {
		valid[r.ID] = true
	}
	for _, id := range splitCSV(ruleFlag) {
		if !valid[id] {
			return fmt.Errorf("未知规则 %q（可用规则见 `litkit rules`）", id)
		}
	}
	return nil
}

// splitCSV 将逗号分隔字符串拆为切片（空串返回 nil）。
func splitCSV(s string) []string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// parseCategories 将逗号分隔的类别字符串解析为 []lint.Category，校验合法性。
func parseCategories(s string) ([]lint.Category, error) {
	parts := splitCSV(s)
	if len(parts) == 0 {
		return nil, nil
	}
	valid := map[string]bool{}
	for _, c := range lint.ValidCategories() {
		valid[string(c)] = true
	}
	out := make([]lint.Category, 0, len(parts))
	for _, p := range parts {
		if !valid[p] {
			return nil, fmt.Errorf("无效检查类别 %q（可选 %s）", p, joinCategoryNames())
		}
		out = append(out, lint.Category(p))
	}
	return out, nil
}

// joinCategoryNames 拼接全部合法类别名（用于错误提示）。
func joinCategoryNames() string {
	cats := lint.ValidCategories()
	names := make([]string, len(cats))
	for i, c := range cats {
		names[i] = string(c)
	}
	return strings.Join(names, ",")
}

func validateVerifyOptions(mode lint.Mode, lang, paperType, reportFlag string, langSet bool) error {
	modeStr := string(mode)
	switch mode {
	case lint.ModeChapter, lint.ModeDraft, lint.ModeFinal:
	default:
		return &paramError{msg: fmt.Sprintf("verify: 无效 mode %q（可选 chapter|draft|final）", modeStr)}
	}
	if (lang != "" || langSet) && lang != "zh" && lang != "en" {
		return &paramError{msg: fmt.Sprintf("verify: 无效 lang %q（可选 zh|en）", lang)}
	}
	if paperType != "" && !lint.IsValidPaperType(paperType) {
		return &paramError{msg: fmt.Sprintf("verify: 无效 type %q（可选 %s）", paperType, lint.PaperTypesLabel())}
	}
	if reportFlag != "json" && reportFlag != "citation-refs" {
		return &paramError{msg: fmt.Sprintf("verify: 无效 --report %q（可选 json|citation-refs）", reportFlag)}
	}

	return nil
}

func scoreReferences(ctx context.Context, engine *core.ScorerEngine, vm *core.VerifierModels, rel string, refs []core.CiteSentence, papers map[string]*model.Paper, cr *lint.CitationRelevanceReport) {
	// 逐个评分
	for _, r := range refs {
		paper := papers[r.CiteKey]
		if paper == nil || !paper.HasAbstract() {
			cr.Skipped++
			continue
		}
		if paper.AbstractSource == "ai" {
			cr.Skipped++
			cr.SkippedAI++
			continue
		}
		result, err := engine.Score(ctx, paper.CiteKey, r.SentenceHash, r.Sentence, paper.Abstract)
		if err != nil || result == nil {
			continue
		}
		item := buildRelevanceItem(rel, r.Line, paper.CiteKey, r.Sentence, result, vm)
		item.AbstractSource = paper.AbstractSource
		if !item.Insufficient {
			cr.Scored++
		}
		item.UnverifiedNumbers = unverifiedNumbers(r.Sentence, paper.Abstract)
		cr.Results = append(cr.Results, item)
	}
}

func checkCoverage(report *lint.Report, strict bool) {
	cr := report.CitationRefs
	incomplete := cr != nil && (!cr.Enabled || cr.Skipped+cr.Unconfirmed > 0)
	skipped := strict && report.Retractions != nil && report.Retractions.Skipped > 0
	if incomplete {
		report.ManualChecklist = append(report.ManualChecklist, "引用评分未启用或有未出分条目，请检查模型配置、摘要来源和评分覆盖情况")
	}
	if skipped {
		report.ManualChecklist = append(report.ManualChecklist, "有引用跳过撤稿检查，请人工核验")
	}
	flagged := false
	if cr != nil {
		for _, item := range cr.Results {
			if item.LowScore || item.LowConsensus {
				flagged = true
				report.ManualChecklist = append(report.ManualChecklist, fmt.Sprintf("%s 第 %d 行 [%s] 评分低或模型分歧，请核对原句与所引文献的摘要和原文", item.File, item.Line, item.CiteKey))
			}
		}
	}
	if report.Passed && (incomplete || skipped || flagged) {
		report.Passed = false
		report.ExitHint = "manual_review"
	}
}
