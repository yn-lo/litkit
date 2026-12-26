// export_cmd.go 实现 `litkit export` 命令（FR-REF-10）。
//
// 读取 papers.json（数组或 {"papers":[...]}），按格式导出：
// bibtex | ris | text（text 需 --style 指定引用样式，CSL 渲染）。
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"

	"github.com/spf13/cobra"

	"litkit/internal/core"
	"litkit/internal/model"
)

// exportOutput 导出结果。
type exportOutput struct {
	OmittedAbstracts []core.OmittedAbstract `json:"omittedAbstracts,omitempty"`
	Missing          []string               `json:"missing,omitempty"`
	Format           string                 `json:"format"`
	Count            int                    `json:"count"`
	Content          string                 `json:"content"`
}

// newExportCmd 构造 `litkit export [papers.json | -] [--keys | --all]`。
func newExportCmd(d *deps) *cobra.Command {
	cfg := d.cfg
	cmd := &cobra.Command{
		Use:   "export [papers.json | -] [--keys K1,K2 | --all] [-f bibtex|ris|text] [-s style]",
		Short: "批量导出引用（bibtex | ris | text）",
		Long: `批量导出引用。数据源三选一：

  <papers.json | ->   读取 []Paper 或 {"papers":[...]}；传 - 从 stdin 读取
  --keys K1,K2         直接从本地文献库按 citeKey 取（免中间文件）
  --all                导出本地文献库全部条目

text 格式由 CSL 引擎渲染（默认取项目 citation.style，无项目时 APA），bibtex/ris 为结构化导出。`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			format, _ := cmd.Flags().GetString("format")
			styleFlag, _ := cmd.Flags().GetString("style")
			keysFlag, _ := cmd.Flags().GetString("keys")
			allFlag, _ := cmd.Flags().GetBool("all")
			switch format {
			case "bibtex", "ris", "text":
			default:
				return &paramError{msg: fmt.Sprintf("未知导出格式 %q（支持 bibtex|ris|text）", format)}
			}

			strict, _ := cmd.Flags().GetBool("strict")
			papers, missing, err := exportPapers(d, args, keysFlag, allFlag)
			if err != nil {
				return err
			}

			if strict && len(missing) > 0 {
				if err := printJSON(exportOutput{Format: format, Missing: missing}); err != nil {
					return err
				}
				return &exitError{code: 1}
			}
			var content string
			switch format {
			case "bibtex":
				content = core.BibTeXFromPapers(papers)
			case "ris":
				content = core.RISFromPapers(papers)
			case "text":
				_, style, err := projectStyle(cmd, cfg, styleFlag)
				if err != nil {
					return &paramError{msg: err.Error()}
				}
				content, err = core.RenderReferenceList(papers, style)
				if err != nil {
					return err
				}
			}
			out := exportOutput{Format: format, Missing: missing, Count: len(papers), Content: content}
			if format != "text" {
				out.OmittedAbstracts = core.OmittedAbstracts(papers)
			}
			return printJSON(out)
		},
	}
	cmd.Flags().String("type", "", "选择文本导出的项目论文类型")
	cmd.Flags().String("lang", configuredLang(cfg), "选择文本导出的项目语言")
	cmd.Flags().StringP("format", "f", "bibtex", "导出格式 bibtex|ris|text")
	cmd.Flags().StringP("style", "s", "", "引用样式（text 格式用）：gb7714-2025|apa|ieee 或 .csl 路径")
	cmd.Flags().String("keys", "", "从本地文献库按 citeKey 导出（逗号分隔）")
	cmd.Flags().Bool("strict", false, "--keys 缺失任一文献时列出 missing，退出 1 且不导出部分结果")
	cmd.Flags().Bool("all", false, "从本地文献库导出全部条目")
	return cmd
}

