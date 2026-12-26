package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "litkit-config-test")
	if err != nil {
		panic(err)
	}
	// 隔离用户配置目录，避免测试意外读写本机配置
	_ = os.Setenv("AppData", dir)         // Windows
	_ = os.Setenv("XDG_CONFIG_HOME", dir) // Linux
	_ = os.Setenv("HOME", dir)            // macOS / Linux 回落
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

// writeGlobalEnv 在隔离的用户配置目录写入全局 .env 并返回其路径。
func writeGlobalEnv(t *testing.T, content string) string {
	t.Helper()
	dir, err := os.UserConfigDir()
	if err != nil {
		t.Fatalf("UserConfigDir: %v", err)
	}
	p := filepath.Join(dir, "litkit", ".env")
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		t.Fatalf("mkdir global config: %v", err)
	}
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatalf("write global .env: %v", err)
	}
	t.Cleanup(func() { _ = os.Remove(p) })
	return p
}

// unsetEnv 临时移除进程环境变量（t.Cleanup 时恢复）。
func unsetEnv(t *testing.T, keys ...string) {
	t.Helper()
	for _, k := range keys {
		t.Setenv(k, "")
		_ = os.Unsetenv(k)
	}
}

// writeEnv 在临时目录创建 .env 并返回其路径。
func writeEnv(t *testing.T, dir, content string) string {
	t.Helper()
	p := filepath.Join(dir, ".env")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatalf("write .env: %v", err)
	}
	return p
}

// .env 里非 LITKIT_ 前缀的键不得注入进程环境（其他工具的密钥不得外泄给子进程）。
func TestLoadEnvFile_onlyExportsLitkitKeys(t *testing.T) {
	const foreign = "OTHER_TOOL_TEST_SECRET"
	t.Setenv(foreign, "")
	_ = os.Unsetenv(foreign)
	t.Setenv("LITKIT_LANG", "")
	_ = os.Unsetenv("LITKIT_LANG")

	p := writeEnv(t, t.TempDir(), "LITKIT_LANG=en\n"+foreign+"=secret\n")
	fromFile, err := loadEnvFile(p)
	if err != nil {
		t.Fatalf("loadEnvFile: %v", err)
	}
	if !fromFile["LITKIT_LANG"] {
		t.Error("LITKIT_ 前缀键应被加载")
	}
	if _, ok := os.LookupEnv(foreign); ok {
		t.Errorf("%s 不应被注入进程环境", foreign)
	}
}

// .env 键名大小写混写也应识别（Windows 环境变量名大小写不敏感）。
func TestLoadEnvFile_caseInsensitivePrefix(t *testing.T) {
	const key = "LitKit_Test_Case_Key"
	t.Setenv(key, "")
	_ = os.Unsetenv(key)

	p := writeEnv(t, t.TempDir(), key+"=v\n")
	fromFile, err := loadEnvFile(p)
	if err != nil {
		t.Fatalf("loadEnvFile: %v", err)
	}
	if !fromFile[key] {
		t.Errorf("大小写混写的 litkit 键应被加载：%v", fromFile)
	}
}

func TestLoad_explicitMissingEnvFileFails(t *testing.T) {
	t.Setenv("LITKIT_ENV_FILE", filepath.Join(t.TempDir(), "missing.env"))
	if _, err := Load(); err == nil {
		t.Fatal("显式指定的 .env 不存在时应报错，不得回退到其他项目配置")
	}
}

func TestDiscoverEnvFile_explicitEnvFile(t *testing.T) {
	dir := t.TempDir()
	p := writeEnv(t, dir, "LITKIT_LANG=en\n")
	t.Setenv("LITKIT_ENV_FILE", p)
	// 即使 WORK_DIR 与 CWD 也有 .env，显式指定优先
	wd := t.TempDir()
	writeEnv(t, wd, "LITKIT_LANG=zh\n")
	t.Setenv("LITKIT_WORK_DIR", wd)

	got := DiscoverEnvFile()
	if got != p {
		t.Fatalf("LITKIT_ENV_FILE 应优先：got %s want %s", got, p)
	}
}

