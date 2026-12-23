// manuscript_cmd.go 实现 `litkit manuscript` 命令（FR-REF-08/09/11）。
//
// 解析手稿占位符 [@token]，产出投稿版 {base}_{ts}.md + .bib + .ris
// +（可选）.docx（需 Pandoc，缺失优雅降级）。
// --preview 产出校对版视图（自描述标记），不经过 CSL 引擎。
package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"litkit/internal/config"
	"litkit/internal/core"
	"litkit/internal/csl"
	"litkit/internal/lint"
	"litkit/internal/model"
)

// manuscriptOutput 默认输出（精简视图 + 产物清单，FR-IFACE-04）。
type manuscriptOutput struct {
	Clusters    []core.CitationCluster `json:"clusters,omitempty"`
	CitationMap map[string]string      `json:"citationMap"`
	Papers      []model.PaperSummary   `json:"papers"`
	Unresolved  []string               `json:"unresolved"`
	Files       map[string]string      `json:"files"`
}

// 产物目录权限（对齐仓库惯例 0750，gosec G301）。
const outDirPerm = 0o750

// lookPath 可注入，便于测试 Pandoc 缺失时的降级路径。
var lookPath = exec.LookPath

// newManuscriptCmd 构造 `litkit manuscript <draft.md>`。
func newManuscriptCmd(d *deps) *cobra.Command {
	cfg := d.cfg
	cmd := &cobra.Command{
		Use:   "manuscript <draft.md>",
		Short: "手稿流水线（草稿版 → 校对版/投稿版，解析 [@token] 占位符）",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireWorkDir(cfg); err != nil {
				return err
			}
			st, err := d.OpenStore()
			if err != nil {
				return err
			}
			f := d.fetcher
			styleFlag, _ := cmd.Flags().GetString("style")
			preview, _ := cmd.Flags().GetBool("preview")
			docx, _ := cmd.Flags().GetBool("docx")
			outDir, _ := cmd.Flags().GetString("output-dir")

			lang, style, err := projectStyle(cmd, cfg, styleFlag)
			if err != nil {
				return err
			}
			src, err := os.ReadFile(args[0]) // 保留 BOM 信息供逐字节还原
			if err != nil {
				return fmt.Errorf("manuscript: 读取手稿失败: %w", err)
			}

			allow, _ := cmd.Flags().GetBool("allow-no-abstract")
			strict, _ := cmd.Flags().GetBool("strict")
			keep, _ := cmd.Flags().GetBool("keep-references")
			showClusters, _ := cmd.Flags().GetBool("clusters")
			prefix, body, refs := lint.SplitManuscript(string(src))
			resolved, err := core.ResolveWithOptions(cmd.Context(), st, f, body, allow)
			if err != nil {
				return err
			}
			if strict && len(resolved.Unresolved) > 0 {
				if err := printJSON(manuscriptOutput{CitationMap: map[string]string{}, Papers: model.SummarizePapers(resolved.Papers), Unresolved: resolved.Unresolved, Files: map[string]string{}}); err != nil {
					return err
				}
				return &exitError{code: 1}
			}
			if refs != "" && len(resolved.Papers) > 0 && !keep {
				return &paramError{msg: "manuscript: 已存在参考文献节，移除该节后自动生成，或用 --keep-references 保留原列表并人工核对编号"}
			}
			res, err := formatDraft(resolved, style, prefix, refs, showClusters)
			if err != nil {
				return err
			}

			if outDir == "" {
				outDir = filepath.Join(cfg.WorkDir, "outputs")
			}
			if err := os.MkdirAll(outDir, outDirPerm); err != nil {
				return fmt.Errorf("manuscript: 创建输出目录失败: %w", err)
			}
			base := strings.TrimSuffix(filepath.Base(args[0]), filepath.Ext(args[0]))
			ts, release, err := reserveStamp(outDir, base, time.Now())
			if err != nil {
				return err
			}
			defer release()
			files, err := writeManuscriptArtifacts(outDir, base, ts, res, core.RefListHeading(lang), docx)
			if err != nil {
				return err
			}

			// --preview：额外产出 preview 版本 md，与正常 formatted.md 并存。
			// 正文用自描述标记（[@doi:{DOI} — 标题]），便于人工核查引用指向。
			if preview {
				pres := core.FormatPreview(resolved)
				if refs != "" {
					pres.Bibliography = nil
				}
				p, err := core.WritePreviewOutput(outDir, base, ts, pres, core.RefListHeading(lang))
				if err != nil {
					return err
				}
				files["formatted.preview.md"] = p
			}

			return printJSON(manuscriptOutput{
				CitationMap: res.CitationMap,
				Clusters:    res.Clusters,
				Papers:      model.SummarizePapers(res.Papers),
				Unresolved:  res.Unresolved,
				Files:       files,
			})
		},
	}
	cmd.Flags().String("type", "", "选择项目论文类型")
	cmd.Flags().String("lang", configuredLang(cfg), "写作语言模式 zh|en（默认 LITKIT_LANG）")
	cmd.Flags().StringP("style", "s", "", "引用样式：gb7714-2025|apa|ieee 或 .csl 路径（默认取项目 citation.style，再按语言）")
	cmd.Flags().Bool("allow-no-abstract", false, "允许反查无摘要的占位符入库并引用（默认列入 unresolved）")
	cmd.Flags().Bool("clusters", false, "按位置输出引用簇及正文 UTF-8 字节区间")
	cmd.Flags().Bool("keep-references", false, "已有文末参考文献时保留原列表，不自动追加，编号需人工核对")
	cmd.Flags().Bool("strict", false, "有未解析引用时退出 1，不写排版产物")
	cmd.Flags().Bool("preview", false, "生成校对版 md：内联自描述标记 [@doi:{DOI} — 标题]/[@标题]，用于核对引用指向，不经过 CSL")
	cmd.Flags().Bool("docx", false, "生成 Word（需 Pandoc）")
	cmd.Flags().StringP("output-dir", "o", "", "输出目录（默认 WORK_DIR/outputs）")
	return cmd
}

