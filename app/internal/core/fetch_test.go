package core

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"litkit/internal/model"
	"litkit/internal/storage"
	"litkit/internal/util/httpclient"
)

// buildMinimalPDF 生成单页、含指定文本的最小 PDF（text extraction 测试 fixture）。
// 动态构建以保证 xref 偏移精确（rsc/pdf 系解析器依赖 xref 表）。
func buildMinimalPDF(text string) []byte {
	content := "BT /F1 24 Tf 100 700 Td (" + text + ") Tj ET"
	stream := "stream\n" + content + "\nendstream"
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
		"<< /Length " + strconv.Itoa(len(content)) + " >>\n" + stream,
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, "%%PDF-1.4\n")
	offsets := make([]int, len(objs))
	for i, o := range objs {
		offsets[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xrefPos := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n", len(objs)+1)
	fmt.Fprintf(&b, "0000000000 65535 f \n")
	for _, off := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xrefPos)
	return b.Bytes()
}

// fetchTestEnv 组合 httptest server + Fetcher + 库。
type fetchTestEnv struct {
	srv        *httptest.Server
	fetcher    *FulltextFetcher
	store      *storage.Store
	upCount    int // Unpaywall 请求计数
	sciCount   int // Sci-Hub 请求计数
	pdfCount   int // PDF 下载请求计数
	paperBytes []byte
}

