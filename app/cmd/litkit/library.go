// library.go 实现 `litkit lib` 本地文献库命令（FR-LIB-02/04/06）。
//
// 检索结果自动入库（FR-LIB-01）；cite_key 为 3 字母引用标识，是 AI 引用的唯一入口。
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"litkit/internal/core"
	"litkit/internal/model"
	"litkit/internal/storage"
)

// libPapersOutput lib list/search 默认输出（FR-IFACE-04：精简视图）。
type libPapersOutput struct {
	Total  int                  `json:"total"`
	Papers []model.PaperSummary `json:"papers"`
}

// libPapersOutputFull lib list/search --full 输出（完整元数据）。
type libPapersOutputFull struct {
	Total  int           `json:"total"`
	Papers []model.Paper `json:"papers"`
}

// noStoreError 文献库不可用时的错误，附带当前目录与 .env 查找范围：
// 子进程/后台任务（如 Start-Job）不继承 cwd 时，用户需要看到实际工作目录才能定位。
func noStoreError() error {
	cwd, err := os.Getwd()
	if err != nil {
		cwd = "<未知>"
	}
	return fmt.Errorf("本地文献库不可用：请确认当前目录可读，或用 LITKIT_WORK_DIR 指定工作目录（当前目录：%s；.env 只在当前目录查找）", cwd)
}

// newLibraryCmd 构造 `litkit lib` 子命令。
func newLibraryCmd(d *deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "lib",
		Short: "本地文献库管理（add | get | list | search | rm | stats | path）",
	}
	cmd.AddCommand(
		newLibAddCmd(d),
		newLibGetCmd(d),
		newLibListCmd(d),
		newLibSearchCmd(d),
		newLibRmCmd(d),
		newLibStatsCmd(d),
		newLibPathCmd(d),
	)
	return cmd
}

// libAddResult 单篇手动录入结果。
type libAddResult struct {
	Preserved []string `json:"preserved,omitempty"`
	CiteKey   string   `json:"citeKey"`
	Title     string   `json:"title"`
	Inserted  bool     `json:"inserted"` // true=首次入库；false=更新已有文献（citeKey 不变）
}

func newLibAddCmd(d *deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "add <metadata.json | -> [--doi DOI | --pmid PMID | --arxiv ID]",
		Short: "录入文献元数据（JSON 手动 / 按标识符反查入库）",
		Long: `litkit lib add —— 录入文献

两种模式（二选一）：
  1. <metadata.json | ->  手动录入。读取元数据 JSON（单对象或对象数组），校验后入库并分配 citeKey。
                         传 - 从 stdin 读取（免临时文件）。
                         必填 title，默认须有真实摘要 abstract。可选 authors/year/venue/doi/pmid/arxivId/publishedDoi/url/docType 等。
                         abstractSource 为 original/manual/ai（默认 manual），AI 摘要不参与评分。
  2. --doi/--pmid/--arxiv  按标识符反查（CrossRef / PubMed efetch / arXiv）并入库，返回 citeKey。

缺摘要默认拒绝入库；可显式 --allow-no-abstract。数组整批提交或回滚。
DOI 反查摘要缺失时自动回落 OpenAlex 补齐（Crossref 常不上传摘要）。`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			st, err := d.OpenStore()
			if err != nil {
				return err
			}
			f := d.fetcher
			replace, _ := cmd.Flags().GetBool("replace-metadata")
			hardAbstract, _ := cmd.Flags().GetBool("require-abstract")
			allow, _ := cmd.Flags().GetBool("allow-no-abstract")
			if allow && hardAbstract && cmd.Flags().Changed("require-abstract") {
				return &paramError{msg: "lib add: --allow-no-abstract 与 --require-abstract 冲突"}
			}
			allow = allow || !hardAbstract
			idType, ident, idErr := identifierFromFlags(cmd)
			if idErr != nil {
				return idErr
			}
			if idType != "" {
				if replace {
					return &paramError{msg: "--replace-metadata 仅适用于手动导入"}
				}
				if len(args) > 0 {
					return &paramError{msg: "lib add: --" + idType + " 不接受位置参数"}
				}
				return addPaperByIdentifier(cmd.Context(), st, f, idType, ident, !allow)
			}
			if len(args) != 1 {
				return &paramError{msg: "lib add 需要 <metadata.json | -> 或 --doi/--pmid/--arxiv <标识符>"}
			}
			inputs, err := readManualPapers(args[0])
			if err != nil {
				return err
			}
			papers := make([]model.Paper, len(inputs))
			for i, in := range inputs {
				p, err := core.ManualPaper(in, allow)
				if err != nil {
					return &paramError{msg: fmt.Sprintf("lib add #%d: %v", i+1, err)}
				}
				papers[i] = p
			}
			rows, err := st.ImportPapers(papers, replace)
			if err != nil {
				return err
			}
			results := make([]libAddResult, len(rows))
			for i, row := range rows {
				results[i] = libAddResult{Preserved: row.Preserved, CiteKey: row.CiteKey, Title: papers[i].Title, Inserted: row.Inserted}
			}
			return printJSON(struct {
				Added  int            `json:"added"`
				Papers []libAddResult `json:"papers"`
			}{Added: len(results), Papers: results})
		},
	}
	cmd.Flags().String("doi", "", "按 DOI 反查 CrossRef 并入库（与 <metadata.json> 二选一）")
	cmd.Flags().String("pmid", "", "按 PMID 反查 PubMed 并入库（含摘要）")
	cmd.Flags().String("arxiv", "", "按 arXiv ID 反查并入库")
	cmd.Flags().Bool("replace-metadata", false, "手动导入时允许用人工概述、AI 摘要、较短作者列表覆盖原数据")
	cmd.Flags().Bool("require-abstract", true, "摘要缺失时拒绝入库")
	cmd.Flags().Bool("allow-no-abstract", false, "显式允许录入无摘要文献，不参与摘要评分")
	return cmd
}