func TestDiscoverEnvFile_workDirEnv(t *testing.T) {
	wd := t.TempDir()
	want := writeEnv(t, wd, "LITKIT_LANG=en\n")
	t.Setenv("LITKIT_ENV_FILE", "")
	t.Setenv("LITKIT_WORK_DIR", wd)

	got := DiscoverEnvFile()
	if got != want {
		t.Fatalf("WORK_DIR/.env 应命中：got %s want %s", got, want)
	}
}

func TestDiscoverEnvFile_cwdEnv(t *testing.T) {
	cwd := t.TempDir()
	want := writeEnv(t, cwd, "LITKIT_LANG=en\n")
	t.Setenv("LITKIT_ENV_FILE", "")
	t.Setenv("LITKIT_WORK_DIR", "")
	t.Chdir(cwd)

	got := DiscoverEnvFile()
	if got != want {
		t.Fatalf("CWD/.env 应命中：got %s want %s", got, want)
	}
}

func TestDiscoverEnvFile_notFound(t *testing.T) {
	t.Setenv("LITKIT_ENV_FILE", "")
	t.Setenv("LITKIT_WORK_DIR", "")
	t.Chdir(t.TempDir())
	got := DiscoverEnvFile()
	if got != "" {
		t.Fatalf("无 .env 时应返回空串，got %s", got)
	}
}

// 父目录的 .env 不得被继承：工作区不跨目录生效。
func TestDiscoverEnvFile_ignoresParentEnv(t *testing.T) {
	root := t.TempDir()
	writeEnv(t, root, "LITKIT_LANG=en\n")
	sub := filepath.Join(root, "sub")
	if err := os.MkdirAll(sub, 0o750); err != nil {
		t.Fatalf("mkdir sub: %v", err)
	}
	t.Setenv("LITKIT_ENV_FILE", "")
	t.Setenv("LITKIT_WORK_DIR", "")
	t.Chdir(sub)

	if got := DiscoverEnvFile(); got != "" {
		t.Fatalf("不应发现父目录 .env，got %s", got)
	}
}

func TestDiscoverEnvFile_ignoresGlobalConfig(t *testing.T) {
	unsetEnv(t, "LITKIT_LANG")
	cwd := t.TempDir()
	t.Chdir(cwd) // 无项目级 .env
	t.Setenv("LITKIT_ENV_FILE", "")
	t.Setenv("LITKIT_WORK_DIR", "")
	// 即使存在旧版全局配置，也不得回退加载（配置仅作用于项目）
	writeGlobalEnv(t, "LITKIT_LANG=en\n")

	if got := DiscoverEnvFile(); got != "" {
		t.Fatalf("不应回落到全局配置，got %s", got)
	}
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Lang != DefaultLang {
		t.Fatalf("全局配置不应生效：Lang=%q want %q", cfg.Lang, DefaultLang)
	}
	if cfg.EnvFile != "" {
		t.Fatalf("无项目 .env 时 EnvFile 应为空，got %q", cfg.EnvFile)
	}
}

// TestLoad_envWithBOM 兼容 Windows 记事本 / PowerShell 5 保存的 UTF-8 BOM。
func TestLoad_envWithBOM(t *testing.T) {
	unsetEnv(t, "LITKIT_LANG", "LITKIT_WORK_DIR")
	dir := t.TempDir()
	p := writeEnv(t, dir, "\uFEFFLITKIT_WORK_DIR=.\nLITKIT_LANG=en\n")
	t.Setenv("LITKIT_ENV_FILE", p)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Lang != "en" {
		t.Errorf("BOM 后首个键应正常解析：Lang=%q", cfg.Lang)
	}
	if cfg.WorkDir != dir {
		t.Errorf("WorkDir 应为 .env 目录：got %s want %s", cfg.WorkDir, dir)
	}
}