// reserveStamp 用同目录独占标记协调并发进程；重试时也避开已完成或残缺的整套产物。
func reserveStamp(dir, base string, now time.Time) (string, func(), error) {
	for ; ; now = now.Add(time.Millisecond) {
		stamp := core.ManuscriptStamp(now)
		prefix := filepath.Join(dir, base+"_"+stamp)
		lock := prefix + ".lock"
		if err := os.Mkdir(lock, outDirPerm); err != nil {
			if os.IsExist(err) {
				continue
			}
			return "", nil, err
		}
		release := func() { _ = os.Remove(lock) }
		used := false
		for _, ext := range []string{".md", ".bib", ".ris", ".restore.json", ".preview.md", ".docx"} {
			if _, err := os.Lstat(prefix + ext); err == nil {
				used = true
				break
			} else if !os.IsNotExist(err) {
				release()
				return "", nil, err
			}
		}
		if !used {
			return stamp, release, nil
		}
		release()
	}
}

// resolveStyle 由 --style / --lang 解析引用样式；无效值返回参数错误（退出码 2）。
func resolveStyle(cfg *config.Config, lang, styleFlag string) (*csl.Style, error) {
	s, err := core.ResolveStyle(lang, styleFlag, userStylesDir(cfg))
	if err != nil {
		return nil, &paramError{msg: err.Error()}
	}
	return s, nil
}

// writeManuscriptArtifacts 落盘 {base}_{ts}.md（正文+文末引用列表）/ .bib / .ris
// +（可选）{base}_{ts}.docx（需 Pandoc，缺失优雅降级）。
func writeManuscriptArtifacts(outDir, base, ts string, res *core.ManuscriptResult, heading string, docx bool) (map[string]string, error) {
	files, err := core.WriteManuscriptOutputs(outDir, base, ts, res, heading)
	if err != nil {
		return nil, err
	}

	if docx {
		docxPath := filepath.Join(outDir, base+"_"+ts+".docx")
		if _, err := lookPath("pandoc"); err != nil {
			// FR-REF-11：Pandoc 缺失仅 docx 不可用，其余产物正常
			fmt.Fprintf(os.Stderr, "litkit: 未找到 pandoc，跳过 docx 生成（formatted.md 已就绪）。\n")
			fmt.Fprintf(os.Stderr, "litkit: 如需 docx，请安装 pandoc 后重试：https://pandoc.org/installing.html\n")
		} else if err := core.PandocToDocx(files[core.ManuscriptFormatted], docxPath); err != nil {
			fmt.Fprintf(os.Stderr, "litkit: pandoc 转换失败，跳过 docx: %v\n", err)
		} else {
			files["formatted.docx"] = docxPath
		}
	}
	return files, nil
}

func formatDraft(resolved *core.ResolvedManuscript, style *csl.Style, prefix, refs string, showClusters bool) (*core.ManuscriptResult, error) {
	if prefix != "" {
		resolved.HadBOM = strings.HasPrefix(prefix, "\uFEFF")
		prefix = strings.TrimPrefix(prefix, "\uFEFF")
		for i := range resolved.Items {
			resolved.Items[i].Start += len(prefix)
			resolved.Items[i].End += len(prefix)
		}
	}
	resolved.Source = prefix + resolved.Source + refs
	res, err := core.FormatManuscript(resolved, style)
	if err != nil {
		return nil, err
	}

	if refs != "" {
		res.Bibliography = nil
	}
	if !showClusters {
		res.Clusters = nil
	}
	return res, nil
}
