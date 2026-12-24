package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"litkit/internal/config"
	"litkit/internal/core"
	"litkit/internal/lint"
)

func TestComputeSince_sincePriority(t *testing.T) {
	if got := computeSince(2020, 3); got != 2020 {
		t.Fatalf("--since 应优先，got %d", got)
	}
}

func TestComputeSince_years(t *testing.T) {
	want := time.Now().Year() - 3 + 1
	if got := computeSince(0, 3); got != want {
		t.Fatalf("years=3 应得 %d，got %d", want, got)
	}
}

func TestComputeSince_bothZero(t *testing.T) {
	if got := computeSince(0, 0); got != 0 {
		t.Fatalf("应返回 0（不过滤），got %d", got)
	}
}

func TestRequireWorkDir(t *testing.T) {
	if err := requireWorkDir(&config.Config{}); err == nil {
		t.Error("WorkDir 为空应拒绝（errNoWorkDir）")
	}
	if err := requireWorkDir(&config.Config{WorkDir: "e:\\Codes\\litkit\\workspace"}); err != nil {
		t.Errorf("WorkDir 非空应通过，got %v", err)
	}
}

func TestInitCmd_defaultsToCwd(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	cmd := newInitCmd(&config.Config{Lang: lint.LangZH})
	cmd.SetArgs([]string{"--type", "empirical", "--lang", "zh"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("未显式设置工作目录时应默认当前目录：%v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".env")); err != nil {
		t.Errorf("应在当前目录生成 .env：%v", err)
	}
}

func TestInitWorkdir_createsFiles(t *testing.T) {
	dir := t.TempDir()
	if err := initWorkdir(dir, false, lint.PaperTypeEmpirical, lint.LangZH, "", initOptions{}); err != nil {
		t.Fatalf("initWorkdir: %v", err)
	}
	// .env / .litkit/AGENTS.md / .litkit/litkit.db
	for _, name := range []string{".env", ".litkit/AGENTS.md", ".litkit/litkit.db"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("应生成 %s：%v", name, err)
		}
	}
	// .litkit/ 目录共享文件 + 类型文件
	for _, rel := range []string{
		".litkit/verifier_models.json",
		".litkit/empirical-zh/manuscript-spec.yaml",
	} {
		if _, err := os.Stat(filepath.Join(dir, rel)); err != nil {
			t.Errorf("应生成 %s：%v", rel, err)
		}
	}
	if _, err := core.LoadVerifierModels(filepath.Join(dir, ".litkit", "verifier_models.json")); err != nil {
		t.Fatalf("生成的 verifier_models.json 应可加载: %v", err)
	}
	// .agents/skills/ Agent Skills（仓库级标准位置）
	skillPath := filepath.Join(dir, ".agents", "skills", "litkit", "SKILL.md")
	if _, err := os.Stat(skillPath); err != nil {
		t.Errorf("应生成 .agents/skills/litkit/SKILL.md：%v", err)
	}
	skillData, err := os.ReadFile(skillPath)
	if err != nil {
		t.Fatalf("read SKILL.md: %v", err)
	}
	skillContent := string(skillData)
	for _, want := range []string{"name: litkit", "litkit search", "litkit verify", "--check"} {
		if !strings.Contains(skillContent, want) {
			t.Errorf("SKILL.md 应含 %q", want)
		}
	}
	// 参考文献文件
	for _, rel := range []string{
		".agents/skills/litkit/references/literature-search.md",
		".agents/skills/litkit/references/manuscript-writing.md",
		".agents/skills/academic-style/SKILL.md",
		".agents/skills/citation-audit/SKILL.md",
		".agents/skills/manuscript-format/SKILL.md",
		".agents/skills/manuscript-format/references/empirical.md",
		".agents/skills/manuscript-format/references/qualitative.md",
		".agents/skills/manuscript-format/references/figures-tables.md",
		".agents/skills/observational-study/SKILL.md",
		".agents/skills/observational-study/references/protocol.md",
		".agents/skills/observational-study/references/icf.md",
		".agents/skills/observational-study/references/study-facts.yaml",
	} {
		if _, err := os.Stat(filepath.Join(dir, rel)); err != nil {
			t.Errorf("应生成 %s：%v", rel, err)
		}
	}
	obsSkill := filepath.Join(dir, ".agents", "skills", "observational-study", "SKILL.md")
	if data, err := os.ReadFile(obsSkill); err != nil {
		t.Errorf("read observational-study SKILL.md: %v", err)
	} else if !strings.Contains(string(data), "study-facts.yaml") {
		t.Error("observational-study SKILL.md 应指向 study-facts.yaml")
	}
	// AGENTS.md 应含检索命令 + 论文类型清单
	data, err := os.ReadFile(filepath.Join(dir, ".litkit", "AGENTS.md"))
	if err != nil {
		t.Fatalf("read AGENTS.md: %v", err)
	}
	got := string(data)
	for _, want := range []string{"文件索引", ".agents/skills", "citation-audit", "litkit search", "--mode", "litkit verify", "--check", "ls .litkit/", "abstract.draft", "abstract.final", "proposal", "qualitative", "citation_mode", "默认草稿", ".preview.md"} {
		if !strings.Contains(got, want) {
			t.Errorf("AGENTS.md 应含 %q", want)
		}
	}

	// 根 AGENTS.md：AI 工具自动加载，须含受管区块与必读指路
	rootAgents, err := os.ReadFile(filepath.Join(dir, "AGENTS.md"))
	if err != nil {
		t.Fatalf("应生成根 AGENTS.md：%v", err)
	}
	for _, want := range []string{rootAGENTSBegin, rootAGENTSEnd, "动笔前必读", "manuscript-spec.yaml", "默认草稿版", "不编造文献", "十条写作规定", "endnote"} {
		if !strings.Contains(string(rootAgents), want) {
			t.Errorf("根 AGENTS.md 应含 %q", want)
		}
	}
}

// 已有根 AGENTS.md 时只追加受管区块，重复 init 不产生重复区块。
func TestInitRootAGENTS_preservesUserContentAndIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	custom := "# 我的规则\n\n自定义内容，不得被覆盖。\n"
	if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte(custom), 0o600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := initWorkdir(dir, false, lint.PaperTypeEmpirical, lint.LangZH, "", initOptions{}); err != nil {
			t.Fatalf("initWorkdir: %v", err)
		}
	}
	data, err := os.ReadFile(filepath.Join(dir, "AGENTS.md"))
	if err != nil {
		t.Fatal(err)
	}
	got := string(data)
	if !strings.Contains(got, "自定义内容，不得被覆盖。") {
		t.Error("用户原有内容被覆盖")
	}
	if n := strings.Count(got, rootAGENTSBegin); n != 1 {
		t.Errorf("受管区块应恰好 1 个，got %d", n)
	}
}