// TestLoad_relativeWorkDirAnchoredToEnvFile 覆盖 Start-Job / 子进程场景：
// .env 被从其他 cwd 加载时，其中相对的 LITKIT_WORK_DIR 应锚定到 .env 所在目录，
// 而不是静默落到进程 cwd（否则会新建空库）。
func TestLoad_relativeWorkDirAnchoredToEnvFile(t *testing.T) {
	unsetEnv(t, "LITKIT_WORK_DIR")
	project := t.TempDir()
	t.Setenv("LITKIT_ENV_FILE", writeEnv(t, project, "LITKIT_WORK_DIR=.\n"))
	t.Chdir(t.TempDir()) // 模拟子进程继承了别的 cwd

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.WorkDir != project {
		t.Fatalf("相对 WorkDir 应锚定到 .env 目录：got %s want %s", cfg.WorkDir, project)
	}
}

// TestLoad_relativeWorkDirFromProcessEnvUsesCwd 进程环境变量中的相对值仍按 cwd 解析。
func TestLoad_relativeWorkDirFromProcessEnvUsesCwd(t *testing.T) {
	cwd := t.TempDir()
	t.Chdir(cwd)
	t.Setenv("LITKIT_ENV_FILE", writeEnv(t, cwd, "# 无配置项，仅确保加载的是项目文件\n"))
	t.Setenv("LITKIT_WORK_DIR", "sub")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := filepath.Join(cwd, "sub")
	if cfg.WorkDir != want {
		t.Fatalf("进程环境变量相对 WorkDir 应按 cwd 解析：got %s want %s", cfg.WorkDir, want)
	}
}

