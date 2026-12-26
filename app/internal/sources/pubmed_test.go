package sources

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"litkit/internal/util/ratelimit"
)

const pubmedESearchSample = `<?xml version="1.0"?>
<!DOCTYPE eSearchResult>
<eSearchResult>
  <Count>2</Count>
  <IdList>
    <Id>11111111</Id>
    <Id>22222222</Id>
  </IdList>
</eSearchResult>`

const pubmedEFetchSample = `<?xml version="1.0"?>
<!DOCTYPE PubmedArticleSet>
<PubmedArticleSet>
  <PubmedArticle>
    <MedlineCitation>
      <PMID Version="1">11111111</PMID>
      <Article>
        <ArticleTitle>Deep Learning for Healthcare</ArticleTitle>
        <Abstract>
          <AbstractText>This paper explores deep learning in healthcare.</AbstractText>
        </Abstract>
        <AuthorList>
          <Author><ForeName>Alice</ForeName><LastName>Smith</LastName></Author>
          <Author><ForeName>Bob</ForeName><LastName>Jones</LastName></Author>
        </AuthorList>
        <Journal>
          <Title>Nature Medicine</Title>
          <JournalIssue>
            <PubDate><Year>2023</Year></PubDate>
          </JournalIssue>
        </Journal>
      </Article>
    </MedlineCitation>
    <PubmedData>
      <ArticleIdList>
        <ArticleId IdType="doi">10.1000/abc</ArticleId>
      </ArticleIdList>
    </PubmedData>
  </PubmedArticle>
  <PubmedArticle>
    <MedlineCitation>
      <PMID Version="1">22222222</PMID>
      <Article>
        <ArticleTitle>Transformer Architectures</ArticleTitle>
        <Abstract>
          <AbstractText>Transformers have revolutionized NLP.</AbstractText>
        </Abstract>
        <AuthorList>
          <Author><LastName>Wang</LastName></Author>
        </AuthorList>
        <Journal>
          <Title>IEEE TPAMI</Title>
          <JournalIssue>
            <PubDate><Year>2024</Year></PubDate>
          </JournalIssue>
        </Journal>
      </Article>
    </MedlineCitation>
  </PubmedArticle>
</PubmedArticleSet>`

func TestParsePubmedESearch(t *testing.T) {
	ids, err := parsePubmedESearch([]byte(pubmedESearchSample), nil)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(ids) != 2 || ids[0] != "11111111" || ids[1] != "22222222" {
		t.Fatalf("应返回 [11111111 22222222]，got %v", ids)
	}
}

func TestParsePubmedESearch_empty(t *testing.T) {
	ids, err := parsePubmedESearch([]byte(`<?xml version="1.0"?>
<eSearchResult><IdList></IdList></eSearchResult>`), nil)
	if err != nil {
		t.Fatalf("空 IdList 不应报错： %v", err)
	}
	if len(ids) != 0 {
		t.Fatalf("应返回 0 个 id，got %d", len(ids))
	}
}

