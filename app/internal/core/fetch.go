// fetch.go 全文获取：Unpaywall OA 优先 → Sci-Hub 兜底 → 本地抽取缓存（FR-FETCH）。
//
// 流程（FR-FETCH-01/04）：
//  1. 按 cite_key / DOI 定位库内论文；库中已有全文缓存直接返回（Via=cache，零网络）。
//  2. Unpaywall 按 DOI 解析最佳 OA PDF URL（需 LITKIT_UNPAYWALL_EMAIL，FR-FETCH-02）。
//  3. Unpaywall 未命中则 Sci-Hub 兜底（默认开启，URL 可配；失败静默降级，FR-FETCH-03）。
//  4. 下载 PDF → 落盘 <downloadDir>/<citeKey>.pdf。
//  5. 纯 Go 抽取全文（ledongthuc/pdf，FR-FETCH-05）；扫描版 PDF 返回空文本，
//     以已落盘 PDF 作为缓存凭证，避免重复下载。
//  6. 全文写入库（papers.fulltext，FR-FETCH-04），后续 Fetch 命中缓存。
//
// Sci-Hub 失败静默：任何一步失败仅跳过该源，不中断整体流程；仅当两个源都未命中时返回错误。

package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/ledongthuc/pdf"

	"litkit/internal/model"
	"litkit/internal/storage"
	"litkit/internal/util/httpclient"
)

// FetchResult 全文获取结果（FR-FETCH-01）。
type FetchResult struct {
	CiteKey  string `json:"citeKey"`
	PdfPath  string `json:"pdfPath,omitempty"` // PDF 落盘路径（缓存命中且无本地 PDF 时为空）
	Fulltext string `json:"fulltext"`
	Via      string `json:"via"` // cache | unpaywall | scihub
}

// FulltextFetcher 全文获取器（FR-FETCH）。依赖注入 httpclient.Client 与存储，便于测试。
type FulltextFetcher struct {
	store          *storage.Store
	client         *httpclient.Client
	pdfClient      *httpclient.Client // 第三方 PDF 直链专用：默认启用 SSRF 防护
	unpaywallBase  string             // 测试可覆盖，默认 https://api.unpaywall.org/v2
	unpaywallEmail string             // 无 email 时跳过 Unpaywall（FR-FETCH-02）
	sciHubBase     string             // 兜底镜像，默认来自 config（https://sci-hub.se）
	downloadDir    string             // PDF 落盘目录，默认 <WorkDir>/downloads
}

const (
	defaultUnpaywallBase = "https://api.unpaywall.org/v2"
	defaultSciHubBase    = "https://sci-hub.se"

	// 目录与文件权限（仅所有者读写/执行）。
	dirPerm  = 0o700
	filePerm = 0o600
)

// fetchUserAgent 全文获取 User-Agent（Unpaywall 要求 UA 含联系邮箱）。
const fetchUserAgent = "litkit/0.1 (https://github.com/litkit/litkit)"

// browserUA Sci-Hub 等对默认 UA 有反爬，用浏览器 UA 降低失败率（旧实现同策略）。
const browserUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0 Safari/537.36"

// NewFulltextFetcher 创建全文获取器。
func NewFulltextFetcher(store *storage.Store, client *httpclient.Client, unpaywallEmail, sciHubURL, downloadDir string) *FulltextFetcher {
	if sciHubURL == "" {
		sciHubURL = defaultSciHubBase
	}
	return &FulltextFetcher{
		store:          store,
		client:         client,
		pdfClient:      client.WithSSRFProtection(),
		unpaywallBase:  defaultUnpaywallBase,
		unpaywallEmail: strings.TrimSpace(unpaywallEmail),
		sciHubBase:     strings.TrimRight(sciHubURL, "/"),
		downloadDir:    downloadDir,
	}
}