// TestLoad_doesNotInheritParentEnv 子目录不继承父目录 .env：
// 未显式配置时 WorkDir 固定为当前目录。
func TestLoad_doesNotInheritParentEnv(t *testing.T) {
	unsetEnv(t, "LITKIT_WORK_DIR")
	root := t.TempDir()
	writeEnv(t, root, "LITKIT_WORK_DIR=.\n")
	sub := filepath.Join(root, "sub")
	if err := os.MkdirAll(sub, 0o750); err != nil {
		t.Fatalf("mkdir sub: %v", err)
	}
	t.Chdir(sub)
	t.Setenv("LITKIT_ENV_FILE", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.WorkDir != sub {
		t.Fatalf("子目录工作目录应为自身：got %s want %s", cfg.WorkDir, sub)
	}
	if cfg.EnvFile != "" {
		t.Fatalf("不应加载父目录 .env，got %s", cfg.EnvFile)
	}
}

// TestLoad_defaultsWorkDirToCwd 未配置工作目录时默认当前目录，不再视为错误。
func TestLoad_defaultsWorkDirToCwd(t *testing.T) {
	unsetEnv(t, "LITKIT_WORK_DIR", "LITKIT_ENV_FILE")
	cwd := t.TempDir()
	t.Chdir(cwd)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.WorkDir != cwd {
		t.Fatalf("WorkDir 应默认当前目录：got %s want %s", cfg.WorkDir, cwd)
	}
}

// TestLoad_searchSourceLists 解析 .env 中的检索源白名单/排除列表：trim、去空、去重。
func TestLoad_searchSourceLists(t *testing.T) {
	unsetEnv(t, "LITKIT_SEARCH_SOURCES", "LITKIT_SEARCH_EXCLUDE_SOURCES")
	t.Setenv("LITKIT_ENV_FILE", writeEnv(t, t.TempDir(),
		"LITKIT_SEARCH_SOURCES=pubmed, openalex, ,pubmed\nLITKIT_SEARCH_EXCLUDE_SOURCES=crossref, doaj\n"))

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if want := []string{"pubmed", "openalex"}; !slices.Equal(cfg.SearchSources, want) {
		t.Errorf("SearchSources = %v, want %v", cfg.SearchSources, want)
	}
	if want := []string{"crossref", "doaj"}; !slices.Equal(cfg.SearchExcludeSources, want) {
		t.Errorf("SearchExcludeSources = %v, want %v", cfg.SearchExcludeSources, want)
	}
}

func TestLoad_ignoresGlobalConfig(t *testing.T) {
	unsetEnv(t, "LITKIT_LANG", "LITKIT_LLM_API_KEY")
	writeGlobalEnv(t, "LITKIT_LANG=en\nLITKIT_LLM_API_KEY=sk-global\n")
	project := writeEnv(t, t.TempDir(), "LITKIT_LANG=zh\n")
	t.Setenv("LITKIT_ENV_FILE", project)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Lang != "zh" {
		t.Errorf("项目级 .env 应生效：got %q", cfg.Lang)
	}
	if cfg.LLMAPIKey != "" {
		t.Errorf("全局 .env 不应被加载：got %q", cfg.LLMAPIKey)
	}
	if cfg.EnvFile != project {
		t.Errorf("EnvFile 应记录项目级路径：got %s", cfg.EnvFile)
	}
}

func TestLoad_processEnvOverridesFiles(t *testing.T) {
	t.Setenv("LITKIT_ENV_FILE", writeEnv(t, t.TempDir(), "LITKIT_LANG=zh\n"))
	t.Setenv("LITKIT_LANG", "en")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Lang != "en" {
		t.Errorf("进程环境变量应优先于 .env：got %q", cfg.Lang)
	}
}

func TestLoad_defaults(t *testing.T) {
	t.Setenv("LITKIT_ENV_FILE", "")
	t.Setenv("LITKIT_WORK_DIR", "")
	t.Setenv("LITKIT_LANG", "")
	t.Setenv("LITKIT_HTTP_TIMEOUT_MS", "")
	t.Setenv("LITKIT_HTTP_RETRIES", "")
	t.Setenv("LITKIT_PROXY_URL", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Lang != "zh" {
		t.Errorf("默认 Lang 应为 zh，got %q", cfg.Lang)
	}
	if cfg.ProxyURL != "" {
		t.Errorf("默认 ProxyURL 应为空，got %q", cfg.ProxyURL)
	}
	if cfg.HTTPTimeoutMS != 15000 {
		t.Errorf("默认 HTTPTimeoutMS 应为 15000，got %d", cfg.HTTPTimeoutMS)
	}
	if cfg.HTTPRetries != 2 {
		t.Errorf("默认 HTTPRetries 应为 2，got %d", cfg.HTTPRetries)
	}
	if cfg.RecentYears != 3 {
		t.Errorf("默认 RecentYears 应为 3，got %d", cfg.RecentYears)
	}
	if cfg.SearchMode != "tiab" {
		t.Errorf("默认 SearchMode 应为 tiab，got %q", cfg.SearchMode)
	}
}

func TestLoad_proxyURLFromEnv(t *testing.T) {
	t.Setenv("LITKIT_ENV_FILE", "")
	t.Setenv("LITKIT_WORK_DIR", "")
	t.Setenv("LITKIT_PROXY_URL", "http://127.0.0.1:7890")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.ProxyURL != "http://127.0.0.1:7890" {
		t.Errorf("ProxyURL 读取失败：got %q", cfg.ProxyURL)
	}
}

func TestLoad_recentYearsAndSearchModeFromEnv(t *testing.T) {
	t.Setenv("LITKIT_ENV_FILE", "")
	t.Setenv("LITKIT_WORK_DIR", "")
	t.Setenv("LITKIT_DEFAULT_RECENT_YEARS", "10")
	t.Setenv("LITKIT_DEFAULT_SEARCH_MODE", "full")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.RecentYears != 10 {
		t.Errorf("RecentYears 应为 10，got %d", cfg.RecentYears)
	}
	if cfg.SearchMode != "full" {
		t.Errorf("SearchMode 应为 full，got %q", cfg.SearchMode)
	}
}

func TestLoad_readsEnvFile(t *testing.T) {
	unsetEnv(t, "LITKIT_LANG", "LITKIT_HTTP_TIMEOUT_MS")
	dir := t.TempDir()
	p := writeEnv(t, dir, "LITKIT_LANG=en\nLITKIT_HTTP_TIMEOUT_MS=8000\n")
	t.Setenv("LITKIT_ENV_FILE", p)
	// 已加载的 .env 变量应被识别
	t.Setenv("LITKIT_HTTP_RETRIES", "5")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Lang != "en" {
		t.Errorf("Lang 应从 .env 读 en，got %q", cfg.Lang)
	}
	if cfg.HTTPTimeoutMS != 8000 {
		t.Errorf("HTTPTimeoutMS 应从 .env 读 8000，got %d", cfg.HTTPTimeoutMS)
	}
	if cfg.HTTPRetries != 5 {
		t.Errorf("HTTPRetries 应从环境读 5，got %d", cfg.HTTPRetries)
	}
}

func TestLoad_invalidIntFallsBackToDefault(t *testing.T) {
	t.Setenv("LITKIT_ENV_FILE", "")
	t.Setenv("LITKIT_WORK_DIR", "")
	t.Setenv("LITKIT_HTTP_TIMEOUT_MS", "not-a-number")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load 不应因 HTTP_TIMEOUT_MS 非法而报错： %v", err)
	}
	if cfg.HTTPTimeoutMS != 15000 {
		t.Errorf("非法值应回退默认 15000，got %d", cfg.HTTPTimeoutMS)
	}
}

func TestLoad_negativeValuesClamped(t *testing.T) {
	// 负重试次数/非正超时应钳制到安全下界，避免 httpclient panic 或无超时
	t.Setenv("LITKIT_ENV_FILE", "")
	t.Setenv("LITKIT_WORK_DIR", "")
	t.Setenv("LITKIT_HTTP_RETRIES", "-1")
	t.Setenv("LITKIT_HTTP_TIMEOUT_MS", "-5")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.HTTPRetries != 0 {
		t.Errorf("HTTPRetries=-1 应钳制为 0，got %d", cfg.HTTPRetries)
	}
	if cfg.HTTPTimeoutMS != DefaultHTTPTimeoutMS {
		t.Errorf("负超时应回退默认 %d，got %d", DefaultHTTPTimeoutMS, cfg.HTTPTimeoutMS)
	}
}

// TestLoad_invalidEnumsFallBackToDefaults 拼错的枚举值不应让后续命令以误导性参数错误失败。
func TestLoad_invalidEnumsFallBackToDefaults(t *testing.T) {
	unsetEnv(t, "LITKIT_LANG", "LITKIT_DEFAULT_SEARCH_MODE")
	t.Setenv("LITKIT_ENV_FILE", writeEnv(t, t.TempDir(), "LITKIT_LANG=fr\nLITKIT_DEFAULT_SEARCH_MODE=title\n"))

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Lang != DefaultLang {
		t.Errorf("非法 Lang 应回落 %q，got %q", DefaultLang, cfg.Lang)
	}
	if cfg.SearchMode != DefaultSearchMode {
		t.Errorf("非法 SearchMode 应回落 %q，got %q", DefaultSearchMode, cfg.SearchMode)
	}
}

// TestLoad_nonPositiveValuesFallBack 非正的检索/超时配置统一钳制到默认值。
func TestLoad_nonPositiveValuesFallBack(t *testing.T) {
	t.Setenv("LITKIT_ENV_FILE", "")
	t.Setenv("LITKIT_WORK_DIR", "")
	t.Setenv("LITKIT_DEFAULT_RECENT_YEARS", "-2")
	t.Setenv("LITKIT_DEFAULT_MAX_RESULTS", "0")
	t.Setenv("LITKIT_SEARCH_TIMEOUT_MS", "-1")
	t.Setenv("LITKIT_LLM_TIMEOUT_MS", "0")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.RecentYears != DefaultRecentYears {
		t.Errorf("RecentYears=-2 应回落 %d，got %d", DefaultRecentYears, cfg.RecentYears)
	}
	if cfg.DefaultMaxResults != DefaultMaxResults {
		t.Errorf("DefaultMaxResults=0 应回落 %d，got %d", DefaultMaxResults, cfg.DefaultMaxResults)
	}
	if cfg.SearchTimeoutMS != DefaultSearchTimeoutMS {
		t.Errorf("SearchTimeoutMS=-1 应回落 %d，got %d", DefaultSearchTimeoutMS, cfg.SearchTimeoutMS)
	}
	if cfg.LLMTimeoutMS != DefaultLLMTimeoutMS {
		t.Errorf("LLMTimeoutMS=0 应回落 %d，got %d", DefaultLLMTimeoutMS, cfg.LLMTimeoutMS)
	}
}

// TestLoad_relativeDownloadDirAnchoredToEnvFile .env 中的相对下载目录应锚定 .env 目录，
// 而不是执行命令时的 cwd（与 LITKIT_WORK_DIR 的锚定语义一致）。
func TestLoad_relativeDownloadDirAnchoredToEnvFile(t *testing.T) {
	unsetEnv(t, "LITKIT_WORK_DIR", "LITKIT_FETCH_DOWNLOAD_DIR")
	project := t.TempDir()
	t.Setenv("LITKIT_ENV_FILE", writeEnv(t, project, "LITKIT_WORK_DIR=.\nLITKIT_FETCH_DOWNLOAD_DIR=pdfs\n"))
	t.Chdir(t.TempDir()) // 模拟从其他目录调用

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := filepath.Join(project, "pdfs")
	if cfg.FetchDownloadDir != want {
		t.Fatalf("相对下载目录应锚定 .env 目录：got %s want %s", cfg.FetchDownloadDir, want)
	}
	if cfg.DownloadDir() != want {
		t.Errorf("DownloadDir 应返回锚定后的路径，got %s", cfg.DownloadDir())
	}
}

// TestLoad_relativeDownloadDirFromProcessEnvUsesCwd 进程环境变量中的相对路径仍按 cwd 解析。
func TestLoad_relativeDownloadDirFromProcessEnvUsesCwd(t *testing.T) {
	cwd := t.TempDir()
	t.Chdir(cwd)
	t.Setenv("LITKIT_ENV_FILE", writeEnv(t, cwd, "# 无配置项，仅确保加载的是项目文件\n"))
	t.Setenv("LITKIT_FETCH_DOWNLOAD_DIR", "pdfs")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := filepath.Join(cwd, "pdfs")
	if cfg.FetchDownloadDir != want {
		t.Fatalf("进程环境变量相对路径应按 cwd 解析：got %s want %s", cfg.FetchDownloadDir, want)
	}
}

// TestConfig_DownloadDir 显式配置优先，否则回落 <WorkDir>/downloads。
func TestConfig_DownloadDir(t *testing.T) {
	if got := (&Config{WorkDir: "w"}).DownloadDir(); got != filepath.Join("w", "downloads") {
		t.Errorf("默认下载目录应为 <WorkDir>/downloads，got %q", got)
	}
	if got := (&Config{WorkDir: "w", FetchDownloadDir: "x"}).DownloadDir(); got != "x" {
		t.Errorf("显式下载目录应优先，got %q", got)
	}
	if got := (&Config{}).DownloadDir(); got != "" {
		t.Errorf("WorkDir 为空时应返回空串，got %q", got)
	}
}

func TestLoad_secretsFromEnv(t *testing.T) {
	t.Setenv("LITKIT_ENV_FILE", "")
	t.Setenv("LITKIT_SEMANTIC_SCHOLAR_API_KEY", "key-xyz")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.SemanticScholarAPIKey != "key-xyz" {
		t.Errorf("SemanticScholarAPIKey 读取失败：got %q", cfg.SemanticScholarAPIKey)
	}
}

func TestLoad_llmConfig(t *testing.T) {
	t.Setenv("LITKIT_ENV_FILE", "")
	t.Setenv("LITKIT_LLM_API_KEY", "sk-abc123")
	t.Setenv("LITKIT_LLM_BASE_URL", "https://llm.example.com/v1")
	t.Setenv("LITKIT_LLM_TIMEOUT_MS", "60000")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.LLMAPIKey != "sk-abc123" {
		t.Errorf("LLMAPIKey 读取失败：got %q", cfg.LLMAPIKey)
	}
	if cfg.LLMBaseURL != "https://llm.example.com/v1" {
		t.Errorf("LLMBaseURL 读取失败：got %q", cfg.LLMBaseURL)
	}
	if cfg.LLMTimeoutMS != 60000 {
		t.Errorf("LLMTimeoutMS 应为 60000，got %d", cfg.LLMTimeoutMS)
	}
}

func TestLoad_llmDefaults(t *testing.T) {
	t.Setenv("LITKIT_ENV_FILE", "")
	t.Setenv("LITKIT_LLM_API_KEY", "")
	t.Setenv("LITKIT_LLM_BASE_URL", "")
	t.Setenv("LITKIT_LLM_TIMEOUT_MS", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.LLMAPIKey != "" {
		t.Errorf("LLMAPIKey 默认应为空，got %q", cfg.LLMAPIKey)
	}
	if cfg.LLMBaseURL != "" {
		t.Errorf("LLMBaseURL 默认应为空，got %q", cfg.LLMBaseURL)
	}
	if cfg.LLMTimeoutMS != 30000 {
		t.Errorf("LLMTimeoutMS 默认应为 30000，got %d", cfg.LLMTimeoutMS)
	}
}

func TestConfig_LLMCredentials(t *testing.T) {
	cfg := &Config{LLMAPIKey: "global-key", LLMBaseURL: "https://global.example.com/v1"}

	// 无按模型变量 → 回落全局
	key, base := cfg.LLMCredentials("deepseek-chat")
	if key != "global-key" || base != "https://global.example.com/v1" {
		t.Fatalf("无按模型变量应回落全局：key=%q base=%q", key, base)
	}

	// 按模型变量优先（deepseek-chat → DEEPSEEK_CHAT）
	t.Setenv("LITKIT_LLM_API_KEY_DEEPSEEK_CHAT", "sk-ds")
	t.Setenv("LITKIT_LLM_BASE_URL_DEEPSEEK_CHAT", "https://api.deepseek.com/v1")
	key, base = cfg.LLMCredentials("deepseek-chat")
	if key != "sk-ds" || base != "https://api.deepseek.com/v1" {
		t.Fatalf("按模型变量应优先：key=%q base=%q", key, base)
	}

	// 归一化：gpt-4o → GPT_4O（仅 key 覆盖，base 回落全局）
	t.Setenv("LITKIT_LLM_API_KEY_GPT_4O", "sk-oai")
	key, base = cfg.LLMCredentials("gpt-4o")
	if key != "sk-oai" {
		t.Fatalf("gpt-4o 应命中 LITKIT_LLM_API_KEY_GPT_4O，got %q", key)
	}
	if base != "https://global.example.com/v1" {
		t.Fatalf("base 未设置按模型变量应回落全局，got %q", base)
	}

	// 其他模型不受按模型变量影响
	if key, _ := cfg.LLMCredentials("qwen-plus"); key != "global-key" {
		t.Fatalf("qwen-plus 应回落全局，got %q", key)
	}
}

func TestInvalidEnvHidesContents(t *testing.T) {
	_, err := loadFrom(writeEnv(t, t.TempDir(), "!invalid-key=secret-marker\n"))
	if err == nil || strings.Contains(err.Error(), "secret-marker") {
		t.Fatalf("expected safe error, got %v", err)
	}
}

func TestContactConfig(t *testing.T) {
	unsetEnv(t, "LITKIT_OPENALEX_API_KEY", "LITKIT_CONTACT_EMAIL")
	cfg, err := loadFrom(writeEnv(t, t.TempDir(), "LITKIT_OPENALEX_API_KEY=marker\nLITKIT_CONTACT_EMAIL=mail@example.org\n"))
	if err != nil || cfg.OpenAlexAPIKey != "marker" || cfg.ContactEmail != "mail@example.org" {
		t.Fatalf("contact config not loaded: %v", err)
	}
}
