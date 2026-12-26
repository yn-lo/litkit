package main

import (
	"encoding/json"
	"fmt"
	"litkit/internal/config"
	"litkit/internal/sources"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRecordedSearch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch r.URL.Path {
		case "/oa":
			if q.Get("api_key") != "credential" || q.Get("mailto") != "mail@example.org" || q.Get("search") != "a,b" {
				t.Error("OpenAlex parameters")
			}
			fmt.Fprint(w, `{"meta":{"count":8},"results":[{"title":"No abstract","publication_year":2024},{"title":"Old","publication_year":2001},{"title":"Excluded","publication_year":2024,"abstract_inverted_index":{"remove":[0]}},{"title":"Keep","publication_year":2024,"abstract_inverted_index":{"ok":[0]}}]}`)
		case "/s2":
			if r.Header.Get("x-api-key") != "" {
				w.WriteHeader(403)
				return
			}
			fmt.Fprint(w, `{"total":0,"data":[]}`)
		case "/pubmed":
			if q.Get("api_key") != "pubcredential" || q.Get("email") != "mail@example.org" || q.Get("tool") != "litkit" {
				t.Error("PubMed parameters")
			}
			fmt.Fprint(w, `<eSearchResult><ERROR>credential</ERROR></eSearchResult>`)
		case "/details/medrxiv/100":
			fmt.Fprint(w, `{"messages":[{"status":"ok"}],"collection":[{"title":"Old trial","date":"2024-01-01"}]}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer srv.Close()
	cfg := &config.Config{OpenAlexAPIKey: "credential", PubMedAPIKey: "pubcredential", ContactEmail: "mail@example.org", SemanticScholarAPIKey: "secret", DefaultMaxResults: 4, SearchMode: "tiab"}
	reg := sources.NewDefaultRegistry(cfg, nil)
	for _, src := range reg.List() {
		switch s := src.(type) {
		case *sources.PubmedSource:
			s.ESearchURL = srv.URL + "/pubmed"
		case *sources.OpenAlexSource:
			s.BaseURL = srv.URL + "/oa"
		case *sources.SemanticScholarSource:
			s.BaseURL = srv.URL + "/s2"
		case *sources.BiorxivSource:
			s.BaseURL = srv.URL
		}
	}
	path := filepath.Join(t.TempDir(), "record.json")
	cmd := newSearchCmd(&deps{cfg: cfg, registry: reg})
	cmd.SetArgs([]string{"a,b", "-s", "pubmed,openalex,semantic_scholar,medrxiv", "--since", "2023", "--exclude", "remove", "--no-store", "--record", path})
	cmd.SilenceUsage = true
	if err, ok := cmd.Execute().(*exitError); !ok || err.code != 3 {
		t.Fatalf("expected partial failure: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"credential", "secret", "mail@example.org", "%40", "api_key", "mailto"} {
		if strings.Contains(string(data), secret) {
			t.Errorf("record leaked %s", secret)
		}
	}
	var record struct {
		Version string
		Total   int
		Sources map[string]struct {
			Mode                                                                                  string
			Parameters                                                                            map[string]string
			UpstreamTotal                                                                         *int
			Error                                                                                 string
			Warnings                                                                              []string
			Window, Returned, FilteredYear, FilteredNoAbstract, FilteredExcluded, FilteredKeyword int
			LimitReached                                                                          bool
		}
	}
	if err := json.Unmarshal(data, &record); err != nil {
		t.Fatal(err)
	}
	oa := record.Sources["openalex"]
	if record.Version == "" || record.Total != 1 || len(record.Sources) != 4 || oa.Parameters["search"] != "a,b" || oa.Mode != "full" || oa.Window != 4 || oa.Returned != 4 || oa.FilteredYear != 1 || oa.FilteredNoAbstract != 1 || oa.FilteredExcluded != 1 || !oa.LimitReached || oa.UpstreamTotal == nil || *oa.UpstreamTotal != 8 || len(oa.Warnings) == 0 {
		t.Errorf("record missing query or upstream counts: %s", data)
	}
	if record.Sources["medrxiv"].Window != 100 || record.Sources["medrxiv"].FilteredKeyword != 1 || record.Sources["pubmed"].Error == "" || len(record.Sources["semantic_scholar"].Warnings) == 0 {
		t.Errorf("record missing source status: %s", data)
	}
}