func TestParsePubmedEFetch(t *testing.T) {
	papers, err := ParsePubmedEFetch([]byte(pubmedEFetchSample))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(papers) != 2 {
		t.Fatalf("应返回 2 篇，got %d", len(papers))
	}

	p1 := papers[0]
	if p1.PMID != "11111111" {
		t.Errorf("PMID：got %q want 11111111", p1.PMID)
	}
	if p1.Title != "Deep Learning for Healthcare" {
		t.Errorf("Title：got %q", p1.Title)
	}
	if p1.Abstract == "" {
		t.Errorf("Abstract 不应为空（FR-SRC-19）")
	}
	if p1.DOI != "10.1000/abc" {
		t.Errorf("DOI：got %q want 10.1000/abc", p1.DOI)
	}
	if p1.Year != 2023 {
		t.Errorf("Year：got %d want 2023", p1.Year)
	}
	if p1.Venue != "Nature Medicine" {
		t.Errorf("Venue：got %q want Nature Medicine", p1.Venue)
	}
	if p1.Source != "pubmed" {
		t.Errorf("Source：got %q want pubmed", p1.Source)
	}
	if len(p1.Authors) != 2 {
		t.Fatalf("应有 2 位作者，got %d", len(p1.Authors))
	}
	if p1.Authors[0].Given != "Alice" || p1.Authors[0].Family != "Smith" {
		t.Errorf("第 1 位作者：got %+v", p1.Authors[0])
	}

	// 第二篇无 DOI，ID 仍应基于 PMID 生成
	p2 := papers[1]
	if p2.PMID != "22222222" {
		t.Errorf("p2 PMID：got %q", p2.PMID)
	}
	if !strings.HasPrefix(p2.ID, "sha256:") {
		t.Errorf("p2 ID 应 sha256: 前缀，got %q", p2.ID)
	}
	if len(p2.Authors) != 1 || p2.Authors[0].Family != "Wang" {
		t.Errorf("p2 作者应仅 Wang，got %+v", p2.Authors)
	}
}

// 标题/摘要内嵌 sup/sub 等标签时，内容不得丢失（chardata 会丢弃子元素文本），
// 上下标语义转 Unicode 字符保留（10³ / H₂O / CD⁴）。
func TestParsePubmedEFetch_MixedContent(t *testing.T) {
	xml := `<?xml version="1.0"?>
<PubmedArticleSet>
  <PubmedArticle>
    <MedlineCitation>
      <PMID Version="1">33333333</PMID>
      <Article>
        <ArticleTitle>CD<sup>4</sup> T cells at 10<sup>3</sup> per μL &amp; H<sub>2</sub>O assays</ArticleTitle>
        <Abstract>
          <AbstractText Label="METHODS">Doses of 10<sup>3</sup> CFU with H<sub>2</sub>O control.</AbstractText>
          <AbstractText>Plain segment with &lt;b&gt;escaped&lt;/b&gt; markup.</AbstractText>
        </Abstract>
        <Journal>
          <Title>J Immuno</Title>
          <JournalIssue><PubDate><Year>2022</Year></PubDate></JournalIssue>
        </Journal>
      </Article>
    </MedlineCitation>
  </PubmedArticle>
</PubmedArticleSet>`
	papers, err := ParsePubmedEFetch([]byte(xml))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(papers) != 1 {
		t.Fatalf("应返回 1 篇，got %d", len(papers))
	}
	p := papers[0]
	wantTitle := "CD⁴ T cells at 10³ per μL & H₂O assays"
	if p.Title != wantTitle {
		t.Errorf("Title 上标语义应保留：got %q want %q", p.Title, wantTitle)
	}
	for _, want := range []string{"10³ CFU", "H₂O control", "Plain segment with"} {
		if !strings.Contains(p.Abstract, want) {
			t.Errorf("Abstract 应含 %q，got %q", want, p.Abstract)
		}
	}
	if !strings.HasPrefix(p.Abstract, "METHODS: ") {
		t.Errorf("Abstract 应保留段 Label 前缀，got %q", p.Abstract)
	}
}

func TestPubmedSource_Search_endToEnd(t *testing.T) {
	// httptest 同时模拟 esearch + efetch；按 path 分流
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "esearch"):
			if r.URL.Query().Get("retmax") != "2" {
				t.Errorf("esearch retmax=2，got %q", r.URL.Query().Get("retmax"))
			}
			if r.URL.Query().Get("term") == "" {
				t.Errorf("esearch term 不应为空")
			}
			_, _ = w.Write([]byte(pubmedESearchSample))
		case strings.Contains(r.URL.Path, "efetch"):
			ids := r.URL.Query().Get("id")
			if !strings.Contains(ids, "11111111") {
				t.Errorf("efetch id 应含 esearch 返回的 PMID，got %q", ids)
			}
			_, _ = w.Write([]byte(pubmedEFetchSample))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	src := NewPubmedSource(newHTTPClient(2000, 1, nil), ratelimit.New(100, 5), "")
	src.ESearchURL = srv.URL + "/esearch.fcgi"
	src.EFetchURL = srv.URL + "/efetch.fcgi"

	papers, err := src.Search(context.Background(), "deep learning", SearchOptions{MaxResults: 2})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(papers) != 2 {
		t.Fatalf("应返回 2 篇，got %d", len(papers))
	}
	if papers[0].Source != "pubmed" {
		t.Errorf("Source 应为 pubmed，got %q", papers[0].Source)
	}
}

