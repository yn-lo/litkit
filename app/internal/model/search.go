package model

// SearchResult 跨源检索结果。
//
// 单源失败归入 Errors，不中断整体（FR-SEARCH-01）。
// Papers 是去重合并后的最终结果集（核对强标识符、版本与题名证据，FR-SEARCH-02）。
type SearchResult struct {
	Sources          map[string]SourceRecord `json:"-"` // 详细追溯信息仅供 --record
	Warnings         map[string][]string     `json:"warnings,omitempty"`
	FilteredExcluded int                     `json:"filteredExcluded,omitempty"`
	Deduplicated     int                     `json:"deduplicated,omitempty"`
	Total            int                     `json:"total"`
	SourceResults    map[string][]Paper      `json:"sourceResults"`
	Errors           []SourceError           `json:"errors"`
	Papers           []Paper                 `json:"papers"` // 去重合并后
	// FilteredNoAbstract 因无摘要被剔除的论文数（去重后口径）。
	// 让调用方能区分「真无结果」与「命中但全无摘要被过滤」（sourceResults 仍是过滤前命中数）。
	FilteredNoAbstract int `json:"filteredNoAbstract,omitempty"`
}

// SourceError 单源失败记录（不中断整体检索）。
type SourceError struct {
	Source string `json:"source"`
	Error  string `json:"error"`
}

// NewSearchResult 构造空 SearchResult，初始化内部切片与 map。
func NewSearchResult() *SearchResult {
	return &SearchResult{
		Sources:       map[string]SourceRecord{},
		Warnings:      map[string][]string{},
		SourceResults: map[string][]Paper{},
		Errors:        []SourceError{},
		Papers:        []Paper{},
	}
}

// SourceRecord 单源查询记录，脱敏后的检索条件和上游返回量均位于跨源合并之前。
// filteredNoAbstract 和 filteredExcluded 仅描述该源候选，其他源可能补全摘要。
type SourceRecord struct {
	Mode               string            `json:"mode"`
	Parameters         map[string]string `json:"parameters"`
	Window             int               `json:"window"`
	UpstreamTotal      *int              `json:"upstreamTotal"` // nil 表示未知，不能用本次返回量代替
	Returned           int               `json:"returned"`
	FilteredKeyword    int               `json:"filteredKeyword"`
	FilteredYear       int               `json:"filteredYear"`
	FilteredLimit      int               `json:"filteredLimit"`
	FilteredNoAbstract int               `json:"filteredNoAbstract"`
	FilteredExcluded   int               `json:"filteredExcluded"`
	LimitReached       bool              `json:"limitReached"`
	Warnings           []string          `json:"warnings,omitempty"`
	Error              string            `json:"error,omitempty"`
}