func newFetchTestEnv(t *testing.T, store *storage.Store) *fetchTestEnv {
	t.Helper()
	env := &fetchTestEnv{store: store}
	mux := http.NewServeMux()
	mux.HandleFunc("/unpaywall/", func(w http.ResponseWriter, r *http.Request) {
		env.upCount++
		doi := strings.TrimPrefix(r.URL.Path, "/unpaywall/")
		if strings.HasPrefix(doi, "10.404") {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		switch doi {
		case "10.1/retry":
			writeJSON(w, map[string]any{
				"best_oa_location": map[string]any{"url_for_pdf": env.srv.URL + "/landing"},
				"oa_locations":     []map[string]any{{"url_for_pdf": env.srv.URL + "/html"}, {"url_for_pdf": env.srv.URL + "/pdf/paper.pdf"}},
			})
		case "10.1/oa":
			writeJSON(w, map[string]any{
				"is_oa": true,
				"best_oa_location": map[string]any{
					"url":         env.srv.URL + "/landing",
					"url_for_pdf": env.srv.URL + "/pdf/paper.pdf",
				},
			})
		default: // 无 OA
			writeJSON(w, map[string]any{"is_oa": false, "best_oa_location": nil, "oa_locations": []any{}})
		}
	})
	mux.HandleFunc("/scihub/", func(w http.ResponseWriter, r *http.Request) {
		env.sciCount++
		doi := strings.TrimPrefix(r.URL.Path, "/scihub/")
		if strings.HasPrefix(doi, "10.404") {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprintf(w, `<html><embed type="application/pdf" src="%s/pdf/paper.pdf"></html>`, env.srv.URL)
	})
	mux.HandleFunc("/html", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<html>landing</html>"))
	})
	mux.HandleFunc("/pdf/paper.pdf", func(w http.ResponseWriter, r *http.Request) {
		env.pdfCount++
		w.Header().Set("Content-Type", "application/pdf")
		_, _ = w.Write(env.paperBytes)
	})
	env.srv = httptest.NewServer(mux)
	t.Cleanup(env.srv.Close)
	env.paperBytes = buildMinimalPDF("Hello PDF")
	client := httpclient.New(httpclient.Options{TimeoutMS: 5000})
	env.fetcher = &FulltextFetcher{
		store:          store,
		client:         client,
		pdfClient:      client.WithSSRFProtection("127.0.0.1"),
		unpaywallBase:  env.srv.URL + "/unpaywall",
		unpaywallEmail: "test@example.com",
		sciHubBase:     env.srv.URL + "/scihub",
		downloadDir:    t.TempDir(),
	}
	return env
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// newFetchTestStore 打开临时库（core 包测试用），测试结束自动关闭。
func newFetchTestStore(t *testing.T) *storage.Store {
	t.Helper()
	s, err := storage.Open(filepath.Join(t.TempDir(), "litkit.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// insertPaper 入库一篇带 DOI 的论文，返回 citeKey。
func insertPaper(t *testing.T, s *storage.Store, doi string) string {
	t.Helper()
	citeKey, _, err := s.UpsertPaper(model.Paper{
		Title: "Test Paper", DOI: doi, Abstract: "abstract", Source: "fake",
	})
	if err != nil {
		t.Fatalf("UpsertPaper: %v", err)
	}
	return citeKey
}

func TestFetch_LookupAcceptsThreeToFiveLetterCiteKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), "litkit.db")
	s, err := storage.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	for _, key := range []string{"Abc", "aBcD", "AbCdE"} {
		oldKey := insertPaper(t, s, "10.1/"+key)
		if _, err := db.Exec(`UPDATE papers SET cite_key = ? WHERE cite_key = ?`, key, oldKey); err != nil {
			t.Fatal(err)
		}
		f := &FulltextFetcher{store: s}
		p, err := f.lookup(strings.ToLower(key))
		if err != nil || p == nil || p.CiteKey != key {
			t.Errorf("lookup(%q) = %+v, %v; want citeKey %q", key, p, err, key)
		}
	}
}

// ---- 抽取（FR-FETCH-05）----

func TestExtractTextFromMinimalPDF(t *testing.T) {
	text, err := extractText(buildMinimalPDF("Hello PDF"))
	if err != nil {
		t.Fatalf("extractText: %v", err)
	}
	if !strings.Contains(text, "Hello PDF") {
		t.Fatalf("应抽取到 Hello PDF，got %q", text)
	}
}

// TestExtractText_CorruptPDFDoesNotPanic：畸形 PDF 应返回错误而非让进程崩溃。
func TestExtractText_CorruptPDFDoesNotPanic(t *testing.T) {
	if _, err := extractText([]byte("%PDF-1.4\n1 0 obj\n<< >>\nendobj\ntrailer\n")); err == nil {
		t.Fatal("畸形 PDF 应返回错误")
	}
}

// ---- 缓存命中（FR-FETCH-04）----

func TestFetch_CacheHitNoNetwork(t *testing.T) {
	s := newFetchTestStore(t)
	env := newFetchTestEnv(t, s)
	citeKey := insertPaper(t, s, "10.1/oa")
	if err := s.SetFulltext(citeKey, "cached full text"); err != nil {
		t.Fatalf("SetFulltext: %v", err)
	}
	res, err := env.fetcher.Fetch(t.Context(), citeKey)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if res.Via != "cache" || res.Fulltext != "cached full text" {
		t.Fatalf("缓存命中应直接返回，got %+v", res)
	}
	if env.upCount != 0 || env.sciCount != 0 || env.pdfCount != 0 {
		t.Fatalf("缓存命中不应发起任何网络请求，up=%d sci=%d pdf=%d", env.upCount, env.sciCount, env.pdfCount)
	}
}

// ---- Unpaywall OA（FR-FETCH-02）----

func TestFetch_UnpaywallDownloadsAndCaches(t *testing.T) {
	s := newFetchTestStore(t)
	env := newFetchTestEnv(t, s)
	citeKey := insertPaper(t, s, "10.1/oa")

	res, err := env.fetcher.Fetch(t.Context(), citeKey)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if res.Via != "unpaywall" {
		t.Fatalf("应走 unpaywall，got %q", res.Via)
	}
	if res.PdfPath == "" {
		t.Fatal("应返回 PDF 落盘路径")
	}
	if !strings.Contains(res.Fulltext, "Hello PDF") {
		t.Fatalf("应抽取到全文，got %q", res.Fulltext)
	}
	if env.pdfCount != 1 || env.sciCount != 0 {
		t.Fatalf("OA 命中不应触达 Sci-Hub，pdf=%d sci=%d", env.pdfCount, env.sciCount)
	}
	again, err := env.fetcher.Fetch(t.Context(), "10.1/oa")
	if err != nil || again.Via != "cache" || again.PdfPath != res.PdfPath || again.Fulltext != res.Fulltext || env.pdfCount != 1 {
		t.Fatalf("缓存命中应返回同一份 PDF 及全文: %+v err=%v", again, err)
	}
	// 全文已缓存，二次 Fetch 直接命中
	cached, err := s.GetFulltext(citeKey)
	if err != nil || cached == "" {
		t.Fatalf("全文应已入库，got %q err=%v", cached, err)
	}
	if _, err := os.Stat(res.PdfPath); err != nil {
		t.Fatalf("PDF 应已落盘：%v", err)
	}
	p, err := s.GetByCiteKey(citeKey)
	if err != nil {
		t.Fatal(err)
	}
	stamp, err := s.PDFStamp(citeKey)
	if err != nil {
		t.Fatal(err)
	}
	if owned, err := RemoveOwnedPDF(env.fetcher.downloadDir, "different.db", p, stamp); err == nil || owned {
		t.Fatal("deleted across projects")
	}
	if owned, err := RemoveOwnedPDF(env.fetcher.downloadDir, s.Path(), p, stamp); err != nil || !owned {
		t.Fatalf("cleanup: %v", err)
	}
}

// ---- Sci-Hub 兜底（FR-FETCH-03）----

func TestFetch_UnpaywallMissFallsBackToSciHub(t *testing.T) {
	s := newFetchTestStore(t)
	env := newFetchTestEnv(t, s)
	citeKey := insertPaper(t, s, "10.1/no-oa")

	res, err := env.fetcher.Fetch(t.Context(), citeKey)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if res.Via != "scihub" {
		t.Fatalf("Unpaywall 无 OA 应走 Sci-Hub 兜底，got %q", res.Via)
	}
	if !strings.Contains(res.Fulltext, "Hello PDF") {
		t.Fatalf("应抽取到全文，got %q", res.Fulltext)
	}
	if env.upCount != 1 || env.sciCount != 1 || env.pdfCount != 1 {
		t.Fatalf("应各触发一次，up=%d sci=%d pdf=%d", env.upCount, env.sciCount, env.pdfCount)
	}
}

// ---- 无 DOI / 全部失败 ----

func TestFetch_NoDOI(t *testing.T) {
	s := newFetchTestStore(t)
	env := newFetchTestEnv(t, s)
	citeKey := insertPaper(t, s, "") // 无 DOI

	if _, err := env.fetcher.Fetch(t.Context(), citeKey); err == nil {
		t.Fatal("无 DOI 应报错（Unpaywall/Sci-Hub 均需 DOI）")
	}
}

func TestFetch_NotFoundInLibrary(t *testing.T) {
	s := newFetchTestStore(t)
	env := newFetchTestEnv(t, s)
	if _, err := env.fetcher.Fetch(t.Context(), "10.1/not-in-library"); err == nil {
		t.Fatal("库中不存在的论文应报错")
	}
}

func TestFetch_AllSourcesFail(t *testing.T) {
	s := newFetchTestStore(t)
	env := newFetchTestEnv(t, s)
	citeKey := insertPaper(t, s, "10.404/absent")

	_, err := env.fetcher.Fetch(t.Context(), citeKey)
	if err == nil {
		t.Fatal("Unpaywall 与 Sci-Hub 均未命中应报错")
	}
	if !strings.Contains(err.Error(), "PDF") {
		t.Fatalf("错误信息应提示未找到 PDF，got %v", err)
	}
}

func TestFetch_AllSourcesFailReportsReason(t *testing.T) {
	// 缺少 Unpaywall email 与 Sci-Hub 失败原因都应出现在错误信息中（report 问题5）。
	s := newFetchTestStore(t)
	env := newFetchTestEnv(t, s)
	env.fetcher.unpaywallEmail = "" // 未配置 email
	citeKey := insertPaper(t, s, "10.404/absent")

	_, err := env.fetcher.Fetch(t.Context(), citeKey)
	if err == nil {
		t.Fatal("应报错")
	}
	msg := err.Error()
	if !strings.Contains(msg, "Unpaywall") || !strings.Contains(msg, "LITKIT_UNPAYWALL_EMAIL") {
		t.Fatalf("错误应指出未配置 Unpaywall email，got %v", msg)
	}
	if !strings.Contains(msg, "Sci-Hub") {
		t.Fatalf("错误应包含 Sci-Hub 失败原因，got %v", msg)
	}
}

// TestFetch_EmptyTextScannedPDFCachesViaPdfURL：扫描版 PDF 抽取为空文本时，
// 应写缓存 + 记录 PdfURL，第二次 Fetch 以落盘 PDF 为凭证命中缓存（零网络）。
func TestFetch_EmptyTextScannedPDFCachesViaPdfURL(t *testing.T) {
	s := newFetchTestStore(t)
	env := newFetchTestEnv(t, s)
	env.paperBytes = buildMinimalPDF("") // 无文本内容 → 抽取为空
	citeKey := insertPaper(t, s, "10.1/oa")

	res, err := env.fetcher.Fetch(t.Context(), citeKey)
	if err != nil {
		t.Fatalf("扫描版 PDF 抽取空文本不应报错: %v", err)
	}
	if res.Fulltext != "" {
		t.Fatalf("空文本应原样返回，got %q", res.Fulltext)
	}
	if _, err := os.Stat(res.PdfPath); err != nil {
		t.Fatalf("PDF 应已落盘：%v", err)
	}
	if cached, _ := s.GetFulltext(citeKey); cached != "" {
		t.Fatalf("fulltext 应为空字符串，got %q", cached)
	}
	if url, _ := s.GetByCiteKey(citeKey); url == nil || url.PdfURL == "" {
		t.Fatal("PdfURL 应已记录作为缓存凭证")
	}

	// 第二次 fetch：零网络命中缓存
	env.upCount, env.sciCount, env.pdfCount = 0, 0, 0
	res2, err := env.fetcher.Fetch(t.Context(), citeKey)
	if err != nil {
		t.Fatalf("第二次 fetch 不应报错: %v", err)
	}
	if res2.Via != "cache" {
		t.Fatalf("第二次应命中缓存，got %q", res2.Via)
	}
	if env.upCount != 0 || env.sciCount != 0 || env.pdfCount != 0 {
		t.Fatalf("扫描版缓存命中不应发起网络请求，up=%d sci=%d pdf=%d", env.upCount, env.sciCount, env.pdfCount)
	}
}

// TestDownloadPDF_SizeLimit：超限响应应报错且不落盘。
func TestDownloadPDF_SizeLimit(t *testing.T) {
	s := newFetchTestStore(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/pdf")
		_, _ = w.Write(make([]byte, maxPDFBytes+1)) // Content-Length 超限
	}))
	defer srv.Close()

	client := httpclient.New(httpclient.Options{TimeoutMS: 5000})
	f := &FulltextFetcher{
		store:       s,
		client:      client,
		pdfClient:   client.WithSSRFProtection("127.0.0.1"),
		downloadDir: t.TempDir(),
	}
	_, err := f.downloadPDF(t.Context(), srv.URL+"/big.pdf")
	if err == nil {
		t.Fatal("超限 PDF 应报错")
	}
}

