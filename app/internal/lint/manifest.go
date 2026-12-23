// manifest.go 项目初始化内容清单：记录模板与项目文件基线，
// 用于区分「模板已升级」与「用户自定义」，支持过期检测与安全刷新。

package lint

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"time"
)

// ManifestVersion 清单格式版本。
const ManifestVersion = 1

// ManifestPath 返回项目模板清单路径（.litkit/manifest.json）。
func ManifestPath(dir string) string {
	return filepath.Join(dir, LitkitDir, "manifest.json")
}

// ManifestEntry 单个文件的基线：初始化/刷新时的嵌入模板哈希与项目文件哈希。
// Custom=true 表示用户已自定义，刷新时默认跳过。
type ManifestEntry struct {
	Template string `json:"template"`
	Project  string `json:"project"`
	Custom   bool   `json:"custom,omitempty"`
}

// Manifest 项目初始化内容清单。Files 的键为相对项目根的斜杠路径。
type Manifest struct {
	Version       int                      `json:"version"`
	LitkitVersion string                   `json:"litkitVersion"`
	UpdatedAt     string                   `json:"updatedAt"`
	Files         map[string]ManifestEntry `json:"files"`
}

// TemplateEntry 一条「项目相对路径 → 嵌入模板路径」的映射。
type TemplateEntry struct {
	Rel  string
	Tmpl string
}

// RefreshResult 刷新结果（相对路径，已排序）。
type RefreshResult struct {
	Updated []string
	Skipped []string
}

// LoadManifest 读取项目清单；文件不存在时返回 (nil, nil)。
func LoadManifest(dir string) (*Manifest, error) {
	data, err := os.ReadFile(ManifestPath(dir))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("lint: read manifest: %w", err)
	}
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("lint: parse manifest: %w", err)
	}
	if m.Files == nil {
		m.Files = map[string]ManifestEntry{}
	}
	return &m, nil
}

// ProjectTemplateEntries 返回当前项目相关的受管模板：
// .litkit/AGENTS.md、.agents/skills/**、已有类型目录的 manuscript-spec.yaml。
// verifier_models.json 与 .env 属于用户配置，不纳入刷新。
func ProjectTemplateEntries(dir string) ([]TemplateEntry, error) {
	entries := []TemplateEntry{{
		Rel:  filepath.ToSlash(filepath.Join(LitkitDir, "AGENTS.md")),
		Tmpl: "templates/root-AGENTS.md",
	}}
	for _, f := range skillFiles {
		entries = append(entries, TemplateEntry{
			Rel:  filepath.ToSlash(filepath.Join(SkillsSubDir, f.rel)),
			Tmpl: f.tmpl,
		})
	}
	types, err := ListPaperTypes(dir)
	if err != nil {
		return nil, err
	}
	for _, td := range types {
		// 嵌入模板路径固定用 path.Join（embed.FS 只认 / 分隔）；项目落盘路径才用 filepath.Join。
		tmpl := path.Join("templates", td, "manuscript-spec.yaml")
		if _, err := templatesFS.ReadFile(tmpl); err != nil {
			continue // 用户自定义类型没有嵌入模板，不跟踪
		}
		entries = append(entries, TemplateEntry{
			Rel:  filepath.ToSlash(filepath.Join(LitkitDir, td, "manuscript-spec.yaml")),
			Tmpl: tmpl,
		})
	}
	return entries, nil
}

// StaleReasons 返回项目受管内容落后于当前二进制的具体原因；空表示最新。
func StaleReasons(dir string) ([]string, error) {
	m, err := LoadManifest(dir)
	if err != nil {
		return nil, err
	}
	if m == nil {
		if info, err := os.Stat(filepath.Join(dir, LitkitDir)); err == nil && info.IsDir() {
			return []string{"缺少模板清单（项目由旧版初始化）"}, nil
		}
		return nil, nil
	}
	entries, err := ProjectTemplateEntries(dir)
	if err != nil {
		return nil, err
	}
	var reasons []string
	for _, e := range entries {
		cur, err := templateHash(e.Tmpl)
		if err != nil {
			return nil, err
		}
		me, ok := m.Files[e.Rel]
		if !ok {
			reasons = append(reasons, "新增 "+e.Rel)
			continue
		}
		if me.Custom {
			continue
		}
		if me.Template != cur {
			reasons = append(reasons, "模板已更新 "+e.Rel)
			continue
		}
		if _, exists, err := projectFileHash(filepath.Join(dir, filepath.FromSlash(e.Rel))); err != nil {
			return nil, err
		} else if !exists {
			reasons = append(reasons, "缺失 "+e.Rel)
		}
	}
	sort.Strings(reasons)
	return reasons, nil
}