func TestPubmedSource_Search_yearServerSideFilter(t *testing.T) {
	var capturedMindate, capturedMaxdate, order string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "esearch") {
			order = r.URL.Query().Get("sort")
			capturedMindate = r.URL.Query().Get("mindate")
			capturedMaxdate = r.URL.Query().Get("maxdate")
			_, _ = w.Write([]byte(pubmedESearchSample))
		} else {
			_, _ = w.Write([]byte(pubmedEFetchSample))
		}
	}))
	defer srv.Close()

	src := NewPubmedSource(newHTTPClient(2000, 1, nil), ratelimit.New(100, 5), "")
	src.ESearchURL = srv.URL + "/esearch.fcgi"
	src.EFetchURL = srv.URL + "/efetch.fcgi"

	_, err := src.Search(context.Background(), "x", SearchOptions{MaxResults: 1, Year: 2023})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if order != "relevance" {
		t.Errorf("精确年份检索排序 %q", order)
	}
	if capturedMindate != "2023" || capturedMaxdate != "2023" {
		t.Errorf("year=2023 应转换为 mindate/maxdate=2023，got mindate=%s maxdate=%s", capturedMindate, capturedMaxdate)
	}
}

func TestPubmedTerm_tiabDefault(t *testing.T) {
	// 默认/空 mode → tiab：题目+摘要+关键词
	got := pubmedTerm("fear of pain", "")
	want := "(fear of pain[Title/Abstract]) OR (fear of pain[Keyword])"
	if got != want {
		t.Fatalf("tiab 检索词不符：got %q want %q", got, want)
	}
}

func TestPubmedTerm_full(t *testing.T) {
	got := pubmedTerm("fear of pain", "full")
	if got != "fear of pain" {
		t.Fatalf("full 检索词不符：%q", got)
	}
}

func TestPubmedSource_Search_sinceServerSideFilter(t *testing.T) {
	// Since 范围过滤（FR-SEARCH-13）：mindate=since，maxdate=当前年
	var capturedMindate, capturedMaxdate string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "esearch") {
			capturedMindate = r.URL.Query().Get("mindate")
			capturedMaxdate = r.URL.Query().Get("maxdate")
			_, _ = w.Write([]byte(pubmedESearchSample))
		} else {
			_, _ = w.Write([]byte(pubmedEFetchSample))
		}
	}))
	defer srv.Close()

	src := NewPubmedSource(newHTTPClient(2000, 1, nil), ratelimit.New(100, 5), "")
	src.ESearchURL = srv.URL + "/esearch.fcgi"
	src.EFetchURL = srv.URL + "/efetch.fcgi"

	_, err := src.Search(context.Background(), "x", SearchOptions{MaxResults: 1, Since: 2020})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if capturedMindate != "2020" {
		t.Errorf("since=2020 应转换为 mindate=2020，got %s", capturedMindate)
	}
	if capturedMaxdate != strconv.Itoa(time.Now().Year()) {
		t.Errorf("maxdate 应为当前年，got %s", capturedMaxdate)
	}
}