// force 刷新受管区块，不影响区块外的用户内容。
func TestInitRootAGENTS_forceRefreshesBlock(t *testing.T) {
	dir := t.TempDir()
	stale := "# 用户内容\n\n" + rootAGENTSBegin + "\n旧内容\n" + rootAGENTSEnd + "\n"
	if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte(stale), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := initWorkdir(dir, true, lint.PaperTypeEmpirical, lint.LangZH, "", initOptions{}); err != nil {
		t.Fatalf("initWorkdir: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "AGENTS.md"))
	if err != nil {
		t.Fatal(err)
	}
	got := string(data)
	if strings.Contains(got, "旧内容") {
		t.Error("force 应刷新受管区块")
	}
	if !strings.Contains(got, "# 用户内容") || !strings.Contains(got, "默认草稿版") {
		t.Errorf("force 后应保留区块外内容并写入新区块，got:\n%s", got)
	}
}

func TestInitWorkdir_createsMissingDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "papers", "new-project")
	if err := initWorkdir(dir, false, lint.PaperTypeEmpirical, lint.LangZH, "", initOptions{}); err != nil {
		t.Fatalf("initWorkdir: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".env")); err != nil {
		t.Errorf("应在新目录生成 .env：%v", err)
	}
}

// TestInitWorkdir_appendsWorkDirToExistingEnv 项目已有 .env（其他工具）时，
// 只补 LITKIT_WORK_DIR，不覆盖原内容，且重复 init 不重复追加。
func TestInitWorkdir_appendsWorkDirToExistingEnv(t *testing.T) {
	dir := t.TempDir()
	envPath := filepath.Join(dir, ".env")
	if err := os.WriteFile(envPath, []byte("DATABASE_URL=sqlite://local"), 0o600); err != nil {
		t.Fatalf("write .env: %v", err)
	}
	if err := initWorkdir(dir, false, lint.PaperTypeEmpirical, lint.LangZH, "", initOptions{}); err != nil {
		t.Fatalf("initWorkdir: %v", err)
	}
	data, err := os.ReadFile(envPath)
	if err != nil {
		t.Fatalf("read .env: %v", err)
	}
	got := string(data)
	if !strings.Contains(got, "DATABASE_URL=sqlite://local") {
		t.Errorf("不应覆盖已有配置：%s", got)
	}
	if !strings.Contains(got, "\nLITKIT_WORK_DIR=.\n") {
		t.Errorf("应追加 LITKIT_WORK_DIR：%q", got)
	}
	// 幂等：再次 init 不应重复追加
	if err := initWorkdir(dir, false, lint.PaperTypeEmpirical, lint.LangZH, "", initOptions{}); err != nil {
		t.Fatalf("initWorkdir again: %v", err)
	}
	data, _ = os.ReadFile(envPath)
	if n := strings.Count(string(data), "LITKIT_WORK_DIR="); n != 1 {
		t.Errorf("LITKIT_WORK_DIR 应只出现一次，got %d：%q", n, string(data))
	}
}

// TestInitWorkdir_forceKeepsEnv --force 不得覆盖已有 .env（可能含密钥）。
func TestInitWorkdir_forceKeepsEnv(t *testing.T) {
	dir := t.TempDir()
	envPath := filepath.Join(dir, ".env")
	original := "LITKIT_WORK_DIR=.\nLITKIT_LLM_API_KEY=sk-secret\n"
	if err := os.WriteFile(envPath, []byte(original), 0o600); err != nil {
		t.Fatalf("write .env: %v", err)
	}
	if err := initWorkdir(dir, true, lint.PaperTypeEmpirical, lint.LangZH, "", initOptions{}); err != nil {
		t.Fatalf("initWorkdir: %v", err)
	}
	data, _ := os.ReadFile(envPath)
	if string(data) != original {
		t.Errorf("--force 不应改动 .env：got %q", string(data))
	}
}

// TestInitWorkdir_forceKeepsVerifierModels --force 不得清空用户已改写的 verifier_models.json。
func TestInitWorkdir_forceKeepsVerifierModels(t *testing.T) {
	dir := t.TempDir()
	if err := initWorkdir(dir, false, lint.PaperTypeEmpirical, lint.LangZH, "", initOptions{}); err != nil {
		t.Fatalf("initWorkdir: %v", err)
	}
	vmPath := filepath.Join(dir, ".litkit", "verifier_models.json")
	custom := `{"models":[{"id":"x","enabled":true,"base_url":"https://example.com/v1"}]}`
	if err := os.WriteFile(vmPath, []byte(custom), 0o600); err != nil {
		t.Fatalf("write verifier_models: %v", err)
	}
	if err := initWorkdir(dir, true, lint.PaperTypeEmpirical, lint.LangZH, "", initOptions{}); err != nil {
		t.Fatalf("initWorkdir force: %v", err)
	}
	data, _ := os.ReadFile(vmPath)
	if string(data) != custom {
		t.Errorf("--force 不应覆盖 verifier_models.json：got %q", string(data))
	}
}

// TestEnsureEnvWorkDir_bomKeyDetected BOM 后的 LITKIT_WORK_DIR 应被识别，不重复追加。
func TestEnsureEnvWorkDir_bomKeyDetected(t *testing.T) {
	dir := t.TempDir()
	envPath := filepath.Join(dir, ".env")
	if err := os.WriteFile(envPath, []byte("\uFEFFLITKIT_WORK_DIR=.\n"), 0o600); err != nil {
		t.Fatalf("write .env: %v", err)
	}
	added, err := ensureEnvWorkDir(envPath)
	if err != nil {
		t.Fatalf("ensureEnvWorkDir: %v", err)
	}
	if added {
		t.Error("BOM 后的工作目录应被识别，不应重复追加")
	}
}

// TestEnsureEnvWorkDir_emptyValueTreatedAsMissing 空值的 LITKIT_WORK_DIR 视为未配置。
func TestEnsureEnvWorkDir_emptyValueTreatedAsMissing(t *testing.T) {
	dir := t.TempDir()
	envPath := filepath.Join(dir, ".env")
	if err := os.WriteFile(envPath, []byte("LITKIT_WORK_DIR=\n"), 0o600); err != nil {
		t.Fatalf("write .env: %v", err)
	}
	added, err := ensureEnvWorkDir(envPath)
	if err != nil {
		t.Fatalf("ensureEnvWorkDir: %v", err)
	}
	if !added {
		t.Fatal("空值应补写 LITKIT_WORK_DIR")
	}
	data, _ := os.ReadFile(envPath)
	if !strings.HasSuffix(string(data), "\nLITKIT_WORK_DIR=.\n") {
		t.Errorf("应追加非空工作目录：%q", string(data))
	}
}

func TestInitWorkdir_typeReview(t *testing.T) {
	dir := t.TempDir()
	if err := initWorkdir(dir, false, lint.PaperTypeReview, lint.LangZH, "", initOptions{}); err != nil {
		t.Fatalf("initWorkdir: %v", err)
	}
	spec, err := lint.LoadSpec(lint.SpecPath(dir, lint.PaperTypeReview, lint.LangZH))
	if err != nil {
		t.Fatalf("LoadSpec: %v", err)
	}
	if spec.PaperType != lint.PaperTypeReview {
		t.Errorf("paper_type 应为 review，got %s", spec.PaperType)
	}
}

func TestInitWorkdir_typeQualitative(t *testing.T) {
	dir := t.TempDir()
	if err := initWorkdir(dir, false, lint.PaperTypeQualitative, lint.LangZH, "", initOptions{}); err != nil {
		t.Fatalf("initWorkdir: %v", err)
	}
	spec, err := lint.LoadSpec(lint.SpecPath(dir, lint.PaperTypeQualitative, lint.LangZH))
	if err != nil {
		t.Fatalf("LoadSpec: %v", err)
	}
	if spec.PaperType != lint.PaperTypeQualitative {
		t.Errorf("paper_type 应为 qualitative，got %s", spec.PaperType)
	}
}

// TestInitWorkdir_journalKeepsSpecComments --journal 不得抹掉模板顶部的撰写规定注释。
func TestInitWorkdir_journalKeepsSpecComments(t *testing.T) {
	dir := t.TempDir()
	if err := initWorkdir(dir, false, lint.PaperTypeReview, lint.LangZH, "测试期刊", initOptions{}); err != nil {
		t.Fatalf("initWorkdir: %v", err)
	}
	path := lint.SpecPath(dir, lint.PaperTypeReview, lint.LangZH)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read spec: %v", err)
	}
	if !strings.Contains(string(data), "撰写硬性规定") {
		t.Errorf("--journal 后模板注释丢失：%s", data)
	}
	spec, err := lint.LoadSpec(path)
	if err != nil {
		t.Fatalf("LoadSpec: %v", err)
	}
	if spec.Journal != "测试期刊" {
		t.Errorf("journal 应为 测试期刊，got %q", spec.Journal)
	}
}