// identifierFromFlags 从 --doi/--pmid/--arxiv 中取唯一指定的标识符。
// 三者互斥：同时指定多个返回参数错误（退出码 2）。
func identifierFromFlags(cmd *cobra.Command) (idType, ident string, err error) {
	for _, f := range []struct{ flag, typ string }{
		{"doi", "doi"}, {"pmid", "pmid"}, {"arxiv", "arxiv"},
	} {
		v, _ := cmd.Flags().GetString(f.flag)
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		if idType != "" {
			return "", "", &paramError{msg: "lib add: --doi/--pmid/--arxiv 只能指定一个"}
		}
		idType, ident = f.typ, v
	}
	return idType, ident, nil
}

// absGateResult 摘要门禁决策结果。
type absGateResult int

const (
	absGateOK     absGateResult = iota // 有摘要，直接入库
	absGateWarn                        // 缺摘要，soft：告警并仍入库
	absGateReject                      // 缺摘要，hard：拒绝入库
)

// abstractGate 依据是否有摘要与 hard 开关判定 DOI 入库门禁结果。
func abstractGate(hasAbstract, hardRequire bool) absGateResult {
	if !hasAbstract && hardRequire {
		return absGateReject
	}
	if !hasAbstract {
		return absGateWarn
	}
	return absGateOK
}

// addPaperByIdentifier 按标识符反查并入库（doi|pmid|arxiv）。
// 摘要策略：默认要求摘要，显式允许后才可缺失。
func addPaperByIdentifier(ctx context.Context, st *storage.Store, f *core.MetadataFetcher, idType, ident string, hardRequireAbstract bool) error {
	if f == nil {
		return errNoFetcher
	}
	p, err := f.Fetch(ctx, idType, ident)
	if err != nil {
		return err
	}
	if p == nil {
		return fmt.Errorf("lib add --%s: 未检索到 %q", idType, ident)
	}
	switch abstractGate(strings.TrimSpace(p.Abstract) != "", hardRequireAbstract) {
	case absGateReject:
		return &paramError{msg: fmt.Sprintf("lib add --%s: 文献 %q 无摘要，已拒绝入库（可显式 --allow-no-abstract）", idType, p.Title)}
	case absGateWarn:
		fmt.Fprintf(os.Stderr, "litkit: 文献 %q 无摘要，将跳过摘要评分\n", p.Title)
	}
	citeKey, inserted, err := st.UpsertPaper(*p)
	if err != nil {
		return fmt.Errorf("lib add --%s: 入库失败: %w", idType, err)
	}
	return printJSON(libAddResult{CiteKey: citeKey, Title: p.Title, Inserted: inserted})
}

