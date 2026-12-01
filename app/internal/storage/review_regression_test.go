package storage

import (
	"testing"

	"litkit/internal/model"
)

func TestRound2_RenamedTitleDoesNotMatchOldTitle(t *testing.T) {
	s := newTestStore(t)
	p := model.Paper{Title: "Old title", PMID: "42", Abstract: "original"}
	p.ID = p.ComputeID()
	key, _, err := s.UpsertPaper(p)
	if err != nil {
		t.Fatal(err)
	}
	p.Title = "Corrected title"
	if _, _, err := s.UpsertPaper(p); err != nil {
		t.Fatal(err)
	}
	other := model.Paper{Title: "Old title", PMID: "99", Abstract: "different paper"}
	other.ID = other.ComputeID()
	otherKey, inserted, err := s.UpsertPaper(other)
	if err != nil {
		t.Fatal(err)
	}
	if key == otherKey || !inserted {
		t.Fatalf("stale title key overwrote corrected paper: key=%s, inserted=%v", otherKey, inserted)
	}
}

func TestCiteKeyIsUniqueCaseInsensitive(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.db.Exec(`INSERT INTO papers (dedup_key, cite_key, title, fetched_at) VALUES (?, ?, ?, ?)`,
		"doi:10.1/case-a", "Ywh", "Case A", "2026-11-30T00:00:00Z"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO papers (dedup_key, cite_key, title, fetched_at) VALUES (?, ?, ?, ?)`,
		"doi:10.1/case-b", "YWH", "Case B", "2026-11-30T00:00:00Z"); err == nil {
		t.Fatal("大小写不同的 cite_key 不得同时存在")
	}
	for _, variant := range []string{"Ywh", "ywh", "YWH"} {
		p, err := s.GetByCiteKey(variant)
		if err != nil || p == nil || p.Title != "Case A" {
			t.Fatalf("GetByCiteKey(%q) 应唯一命中 Case A，got %+v err=%v", variant, p, err)
		}
	}
}

func TestUpsertPapersRollsBackWholeBatch(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.db.Exec(`CREATE TRIGGER reject_second_paper BEFORE INSERT ON papers
		WHEN NEW.doi = '10.1/b' BEGIN SELECT RAISE(ABORT, 'forced failure'); END`); err != nil {
		t.Fatal(err)
	}
	_, err := s.UpsertPapers([]model.Paper{
		{Title: "A", DOI: "10.1/a", Abstract: "a"},
		{Title: "B", DOI: "10.1/b", Abstract: "b"},
	})
	if err == nil {
		t.Fatal("第二篇失败时整批应返回错误")
	}
	var count int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM papers`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("批次失败后不得留下部分提交数据，got %d 篇", count)
	}
}

func TestRefsTransactionsRollbackOnFailure(t *testing.T) {
	s := newTestStore(t)
	key, _, err := s.UpsertPaper(model.Paper{Title: "Study", Abstract: "Evidence"})
	if err != nil {
		t.Fatal(err)
	}
	old := model.PaperRef{CiteKey: key, SentenceHash: "old", Manuscript: "doc.md", Sentence: "Old"}
	if err := s.AddRef(old); err != nil {
		t.Fatal(err)
	}
	refs := []model.PaperRef{
		{CiteKey: key, SentenceHash: "new", Manuscript: "doc.md", Sentence: "New"},
		{CiteKey: "missing-key", SentenceHash: "missing", Manuscript: "doc.md"},
	}
	for _, replace := range []bool{false, true} {
		var err error
		if replace {
			err = s.ReplaceRefsByManuscript("doc.md", refs)
		} else {
			err = s.AddRefs(refs)
		}
		if err == nil {
			t.Fatal("missing key must fail")
		}
		got, err := s.GetRefsByManuscript("doc.md")
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || got[0].SentenceHash != "old" {
			t.Fatalf("failed operation changed old refs: %+v", got)
		}
	}
}