func TestInitWorkdir_typeProposal(t *testing.T) {
	dir := t.TempDir()
	if err := initWorkdir(dir, false, lint.PaperTypeProposal, lint.LangZH, "", initOptions{}); err != nil {
		t.Fatalf("initWorkdir: %v", err)
	}
	spec, err := lint.LoadSpec(lint.SpecPath(dir, lint.PaperTypeProposal, lint.LangZH))
	if err != nil {
		t.Fatalf("LoadSpec: %v", err)
	}
	if spec.PaperType != lint.PaperTypeProposal {
		t.Errorf("paper_type 应为 proposal，got %s", spec.PaperType)
	}
	if spec.CitationMode != lint.CitationModeEndnote {
		t.Errorf("proposal 引用模式应为 endnote，got %s", spec.CitationMode)
	}
	if len(spec.SectionList()) == 0 {
		t.Error("proposal 应有章节清单")
	}
}

// TestInitWorkdir_createsGitignore 初始化应写入受管 .gitignore 区块，防止密钥/库/产物被提交。
func TestInitWorkdir_createsGitignore(t *testing.T) {
	dir := t.TempDir()
	if err := initWorkdir(dir, false, lint.PaperTypeEmpirical, lint.LangZH, "", initOptions{}); err != nil {
		t.Fatalf("initWorkdir: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if err != nil {
		t.Fatalf("应生成 .gitignore：%v", err)
	}
	got := string(data)
	for _, want := range []string{gitignoreMarker, ".env", ".litkit/", ".agents/", "outputs/", "downloads/"} {
		if !strings.Contains(got, want) {
			t.Errorf(".gitignore 应含 %q：%s", want, got)
		}
	}
}

// TestEnsureGitignore_preservesExistingAndIsIdempotent 保留用户已有规则，重复 init 不重复追加。
func TestEnsureGitignore_preservesExistingAndIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".gitignore")
	if err := os.WriteFile(path, []byte("node_modules/"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	created, err := ensureGitignore(dir, false, false)
	if err != nil {
		t.Fatalf("ensureGitignore: %v", err)
	}
	if !created {
		t.Error("首次应写入受管区块")
	}
	created, err = ensureGitignore(dir, false, false)
	if err != nil {
		t.Fatalf("ensureGitignore again: %v", err)
	}
	if created {
		t.Error("已有区块时不应重复写入")
	}
	data, _ := os.ReadFile(path)
	got := string(data)
	if !strings.Contains(got, "node_modules/") {
		t.Errorf("不应丢失用户规则：%q", got)
	}
	if n := strings.Count(got, gitignoreMarker); n != 1 {
		t.Errorf("受管区块应只出现一次，got %d", n)
	}
}

// TestEnsureProjectInfra_reportsDBOnlyWhenCreated 重跑 init 不应再声称创建了数据库。
func TestEnsureProjectInfra_reportsDBOnlyWhenCreated(t *testing.T) {
	dir := t.TempDir()
	created, err := ensureProjectInfra(dir, false)
	if err != nil {
		t.Fatalf("ensureProjectInfra: %v", err)
	}
	dbEntry := filepath.Join(".litkit", "litkit.db")
	if !containsStr(created, dbEntry) {
		t.Errorf("首次应报告创建数据库：%v", created)
	}
	created, err = ensureProjectInfra(dir, false)
	if err != nil {
		t.Fatalf("ensureProjectInfra again: %v", err)
	}
	if containsStr(created, dbEntry) {
		t.Errorf("重跑不应再报告创建数据库：%v", created)
	}
}

// TestRefreshProject_updatesManagedAndPreservesCustom init --refresh 应刷新受管区块、
// 恢复缺失模板，并保留用户改过的技能文件。
func TestRefreshProject_updatesManagedAndPreservesCustom(t *testing.T) {
	dir := t.TempDir()
	if err := initWorkdir(dir, false, lint.PaperTypeEmpirical, lint.LangZH, "", initOptions{}); err != nil {
		t.Fatalf("initWorkdir: %v", err)
	}

	customSkill := filepath.Join(dir, ".agents", "skills", "litkit", "SKILL.md")
	if err := os.WriteFile(customSkill, []byte("custom skill"), 0o600); err != nil {
		t.Fatal(err)
	}
	missingSkill := filepath.Join(dir, ".agents", "skills", "academic-style", "SKILL.md")
	if err := os.Remove(missingSkill); err != nil {
		t.Fatal(err)
	}
	oldGitignore := gitignoreMarker + "\n.env\n" + gitignoreEndMarker + "\n"
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte(oldGitignore), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := refreshProject(dir, false, false); err != nil {
		t.Fatalf("refreshProject: %v", err)
	}

	if data, _ := os.ReadFile(customSkill); string(data) != "custom skill" {
		t.Errorf("用户自定义技能不应被覆盖：%q", string(data))
	}
	if _, err := os.Stat(missingSkill); err != nil {
		t.Errorf("缺失的受管技能应被恢复：%v", err)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, ".gitignore")); !strings.Contains(string(data), ".agents/") {
		t.Errorf(".gitignore 受管区块应更新：%s", string(data))
	}
	if _, err := os.Stat(filepath.Join(dir, ".litkit", "manifest.json")); err != nil {
		t.Errorf("刷新后应生成模板清单：%v", err)
	}
	if managedBlocksStale(dir) {
		t.Error("刷新后受管区块不应过期")
	}
}