// Fetch 取回论文全文：ref 为 cite_key（3–5 位字母）或 DOI。
//
// 返回 (nil, error) 表示库中无此论文 / 无 DOI / 两个源均未命中 / 下载或抽取失败。
// 抽取失败不删除已落盘 PDF（FR-FETCH-05）。
func (f *FulltextFetcher) Fetch(ctx context.Context, ref string) (*FetchResult, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil, errors.New("fetch: ref 为空")
	}
	p, err := f.lookup(ref)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, fmt.Errorf("fetch: 库中未找到论文 %q（请先 search/metadata 入库）", ref)
	}

	// 全文缓存命中：直接返回，零网络（FR-FETCH-04）
	if ft, err := f.store.GetFulltext(p.CiteKey); err == nil {
		if strings.TrimSpace(ft) != "" {
			return &FetchResult{CiteKey: p.CiteKey, Fulltext: ft, Via: "cache"}, nil
		}
		// 扫描版 PDF 抽取成功但无文本层：以已记录的 PDF 直链 + 落盘文件作为缓存凭证，
		// 避免每次 fetch 重复下载（PdfURL 仅在抽取成功后写入，抽取失败仍会重试）。
		if p.PdfURL != "" {
			if path := PDFPath(f.downloadDir, p.CiteKey); path != "" {
				if st, statErr := os.Stat(path); statErr == nil && st.Size() > 0 {
					return &FetchResult{CiteKey: p.CiteKey, PdfPath: path, Fulltext: ft, Via: "cache"}, nil
				}
			}
		}
	}

	if p.DOI == "" {
		return nil, fmt.Errorf("fetch: 论文 %s 无 DOI，Unpaywall/Sci-Hub 均需 DOI", p.CiteKey)
	}

	// 1) Unpaywall OA 优先（FR-FETCH-02）
	pdfURL, via := "", ""
	unpayURL, unpayReason := f.resolveUnpaywallWithReason(ctx, p.DOI)
	if unpayURL != "" {
		pdfURL, via = unpayURL, "unpaywall"
	} else {
		// 2) Sci-Hub 兜底（FR-FETCH-03）：继续尝试并记录失败原因
		sciURL, sciReason := f.resolveSciHubWithReason(ctx, p.DOI)
		if sciURL != "" {
			pdfURL, via = sciURL, "scihub"
		} else {
			return nil, fmt.Errorf("fetch: 未找到可用 PDF：Unpaywall（%s）；Sci-Hub（%s）", unpayReason, sciReason)
		}
	}

	pdfPath, err := f.downloadPDF(ctx, pdfURL, p.CiteKey)
	if err != nil {
		return nil, fmt.Errorf("fetch: 下载 PDF 失败: %w", err)
	}

	text, err := f.extractText(pdfPath)
	if err != nil {
		// 抽取失败不删除已落盘 PDF（FR-FETCH-05）
		return nil, fmt.Errorf("fetch: 抽取全文失败（PDF 已保存至 %s）: %w", pdfPath, err)
	}
	// 抽取成功（可能为空文本——扫描版 PDF 无文本层），全文缓存入库。
	// 写入失败必须上报：否则调用方以为缓存成功，后续 fetch 会重复下载并覆盖同一 PDF。
	if err := f.store.SetFulltext(p.CiteKey, text); err != nil {
		return nil, fmt.Errorf("fetch: 全文已抽取（PDF 已保存至 %s），但缓存入库失败: %w", pdfPath, err)
	}
	if err := f.store.SetPDFURL(p.CiteKey, pdfURL); err != nil {
		return nil, fmt.Errorf("fetch: PDF 已保存至 %s，但记录 PDF 地址失败: %w", pdfPath, err)
	}

	return &FetchResult{CiteKey: p.CiteKey, PdfPath: pdfPath, Fulltext: text, Via: via}, nil
}

// lookup 定位论文：3–5 位纯字母视为 cite_key，否则按 DOI 查询。
func (f *FulltextFetcher) lookup(ref string) (*model.Paper, error) {
	if len(ref) >= 3 && len(ref) <= 5 && isAlphaOnly(ref) {
		if p, err := f.store.GetByCiteKey(ref); err != nil {
			return nil, fmt.Errorf("fetch: 按 cite_key 查询: %w", err)
		} else if p != nil {
			return p, nil
		}
	}
	p, err := f.store.GetByDOI(ref)
	if err != nil {
		return nil, fmt.Errorf("fetch: 按 DOI 查询: %w", err)
	}
	return p, nil
}

func isAlphaOnly(s string) bool {
	for _, r := range s {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') {
			return false
		}
	}
	return true
}

// ---- Unpaywall（FR-FETCH-02）----

// unpaywallResponse Unpaywall API v2 响应（仅解析所需字段）。
type unpaywallResponse struct {
	IsOA           bool                `json:"is_oa"`
	BestOALocation *unpaywallLocation  `json:"best_oa_location"`
	OALocations    []unpaywallLocation `json:"oa_locations"`
}

type unpaywallLocation struct {
	URL       string `json:"url"`
	URLForPDF string `json:"url_for_pdf"`
}

