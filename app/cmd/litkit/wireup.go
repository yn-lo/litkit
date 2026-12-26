// wireup.go 在 CLI 入口层组装依赖：config → registry/store/searcher。
//
// 入口层负责依赖注入（boundaries.md）；业务逻辑全部下沉 internal/core。
// 文献库按需打开：只读命令（rules/styles/export/--help 等）不创建库文件、
// 不触发 schema 迁移，避免并行调用时无谓争锁。
package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"litkit/internal/config"
	"litkit/internal/core"
	"litkit/internal/lint"
	"litkit/internal/sources"
	"litkit/internal/storage"
	"litkit/internal/util/httpclient"
)

// errNoWorkDir 无法确定工作目录（当前目录不可读）时的公共错误。
// 工作目录默认当前目录；显式 LITKIT_WORK_DIR 可覆盖。
var errNoWorkDir = errors.New(`无法确定工作目录（当前目录不可读）。
  请显式指定后重跑，例如：
    PowerShell: $env:LITKIT_WORK_DIR = "<项目目录>"; litkit init --type empirical --lang zh
    bash:       LITKIT_WORK_DIR="<项目目录>" litkit init --type empirical --lang zh
  工作目录默认当前目录；.env 只在当前目录查找，不向父级溯源。`)

// deps 持有一次 CLI 调用所需的全部依赖。
type deps struct {
	cfg      *config.Config
	registry *sources.Registry
	client   *httpclient.Client
	fetcher  *core.MetadataFetcher // 标识符反查（metadata/manuscript 用）

	storeOnce sync.Once
	store     *storage.Store
	storeErr  error
}

// Store 返回本地文献库；仅首次调用时打开（未设置工作目录或打开失败返回 nil）。
func (d *deps) Store() *storage.Store {
	if d.store != nil {
		return d.store // 测试注入或已打开
	}
	d.storeOnce.Do(func() {
		if d.cfg == nil || d.cfg.WorkDir == "" {
			return
		}
		s, err := storage.Open(storage.DBPath(d.cfg.WorkDir))
		if err != nil {
			d.storeErr = fmt.Errorf("文献库初始化失败: %w", err)
			return
		}
		d.store = s
	})
	return d.store
}

// OpenStore 返回本地文献库；未配置工作目录或打开失败时返回明确错误。
func (d *deps) OpenStore() (*storage.Store, error) {
	st := d.Store()
	if st == nil {
		if d.storeErr != nil {
			return nil, d.storeErr
		}
		return nil, noStoreError()
	}
	return st, nil
}

// Searcher 构造正式检索器；文献库不可用时返回错误，不得静默退化为不入库。
func (d *deps) Searcher() (*core.Searcher, error) {
	st, err := d.OpenStore()
	if err != nil {
		return nil, err
	}
	return core.NewSearcher(d.registry, st, d.cfg.DefaultMaxResults, d.cfg.SearchTimeoutMS), nil
}

// Fulltext 构造全文获取器；文献库不可用时返回错误。
func (d *deps) Fulltext() (*core.FulltextFetcher, error) {
	st, err := d.OpenStore()
	if err != nil {
		return nil, err
	}
	return core.NewFulltextFetcher(st, d.client, d.cfg.UnpaywallEmail, d.cfg.SciHubURL, d.cfg.DownloadDir()), nil
}

// Close 释放依赖持有的资源（文献库连接）。
func (d *deps) Close() {
	if d.store != nil {
		_ = d.store.Close()
	}
}

// loadDeps 加载配置并组装依赖；配置错误直接返回，避免丢失密钥、代理和工作目录后静默运行。
// 文献库延迟到命令实际需要时再打开。
func loadDeps() (*deps, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, fmt.Errorf("配置加载失败: %w", err)
	}
	// 显式代理（LITKIT_PROXY_URL）：入口层一次性解析校验，非法时仅允许本地操作
	proxy, perr := httpclient.ParseProxyURL(cfg.ProxyURL)
	if perr != nil {
		fmt.Fprintf(os.Stderr, "litkit: LITKIT_PROXY_URL: %v\n", perr)
	}
	client := httpclient.New(httpclient.Options{
		TimeoutMS:  cfg.HTTPTimeoutMS,
		MaxRetries: cfg.HTTPRetries,
		Proxy:      proxy,
	})
	registry := sources.NewDefaultRegistry(cfg, proxy)
	fetcher := core.NewMetadataFetcher(client)
	fetcher.Registry = registry
	return &deps{
		cfg:      cfg,
		registry: registry,
		client:   client,
		fetcher:  fetcher,
	}, nil
}

// requireWorkDir 校验工作目录可用；仅在当前目录不可读时返回 errNoWorkDir（FR-LIB-03）。
func requireWorkDir(cfg *config.Config) error {
	if cfg.WorkDir == "" {
		return errNoWorkDir
	}
	return nil
}

// configuredLang 保留“未指定”，供 verify、fix 按类型选择项目规范。
func configuredLang(cfg *config.Config) string {
	if cfg != nil && !cfg.LangDefaulted {
		return cfg.Lang
	}
	return ""
}

// defaultLang 用于无需选择论文类型的命令，多种语言共存时回落默认值。
func defaultLang(cfg *config.Config) string {
	if lang := configuredLang(cfg); lang != "" {
		return lang
	}
	if cfg == nil || cfg.WorkDir == "" {
		return config.DefaultLang
	}
	types, _ := lint.ListPaperTypes(cfg.WorkDir)
	var lang string
	for _, dir := range types {
		_, lng, _ := strings.Cut(dir, "-")
		if lng != lint.LangEN && lng != lint.LangZH {
			continue
		}
		if lang != "" && lang != lng {
			return config.DefaultLang
		}
		lang = lng
	}
	if lang != "" {
		return lang
	}
	return config.DefaultLang
}

// userStylesDir 返回用户 CSL 样式目录（WORK_DIR/styles）；未设置工作目录时为空。
func userStylesDir(cfg *config.Config) string {
	if cfg == nil || cfg.WorkDir == "" {
		return ""
	}
	return filepath.Join(cfg.WorkDir, "styles")
}

// readFileTrimBOM 读取文本文件并去除 UTF-8 BOM（Windows 记事本 / PowerShell 5 常见）。
// 所有面向用户的文本输入统一走此函数，避免 BOM 泄漏到产物或解析失败。
func readFileTrimBOM(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF}), nil
}

// readInputTrimBOM 读取 path（"-" 表示 stdin）并去除 UTF-8 BOM。
func readInputTrimBOM(path string) ([]byte, error) {
	if path != "-" {
		return readFileTrimBOM(path)
	}
	data, err := io.ReadAll(os.Stdin)
	if err != nil {
		return nil, err
	}
	return bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF}), nil
}