// TestManagedBlocksStale_detectsMissingBlock 缺少受管区块时应判定为过期。
func TestManagedBlocksStale_detectsMissingBlock(t *testing.T) {
	dir := t.TempDir()
	if err := initWorkdir(dir, false, lint.PaperTypeEmpirical, lint.LangZH, "", initOptions{}); err != nil {
		t.Fatalf("initWorkdir: %v", err)
	}
	if managedBlocksStale(dir) {
		t.Fatal("新初始化项目不应过期")
	}
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("node_modules/\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !managedBlocksStale(dir) {
		t.Fatal("缺少受管区块应判定为过期")
	}
}

// envKeyRe 提取模板中的 LITKIT_* 键（含注释行）。
var envKeyRe = regexp.MustCompile(`(?m)^\s*#?\s*(LITKIT_[A-Z0-9_]+)=`)

func envKeysOf(s string) map[string]bool {
	keys := map[string]bool{}
	for _, m := range envKeyRe.FindAllStringSubmatch(s, -1) {
		keys[m[1]] = true
	}
	return keys
}

// TestEnvTemplate_matchesEnvExample init 生成的 .env 必须覆盖 .env.example 的全部配置项，
// 防止新配置只写进文档、init 用户看不到。
func TestEnvTemplate_matchesEnvExample(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", ".env.example"))
	if err != nil {
		t.Fatalf("read .env.example: %v", err)
	}
	want := envKeysOf(string(data))
	got := envKeysOf(envTemplate)
	for k := range want {
		if !got[k] {
			t.Errorf("envTemplate 缺少配置项 %s（请同步 app/.env.example）", k)
		}
	}
	for k := range got {
		if !want[k] {
			t.Errorf("envTemplate 多出配置项 %s（请同步 app/.env.example）", k)
		}
	}
}