func TestPubmedSource_Search_emptyIDListReturnsEmpty(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<?xml version="1.0"?><eSearchResult><IdList></IdList></eSearchResult>`))
	}))
	defer srv.Close()

	src := NewPubmedSource(newHTTPClient(2000, 1, nil), ratelimit.New(100, 5), "")
	src.ESearchURL = srv.URL + "/esearch.fcgi"
	src.EFetchURL = srv.URL + "/efetch.fcgi"

	papers, err := src.Search(context.Background(), "x", SearchOptions{MaxResults: 5})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(papers) != 0 {
		t.Fatalf("空 IdList 不应调 efetch，应返回 0 篇，got %d", len(papers))
	}
}

func TestPubmedYear(t *testing.T) {
	if got := pubmedYear("2023", ""); got != 2023 {
		t.Errorf("标准 Year：got %d", got)
	}
	if got := pubmedYear("", "2023 Nov-Dec"); got != 2023 {
		t.Errorf("MedlineDate 应回退取年份：got %d", got)
	}
	if got := pubmedYear("", ""); got != 0 {
		t.Errorf("无年份应为 0：got %d", got)
	}
}

// TestParsePubmedEFetch_bookArticle 书籍/章节条目不应被静默丢弃。
func TestParsePubmedEFetch_bookArticle(t *testing.T) {
	data := `<PubmedArticleSet>
  <PubmedBookArticle>
    <BookDocument>
      <PMID>12345678</PMID>
      <ArticleTitle>A Chapter Title</ArticleTitle>
      <Abstract><AbstractText>Chapter abstract.</AbstractText></Abstract>
      <AuthorList><Author><LastName>Smith</LastName><ForeName>J</ForeName></Author></AuthorList>
      <Book><BookTitle>Handbook of Tests</BookTitle><PubDate><Year>2021</Year></PubDate></Book>
    </BookDocument>
  </PubmedBookArticle>
</PubmedArticleSet>`
	papers, err := ParsePubmedEFetch([]byte(data))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(papers) != 1 {
		t.Fatalf("书籍条目应解析为 1 篇，got %d", len(papers))
	}
	p := papers[0]
	if p.Title != "A Chapter Title" || p.Year != 2021 || p.Venue != "Handbook of Tests" || p.PMID != "12345678" {
		t.Errorf("书籍条目字段解析不符：%+v", p)
	}
}

func TestPubmedTerm_syntaxPassthrough(t *testing.T) {
	// 已含原生布尔/字段语法的检索词不得再套字段标签（会改变布尔优先级）
	if got := pubmedTerm("gut AND depression", ""); got != "gut AND depression" {
		t.Errorf("含布尔语法的检索词应原样下发，got %q", got)
	}
}

func TestPubmedSearch_requireAbstractPushedDown(t *testing.T) {
	// 默认丢弃无摘要论文时，hasabstract 应下推到 esearch，避免先截断后过滤导致整源为空
	var term string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "esearch") {
			term = r.URL.Query().Get("term")
			_, _ = w.Write([]byte(pubmedESearchSample))
			return
		}
		_, _ = w.Write([]byte(pubmedEFetchSample))
	}))
	defer srv.Close()

	src := NewPubmedSource(newHTTPClient(2000, 1, nil), ratelimit.New(100, 5), "")
	src.ESearchURL = srv.URL + "/esearch.fcgi"
	src.EFetchURL = srv.URL + "/efetch.fcgi"

	if _, err := src.Search(context.Background(), "sepsis", SearchOptions{MaxResults: 5, RequireAbstract: true}); err != nil {
		t.Fatalf("Search: %v", err)
	}
	if !strings.Contains(term, "hasabstract") {
		t.Errorf("term 应含 hasabstract，got %q", term)
	}

	if _, err := src.Search(context.Background(), "sepsis", SearchOptions{MaxResults: 5}); err != nil {
		t.Fatalf("Search: %v", err)
	}
	if strings.Contains(term, "hasabstract") {
		t.Errorf("未要求摘要时不应加 hasabstract，got %q", term)
	}
}
