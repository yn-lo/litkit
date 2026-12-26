// fix.go 实现 `litkit fix` 子命令：自动修正可修的格式违规（原地覆盖）。
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"litkit/internal/config"
	"litkit/internal/lint"
)

// newFixCmd 构造 `litkit fix <file.md> [file2.md ...]`。
func newFixCmd(cfg *config.Config) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "fix <file.md> [file2.md ...]",
		Short: "自动修正可修的格式违规（原地覆盖）",
		Long: `litkit fix —— 自动修正

对 Markdown 文稿应用可自动修正的规则（字符级确定性替换）：
全半角标点（R3.1）、直引号（R3.2）、P 值格式（R2.1）、加粗标记（R1.4）、
标题冒号（R7.1）、标题末尾标点（R1.2）、引用位置（R6.1）、数字范围（R3.3）。
语义/结构类规则不可自动修，需人工处理（litkit verify 会提示）。

文件原地覆盖；修复后建议再跑 litkit verify 验证。`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			args = expandPathPatterns(args)
			dry, _ := cmd.Flags().GetBool("dry-run")
			backup, _ := cmd.Flags().GetBool("backup")
			lang, _ := cmd.Flags().GetString("lang")
			paperType, _ := cmd.Flags().GetString("type")
			ruleFlag, _ := cmd.Flags().GetString("rule")
			skipFlag, _ := cmd.Flags().GetString("skip")
			if lang != "" && lang != lint.LangZH && lang != lint.LangEN {
				return &paramError{msg: fmt.Sprintf("fix: 无效 lang %q（可选 zh|en）", lang)}
			}
			if paperType != "" && !lint.IsValidPaperType(paperType) {
				return &paramError{msg: fmt.Sprintf("fix: 无效 type %q（可选 %s）", paperType, lint.PaperTypesLabel())}
			}
			if err := validateRuleIDs(ruleFlag); err != nil {
				return &paramError{msg: "fix: " + err.Error()}
			}
			if err := validateRuleIDs(skipFlag); err != nil {
				return &paramError{msg: "fix: " + err.Error()}
			}
			if err := validateFixRuleIDs(ruleFlag); err != nil {
				return &paramError{msg: "fix: " + err.Error()}
			}
			// 与 verify 使用同一语言/类型规范；未显式指定时采用配置语言并推断类型。
			spec, err := loadVerifySpec(cfg.WorkDir, paperType, lang)
			if err != nil {
				return err
			}
			// spec 级 skip_rules 与 verify 保持一致：永久跳过，等效每次携带 --skip
			skip := append(splitCSV(skipFlag), spec.DisabledRules()...)
			rules := filterFixRules(lint.FixableRules(), splitCSV(ruleFlag), skip, spec)
			files := map[string]lint.FixReport{}
			for _, p := range args {
				data, err := os.ReadFile(p)
				if err != nil {
					return fmt.Errorf("fix: 读取 %s 失败: %w", p, err)
				}
				content := strings.ReplaceAll(string(data), "\r\n", "\n")
				fixed, rep := lint.ApplyFixes(content, spec, rules)
				if rep.Total() == 0 && len(rep.Review) == 0 {
					continue
				}
				if dry {
					before := strings.Split(content, "\n")
					for i, after := range strings.Split(fixed, "\n") {
						if before[i] != after {
							rep.Changes = append(rep.Changes, lint.LineChange{Line: i + 1, Before: before[i], After: after})
						}
					}
				}
				files[p] = rep
				if dry || rep.Total() == 0 {
					continue
				}
				if err := writeRevision(p, data, fixed, backup); err != nil {
					return err
				}
			}
			return printJSON(map[string]any{
				"spec": specOrigin(cfg.WorkDir, spec), "lang": spec.Lang, "paperType": spec.PaperType,
				"files": files, "dryRun": dry,
			})
		},
	}
	cmd.Flags().Bool("dry-run", false, "预览修正统计、行号和修改前后内容，不写入")
	cmd.Flags().Bool("backup", false, "写回前备份到同名 .bak 文件，不覆盖已有备份")
	cmd.Flags().String("lang", configuredLang(cfg), "写作语言 zh|en（默认 LITKIT_LANG；未配置时自动检测）")
	cmd.Flags().String("type", "", fmt.Sprintf("论文类型 %s（空=从已有 spec 自动检测）", lint.PaperTypesLabel()))
	cmd.Flags().String("rule", "", "仅修正指定规则（逗号分隔，如 R3.1,R3.2）")
	cmd.Flags().String("skip", "", "跳过指定规则（逗号分隔）")
	return cmd
}

func writeRevision(p string, data []byte, fixed string, backup bool) error {
	fixed, err := restoreLineEndings(string(data), fixed)
	if err != nil {
		return fmt.Errorf("fix: %s: %w", p, err)
	}
	var perm os.FileMode = initFilePerm
	if info, err := os.Stat(p); err == nil {
		perm = info.Mode()
	}
	if backup {
		if err := writeNewFile(p+".bak", data, perm); err != nil {
			return fmt.Errorf("fix: 备份 %s 失败，原稿未改动: %w", p, err)
		}
	}
	if err := writeFileAtomic(p, []byte(fixed), perm); err != nil {
		return fmt.Errorf("fix: 写入 %s 失败: %w", p, err)
	}
	return nil
}

// writeFileAtomic 先写同目录临时文件再重命名替换：中断或磁盘满时原稿保持完整。
func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".litkit-fix-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

// validateFixRuleIDs 拒绝已注册但不可自动修 rule，避免 fix 静默跳过人工规则。
func validateFixRuleIDs(ruleFlag string) error {
	fixable := map[string]bool{}
	for _, r := range lint.FixableRules() {
		fixable[r.ID] = true
	}
	for _, id := range splitCSV(ruleFlag) {
		if !fixable[id] {
			return fmt.Errorf("规则 %q 不可自动修正（可用规则见 `litkit rules`）", id)
		}
	}
	return nil
}

// filterFixRules 按 --rule/--skip 与 spec 的 lang/type 过滤可修规则。
//
// 与 verify 共用 lint.Rule.AppliesTo 口径：zh 专属规则（如 R3.1/R3.2/R3.3）不得在 en 文稿上执行，
// 否则英文数字范围会被改成全角波浪线等中文排版形式。
func filterFixRules(rules []lint.Rule, only, skip []string, spec *lint.ManuscriptSpec) []lint.Rule {
	out := make([]lint.Rule, 0, len(rules))
	for _, r := range rules {
		if spec != nil && !r.AppliesTo(spec.Lang, spec.PaperType) {
			continue
		}
		if len(only) > 0 && !containsStr(only, r.ID) {
			continue
		}
		if containsStr(skip, r.ID) {
			continue
		}
		out = append(out, r)
	}
	return out
}

// containsStr 判断切片是否含目标字符串。
func containsStr(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func writeNewFile(path string, data []byte, perm os.FileMode) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm.Perm())
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		_ = os.Remove(path)
	}
	return err
}

// 字符级修复不得增删行。混合行尾逐行还原，避免顺带改写受保护内容。
func restoreLineEndings(original, fixed string) (string, error) {
	before, after := strings.Split(original, "\n"), strings.Split(fixed, "\n")
	if len(before) != len(after) {
		return "", fmt.Errorf("修复改变了行数，已保留原稿")
	}
	for i := 0; i < len(before)-1; i++ {
		if strings.HasSuffix(before[i], "\r") {
			after[i] += "\r"
		}
	}
	return strings.Join(after, "\n"), nil
}