// TestLangDefaultsFollowConfig LITKIT_LANG 应作为相关命令 --lang 的默认值。
func TestLangDefaultsFollowConfig(t *testing.T) {
	cfg := &config.Config{Lang: lint.LangEN}
	cases := []struct {
		name string
		flag func() (string, error)
	}{
		{"init", func() (string, error) { return newInitCmd(cfg).Flags().GetString("lang") }},
		{"lint init", func() (string, error) { return newLintInitCmd(cfg).Flags().GetString("lang") }},
		{"manuscript", func() (string, error) { return newManuscriptCmd(&deps{cfg: cfg}).Flags().GetString("lang") }},
		{"verify", func() (string, error) { return newVerifyCmd(&deps{cfg: cfg}).Flags().GetString("lang") }},
	}
	for _, tc := range cases {
		got, err := tc.flag()
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got != lint.LangEN {
			t.Errorf("%s: --lang 默认值应为 %q，got %q", tc.name, lint.LangEN, got)
		}
	}
	if got := defaultLang(nil); got != config.DefaultLang {
		t.Errorf("nil cfg 应回落 %q，got %q", config.DefaultLang, got)
	}
}

// TestVerifyCmd_rejectsUnknownReport --report 拼错不应静默降级为 json。
func TestVerifyCmd_rejectsUnknownReport(t *testing.T) {
	cmd := newVerifyCmd(&deps{cfg: &config.Config{WorkDir: t.TempDir(), Lang: lint.LangZH}})
	cmd.SetArgs([]string{"x.md", "--report", "citations-refs"})
	err := cmd.Execute()
	if err == nil {
		t.Fatal("未知 --report 应报参数错误")
	}
	if code := exitCodeOf(err); code != 2 {
		t.Errorf("应为参数错误（退出码 2），got %d（%v）", code, err)
	}
}