// readManualPapers 读取元数据 JSON（单对象或数组；容忍 UTF-8 BOM）。
// path 为 "-" 时从 stdin 读取，避免 AI 为了录入一条文献反复创建/删除临时文件。
func readManualPapers(path string) ([]core.ManualPaperInput, error) {
	data, err := readInputTrimBOM(path)
	if err != nil {
		return nil, fmt.Errorf("lib add: 读取 %s 失败: %w", path, err)
	}
	trimmed := strings.TrimSpace(string(data))
	if strings.HasPrefix(trimmed, "[") {
		var inputs []core.ManualPaperInput
		if err := json.Unmarshal(data, &inputs); err != nil {
			return nil, fmt.Errorf("lib add: 解析 %s 失败: %w", path, err)
		}
		return inputs, nil
	}
	var in core.ManualPaperInput
	if err := json.Unmarshal(data, &in); err != nil {
		return nil, fmt.Errorf("lib add: 解析 %s 失败: %w", path, err)
	}
	return []core.ManualPaperInput{in}, nil
}

// libGetOutput lib get 输出：文献条目完整信息 + 未命中的 citeKey 列表。
type libGetOutput struct {
	Papers  []model.Paper `json:"papers"`  // 命中的文献条目（含摘要等完整元数据）
	Missing []string      `json:"missing"` // 库中未命中的 citeKey
}

func newLibGetCmd(d *deps) *cobra.Command {
	return &cobra.Command{
		Use:   "get <cite_key> [cite_key ...]",
		Short: "按一个或多个 citeKey 查询库内文献条目（含摘要等完整信息）",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			st, err := d.OpenStore()
			if err != nil {
				return err
			}
			found, miss, err := st.GetByCiteKeys(args)
			if err != nil {
				return err
			}
			return printJSON(libGetOutput{Papers: found, Missing: miss})
		},
	}
}

// validatePaging 校验分页参数；负数属参数错误（退出码 2）。
func validatePaging(limit, offset int) error {
	if limit < 0 || offset < 0 {
		return &paramError{msg: fmt.Sprintf("分页参数不能为负数（limit=%d, offset=%d）", limit, offset)}
	}
	return nil
}

// validateSort 校验 lib list 排序参数（入口层统一参数校验，退出码 2）。
func validateSort(sortBy string) error {
	switch sortBy {
	case "year", "id", "":
		return nil
	default:
		return &paramError{msg: fmt.Sprintf("lib list: 未知排序 %q（可选 year|id）", sortBy)}
	}
}

func newLibListCmd(d *deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "list",
		Short: "列出库内论文（默认按年份倒序，精简视图）",
		RunE: func(cmd *cobra.Command, _ []string) error {
			st, err := d.OpenStore()
			if err != nil {
				return err
			}
			source, _ := cmd.Flags().GetString("source")
			sortBy, _ := cmd.Flags().GetString("sort")
			limit, _ := cmd.Flags().GetInt("limit")
			offset, _ := cmd.Flags().GetInt("offset")
			full, _ := cmd.Flags().GetBool("full")
			if err := validatePaging(limit, offset); err != nil {
				return err
			}
			if err := validateSort(sortBy); err != nil {
				return err
			}
			papers, err := st.ListPapers(source, sortBy, limit, offset)
			if err != nil {
				return err
			}
			if full {
				return printJSON(libPapersOutputFull{Total: len(papers), Papers: papers})
			}
			return printJSON(libPapersOutput{Total: len(papers), Papers: model.SummarizePapers(papers)})
		},
	}
	cmd.Flags().String("source", "", "按来源过滤")
	cmd.Flags().String("sort", "year", "排序方式：year（年份倒序）| id（入库倒序）")
	cmd.Flags().Int("limit", 0, "最大条数（默认 100）")
	cmd.Flags().Int("offset", 0, "偏移量")
	cmd.Flags().Bool("full", false, "输出完整元数据（默认精简视图，FR-IFACE-04）")
	return cmd
}

