package sources

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"litkit/internal/config"
	"litkit/internal/model"
	"litkit/internal/util/httpclient"
	"litkit/internal/util/ratelimit"
)

func TestEvidenceVersionAndGroupAuthor(t *testing.T) {
	ps, err := ParsePubmedEFetch([]byte(`<PubmedArticleSet><PubmedArticle><MedlineCitation><PMID>101</PMID><Article>
        <ArticleTitle>Trial</ArticleTitle><PublicationTypeList><PublicationType>Preprint</PublicationType></PublicationTypeList>
        <AuthorList><Author><CollectiveName>Trial Group</CollectiveName></Author><Author><LastName>Xu</LastName></Author></AuthorList>
        <Abstract><AbstractText Label="Day">1</AbstractText><AbstractText>20%</AbstractText></Abstract>
        </Article></MedlineCitation></PubmedArticle></PubmedArticleSet>`))
	if err != nil || len(ps) != 1 || ps[0].DocType != "preprint" || ps[0].FirstAuthor() != "Trial Group" || len(ps[0].Authors) != 2 || ps[0].Abstract != "Day: 1\n20%" {
		t.Errorf("PubMed: %+v, %v", ps, err)
	}
	p, _, err := ParseCrossrefWork([]byte(`{"message":{"DOI":"10.1234/pre","type":"posted-content","subtype":"preprint","author":[{"name":"Trial Group"}],"title":["O<sub>2</sub>"],"abstract":"<jats:p>Day 1</jats:p><jats:p>20% at 10<jats:sup>−3</jats:sup> mg, P&lt;0.01 and x > 1</jats:p>"}}`))
	if err != nil || p.DocType != "preprint" || p.FirstAuthor() != "Trial Group" || p.Title != "O₂" || p.Abstract != "Day 1\n20% at 10⁻³ mg, P<0.01 and x > 1" {
		t.Errorf("Crossref: %+v, %v", p, err)
	}
	for raw, want := range map[string]string{
		"P<0.01 and x > 1":                  "P<0.01 and x > 1",
		"p < 0.05, CI > 1":                  "p < 0.05, CI > 1",
		"10<sup class=\"a\"><i>3</i></sup>": "10³",
		"10<sup>x+2</sup>":                  "10^(x+2)",
		"CO<sub>2</sub>":                    "CO₂",
	} {
		if got := stripInlineXML(raw); got != want {
			t.Errorf("%s => %s, want %s", raw, got, want)
		}
	}
}

func TestSearchUpstreamErrors(t *testing.T) {
	for _, raw := range []string{"<ERROR>Unavailable</ERROR>", "<ErrorList><FieldNotFound>X</FieldNotFound></ErrorList><IdList/>", "<Count>1</Count><IdList/>", ""} {
		if _, err := parsePubmedESearch([]byte("<eSearchResult>"+raw+"</eSearchResult>"), nil); err == nil {
			t.Errorf("ignored ESearch error %s", raw)
		}
	}
	if _, err := ParsePubmedEFetch([]byte("<PubmedArticleSet><ERROR>error</ERROR></PubmedArticleSet>")); err == nil {
		t.Error("ignored efetch error")
	}
	if _, err := ParseArxivAtom([]byte("<feed><entry><title>Error</title><id>https://arxiv.org/api/errors#bad_query</id></entry></feed>")); err == nil {
		t.Error("ignored Atom error")
	}
	for name, parse := range map[string]func([]byte, *model.SourceRecord) ([]model.Paper, error){"crossref": parseCrossrefSearch, "doaj": parseDoajJSON, "openalex": parseOpenAlexJSON, "semantic_scholar": parseSemanticScholarJSON} {
		for _, raw := range []string{`{"error":"unavailable"}`, `{}`, `{"error":"unavailable","results":[],"message":{"items":[]},"data":[]}`} {
			if _, err := parse([]byte(raw), nil); err == nil {
				t.Errorf("%s ignored %s", name, raw)
			}
		}
	}
}

func TestMetadataVersionBinding(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/works/https://doi.org/"):
			fmt.Fprint(w, `{"doi":"10.1/x","type":"preprint","title":"Trial","abstract_inverted_index":{"early":[0]}}`)
		case r.URL.Path == "/api/query":
			fmt.Fprint(w, arxivAtomSample)
		default:
			fmt.Fprint(w, `{"message":{"DOI":"10.1/x","type":"journal-article","title":["Trial"]}}`)
		}
	}))
	defer srv.Close()
	f := NewMetadataFetcher(newHTTPClient(1000, 0, nil))
	f.CrossrefBase, f.OpenAlexBase, f.ArxivBase = srv.URL, srv.URL, srv.URL
	p, err := f.Fetch(t.Context(), "doi", "10.1/x")
	if err != nil || p == nil || p.HasAbstract() {
		t.Errorf("mixed publication and preprint: %+v, %v", p, err)
	}
	p, err = f.Fetch(t.Context(), "arxiv", "2301.00001v2")
	if err == nil && p != nil {
		t.Errorf("requested v2, got v1: %+v", p)
	}
}