func TestDownloadPDF_RejectsUnsafeTargets(t *testing.T) {
	client := httpclient.New(httpclient.Options{TimeoutMS: 1000})
	f := &FulltextFetcher{client: client, pdfClient: client.WithSSRFProtection(), downloadDir: t.TempDir()}
	for _, raw := range []string{
		"http://127.0.0.1/admin",
		"http://10.0.0.1/admin",
		"http://169.254.169.254/latest/meta-data",
		"http://[::1]/admin",
		"file:///C:/Windows/win.ini",
		"ftp://example.com/paper.pdf",
		"http://user:pass@example.com/paper.pdf",
	} {
		t.Run(raw, func(t *testing.T) {
			if _, err := f.downloadPDF(t.Context(), raw); err == nil {
				t.Fatalf("不安全目标应被拒绝: %s", raw)
			}
		})
	}
}

func TestDownloadPDF_RejectsRedirectToUnsafeTarget(t *testing.T) {
	var hit atomic.Bool
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hit.Store(true)
		_, _ = w.Write(buildMinimalPDF("unexpected"))
	}))
	defer target.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://localhost/paper.pdf", http.StatusFound)
	}))
	defer redirect.Close()

	client := httpclient.New(httpclient.Options{TimeoutMS: 1000})
	f := &FulltextFetcher{
		client:      client,
		pdfClient:   client.WithSSRFProtection("127.0.0.1"),
		downloadDir: t.TempDir(),
	}
	if _, err := f.downloadPDF(t.Context(), redirect.URL); err == nil {
		t.Fatal("重定向到未授权回环地址应被拒绝")
	}
	if hit.Load() {
		t.Fatal("不安全重定向目标不应收到请求")
	}
}

