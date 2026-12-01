package lint

import (
	"math"
	"testing"
)

// TestSpec_Validate_citationBounds 引用阈值必须处于有效范围且软提示不得晚于硬判定。
func TestSpec_Validate_citationBounds(t *testing.T) {
	cases := []struct {
		name string
		edit func(*CitationSpec)
	}{
		{"negative warn age", func(c *CitationSpec) { c.WarnAgeYears = -1 }},
		{"warn exceeds max", func(c *CitationSpec) { c.WarnAgeYears = 11; c.MaxAgeYears = 10 }},
		{"ratio above one", func(c *CitationSpec) { c.SelfCitationMaxRatio = 1.01 }},
		{"ratio nan", func(c *CitationSpec) { c.SelfCitationMaxRatio = math.NaN() }},
		{"ratio inf", func(c *CitationSpec) { c.SelfCitationMaxRatio = math.Inf(1) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spec := DefaultSpec()
			tc.edit(&spec.Citation)
			if err := spec.Validate(); err == nil {
				t.Fatal("非法 citation 阈值应校验失败")
			}
		})
	}
}

// TestSpec_Validate_forbiddenTerms 空 term 应被拒绝（R7.3 禁用字词校验）。
func TestSpec_Validate_forbiddenTerms(t *testing.T) {
	spec := DefaultSpec()
	spec.ForbiddenTerms = []ForbiddenTerm{{Term: "   "}}
	if err := spec.Validate(); err == nil {
		t.Error("forbidden_terms 空 term 应校验失败")
	}
	spec2 := DefaultSpec()
	spec2.ForbiddenTerms = []ForbiddenTerm{{Term: "Ⓡ", Note: ""}}
	if err := spec2.Validate(); err != nil {
		t.Errorf("合法 forbidden_terms 不应失败: %v", err)
	}
}