// exportPapers 解析导出数据源：库内 citeKey / 全库 / JSON 文件（或 stdin）。
// 三者互斥；未指定任一来源返回参数错误（退出码 2）。
func exportPapers(d *deps, args []string, keysFlag string, allFlag bool) ([]model.Paper, []string, error) {
	keys := splitCSV(keysFlag)
	if allFlag || len(keys) > 0 {
		if len(args) > 0 {
			return nil, nil, &paramError{msg: "export: --keys/--all 不接受位置参数"}
		}
		if allFlag && len(keys) > 0 {
			return nil, nil, &paramError{msg: "export: --keys 与 --all 只能指定一个"}
		}
		st, err := d.OpenStore()
		if err != nil {
			return nil, nil, err
		}
		if allFlag {
			ps, err := st.AllPapers()
			return ps, nil, err
		}
		found, miss, err := st.GetByCiteKeys(keys)
		if err != nil {
			return nil, nil, err
		}
		if len(miss) > 0 {
			fmt.Fprintf(os.Stderr, "litkit: export: 库中未找到 citeKey %v（已跳过）\n", miss)
		}
		return found, miss, nil
	}
	if len(args) != 1 {
		return nil, nil, &paramError{msg: "export 需要 <papers.json | -> 或 --keys/--all"}
	}
	ps, err := readPapersFile(d, args[0])
	return ps, nil, err
}

// readPapersFile 读取 papers.json：兼容裸数组与 {"papers": [...]} 两种形态。
// 兼容 Windows 工具常见的 UTF-8 BOM 前缀。
func readPapersFile(d *deps, path string) ([]model.Paper, error) {
	data, err := readInputTrimBOM(path)
	if err != nil {
		return nil, fmt.Errorf("export: 读取 %s 失败: %w", path, err)
	}
	type entry struct {
		model.Paper
		First *string `json:"firstAuthor"`
	}
	var entries []entry
	if err := json.Unmarshal(data, &entries); err != nil || entries == nil {
		var wrapper struct {
			Papers []entry `json:"papers"`
		}
		if err := json.Unmarshal(data, &wrapper); err != nil || wrapper.Papers == nil {
			return nil, fmt.Errorf("export: 解析 %s 失败（期望 []Paper 或 {\"papers\":[...]}，单个对象请用数组包裹）", path)
		}
		entries = wrapper.Papers
	}
	papers := make([]model.Paper, 0, len(entries))
	for _, item := range entries {
		p := item.Paper
		if item.First != nil && len(p.Authors) == 0 {
			p, err = completeSummary(d, p, *item.First)
			if err != nil {
				return nil, err
			}

		}
		papers = append(papers, p)
	}
	return dedupPapers(papers)
}

// dedupPapers 文件可能来自多个项目，只有同键同记录可合并；键冲突时须由用户消歧。
func dedupPapers(ps []model.Paper) ([]model.Paper, error) {
	seen := make(map[string]int, len(ps))
	out := make([]model.Paper, 0, len(ps))
	for i, p := range ps {
		key := strings.ToLower(strings.TrimSpace(p.CiteKey))
		if key != "" {
			if j, ok := seen[key]; ok {
				prev := ps[j]
				prev.CiteKey = p.CiteKey
				prev.NormalizeIdentifiers()
				p.NormalizeIdentifiers()
				if !reflect.DeepEqual(prev, p) {
					return nil, &paramError{msg: fmt.Sprintf("export: 第 %d、%d 条的 citeKey %q 冲突，请核对文献并分别提供唯一键或移除跨库短键", j+1, i+1, p.CiteKey)}
				}
				continue
			}
			seen[key] = i
		}
		out = append(out, p)
	}
	return out, nil
}

func completeSummary(d *deps, p model.Paper, first string) (model.Paper, error) {
	if p.CiteKey == "" || p.Title == "" {
		return model.Paper{}, &paramError{msg: "export: 精简输入缺少可核对的 citeKey 或题名，请提供 --full 输出"}
	}
	st, err := d.OpenStore()
	if err != nil {
		return model.Paper{}, err
	}
	full, err := st.GetByCiteKey(p.CiteKey)
	if err != nil {
		return model.Paper{}, err
	}
	if full == nil || full.Title != p.Title || full.FirstAuthor() != first || full.Year != p.Year ||
		full.Abstract != p.Abstract || full.Venue != p.Venue ||
		(p.DOI != "" && model.NormalizeDOI(p.DOI) != full.DOI) ||
		(p.DocType != "" && p.DocType != full.DocType) ||
		(p.PublishedDOI != "" && model.NormalizeDOI(p.PublishedDOI) != model.NormalizeDOI(full.PublishedDOI)) ||
		(p.AbstractSource != "" && p.AbstractSource != full.AbstractSource) {
		return model.Paper{}, &paramError{msg: fmt.Sprintf("export: %s 与当前文献库不匹配，请提供原项目 --full 输出", p.CiteKey)}
	}
	return *full, nil
}