// ---- 解析单元 ----

func TestResolveUnpaywallPrefersURLForPDF(t *testing.T) {
	s := newFetchTestStore(t)
	env := newFetchTestEnv(t, s)
	doi := "10.1/oa"
	got, reason := env.fetcher.resolveUnpaywallWithReason(t.Context(), doi)
	if len(got) == 0 || !strings.Contains(got[0], "/pdf/paper.pdf") {
		t.Fatalf("应优先取 url_for_pdf（reason=%q），got %q", reason, got)
	}
}

func TestResolveUnpaywallNoEmail(t *testing.T) {
	s := newFetchTestStore(t)
	env := newFetchTestEnv(t, s)
	env.fetcher.unpaywallEmail = ""
	if got, reason := env.fetcher.resolveUnpaywallWithReason(t.Context(), "10.1/oa"); len(got) != 0 {
		t.Fatalf("无 email 应跳过 Unpaywall（reason=%q），got %q", reason, got)
	}
}

func TestSciHubHTMLParseModes(t *testing.T) {
	cases := []struct {
		name string
		html string
		want string
	}{
		{"embed", `<embed type="application/pdf" src="/pdf/a.pdf">`, "https://sci-hub.se/pdf/a.pdf"},
		{"embed-scheme-relative", `<embed type="application/pdf" src="//host/b.pdf">`, "https://host/b.pdf"},
		{"iframe", `<iframe src="https://cdn.example.com/c.pdf"></iframe>`, "https://cdn.example.com/c.pdf"},
		{"button", `<button onclick="location.href='https://d.example/d.pdf'">download</button>`, "https://d.example/d.pdf"},
		{"link", `<a href="https://e.example/e.pdf">pdf</a>`, "https://e.example/e.pdf"},
		{"none", `<html><body>article not found</body></html>`, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := extractPDFURLFromHTML(c.html, "https://sci-hub.se")
			if got != c.want {
				t.Fatalf("want %q, got %q", c.want, got)
			}
		})
	}
}

