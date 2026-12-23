package lint

import (
	"embed"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

//go:embed templates/verifier_models.json
//go:embed templates/root-AGENTS.md
//go:embed templates/skills/litkit/SKILL.md
//go:embed templates/skills/litkit/references/literature-search.md
//go:embed templates/skills/litkit/references/manuscript-writing.md
//go:embed templates/skills/academic-style/SKILL.md
//go:embed templates/skills/manuscript-format/SKILL.md
//go:embed templates/skills/citation-audit/SKILL.md
//go:embed templates/skills/manuscript-format/references/empirical.md
//go:embed templates/skills/manuscript-format/references/qualitative.md
//go:embed templates/skills/manuscript-format/references/figures-tables.md
//go:embed templates/skills/manuscript-format/references/review.md
//go:embed templates/skills/manuscript-format/references/book.md
//go:embed templates/skills/observational-study/SKILL.md
//go:embed templates/skills/observational-study/references/protocol.md
//go:embed templates/skills/observational-study/references/icf.md
//go:embed templates/skills/observational-study/references/study-facts.yaml
//go:embed templates/empirical-zh/manuscript-spec.yaml
//go:embed templates/qualitative-zh/manuscript-spec.yaml
//go:embed templates/review-zh/manuscript-spec.yaml
//go:embed templates/empirical-en/manuscript-spec.yaml
//go:embed templates/qualitative-en/manuscript-spec.yaml
//go:embed templates/review-en/manuscript-spec.yaml
//go:embed templates/book-zh/manuscript-spec.yaml
//go:embed templates/proposal-zh/manuscript-spec.yaml
var templatesFS embed.FS

// LitkitDir 宿主工作目录的约束目录名。
// 独立于 litkit 自身开发约束 .harness/；统一 litkit 在宿主目录的命名空间。
const LitkitDir = ".litkit"

// SkillsSubDir Agent Skills 存放目录（Agent Skills 开放标准仓库级位置，Codex/Claude/Cursor 等
// 30+ 工具从仓库到根自动扫描 .agents/skills 发现技能）。
const SkillsSubDir = ".agents/skills"

// 文件权限常量（mnd：避免魔法值）。
const (
	harnessDirPerm  = 0o750
	harnessFilePerm = 0o600
)

// tmplFile 一条 embed 模板到宿主目录的映射（rel=部署相对路径，tmpl=embed 源路径）。
type tmplFile struct{ rel, tmpl string }

// sharedFiles 项目级共享文件（复制到 .litkit/ 根目录）。
var sharedFiles = []tmplFile{
	{"verifier_models.json", "templates/verifier_models.json"},
}

// skillFiles Agent Skills 文件（复制到 .agents/skills/ 目录，供宿主 AI 工具自动发现）。
var skillFiles = []tmplFile{
	{"litkit/SKILL.md", "templates/skills/litkit/SKILL.md"},
	{"litkit/references/literature-search.md", "templates/skills/litkit/references/literature-search.md"},
	{"litkit/references/manuscript-writing.md", "templates/skills/litkit/references/manuscript-writing.md"},
	{"academic-style/SKILL.md", "templates/skills/academic-style/SKILL.md"},
	{"citation-audit/SKILL.md", "templates/skills/citation-audit/SKILL.md"},
	{"manuscript-format/SKILL.md", "templates/skills/manuscript-format/SKILL.md"},
	{"manuscript-format/references/empirical.md", "templates/skills/manuscript-format/references/empirical.md"},
	{"manuscript-format/references/qualitative.md", "templates/skills/manuscript-format/references/qualitative.md"},
	{"manuscript-format/references/figures-tables.md", "templates/skills/manuscript-format/references/figures-tables.md"},
	{"manuscript-format/references/review.md", "templates/skills/manuscript-format/references/review.md"},
	{"manuscript-format/references/book.md", "templates/skills/manuscript-format/references/book.md"},
	{"observational-study/SKILL.md", "templates/skills/observational-study/SKILL.md"},
	{"observational-study/references/protocol.md", "templates/skills/observational-study/references/protocol.md"},
	{"observational-study/references/icf.md", "templates/skills/observational-study/references/icf.md"},
	{"observational-study/references/study-facts.yaml", "templates/skills/observational-study/references/study-facts.yaml"},
}

// SpecPath 返回 .litkit/<type-lang>/manuscript-spec.yaml 的绝对路径。
func SpecPath(dir, paperType, lang string) string {
	return filepath.Join(dir, LitkitDir, TypeLangDir(paperType, lang), "manuscript-spec.yaml")
}

// TypeSpecPath 返回 .litkit/<type-lang>/manuscript-spec.yaml 的绝对路径。
// 与 SpecPath 等价，用 typeDir 而非 paperType+lang。
func TypeSpecPath(dir, typeDir string) string {
	return filepath.Join(dir, LitkitDir, typeDir, "manuscript-spec.yaml")
}

// PapersDirPath 返回 .litkit/<type-lang>/ 的绝对路径。
func PapersDirPath(dir, paperType, lang string) string {
	return filepath.Join(dir, LitkitDir, TypeLangDir(paperType, lang))
}

// SetSpecField 仅调整顶层期刊或子类型，保留其余模板注释和用户字段。
func SetSpecField(path, field, value string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("lint: read spec %s: %w", path, err)
	}
	lines := strings.Split(string(data), "\n")
	val := field + ": " + strconv.Quote(value)
	replaced := false
	for i, ln := range lines {
		if strings.HasPrefix(ln, field+":") {
			lines[i] = val
			replaced = true
			break
		}
	}
	if !replaced {
		lines = append(lines, val)
	}
	out := strings.Join(lines, "\n")
	if !strings.HasSuffix(out, "\n") {
		out += "\n"
	}
	if _, err := decodeSpec([]byte(out)); err != nil {
		return err
	}
	if err := os.WriteFile(path, []byte(out), harnessFilePerm); err != nil {
		return fmt.Errorf("lint: write spec %s: %w", path, err)
	}
	return nil
}