func TestSourceBudgetIncludesRetry(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTooManyRequests) }))
	defer srv.Close()
	c := httpclient.New(httpclient.Options{MaxRetries: 1, BackoffBaseMS: 1})
	s := NewBaseSource("test", c, ratelimit.New(20, 1))
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL, nil)
	start := time.Now()
	resp, err := s.Do(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if time.Since(start) < 40*time.Millisecond {
		t.Fatal("retry bypassed source limiter")
	}
}

func TestMetadataSharesSourceIdentity(t *testing.T) {
	const email = "mail@example.org"
	registry := NewDefaultRegistry(&config.Config{OpenAlexAPIKey: "oa-marker", PubMedAPIKey: "pm-marker", ContactEmail: email}, nil)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch r.URL.Path {
		case "/works/10.1/x":
			if q.Get("mailto") != email || q.Has("api_key") {
				t.Error("wrong Crossref identity")
			}
			fmt.Fprint(w, `{"message":{"DOI":"10.1/x","type":"journal-article","title":["Trial"]}}`)
		case "/works/https://doi.org/10.1/x":
			if q.Get("mailto") != email || q.Get("api_key") != "oa-marker" {
				t.Error("wrong OpenAlex identity")
			}
			fmt.Fprint(w, `{"doi":"10.1/x","type":"article","title":"Trial","abstract_inverted_index":{"result":[0]}}`)
		case "/entrez/eutils/efetch.fcgi":
			if q.Get("email") != email || q.Get("api_key") != "pm-marker" || q.Get("tool") != "litkit" {
				t.Error("wrong PubMed identity")
			}
			fmt.Fprint(w, pubmedEFetchSample)
		case "/api/query":
			if q.Has("email") || q.Has("mailto") || q.Has("api_key") {
				t.Error("identity disclosed to arXiv")
			}
			fmt.Fprint(w, arxivAtomSample)
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
		}
	}))
	defer srv.Close()
	f := NewMetadataFetcher(newHTTPClient(1000, 0, nil))
	f.Registry = registry
	f.CrossrefBase, f.OpenAlexBase, f.EutilsBase, f.ArxivBase = srv.URL, srv.URL, srv.URL, srv.URL
	p, err := f.Fetch(t.Context(), "doi", "10.1/x")
	if err != nil || p == nil || p.AbstractSource != "openalex" {
		t.Fatalf("metadata: %+v, %v", p, err)
	}
	for kind, id := range map[string]string{"arxiv": "2301.00001", "pmid": "11111111"} {
		if p, err := f.Fetch(t.Context(), kind, id); err != nil || p == nil {
			t.Errorf("%s: %+v, %v", kind, p, err)
		}
	}
}
func TestSourceIdentificationOfPreprints(t *testing.T) {
	for _, raw := range []string{
		`{"venue":"medRxiv","externalIds":{"DOI":"10.1101/pre"}}`,
		`{"publicationTypes":["Preprint"],"externalIds":{"DOI":"10.1101/pre"}}`,
		`{"venue":"arXiv","externalIds":{"DOI":"10.1/print","ArXiv":"2401.01234"}}`,
	} {
		ps, err := parseSemanticScholarJSON([]byte(`{"data":[`+raw+`]}`), nil)
		if err != nil || len(ps) != 1 || ps[0].DocType != "preprint" {
			t.Errorf("%s => %+v, %v", raw, ps, err)
			continue
		}
		if ps[0].ArXivID != "" && (ps[0].DOI != "" || ps[0].PublishedDOI != "10.1/print") {
			t.Error("arXiv paper assigned journal DOI")
		}
	}
}

func TestMetadataIncompatibleWorkType(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/works/https://doi.org/") {
			fmt.Fprint(w, `{"doi":"10.1/x","type":"dataset","title":"Trial","abstract_inverted_index":{"data":[0]}}`)
			return
		}
		fmt.Fprint(w, `{"message":{"DOI":"10.1/x","type":"journal-article","title":["Trial"]}}`)
	}))
	defer srv.Close()
	f := NewMetadataFetcher(newHTTPClient(1000, 0, nil))
	f.CrossrefBase, f.OpenAlexBase = srv.URL, srv.URL
	p, err := f.Fetch(t.Context(), "doi", "10.1/x")
	if err != nil || p == nil || p.HasAbstract() {
		t.Fatalf("merged dataset with article: %+v %v", p, err)
	}
}