func TestReviewFetchOptIn(t *testing.T) {
	f := NewFulltextFetcher(nil, httpclient.New(httpclient.Options{}), "", "", "")
	if f.sciHubBase != "" {
		t.Fatal("mirror enabled by default")
	}
}

func TestWorkflowRetryOA(t *testing.T) {
	s := newFetchTestStore(t)
	env := newFetchTestEnv(t, s)
	res, err := env.fetcher.Fetch(t.Context(), insertPaper(t, s, "10.1/retry"))
	if err != nil || res.Via != "unpaywall" || !strings.Contains(res.Fulltext, "Hello PDF") || env.sciCount != 0 {
		t.Errorf("failed OA fallback: %+v %v", res, err)
	}
}

func TestFetchPreservesUnknownPDF(t *testing.T) {
	s := newFetchTestStore(t)
	f := newFetchTestEnv(t, s).fetcher
	k := insertPaper(t, s, "10.1/oa")
	path := PDFPath(f.downloadDir, k)
	if err := os.MkdirAll(f.downloadDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("other"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Fetch(t.Context(), k); err == nil {
		t.Error("accepted unrelated PDF")
	}
	if data, _ := os.ReadFile(path); string(data) != "other" {
		t.Fatal("overwrote unrelated file")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	res, err := f.Fetch(t.Context(), k)
	if err != nil {
		t.Fatal(err)
	}
	for _, moved := range []bool{false, true} {
		data := []byte("replaced")
		if moved {
			f.downloadDir = t.TempDir()
			data = buildMinimalPDF("Hello PDF")
		}
		if err := os.WriteFile(PDFPath(f.downloadDir, k), data, 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := f.Fetch(t.Context(), k)
		if err != nil || got.PdfPath != "" || got.Fulltext != res.Fulltext {
			t.Fatalf("unverified file %v %v", got, err)
		}
	}
}
