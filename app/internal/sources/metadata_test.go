package sources

import (
	"testing"

	"litkit/internal/model"
)

func TestUniqueTitle(t *testing.T) {
	papers := []model.Paper{{Title: "Graph Neural Networks: A Review"}, {Title: "护理教育"}}
	for _, tc := range []struct {
		query string
		want  *model.Paper
	}{
		{" graph   neural networks: a review ", &papers[0]},
		{"护理教育", &papers[1]},
		{"graph neural networks", nil},
		{"", nil},
		{"教育护理", nil},
	} {
		if got := uniqueTitle(papers, tc.query); got != tc.want {
			t.Errorf("%q: got %v, want %v", tc.query, got, tc.want)
		}
	}
}