// WriteSpec 序列化 spec 写回 yaml（会丢弃模板注释，仅用于测试/无注释场景）。
func WriteSpec(path string, spec *ManuscriptSpec) error {
	out := *spec
	// 空列表显式停用预设，省略空字段后仍需保留这一语义。
	if out.BoastWords != nil && len(out.BoastWords) == 0 {
		out.BoastPreset = ""
	}
	data, err := yaml.Marshal(out)
	if err != nil {
		return fmt.Errorf("lint: marshal spec: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), harnessDirPerm); err != nil {
		return fmt.Errorf("lint: mkdir %s: %w", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, data, harnessFilePerm); err != nil {
		return fmt.Errorf("lint: write spec %s: %w", path, err)
	}
	return nil
}

func fileExists(p string) bool {
	info, err := os.Stat(p)
	return err == nil && !info.IsDir()
}

// writeTemplates 将一组 embed 模板写入 dir/base 下，已存在且未 force 时跳过。
// 返回创建的相对路径（base/rel）。
func writeTemplates(dir, base string, files []tmplFile, force bool) ([]string, error) {
	created := []string{}
	for _, f := range files {
		data, err := templatesFS.ReadFile(f.tmpl)
		if err != nil {
			return created, fmt.Errorf("lint: embed %s: %w", f.tmpl, err)
		}
		path := filepath.Join(dir, base, f.rel)
		if err := os.MkdirAll(filepath.Dir(path), harnessDirPerm); err != nil {
			return created, fmt.Errorf("lint: mkdir %s: %w", filepath.Dir(path), err)
		}
		if fileExists(path) && !force {
			continue
		}
		if err := os.WriteFile(path, data, harnessFilePerm); err != nil {
			return created, fmt.Errorf("lint: write %s: %w", path, err)
		}
		created = append(created, filepath.Join(base, filepath.ToSlash(f.rel)))
	}
	return created, nil
}

// InitProjectInfra 生成项目基础设施（.litkit/ 下的共享文件，如 verifier_models.json）。
// 已存在时永不覆盖：该文件可能含用户 API key，force 也不得清空。
func InitProjectInfra(dir string) ([]string, error) {
	return writeTemplates(dir, LitkitDir, sharedFiles, false)
}

// InitPaperType 生成论文类型目录（.litkit/<type-lang>/），复制对应模板 yaml。
// 已存在且未 force 时跳过。返回创建的相对路径。
func InitPaperType(dir, paperType, lang string, force bool) ([]string, error) {
	created := []string{}
	typeDir := TypeLangDir(paperType, lang)
	tmpl := path.Join("templates", typeDir, "manuscript-spec.yaml")

	data, err := templatesFS.ReadFile(tmpl)
	if err != nil {
		return created, fmt.Errorf("lint: embed %s: %w", tmpl, err)
	}
	path := filepath.Join(dir, LitkitDir, typeDir, "manuscript-spec.yaml")
	if err := os.MkdirAll(filepath.Dir(path), harnessDirPerm); err != nil {
		return created, fmt.Errorf("lint: mkdir %s: %w", filepath.Dir(path), err)
	}
	if !fileExists(path) || force {
		if err := os.WriteFile(path, data, harnessFilePerm); err != nil {
			return created, fmt.Errorf("lint: write %s: %w", path, err)
		}
		created = append(created, filepath.Join(LitkitDir, typeDir, "manuscript-spec.yaml"))
	}
	return created, nil
}

// ListPaperTypes 扫描 .litkit/ 下的论文类型目录（如 ["empirical-zh", "review-zh"]）。
func ListPaperTypes(dir string) ([]string, error) {
	litkitDir := filepath.Join(dir, LitkitDir)
	entries, err := os.ReadDir(litkitDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var types []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		// 仅识别包含 manuscript-spec.yaml 的目录
		specPath := filepath.Join(litkitDir, e.Name(), "manuscript-spec.yaml")
		if fileExists(specPath) {
			types = append(types, e.Name())
		}
	}
	sort.Strings(types)
	return types, nil
}

// LoadDefaultSpec 从 embed 模板加载指定类型的默认规范。
// 模板文件不存在时返回 error（编译时即应确保存在）。
func LoadDefaultSpec(paperType, lang string) (*ManuscriptSpec, error) {
	typeDir := TypeLangDir(paperType, lang)
	tmpl := path.Join("templates", typeDir, "manuscript-spec.yaml")

	data, err := templatesFS.ReadFile(tmpl)
	if err != nil {
		return nil, fmt.Errorf("未提供 %s/%s 模板（book 和 proposal 目前仅支持 zh）", paperType, lang)
	}
	spec, err := decodeSpec(data)
	if err != nil {
		return nil, fmt.Errorf("lint: 解析默认模板 %s: %w", tmpl, err)
	}
	if spec.PaperType != paperType || spec.Lang != lang {
		return nil, fmt.Errorf("lint: 默认模板 %s 类型/语言与路径不一致", tmpl)
	}
	return spec, nil
}

// RootAgentsContent 返回 embed 模板中的根 AGENTS.md 内容。
func RootAgentsContent() (string, error) {
	data, err := templatesFS.ReadFile("templates/root-AGENTS.md")
	if err != nil {
		return "", fmt.Errorf("lint: embed root-AGENTS.md: %w", err)
	}
	return string(data), nil
}

// InitSkills 生成 Agent Skills 文件（.agents/skills/ 目录，仓库级标准位置，AI 工具自动扫描发现）。
func InitSkills(dir string, force bool) ([]string, error) {
	return writeTemplates(dir, SkillsSubDir, skillFiles, force)
}

// InitStudyFacts 仅首次创建，研究事实始终归用户维护。
func InitStudyFacts(dir string) ([]string, error) {
	return writeTemplates(dir, LitkitDir, []tmplFile{{"study-facts.yaml", "templates/skills/observational-study/references/study-facts.yaml"}}, false)
}