// TestReadFileTrimBOM 输入文本统一去除 UTF-8 BOM。
func TestReadFileTrimBOM(t *testing.T) {
	path := filepath.Join(t.TempDir(), "draft.md")
	if err := os.WriteFile(path, []byte("\uFEFF# 标题\n"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	data, err := readFileTrimBOM(path)
	if err != nil {
		t.Fatalf("readFileTrimBOM: %v", err)
	}
	if string(data) != "# 标题\n" {
		t.Errorf("BOM 应被去除，got %q", string(data))
	}
}

func TestInitWorkdir_noOverwriteWithoutForce(t *testing.T) {
	dir := t.TempDir()
	if err := initWorkdir(dir, false, lint.PaperTypeEmpirical, lint.LangZH, "", initOptions{}); err != nil {
		t.Fatalf("initWorkdir: %v", err)
	}
	envPath := filepath.Join(dir, ".env")
	if err := os.WriteFile(envPath, []byte("# 用户自定义\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := initWorkdir(dir, false, lint.PaperTypeEmpirical, lint.LangZH, "", initOptions{}); err != nil {
		t.Fatalf("再次 init: %v", err)
	}
	after, _ := os.ReadFile(envPath)
	got := string(after)
	if !strings.HasPrefix(got, "# 用户自定义\n") {
		t.Errorf("无 --force 不应覆盖用户 .env：%q", got)
	}
	if !strings.Contains(got, "LITKIT_WORK_DIR=.\n") {
		t.Errorf("应补充 LITKIT_WORK_DIR：%q", got)
	}
}
