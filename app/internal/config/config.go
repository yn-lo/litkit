// Package config 加载 litkit 运行配置（叶子层）。
//
// 所有密钥经本包统一读取，禁止硬编码（FR-CONFIG-01、NFR-SEC-01）。
// .env 自动发现顺序（FR-CONFIG-02）：
//
//	LITKIT_ENV_FILE > WORK_DIR/.env > CWD/.env
//
// 配置仅作用于项目：不加载全局配置（如 %AppData%\litkit\.env），
// 每个项目通过 `litkit init` 生成自己的 .env。
// .env 中声明的相对 LITKIT_WORK_DIR 锚定到该 .env 所在目录（而非进程 cwd），
// 避免从其他目录（如 Start-Job / 子进程）加载同一 .env 时静默落到错误目录的空库。
// 进程环境变量优先于 .env。
// .env 中只有 LITKIT_ 前缀的键会被读取并注入进程环境（其他工具的密钥保持隔离）。
// .env.example 模板见仓库根（FR-CONFIG-03）。
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/joho/godotenv"
)

// 枚举取值（normalize 校验用）。
const (
	langZH         = "zh"
	langEN         = "en"
	searchModeTiab = "tiab"
	searchModeFull = "full"
)

// envPrefix 本工具环境变量前缀：只有该前缀的键会从 .env 注入进程环境。
const envPrefix = "LITKIT_"

// Defaults 默认值常量。
const (
	DefaultLang            = langZH
	DefaultHTTPTimeoutMS   = 15000
	DefaultHTTPRetries     = 2
	DefaultMaxResults      = 5              // 每源默认检索条数
	DefaultRecentYears     = 3              // 默认检索时间范围（最近 N 年，FR-SEARCH-13）
	DefaultSearchMode      = searchModeTiab // 默认检索等级：tiab=题目+摘要（+关键词，源支持时）；full=全文
	DefaultSearchTimeoutMS = 60000          // 默认整体检索超时（含全部源并发 + 重试）
	DefaultLLMTimeoutMS    = 30000          // 默认 LLM 单次评分超时（FR-LINT-08）
)

// Config litkit 运行配置。全部经环境变量读取（FR-CONFIG-01）。
type Config struct {
	EnvFile               string // 实际加载的 .env 路径（空表示未加载文件）
	WorkDir               string
	LangDefaulted         bool     // 未显式指定语言时允许 CLI 从项目规范推断
	Lang                  string   // 默认 zh（FR-CONFIG-04）
	HTTPTimeoutMS         int      // 默认 15000
	HTTPRetries           int      // 默认 2
	DefaultMaxResults     int      // 每源默认检索条数，默认 5
	RecentYears           int      // 默认检索时间范围（最近 N 年），默认 3
	SearchMode            string   // 默认检索等级，tiab|full，默认 tiab
	SearchSources         []string // 默认检索源白名单（空=全部注册源）
	SearchExcludeSources  []string // 默认排除源（仅作用于未显式 -s 的检索）
	SearchTimeoutMS       int      // 整体检索超时（ms），默认 60000
	ProxyURL              string   // 显式代理（http/https/socks5）；空=直连并尊重标准 HTTPS_PROXY 环境变量
	OpenAlexAPIKey        string
	ContactEmail          string
	SemanticScholarAPIKey string
	PubMedAPIKey          string // 可选：PubMed 速率提升（无 key 3 req/s，有 key 10 req/s）
	IEEEAPIKey            string
	ACMAPIKey             string
	UnpaywallEmail        string // 全文 OA 解析（Unpaywall，FR-FETCH-02）
	SciHubURL             string // Sci-Hub 可选兜底镜像（默认关闭）
	FetchDownloadDir      string // 全文 PDF 落盘目录（默认 <WorkDir>/downloads；.env 中相对路径锚定该 .env 目录）
	LLMAPIKey             string // LLM 评分 API key（FR-LINT-08，全局回落）
	LLMBaseURL            string // LLM API base URL（自托管 / 代理 endpoint，全局回落）
	LLMTimeoutMS          int    // LLM 单次评分超时，默认 30000
}

// Load 发现并加载项目级 .env，返回填充好的 Config。
//
// 已存在的进程环境变量优先于 .env 文件（不覆盖已设置变量）。
func Load() (*Config, error) {
	return loadFrom(discoverProjectEnvFile())
}

// DiscoverEnvFile 按 FR-CONFIG-02 优先级查找项目级 .env 路径。
// 未找到返回空串（不视为错误）。
func DiscoverEnvFile() string {
	return discoverProjectEnvFile()
}

// discoverProjectEnvFile 查找项目级 .env（不读取全局配置，也不向父目录溯源）。
func discoverProjectEnvFile() string {
	// 1. LITKIT_ENV_FILE 显式指定
	if p := os.Getenv("LITKIT_ENV_FILE"); p != "" {
		// 显式路径必须由 loadEnvFile 校验并可报告错误，不得静默回退到其他项目配置。
		return p
	}
	// 2. WORK_DIR/.env
	if wd := os.Getenv("LITKIT_WORK_DIR"); wd != "" {
		p := filepath.Join(wd, ".env")
		if fileExists(p) {
			return p
		}
	}
	// 3. 仅当前目录；工作区不跨目录继承
	p := filepath.Join(getCwd(), ".env")
	if fileExists(p) {
		return p
	}
	return ""
}

