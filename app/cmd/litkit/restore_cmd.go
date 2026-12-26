// restore_cmd.go 实现 `litkit restore`：用投稿版同批生成的映射文件还原草稿正文。
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"litkit/internal/core"
)

// newRestoreCmd 构造 `litkit restore <formatted.md>`。
func newRestoreCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "restore <formatted.md>",
		Short: "从投稿版还原草稿版（依赖同批生成的 .restore.json）",
		Long: `litkit restore —— 投稿版反向还原草稿版

投稿版（formatted.md）已把 [@citeKey] 渲染为 [1]/(Author, Year) 并追加文末参考文献，
正文本身不可逆。litkit manuscript 会在生成投稿版时同时写出
{base}_{时间戳}.restore.json，记录每个引用位置的原始占位符；本命令据其逐字节还原
草稿原文（仅移除本批自动追加的文献列表）。

映射文件按 SHA256 锚定投稿版：formatted.md 被改动过则拒绝还原，避免按失效偏移改错位置。
旧版本生成的投稿版没有映射文件，无法精确还原，请用草稿重新生成投稿版。`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			mapFlag, _ := cmd.Flags().GetString("map")
			outFlag, _ := cmd.Flags().GetString("output")

			formattedPath := args[0]
			formatted, err := os.ReadFile(formattedPath)
			if err != nil {
				return fmt.Errorf("restore: 读取投稿版失败: %w", err)
			}
			mapPath := mapFlag
			if mapPath == "" {
				mapPath = defaultRestoreMapPath(formattedPath)
			}
			mapData, err := os.ReadFile(mapPath)
			if err != nil {
				return fmt.Errorf("restore: 读取映射文件 %s 失败（旧版本投稿版无映射，需用草稿重新生成）: %w", mapPath, err)
			}
			var m core.RestoreMap
			if err := json.Unmarshal(mapData, &m); err != nil {
				return fmt.Errorf("restore: 解析映射文件 %s: %w", mapPath, err)
			}

			draft, err := core.RestoreDraft(formatted, &m)
			if err != nil {
				return err
			}

			outPath := outFlag
			if outPath == "" {
				outPath = defaultDraftPath(formattedPath)
			}
			if dir := filepath.Dir(outPath); dir != "" {
				if err := os.MkdirAll(dir, outDirPerm); err != nil {
					return fmt.Errorf("restore: 创建输出目录: %w", err)
				}
			}
			if err := writeNewFile(outPath, draft, initFilePerm); err != nil {
				if os.IsExist(err) {
					return fmt.Errorf("restore: 输出文件已存在：%s（用 -o 指定其他路径）", outPath)
				}
				return fmt.Errorf("restore: 写入草稿: %w", err)
			}
			return printJSON(struct {
				Draft     string `json:"draft"`
				Map       string `json:"map"`
				Citations int    `json:"citations"`
			}{Draft: outPath, Map: mapPath, Citations: len(m.Spans)})
		},
	}
	cmd.Flags().String("map", "", "还原映射路径（默认与投稿版同名 .restore.json）")
	cmd.Flags().StringP("output", "o", "", "草稿输出路径（默认 <输入名>.draft.md）")
	return cmd
}

// defaultRestoreMapPath 由投稿版路径推导映射路径：x.md → x.restore.json。
func defaultRestoreMapPath(p string) string {
	if strings.EqualFold(filepath.Ext(p), ".md") {
		return strings.TrimSuffix(p, filepath.Ext(p)) + ".restore.json"
	}
	return p + ".restore.json"
}

// defaultDraftPath 由投稿版路径推导草稿路径：x.md → x.draft.md。
func defaultDraftPath(p string) string {
	if strings.EqualFold(filepath.Ext(p), ".md") {
		return strings.TrimSuffix(p, filepath.Ext(p)) + ".draft.md"
	}
	return p + ".draft.md"
}
