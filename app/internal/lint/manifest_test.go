package lint

import (
	"os"
	"path/filepath"
	"testing"
)

// setupTemplateProject 构造一个已初始化的最小项目并写入模板基线。
func setupTemplateProject(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if _, err := InitPaperType(dir, PaperTypeEmpirical, LangZH, false); err != nil {
		t.Fatalf("InitPaperType: %v", err)
	}
	agents, err := RootAgentsContent()
	if err != nil {
		t.Fatalf("RootAgentsContent: %v", err)
	}
	agentsPath := filepath.Join(dir, LitkitDir, "AGENTS.md")
	if err := os.MkdirAll(filepath.Dir(agentsPath), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(agentsPath, []byte(agents), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := InitSkills(dir, false); err != nil {
		t.Fatalf("InitSkills: %v", err)
	}
	if err := SyncManifest(dir, "test", false); err != nil {
		t.Fatalf("SyncManifest: %v", err)
	}
	return dir
}

func skillRel() string {
	return filepath.ToSlash(filepath.Join(SkillsSubDir, "litkit", "SKILL.md"))
}

// TestStaleReasons_freshProject 初始化并同步清单后不应报告过期。
func TestStaleReasons_freshProject(t *testing.T) {
	dir := setupTemplateProject(t)
	reasons, err := StaleReasons(dir)
	if err != nil {
		t.Fatalf("StaleReasons: %v", err)
	}
	if len(reasons) != 0 {
		t.Fatalf("新项目不应过期：%v", reasons)
	}
}

// TestStaleReasons_detectsTemplateChangeAndMissingFile 模板基线变化或项目文件缺失时应报告过期。
func TestStaleReasons_detectsTemplateChangeAndMissingFile(t *testing.T) {
	dir := setupTemplateProject(t)
	path := filepath.Join(dir, filepath.FromSlash(skillRel()))

	m, err := LoadManifest(dir)
	if err != nil || m == nil {
		t.Fatalf("LoadManifest: %v", err)
	}
	entry := m.Files[skillRel()]
	entry.Template = "changed-template"
	m.Files[skillRel()] = entry
	if err := writeManifest(dir, m); err != nil {
		t.Fatal(err)
	}
	if reasons, _ := StaleReasons(dir); len(reasons) == 0 {
		t.Fatal("模板哈希变化应报告过期")
	}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if reasons, _ := StaleReasons(dir); len(reasons) == 0 {
		t.Fatal("项目文件缺失应报告过期")
	}
}

// TestRefreshTemplates_skipsCustomAndForceOverwrites 用户改过的文件默认跳过，--force 才覆盖。
func TestRefreshTemplates_skipsCustomAndForceOverwrites(t *testing.T) {
	dir := setupTemplateProject(t)
	rel := skillRel()
	path := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.WriteFile(path, []byte("custom"), 0o600); err != nil {
		t.Fatal(err)
	}

	res, err := RefreshTemplates(dir, "test", false, false)
	if err != nil {
		t.Fatalf("RefreshTemplates: %v", err)
	}
	if !contains(res.Skipped, rel) {
		t.Fatalf("用户改过的文件应跳过：%+v", res)
	}
	if data, _ := os.ReadFile(path); string(data) != "custom" {
		t.Fatalf("跳过时不应覆盖：%q", string(data))
	}

	res, err = RefreshTemplates(dir, "test", true, false)
	if err != nil {
		t.Fatalf("RefreshTemplates force: %v", err)
	}
	if !contains(res.Updated, rel) {
		t.Fatalf("--force 应覆盖：%+v", res)
	}
	want, err := templatesFS.ReadFile("templates/skills/litkit/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(path); string(data) != string(want) {
		t.Fatal("--force 后应恢复为模板内容")
	}
}

// TestRefreshTemplates_recreatesMissing 缺失的受管文件应被重新生成。
func TestRefreshTemplates_recreatesMissing(t *testing.T) {
	dir := setupTemplateProject(t)
	rel := filepath.ToSlash(filepath.Join(SkillsSubDir, "academic-style", "SKILL.md"))
	path := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	res, err := RefreshTemplates(dir, "test", false, false)
	if err != nil {
		t.Fatal(err)
	}
	if !contains(res.Updated, rel) {
		t.Fatalf("缺失文件应重新生成：%+v", res)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("文件未恢复：%v", err)
	}
	if reasons, _ := StaleReasons(dir); len(reasons) != 0 {
		t.Fatalf("刷新后不应过期：%v", reasons)
	}
}

// TestRefreshTemplates_legacyProjectCreatesManifest 旧项目无清单时刷新会建立基线，
// 已存在的文件视为自定义而跳过，之后不再反复提示。
func TestRefreshTemplates_legacyProjectCreatesManifest(t *testing.T) {
	dir := setupTemplateProject(t)
	if err := os.Remove(ManifestPath(dir)); err != nil {
		t.Fatal(err)
	}
	if reasons, _ := StaleReasons(dir); len(reasons) == 0 {
		t.Fatal("缺少清单应报告过期")
	}
	res, err := RefreshTemplates(dir, "test", false, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Skipped) == 0 {
		t.Fatalf("旧项目未跟踪文件应默认跳过：%+v", res)
	}
	if _, err := os.Stat(ManifestPath(dir)); err != nil {
		t.Fatalf("刷新后应生成清单：%v", err)
	}
	if reasons, _ := StaleReasons(dir); len(reasons) != 0 {
		t.Fatalf("建立基线后不应过期：%v", reasons)
	}
}