func newLibSearchCmd(d *deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "search <keyword>",
		Short: "本地库关键词检索（标题/作者/摘要/DOI/PMID/arXiv ID，FR-LIB-04；默认精简视图）",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			st, err := d.OpenStore()
			if err != nil {
				return err
			}
			limit, _ := cmd.Flags().GetInt("limit")
			offset, _ := cmd.Flags().GetInt("offset")
			full, _ := cmd.Flags().GetBool("full")
			if err := validatePaging(limit, offset); err != nil {
				return err
			}
			papers, err := st.SearchLocal(args[0], limit, offset)
			if err != nil {
				return err
			}
			if full {
				return printJSON(libPapersOutputFull{Total: len(papers), Papers: papers})
			}
			return printJSON(libPapersOutput{Total: len(papers), Papers: model.SummarizePapers(papers)})
		},
	}
	cmd.Flags().Int("limit", 0, "最大条数（默认 50）")
	cmd.Flags().Int("offset", 0, "偏移量")
	cmd.Flags().Bool("full", false, "输出完整元数据（默认精简视图，FR-IFACE-04）")
	return cmd
}

func newLibRmCmd(d *deps) *cobra.Command {
	return &cobra.Command{
		Use:     "rm <cite_key>",
		Aliases: []string{"forget"},
		Short:   "删除一篇论文及其引用标记，并清理已下载的 PDF",
		Args:    cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			st, err := d.OpenStore()
			if err != nil {
				return err
			}
			cfg := d.cfg
			// 先取条目拿到规范 citeKey（输入可能大小写不一致），删除后清理其 PDF 产物。
			paper, err := st.GetByCiteKey(args[0])
			if err != nil {
				return err
			}
			var stamp string
			if paper != nil {
				stamp, err = st.PDFStamp(paper.CiteKey)
				if err != nil {
					return err
				}
				refs, err := st.GetRefsByCiteKey(paper.CiteKey)
				if err != nil {
					return err
				}
				if len(refs) > 0 {
					fmt.Fprintf(os.Stderr, "litkit: 将删除 %s 及其 %d 处已索引引用，请核对原稿\n", paper.CiteKey, len(refs))
				}
			}
			removed, err := st.Forget(args[0])
			if err != nil {
				return err
			}
			pdfRemoved := false
			if removed && paper != nil && cfg != nil {
				pdfRemoved, err = core.RemoveOwnedPDF(cfg.DownloadDir(), st.Path(), paper, stamp)
				if err != nil {
					fmt.Fprintf(os.Stderr, "litkit: PDF 未清理: %v\n", err)
				}
			}
			return printJSON(struct {
				CiteKey    string `json:"citeKey"`
				Removed    bool   `json:"removed"`
				PdfRemoved bool   `json:"pdfRemoved"`
			}{CiteKey: args[0], Removed: removed, PdfRemoved: pdfRemoved})
		},
	}
}

func newLibStatsCmd(d *deps) *cobra.Command {
	return &cobra.Command{
		Use:   "stats",
		Short: "文献库统计",
		RunE: func(_ *cobra.Command, _ []string) error {
			st, err := d.OpenStore()
			if err != nil {
				return err
			}
			s, err := st.Stats()
			if err != nil {
				return err
			}
			return printJSON(s)
		},
	}
}

func newLibPathCmd(d *deps) *cobra.Command {
	return &cobra.Command{
		Use:   "path",
		Short: "打印文献库文件路径",
		RunE: func(_ *cobra.Command, _ []string) error {
			st, err := d.OpenStore()
			if err != nil {
				return err
			}
			return printJSON(struct {
				Path string `json:"path"`
			}{Path: st.Path()})
		},
	}
}

// printJSON 以缩进 JSON 输出任意值（FR-IFACE-01）。
func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
