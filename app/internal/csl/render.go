// render.go 面向业务层的渲染器：注册论文、按文档顺序渲染引用簇、生成文末列表。

package csl

import (
	"fmt"
	"slices"
	"strconv"

	"litkit/internal/model"
)

// Renderer 一次渲染会话（正文引用标记 + 文末参考文献）。
type Renderer struct {
	eng  *Engine
	byID map[string]Item
}

// NewRenderer 用样式创建渲染会话。
func NewRenderer(st *Style) (*Renderer, error) {
	if st == nil {
		return nil, fmt.Errorf("csl: 样式为空")
	}
	eng, err := NewEngine(st.Content)
	if err != nil {
		return nil, err
	}
	return &Renderer{eng: eng, byID: make(map[string]Item)}, nil
}

// Add 注册论文条目；后续 Cite 用 ItemFromPaper 生成的 ID 引用。
func (r *Renderer) Add(papers []model.Paper) error {
	items := ItemsFromPapers(papers)
	for _, it := range items {
		r.byID[it.ID] = it
	}
	return r.eng.Add(items...)
}

// Cite 渲染一个引用簇（按传入顺序），返回正文标记。
func (r *Renderer) Cite(ids ...string) (string, error) {
	items := make([]Item, 0, len(ids))
	for _, id := range ids {
		it, ok := r.byID[id]
		if !ok {
			return "", fmt.Errorf("csl: 未注册的条目 %q", id)
		}
		items = append(items, it)
	}
	return r.eng.Cite(items...)
}

// CitationMarks 按提交顺序取回消歧后的全部正文标记。
func (r *Renderer) CitationMarks() []string {
	marks := make([]string, r.eng.nextID)
	for i := range marks {
		marks[i] = r.eng.marks["lk"+strconv.Itoa(i+1)]
	}
	return marks
}

// Bibliography 返回文末参考文献条目（按样式排序/编号）。
func (r *Renderer) Bibliography() ([]string, error) {
	entries, err := r.eng.Bibliography()
	if err == nil && len(entries) != len(r.byID) {
		return nil, fmt.Errorf("csl: 已登记 %d 篇，样式仅生成 %d 条参考文献，请核对条目标识和样式", len(r.byID), len(entries))
	}
	return entries, err
}

// RenderBibliography 一次性渲染整份参考文献列表（按 papers 顺序登记并编号）。
func RenderBibliography(papers []model.Paper, st *Style) ([]string, error) {
	r, err := NewRenderer(st)
	if err != nil {
		return nil, err
	}
	// 批量导出的条目已经过身份校验，匿名记录和旧库存的题名 ID 均可能同名。
	// 以本次导出顺序作为会话内标识，不修改调用方的记录。
	papers = slices.Clone(papers)
	for i := range papers {
		papers[i].CiteKey = strconv.Itoa(i + 1)
	}
	if err := r.Add(papers); err != nil {
		return nil, err
	}
	for _, p := range papers {
		if _, err := r.Cite(p.CiteKey); err != nil {
			return nil, err
		}
	}
	return r.Bibliography()
}
