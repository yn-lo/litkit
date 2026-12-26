package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"litkit/internal/model"
)

// SourceManual 手动录入文献的来源标识（lib stats / list --source 可区分）。
const SourceManual = "manual"

// ManualAuthor 手动录入的作者：兼容字符串（"张三" → Family）与对象（{"family","given"}）两种 JSON 形式。
type ManualAuthor struct {
	Family string `json:"family"`
	Given  string `json:"given"`
}

// UnmarshalJSON 兼容字符串与对象两种形式。
func (a *ManualAuthor) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err == nil {
		a.Family = s
		return nil
	}
	type raw ManualAuthor
	var r raw
	if err := json.Unmarshal(data, &r); err != nil {
		return fmt.Errorf("manual author: %w", err)
	}
	a.Family, a.Given = r.Family, r.Given
	return nil
}

// ManualPaperInput 手动录入的文献元数据（title 必填，默认要求 abstract）。
type ManualPaperInput struct {
	Title          string         `json:"title"`
	Authors        []ManualAuthor `json:"authors"`
	AbstractSource string         `json:"abstractSource"`
	Abstract       string         `json:"abstract"`
	Year           int            `json:"year"`
	Venue          string         `json:"venue"`
	DOI            string         `json:"doi"`
	PublishedDOI   string         `json:"publishedDoi"`
	PMID           string         `json:"pmid"`
	ArXivID        string         `json:"arxivId"`
	URL            string         `json:"url"`
	DocType        string         `json:"docType"`
	Volume         string         `json:"volume"`
	Number         string         `json:"number"`
	Pages          string         `json:"pages"`
	Publisher      string         `json:"publisher"`
	City           string         `json:"city"`
	Institution    string         `json:"institution"`
	AccessDate     string         `json:"accessDate"` // 网页访问日期（GB/T [EB/OL] 用）
}

// AddManualPaper 校验并构造手动录入的文献元数据（信任边界输入校验）。
// 非法 docType 回退 article；year 须在 [0, 2100]。
func AddManualPaper(in ManualPaperInput) (model.Paper, error) {
	return ManualPaper(in, false)
}

// ManualPaper 校验手动输入，仅在用户明确允许时接收缺摘要的条目。
func ManualPaper(in ManualPaperInput, allowNoAbstract bool) (model.Paper, error) {
	if strings.TrimSpace(in.Title) == "" {
		return model.Paper{}, errors.New("manual: title 必填")
	}
	if !allowNoAbstract && strings.TrimSpace(in.Abstract) == "" {
		return model.Paper{}, errors.New("manual: abstract 默认必填（缺失时可显式 --allow-no-abstract）")
	}
	if in.Year < 0 || in.Year > 2100 {
		return model.Paper{}, fmt.Errorf("manual: year %d 超出合理范围 [0, 2100]", in.Year)
	}
	source := strings.ToLower(strings.TrimSpace(in.AbstractSource))
	switch source {
	case "", "original", "manual", "ai":
	default:
		return model.Paper{}, errors.New("manual: abstractSource 须为 original|manual|ai")
	}
	if strings.TrimSpace(in.Abstract) == "" {
		source = ""
	}
	docType := in.DocType
	if !validDocType(docType) {
		docType = model.DocTypeArticle
	}
	authors := make([]model.Author, len(in.Authors))
	for i, a := range in.Authors {
		authors[i] = model.Author{Family: strings.TrimSpace(a.Family), Given: strings.TrimSpace(a.Given)}
	}
	p := model.Paper{
		Title:          strings.TrimSpace(in.Title),
		Authors:        authors,
		Abstract:       strings.TrimSpace(in.Abstract),
		AbstractSource: source,
		Year:           in.Year,
		Venue:          in.Venue,
		DOI:            strings.TrimSpace(in.DOI),
		PublishedDOI:   in.PublishedDOI,
		PMID:           in.PMID,
		ArXivID:        in.ArXivID,
		URL:            in.URL,
		DocType:        docType,
		Volume:         in.Volume,
		Number:         in.Number,
		Pages:          in.Pages,
		Publisher:      in.Publisher,
		City:           in.City,
		Institution:    in.Institution,
		AccessDate:     strings.TrimSpace(in.AccessDate),
		Source:         SourceManual,
	}
	p.NormalizeIdentifiers()
	if p.DocType == "" && (p.ArXivID != "" || p.PublishedDOI != "") {
		p.DocType = model.DocTypePreprint
	}
	if p.PublishedDOI != "" && (p.PublishedDOI == p.DOI || p.DocType != model.DocTypePreprint) {
		return model.Paper{}, errors.New("manual: publishedDoi 应为预印本关联的正式版 DOI，请与本文 doi 分开")
	}
	p.SetFieldSources()
	p.ID = p.ComputeID()
	return p, nil
}

// validDocType 判断文献类型是否为 model 包注册的枚举之一。
func validDocType(dt string) bool {
	switch dt {
	case "", model.DocTypeArticle, model.DocTypeJournalArticle, model.DocTypePreprint,
		model.DocTypeDataset, model.DocTypeBook, model.DocTypeMonograph,
		model.DocTypeConference, model.DocTypeProceedings, model.DocTypeReport,
		model.DocTypeThesis, model.DocTypePatent, model.DocTypeSoftware, model.DocTypeWebpage:
		return true
	}
	return false
}