// SyncManifest 以当前项目文件建立初始基线（init 完成后调用）。
// 普通 init 保留原基线，新增类型时不能把其他文件的用户改动登记成模板。
func SyncManifest(dir, litkitVersion string, force bool) error {
	old, err := LoadManifest(dir)
	if err != nil {
		return err
	}
	entries, err := ProjectTemplateEntries(dir)
	if err != nil {
		return err
	}
	m := &Manifest{Version: ManifestVersion, LitkitVersion: litkitVersion, Files: map[string]ManifestEntry{}}
	for _, e := range entries {
		projHash, exists, err := projectFileHash(filepath.Join(dir, filepath.FromSlash(e.Rel)))
		if err != nil {
			return err
		}
		if !exists {
			continue
		}
		if !force && old != nil {
			if oe, ok := old.Files[e.Rel]; ok {
				m.Files[e.Rel] = oe
				continue
			}
		}
		tmplHash, err := templateHash(e.Tmpl)
		if err != nil {
			return err
		}
		m.Files[e.Rel] = ManifestEntry{Template: tmplHash, Project: projHash, Custom: projHash != tmplHash}
	}
	return writeManifest(dir, m)
}

// RefreshTemplates 按清单刷新受管模板：
// 未改动文件直接更新；用户改过的文件默认跳过并标记 Custom（不再反复提示），--force 时覆盖。
func RefreshTemplates(dir, litkitVersion string, force, dryRun bool) (RefreshResult, error) {
	res := RefreshResult{Updated: []string{}, Skipped: []string{}}
	old, err := LoadManifest(dir)
	if err != nil {
		return res, err
	}
	if old == nil {
		old = &Manifest{Files: map[string]ManifestEntry{}}
	}
	entries, err := ProjectTemplateEntries(dir)
	if err != nil {
		return res, err
	}
	m := &Manifest{Version: ManifestVersion, LitkitVersion: litkitVersion, Files: map[string]ManifestEntry{}}
	for _, e := range entries {
		data, err := templatesFS.ReadFile(e.Tmpl)
		if err != nil {
			return res, fmt.Errorf("lint: embed %s: %w", e.Tmpl, err)
		}
		curTmpl := hashBytes(data)
		p := filepath.Join(dir, filepath.FromSlash(e.Rel))
		projHash, exists, err := projectFileHash(p)
		if err != nil {
			return res, err
		}
		oe, tracked := old.Files[e.Rel]
		edited := exists && (!tracked || oe.Custom || oe.Project != oe.Template || projHash != oe.Project)
		switch {
		case !exists || force || !edited:
			if !exists || projHash != curTmpl {
				if !dryRun {
					if err := writeProjectTemplate(p, data); err != nil {
						return res, err
					}
				}
				res.Updated = append(res.Updated, e.Rel)
			}
			m.Files[e.Rel] = ManifestEntry{Template: curTmpl, Project: hashBytes(data)}
		default:
			m.Files[e.Rel] = ManifestEntry{Template: curTmpl, Project: projHash, Custom: true}
			res.Skipped = append(res.Skipped, e.Rel)
		}
	}
	sort.Strings(res.Updated)
	sort.Strings(res.Skipped)
	if dryRun {
		return res, nil
	}
	if err := writeManifest(dir, m); err != nil {
		return res, err
	}
	return res, nil
}

func writeManifest(dir string, m *Manifest) error {
	m.Version = ManifestVersion
	m.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return fmt.Errorf("lint: marshal manifest: %w", err)
	}
	p := ManifestPath(dir)
	if err := os.MkdirAll(filepath.Dir(p), harnessDirPerm); err != nil {
		return fmt.Errorf("lint: mkdir %s: %w", filepath.Dir(p), err)
	}
	if err := os.WriteFile(p, append(data, '\n'), harnessFilePerm); err != nil {
		return fmt.Errorf("lint: write %s: %w", p, err)
	}
	return nil
}

func templateHash(tmpl string) (string, error) {
	data, err := templatesFS.ReadFile(tmpl)
	if err != nil {
		return "", fmt.Errorf("lint: embed %s: %w", tmpl, err)
	}
	return hashBytes(data), nil
}

func projectFileHash(p string) (string, bool, error) {
	data, err := os.ReadFile(p)
	if os.IsNotExist(err) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("lint: read %s: %w", p, err)
	}
	return hashBytes(data), true, nil
}

func hashBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func writeProjectTemplate(p string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(p), harnessDirPerm); err != nil {
		return fmt.Errorf("lint: mkdir %s: %w", filepath.Dir(p), err)
	}
	if err := os.WriteFile(p, data, harnessFilePerm); err != nil {
		return fmt.Errorf("lint: write %s: %w", p, err)
	}
	return nil
}
