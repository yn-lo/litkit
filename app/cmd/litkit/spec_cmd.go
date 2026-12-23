package main

import (
	"fmt"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"

	"litkit/internal/config"
	"litkit/internal/csl"
	"litkit/internal/lint"
)

func newSpecCmd(cfg *config.Config) *cobra.Command {
	cmd := &cobra.Command{Use: "spec", Short: "查看、校验和比较项目规范"}
	cmd.PersistentFlags().String("type", "", "论文类型，多份规范时指定")
	cmd.PersistentFlags().String("lang", configuredLang(cfg), "写作语言 zh|en")
	cmd.AddCommand(newSpecShowCmd(cfg), newSpecValidateCmd(cfg), newSpecDiffCmd(cfg))
	return cmd
}

func newSpecShowCmd(cfg *config.Config) *cobra.Command {
	return &cobra.Command{Use: "show", Short: "查看生效的项目规范", Args: cobra.NoArgs, RunE: specAction(cfg)}
}
func newSpecValidateCmd(cfg *config.Config) *cobra.Command {
	return &cobra.Command{Use: "validate", Short: "校验项目配置、目录和引用样式", Args: cobra.NoArgs, RunE: specAction(cfg)}
}
func newSpecDiffCmd(cfg *config.Config) *cobra.Command {
	return &cobra.Command{Use: "diff", Short: "比较项目规范与当前内置模板的字段差异", Args: cobra.NoArgs, RunE: specAction(cfg)}
}

func specAction(cfg *config.Config) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, _ []string) error {
		if err := requireWorkDir(cfg); err != nil {
			return err
		}
		typ, _ := cmd.Flags().GetString("type")
		lang, _ := cmd.Flags().GetString("lang")
		typ, lang, err := selectSpec(cfg.WorkDir, typ, lang)
		if err != nil {
			return err
		}
		path := lint.SpecPath(cfg.WorkDir, typ, lang)
		if !fileExists(path) {
			return &paramError{msg: "找不到匹配的项目规范，请核对 --type/--lang 或先运行 litkit init"}
		}
		s, err := loadVerifySpec(cfg.WorkDir, typ, lang)
		if err != nil {
			return &paramError{msg: err.Error()}
		}
		out := map[string]any{"path": path, "specVersion": s.Version, "valid": true}
		if s.Version < lint.SpecVersion {
			out["upgrade"] = "旧版规范，运行 litkit spec diff 查看差异，合并后再更新 spec_version"
		}
		if cmd.Name() == "validate" {
			return printJSON(out)
		}
		current, err := effectiveSpec(*s)
		if err != nil {
			return err
		}
		if cmd.Name() == "show" {
			out["spec"] = current
			return printJSON(out)
		}
		base, err := lint.LoadDefaultSpec(typ, lang)
		if err != nil {
			return err
		}
		preset, err := effectiveSpec(*base)
		if err != nil {
			return err
		}
		changes := map[string]any{}
		diffSpec("", preset, current, changes)
		out["changes"] = changes
		return printJSON(out)
	}
}

// 复用 YAML 标签，使输出字段与用户可编辑的配置一致。
func effectiveSpec(s lint.ManuscriptSpec) (map[string]any, error) {
	s.PDecimals = s.PValueDecimals()
	s.RepeatMinLen = s.RepeatLen()
	s.Citation.MaxAgeYears = s.Citation.MaxAge()
	s.Citation.WarnAgeYears = s.Citation.WarnAge()
	s.Citation.SelfCitationMaxRatio = s.Citation.SelfCiteRatio()
	s.Citation.RunLimit = s.Citation.CiteRunLimit()
	if s.CitationMode == "" {
		s.CitationMode = lint.CitationModeInline
	}
	if s.Citation.Style == "" {
		s.Citation.Style, _ = csl.DefaultName(s.Lang)
	}
	numbered := s.Heading.NumberingRequired()
	s.Heading.RequireNumbering = &numbered
	data, err := yaml.Marshal(s)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err = yaml.Unmarshal(data, &m); err != nil {
		return nil, err
	}
	if s.BoastWords != nil && len(s.BoastWords) == 0 {
		m["boast_words"] = s.BoastWords
	}
	return m, nil
}

func diffSpec(prefix string, base, cur, changes map[string]any) {
	for k, b := range base {
		v, ok := cur[k]
		if ok && reflect.DeepEqual(v, b) {
			continue
		}
		bm, bok := b.(map[string]any)
		vm, vok := v.(map[string]any)
		if bok && vok {
			diffSpec(prefix+k+".", bm, vm, changes)
			continue
		}
		changes[prefix+k] = map[string]any{"default": b, "project": v}
	}
	for k, v := range cur {
		if _, ok := base[k]; !ok {
			changes[prefix+k] = map[string]any{"project": v}
		}
	}
}

func specStyleRef(dir, ref string) string {
	ref = strings.TrimSpace(ref)
	if !filepath.IsAbs(ref) && (strings.HasSuffix(strings.ToLower(ref), ".csl") || strings.ContainsAny(ref, `/\`)) {
		return filepath.Join(dir, ref)
	}
	return ref
}

// 命令行样式优先；无项目配置时，文本导出沿用 APA，手稿按语言选择。
func projectStyle(cmd *cobra.Command, cfg *config.Config, ref string) (string, *csl.Style, error) {
	typ, _ := cmd.Flags().GetString("type")
	lang, _ := cmd.Flags().GetString("lang")
	if ref == "" || typ != "" {
		t, l, err := selectSpec(cfg.WorkDir, typ, lang)
		if err != nil {
			return "", nil, err
		}
		if l != "" {
			lang = l
		}
		if ref == "" && fileExists(lint.SpecPath(cfg.WorkDir, t, l)) {
			s, err := loadVerifySpec(cfg.WorkDir, t, l)
			if err != nil {
				return "", nil, err
			}
			ref = specStyleRef(cfg.WorkDir, s.Citation.Style)
		}
	}
	if lang == "" {
		lang = defaultLang(cfg)
		if cmd.Name() == "export" {
			lang = lint.LangEN
		}
	}
	if lang != lint.LangEN && lang != lint.LangZH {
		return "", nil, &paramError{msg: fmt.Sprintf("无效语言 %q", lang)}
	}
	style, err := resolveStyle(cfg, lang, ref)
	return lang, style, err
}