// loadFrom 加载项目级 .env（进程环境变量最高优先）并填充 Config。
func loadFrom(projectFile string) (*Config, error) {
	fromFile, err := loadEnvFile(projectFile)
	if err != nil {
		return nil, err
	}
	cfg := &Config{
		EnvFile:               projectFile,
		WorkDir:               resolveWorkDir(os.Getenv("LITKIT_WORK_DIR"), anchorFile(projectFile, fromFile, "LITKIT_WORK_DIR")),
		LangDefaulted:         os.Getenv("LITKIT_LANG") == "",
		Lang:                  getenvDefault("LITKIT_LANG", DefaultLang),
		HTTPTimeoutMS:         getenvInt("LITKIT_HTTP_TIMEOUT_MS", DefaultHTTPTimeoutMS),
		HTTPRetries:           getenvInt("LITKIT_HTTP_RETRIES", DefaultHTTPRetries),
		DefaultMaxResults:     getenvInt("LITKIT_DEFAULT_MAX_RESULTS", DefaultMaxResults),
		RecentYears:           getenvInt("LITKIT_DEFAULT_RECENT_YEARS", DefaultRecentYears),
		SearchMode:            getenvDefault("LITKIT_DEFAULT_SEARCH_MODE", DefaultSearchMode),
		SearchSources:         SplitList(os.Getenv("LITKIT_SEARCH_SOURCES")),
		SearchExcludeSources:  SplitList(os.Getenv("LITKIT_SEARCH_EXCLUDE_SOURCES")),
		SearchTimeoutMS:       getenvInt("LITKIT_SEARCH_TIMEOUT_MS", DefaultSearchTimeoutMS),
		ProxyURL:              os.Getenv("LITKIT_PROXY_URL"),
		OpenAlexAPIKey:        strings.TrimSpace(os.Getenv("LITKIT_OPENALEX_API_KEY")),
		ContactEmail:          strings.TrimSpace(os.Getenv("LITKIT_CONTACT_EMAIL")),
		SemanticScholarAPIKey: os.Getenv("LITKIT_SEMANTIC_SCHOLAR_API_KEY"),
		PubMedAPIKey:          os.Getenv("LITKIT_PUBMED_API_KEY"),
		IEEEAPIKey:            os.Getenv("LITKIT_IEEE_API_KEY"),
		ACMAPIKey:             os.Getenv("LITKIT_ACM_API_KEY"),
		UnpaywallEmail:        os.Getenv("LITKIT_UNPAYWALL_EMAIL"),
		SciHubURL:             strings.TrimSpace(os.Getenv("LITKIT_SCI_HUB_URL")),
		FetchDownloadDir:      resolveDir(os.Getenv("LITKIT_FETCH_DOWNLOAD_DIR"), anchorFile(projectFile, fromFile, "LITKIT_FETCH_DOWNLOAD_DIR")),
		LLMAPIKey:             os.Getenv("LITKIT_LLM_API_KEY"),
		LLMBaseURL:            os.Getenv("LITKIT_LLM_BASE_URL"),
		LLMTimeoutMS:          getenvInt("LITKIT_LLM_TIMEOUT_MS", DefaultLLMTimeoutMS),
	}
	cfg.normalize()
	// 未显式配置工作目录时默认当前目录：工作区不向父级继承。
	if cfg.WorkDir == "" {
		if cwd, err := os.Getwd(); err == nil {
			cfg.WorkDir = cwd
		}
	}
	return cfg, nil
}

// normalize 校验并钳制配置值：非法值回落默认，避免单个笔误让命令在运行期
// 以误导性的参数错误失败（如负的 RecentYears 会让每次 search 报 --years 非法），
// 或让超时类配置静默失效（非正超时 = 立即过期 / 无超时）。
func (c *Config) normalize() {
	if c.Lang != langZH && c.Lang != langEN {
		c.Lang = DefaultLang
	}
	if c.SearchMode != searchModeTiab && c.SearchMode != searchModeFull {
		c.SearchMode = DefaultSearchMode
	}
	if c.DefaultMaxResults <= 0 {
		c.DefaultMaxResults = DefaultMaxResults
	}
	if c.RecentYears < 0 {
		c.RecentYears = DefaultRecentYears
	}
	if c.SearchTimeoutMS <= 0 {
		c.SearchTimeoutMS = DefaultSearchTimeoutMS
	}
	// 负重试次数会使 httpclient 重试循环不执行而返回 nil 响应
	if c.HTTPRetries < 0 {
		c.HTTPRetries = 0
	}
	if c.HTTPTimeoutMS <= 0 {
		c.HTTPTimeoutMS = DefaultHTTPTimeoutMS
	}
	if c.LLMTimeoutMS <= 0 {
		c.LLMTimeoutMS = DefaultLLMTimeoutMS
	}
}