// resolveUnpaywallWithReason 按 DOI 解析最佳 OA PDF URL；无 email / 非 OA / 请求失败返回空串，并额外返回失败原因（诊断用，FR-FETCH 可诊断性）。
func (f *FulltextFetcher) resolveUnpaywallWithReason(ctx context.Context, doi string) (string, string) {
	if f.unpaywallBase == "" {
		return "", "Unpaywall 未配置基址"
	}
	if f.unpaywallEmail == "" {
		return "", "未设置 LITKIT_UNPAYWALL_EMAIL（已跳过 Unpaywall）"
	}
	u := f.unpaywallBase + "/" + url.PathEscape(doi) + "?email=" + url.QueryEscape(f.unpaywallEmail)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return "", fmt.Sprintf("Unpaywall 构造请求失败：%v", err)
	}
	req.Header.Set("User-Agent", fetchUserAgent)
	resp, err := f.client.Do(ctx, req)
	if err != nil {
		return "", fmt.Sprintf("Unpaywall 请求失败：%v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Sprintf("Unpaywall HTTP %d", resp.StatusCode)
	}
	data, err := readLimited(resp.Body, maxMetaBytes)
	if err != nil {
		return "", fmt.Sprintf("Unpaywall 读取响应失败：%v", err)
	}
	var r unpaywallResponse
	if err := json.Unmarshal(data, &r); err != nil {
		return "", fmt.Sprintf("Unpaywall 响应解析失败：%v", err)
	}
	if loc := r.BestOALocation; loc != nil {
		if u := pickPDFURL(loc.URLForPDF, loc.URL); u != "" {
			return u, ""
		}
	}
	for _, loc := range r.OALocations {
		if u := pickPDFURL(loc.URLForPDF, loc.URL); u != "" {
			return u, ""
		}
	}
	return "", "Unpaywall 无可用 OA PDF 链接"
}

// pickPDFURL 优先取 url_for_pdf，回退 url。
func pickPDFURL(pdfURL, pageURL string) string {
	if u := strings.TrimSpace(pdfURL); u != "" {
		return u
	}
	return strings.TrimSpace(pageURL)
}

// ---- Sci-Hub 兜底（FR-FETCH-03）----

// resolveSciHubWithReason 按 DOI 请求 Sci-Hub 页面并解析出 PDF 直链；失败返回空串并额外返回失败原因（诊断用，FR-FETCH 可诊断性）。
func (f *FulltextFetcher) resolveSciHubWithReason(ctx context.Context, doi string) (string, string) {
	if f.sciHubBase == "" {
		return "", "Sci-Hub 未配置基址"
	}
	u := f.sciHubBase + "/" + url.PathEscape(doi)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return "", fmt.Sprintf("Sci-Hub 构造请求失败：%v", err)
	}
	req.Header.Set("User-Agent", browserUA)
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	req.Header.Set("Referer", f.sciHubBase)
	resp, err := f.client.Do(ctx, req)
	if err != nil {
		return "", fmt.Sprintf("Sci-Hub 请求失败：%v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Sprintf("Sci-Hub HTTP %d", resp.StatusCode)
	}
	body, err := readLimited(resp.Body, maxMetaBytes)
	if err != nil {
		return "", fmt.Sprintf("Sci-Hub 读取响应失败：%v", err)
	}
	if strings.Contains(strings.ToLower(string(body)), "article not found") {
		return "", "Sci-Hub 未收录该文献（article not found）"
	}
	if u = extractPDFURLFromHTML(string(body), f.sciHubBase); u == "" {
		return "", "Sci-Hub 页面未解析出 PDF 直链"
	}
	return u, ""
}

// pdfURLEmbedRe 匹配 <embed type="application/pdf" src="...">。
var pdfURLEmbedRe = regexp.MustCompile(`(?is)<embed[^>]+src=["']([^"']+)["']`)

// pdfURLIframeRe 匹配 <iframe src="...">。
var pdfURLIframeRe = regexp.MustCompile(`(?is)<iframe[^>]+src=["']([^"']+)["']`)

// pdfURLButtonRe 匹配按钮 onclick 中的 location.href='...'。
var pdfURLButtonRe = regexp.MustCompile(`(?i)location\.href=['"]([^'"]+)['"]`)

// pdfURLLinkRe 匹配含 pdf 的 <a href="...">。
var pdfURLLinkRe = regexp.MustCompile(`(?is)<a[^>]+href=["']([^"']*pdf[^"']*)["']`)

// extractPDFURLFromHTML 从 Sci-Hub 页面提取 PDF 直链（embed → iframe → button → a）。
// base 用于补全协议相对（//）与站内相对（/）URL；未找到返回空串。
func extractPDFURLFromHTML(html, base string) string {
	base = strings.TrimRight(base, "/")
	rems := []*regexp.Regexp{pdfURLEmbedRe, pdfURLIframeRe, pdfURLButtonRe, pdfURLLinkRe}
	for _, re := range rems {
		m := re.FindStringSubmatch(html)
		if len(m) < 2 {
			continue
		}
		if u := normalizeSciHubURL(strings.TrimSpace(m[1]), base); u != "" {
			return u
		}
	}
	return ""
}