// DownloadDir 返回全文 PDF 落盘目录：显式配置优先，否则 <WorkDir>/downloads。
// WorkDir 也为空时返回空串（调用方自行跳过）。
func (c *Config) DownloadDir() string {
	if c.FetchDownloadDir != "" {
		return c.FetchDownloadDir
	}
	if c.WorkDir != "" {
		return filepath.Join(c.WorkDir, "downloads")
	}
	return ""
}

// loadEnvFile 加载项目级 .env，且不覆盖已存在的进程环境变量。
// 只导出 LITKIT_ 前缀的键：项目 .env 可能同时存放其他工具的密钥，
// 全量 os.Setenv 会把它们提升为进程环境变量并传给子进程（pandoc 等）。
// 返回实际由该文件设置成功的键集合（用于判断相对路径应锚定到 .env 还是 cwd）。
// 兼容 Windows 记事本 / PowerShell 5 保存的 UTF-8 BOM（否则首个键名会被污染）。
func loadEnvFile(f string) (map[string]bool, error) {
	fromFile := map[string]bool{}
	if f == "" {
		return fromFile, nil
	}
	data, err := os.ReadFile(f)
	if err != nil {
		return nil, fmt.Errorf("load .env %q: %w", f, err)
	}
	text := strings.TrimPrefix(string(data), "\uFEFF")
	kv, err := godotenv.Unmarshal(text)
	if err != nil {
		// godotenv 的错误可能含整行凭据。
		return nil, fmt.Errorf("load .env %q: 格式错误，请检查变量名、等号与引号", f)
	}
	for k, v := range kv {
		if !strings.HasPrefix(strings.ToUpper(k), envPrefix) {
			continue // 非 litkit 配置：不注入进程环境，避免密钥外泄
		}
		if _, ok := os.LookupEnv(k); ok {
			continue
		}
		if err := os.Setenv(k, v); err != nil {
			return nil, fmt.Errorf("set env %s: %w", k, err)
		}
		fromFile[k] = true
	}
	return fromFile, nil
}

// anchorFile 返回相对路径应锚定的 .env 路径：仅当该键实际来自 .env 时返回，
// 否则返回空串，让进程环境变量中的相对值继续按 cwd 解析（符合环境变量语义）。
func anchorFile(projectFile string, fromFile map[string]bool, key string) string {
	if fromFile[key] {
		return projectFile
	}
	return ""
}

// resolveWorkDir 把 .env 声明的相对工作目录锚定到该 .env 所在目录；
// 进程环境变量中的相对值仍按 cwd 解析（符合环境变量语义）。
func resolveWorkDir(wd, envFile string) string {
	return resolveDir(wd, envFile)
}

// resolveDir 把相对路径锚定到 envFile 所在目录（envFile 为空时按 cwd）；
// 空值或绝对路径原样返回。
func resolveDir(p, envFile string) string {
	if p == "" || filepath.IsAbs(p) {
		return p
	}
	base := getCwd()
	if envFile != "" {
		base = filepath.Dir(envFile)
	}
	if abs, err := filepath.Abs(base); err == nil {
		base = abs
	}
	return filepath.Clean(filepath.Join(base, p))
}

// SplitList 解析逗号分隔列表：trim、去掉空项、按出现顺序去重。
// 同时供 CLI 解析 -s / --rule 等逗号分隔参数复用。
func SplitList(s string) []string {
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	seen := make(map[string]struct{}, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if _, ok := seen[p]; ok {
			continue
		}
		seen[p] = struct{}{}
		out = append(out, p)
	}
	return out
}

func fileExists(p string) bool {
	info, err := os.Stat(p)
	return err == nil && !info.IsDir()
}

// LLMCredentials 按模型 ID 解析该模型的 API key 与 base URL（FR-LINT-08）。
//
// 命名约定：模型 ID 归一化（大写、非字母数字转下划线）后查
// LITKIT_LLM_API_KEY_<ID> / LITKIT_LLM_BASE_URL_<ID>；
// 未设置时回落全局 LITKIT_LLM_API_KEY / LITKIT_LLM_BASE_URL。
// 例：deepseek-chat → LITKIT_LLM_API_KEY_DEEPSEEK_CHAT。
func (c *Config) LLMCredentials(modelID string) (apiKey, baseURL string) {
	norm := normalizeModelID(modelID)
	apiKey = os.Getenv("LITKIT_LLM_API_KEY_" + norm)
	if apiKey == "" {
		apiKey = c.LLMAPIKey
	}
	baseURL = os.Getenv("LITKIT_LLM_BASE_URL_" + norm)
	if baseURL == "" {
		baseURL = c.LLMBaseURL
	}
	return apiKey, baseURL
}

// normalizeModelID 模型 ID → env 变量后缀（大写，非字母数字转下划线）。
// 例：gpt-4o → GPT_4O；qwen-plus → QWEN_PLUS。
func normalizeModelID(id string) string {
	up := strings.ToUpper(id)
	return strings.Map(func(r rune) rune {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			return r
		}
		return '_'
	}, up)
}

func getCwd() string {
	wd, err := os.Getwd()
	if err != nil {
		return "."
	}
	return wd
}

func getenvDefault(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func getenvInt(key string, def int) int {
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}