// normalizeSciHubURL 补全 //、/、相对路径为绝对 URL；非 http(s) 协议丢弃。
func normalizeSciHubURL(u, base string) string {
	u = strings.TrimSpace(u)
	switch {
	case strings.HasPrefix(u, "//"):
		return "https:" + u
	case strings.HasPrefix(u, "/"):
		return base + u
	case strings.HasPrefix(u, "http://"), strings.HasPrefix(u, "https://"):
		return u
	}
	return ""
}

// ---- 下载与抽取 ----

// 单次下载与抽取的字节上限（防超大响应 / PDF bomb 耗尽内存与磁盘）。
const (
	maxPDFBytes      = 50 << 20
	maxFulltextBytes = 20 << 20
	maxMetaBytes     = 5 << 20 // Unpaywall/Sci-Hub 元数据与页面响应上限
)

// readLimited 读取至多 limit 字节；超出返回错误而非静默截断。
func readLimited(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("响应体超过上限 %d 字节", limit)
	}
	return data, nil
}

// downloadPDF 下载 PDF 并落盘为 <downloadDir>/<citeKey>.pdf；返回落盘路径。
func (f *FulltextFetcher) downloadPDF(ctx context.Context, pdfURL, citeKey string) (string, error) {
	if err := os.MkdirAll(f.downloadDir, dirPerm); err != nil {
		return "", fmt.Errorf("创建下载目录: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, pdfURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", browserUA)
	req.Header.Set("Accept", "application/pdf,*/*")
	resp, err := f.pdfClient.Do(ctx, req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > maxPDFBytes {
		return "", fmt.Errorf("PDF 大小 %d 超过上限 %d 字节", resp.ContentLength, maxPDFBytes)
	}
	data, err := readLimited(resp.Body, maxPDFBytes)
	if err != nil {
		return "", err
	}
	if !looksLikePDF(data) {
		return "", errors.New("响应内容不是 PDF")
	}
	path := PDFPath(f.downloadDir, citeKey)
	if path == "" {
		return "", errors.New("未配置 PDF 落盘目录")
	}
	// 原子落盘：先写同目录临时文件再 rename，避免并发/中断留下半截 PDF 被当成有效缓存。
	if err := writeFetchedFile(path, data); err != nil {
		return "", err
	}
	return path, nil
}

// PDFPath 返回某 citeKey 的全文 PDF 落盘路径（fetch 与 lib rm 共用同一命名约定）。
// downloadDir 为空返回空串。
func PDFPath(downloadDir, citeKey string) string {
	if strings.TrimSpace(downloadDir) == "" {
		return ""
	}
	return filepath.Join(downloadDir, citeKey+".pdf")
}

// writeFetchedFile 以临时文件 + rename 原子写入，失败时清理临时文件。
func writeFetchedFile(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".litkit-fetch-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(filePerm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

// looksLikePDFCheckSize 检查 PDF 魔数时读取的头部最大字节数。
const looksLikePDFCheckSize = 1024

// looksLikePDF 检查响应体头部是否含 %PDF 魔数（比 Content-Type 更可靠）。
func looksLikePDF(data []byte) bool {
	head := data
	if len(head) > looksLikePDFCheckSize {
		head = head[:looksLikePDFCheckSize]
	}
	return bytes.Contains(head, []byte("%PDF"))
}

// extractText 用 ledongthuc/pdf 抽取 PDF 全文（FR-FETCH-05）。
// 扫描版 PDF（无文本层）返回空文本，不视为错误。
// 超长文本按 maxFulltextBytes 截断：报错会让已落盘 PDF 每次重下（无缓存凭证）。
func (f *FulltextFetcher) extractText(pdfPath string) (text string, err error) {
	// ledongthuc/pdf 对畸形/截断 PDF 可能 panic：转成错误，避免整个命令崩溃。
	defer func() {
		if rec := recover(); rec != nil {
			text, err = "", fmt.Errorf("PDF 解析失败（文件可能损坏）: %v", rec)
		}
	}()
	fh, reader, err := pdf.Open(pdfPath)
	if err != nil {
		return "", err
	}
	defer func() { _ = fh.Close() }()
	b, err := reader.GetPlainText()
	if err != nil {
		return "", err
	}
	data, err := io.ReadAll(io.LimitReader(b, maxFulltextBytes))
	if err != nil {
		return "", err
	}
	// 截断可能落在多字节字符中间：丢弃非法尾字节，避免下游出现乱码。
	return strings.TrimSpace(strings.ToValidUTF8(string(data), "")), nil
}
