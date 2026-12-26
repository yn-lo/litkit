// manuscript.go 手稿占位符解析与渲染流水线（FR-REF-08/09/11）。
//
// 正文中 [@token] 形式的占位符（Pandoc 风格）：
//   - 裸 token 视为 citeKey，查本地库（先精确匹配，未命中再大写重试一次）
//   - 带前缀 doi:/pmid:/arxiv:/title: 的 token 经 MetadataFetcher 现场反查，成功后 UpsertPaper 入库取 citeKey
//   - 解析失败（库未命中、Fetch 未命中）记入 Unresolved，不静默丢弃
//   - 运行错误（网络、解析、入库失败）向上返回，不伪装成 Unresolved
//
// 正式样式由 CSL 引擎渲染；preview/草稿视图是独立的 Go 实现（不依赖引擎）。
// 同一论文（优先按 citeKey 去重）无论被引用几次只占一个编号，按首次出现顺序编号。

package core

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"litkit/internal/csl"
	"litkit/internal/model"
	"litkit/internal/storage"
	"litkit/internal/util/textutil"
)

// PaperStore 手稿流水线所需的最小存储接口（便于测试注入 fake）。
type PaperStore interface {
	GetByCiteKey(citeKey string) (*model.Paper, error)
	UpsertPaper(p model.Paper) (string, bool, error)
}

// Fetcher 手稿流水线所需的反查接口（*MetadataFetcher 实现之，便于测试注入 fake）。
type Fetcher interface {
	Fetch(ctx context.Context, idType, identifier string) (*model.Paper, error)
}

// CitationCluster 用正文 UTF-8 字节偏移区分同一文献在不同位置的组合。
type CitationCluster struct {
	Start  int      `json:"start"`
	End    int      `json:"end"`
	Tokens []string `json:"tokens"`
	Mark   string   `json:"mark"`
}

// ManuscriptResult 手稿处理产物。
type ManuscriptResult struct {
	Clusters     []CitationCluster
	Text         string            // 占位符替换后的正文
	CitationMap  map[string]string // token（原文写法）→ 正文引用标记，如 "[1]" 或 "(Vaswani, 2017)"
	Papers       []model.Paper     // 按首次出现顺序、去重后的论文（第 i 篇引用编号 = i+1）
	Unresolved   []string          // 未解析 token（原文出现顺序、去重）
	Bibliography []string          // 文末参考文献条目（已按样式渲染）
	Restore      *RestoreMap       // 投稿版 → 草稿的还原映射（FormatManuscript 生成）
}

// RestoreMap 投稿版还原映射：记录渲染后正文的引用位置与原文占位符。
// 随投稿版一起落盘（{base}_{ts}.restore.json），供 `litkit restore` 精确还原草稿。
type RestoreMap struct {
	HadBOM          bool          `json:"hadBOM,omitempty"`
	Version         int           `json:"version"`
	FormattedSHA256 string        `json:"formattedSha256"` // 投稿版 md 全文 SHA256，防止映射与正文错配
	BodyBytes       int           `json:"bodyBytes"`       // 正文字节数（不含文末参考文献）
	Spans           []RestoreSpan `json:"spans"`
}

// RestoreSpan 一处渲染后引用（簇）在正文中的字节区间及原始占位符。
type RestoreSpan struct {
	Start int    `json:"start"`
	End   int    `json:"end"`
	Raw   string `json:"raw"` // 原文占位符（如 [@Kxq] 或 [@Kxq,Abc]）
}

// RestoreMapVersion 当前还原映射格式版本。
const RestoreMapVersion = 1

// ResolvedItem 一个占位符的解析结果。
type ResolvedItem struct {
	Start, End   int
	Line, Column int // 原始行列，按字符从 1 起算
	Reason       string
	Token        string // 占位符内的 token
	Raw          string // 原始 [@token] 文本
	PaperIndex   int    // Papers 下标；-1 表示未解析
}

// UnresolvedCitation 逐处描述无法渲染的占位符，位置指向原稿中的左方括号。
type UnresolvedCitation struct {
	Token  string `json:"token"`
	Line   int    `json:"line"`
	Column int    `json:"column"`
	Reason string `json:"reason"`
}

// ResolvedManuscript 解析完成、尚未渲染的手稿。
type ResolvedManuscript struct {
	HasRefs           bool
	TitleMatched      bool
	UnresolvedDetails []UnresolvedCitation
	HadBOM            bool
	Source            string // 未改写的正文
	Items             []ResolvedItem
	Papers            []model.Paper
	Unresolved        []string
}

// ResolveManuscript 解析手稿中的占位符并建立引用表，不产生任何渲染结果。
//
// 语义未命中（库中无此条目）只记入 Unresolved 不中断流水线；运行错误向上返回。
// 先解析一次，正式渲染与 preview 视图共享同一结果，避免 [@doi:] 重复联网反查。
func ResolveManuscript(ctx context.Context, store PaperStore, fetcher Fetcher, src string) (*ResolvedManuscript, error) {
	return ResolveWithOptions(ctx, store, fetcher, src, false)
}

// ResolveWithOptions 仅在明确允许时将无摘要的反查结果入库。
func ResolveWithOptions(ctx context.Context, store PaperStore, fetcher Fetcher, src string, allowNoAbstract bool) (*ResolvedManuscript, error) {
	res := parseCitations(src)
	seen := make(map[string]int)
	unseen := make(map[string]bool)
	resolved := make(map[string]tokenResult)
	for i := range res.Items {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		m := &res.Items[i]
		r, cached := resolved[m.Token]
		if m.Reason != "" {
			r = tokenResult{reason: m.Reason}
		} else if !cached {
			var err error
			r, err = resolvePaper(ctx, store, fetcher, m.Token, allowNoAbstract)
			if err != nil {
				return nil, err
			}
			resolved[m.Token] = r
		}
		if r.paper == nil {
			if !unseen[m.Token] {
				unseen[m.Token] = true
				res.Unresolved = append(res.Unresolved, m.Token)
			}
			res.UnresolvedDetails = append(res.UnresolvedDetails, UnresolvedCitation{Token: m.Token, Line: m.Line, Column: m.Column, Reason: r.reason})
			m.PaperIndex = -1
			continue
		}
		key := csl.ItemID(*r.paper)
		idx, ok := seen[key]
		if !ok {
			idx = len(res.Papers)
			seen[key] = idx
			res.Papers = append(res.Papers, *r.paper)
		} else if !cached {
			// 反查可能在本地键首次引用后补足字段，所有别名共享最后一次合并结果。
			res.Papers[idx] = *r.paper
		}
		if typ, _, ok := textutil.Identifier(m.Token); ok && typ == "title" {
			res.TitleMatched = true
		}
		m.PaperIndex = idx
	}
	return res, nil
}

func parseCitations(src string) *ResolvedManuscript {
	res := &ResolvedManuscript{HadBOM: strings.HasPrefix(src, "\uFEFF"), Source: strings.TrimPrefix(src, "\uFEFF"), Unresolved: []string{}}
	lines := strings.Split(res.Source, "\n")
	text, _, refs := textutil.CitationLines(lines)
	offset := 0
	for i, line := range text {
		res.HasRefs = res.HasRefs || refs[i]
		for _, m := range textutil.CitationCandidateRE.FindAllStringSubmatchIndex(line, -1) {
			raw := lines[i][m[0]:m[1]]
			item := ResolvedItem{Start: offset + m[0], End: offset + m[1], Raw: raw, Token: raw, Line: i + 1, Column: utf8.RuneCountInString(lines[i][:m[0]]) + 1}
			tokens := textutil.CitationTokens(line[m[2]:m[3]])
			switch {
			case !strings.HasSuffix(raw, "]"):
				item.Reason = "unclosed"
			case len(tokens) == 0:
				item.Reason = "malformed"
			default:
				for _, token := range tokens {
					item.Token = token
					if len(tokens) > 1 {
						item.Raw = "[@" + token + "]"
					}
					res.Items = append(res.Items, item)
					// 组合中只有首项消费原始占位符，后续成员在同一末尾位置插入，便于精确还原。
					item.Start = item.End
				}
				continue
			}
			res.Items = append(res.Items, item)
		}
		offset += len(lines[i]) + 1
	}
	return res
}

type tokenResult struct {
	paper  *model.Paper
	reason string
}

// FormatManuscript 用 CSL 样式渲染正文引用标记与文末列表。
func FormatManuscript(res *ResolvedManuscript, style *csl.Style) (*ManuscriptResult, error) {
	renderer, err := csl.NewRenderer(style)
	if err != nil {
		return nil, err
	}
	if err := renderer.Add(res.Papers); err != nil {
		return nil, err
	}
	out := &ManuscriptResult{
		CitationMap: make(map[string]string),
		Papers:      res.Papers,
		Unresolved:  res.Unresolved,
	}
	// 先向 CSL 提交所有簇，再用最终标记计算正文与还原偏移。
	var groups [][]ResolvedItem
	for i := 0; i < len(res.Items); {
		j := i + 1
		if res.Items[i].PaperIndex >= 0 {
			for j < len(res.Items) && res.Items[j].PaperIndex >= 0 && strings.Trim(res.Source[res.Items[j-1].End:res.Items[j].Start], " \t") == "" {
				j++
			}
			ids := make([]string, 0, j-i)
			for _, it := range res.Items[i:j] {
				ids = append(ids, csl.ItemID(res.Papers[it.PaperIndex]))
			}
			if _, err := renderer.Cite(ids...); err != nil {
				return nil, err
			}
		}
		groups = append(groups, res.Items[i:j])
		i = j
	}
	marks := renderer.CitationMarks()
	spans := make([]RestoreSpan, 0, len(groups))
	var b strings.Builder
	pos := 0
	for _, group := range groups {
		first, last := group[0], group[len(group)-1]
		b.WriteString(res.Source[pos:first.Start])
		pos = last.End
		raw := res.Source[first.Start:pos]
		mark := first.Raw
		if first.PaperIndex >= 0 {
			mark, marks = marks[0], marks[1:]
			cluster := CitationCluster{Start: b.Len(), End: b.Len() + len(mark), Mark: mark}
			for _, it := range group {
				cluster.Tokens = append(cluster.Tokens, it.Token)
				if _, ok := out.CitationMap[it.Token]; !ok || len(group) == 1 {
					out.CitationMap[it.Token] = mark
				}
			}
			out.Clusters = append(out.Clusters, cluster)
		}
		start := b.Len()
		b.WriteString(mark)
		if raw != mark {
			spans = append(spans, RestoreSpan{Start: start, End: b.Len(), Raw: raw})
		}
	}
	b.WriteString(res.Source[pos:])
	out.Text = b.String()
	out.Restore = &RestoreMap{Version: RestoreMapVersion, HadBOM: res.HadBOM, BodyBytes: b.Len(), Spans: spans}
	if !res.HasRefs {
		out.Bibliography, err = renderer.Bibliography()
	}
	if err != nil {
		return nil, err
	}
	return out, nil
}

// FormatPreview 渲染 preview/草稿视图：内联自描述标记 + 核对清单，不经过 CSL 引擎。
func FormatPreview(res *ResolvedManuscript) *ManuscriptResult {
	out := &ManuscriptResult{
		CitationMap: make(map[string]string),
		Papers:      res.Papers,
		Unresolved:  res.Unresolved,
	}
	var b strings.Builder
	pos := 0
	for _, it := range res.Items {
		b.WriteString(res.Source[pos:it.Start])
		if it.PaperIndex >= 0 {
			mark := previewMark(res.Papers[it.PaperIndex])
			out.CitationMap[it.Token] = mark
			b.WriteString(mark)
		} else {
			b.WriteString(it.Raw)
		}
		pos = it.End
	}
	b.WriteString(res.Source[pos:])
	out.Text = b.String()
	if !res.HasRefs {
		out.Bibliography = previewBibliography(res.Papers)
	}
	return out
}

// resolvePaper 运行错误直接返回。语义未命中和冲突保留逐处原因，交由严格模式阻断。
func resolvePaper(ctx context.Context, store PaperStore, fetcher Fetcher, token string, allowNoAbstract bool) (tokenResult, error) {
	if store == nil {
		return tokenResult{}, fmt.Errorf("manuscript: 未初始化文献库，无法解析 %s", token)
	}
	idType, ident, isIdentifier := textutil.Identifier(token)
	if !isIdentifier {
		p, err := store.GetByCiteKey(token)
		if err == nil && p == nil {
			p, err = store.GetByCiteKey(strings.ToUpper(token))
		}
		return tokenResult{paper: p, reason: "not_found"}, err
	}
	if ident == "" || fetcher == nil {
		return tokenResult{reason: "not_resolved"}, nil
	}
	p, err := fetcher.Fetch(ctx, idType, ident)
	if err != nil {
		return tokenResult{}, fmt.Errorf("manuscript: 反查 %s 失败: %w", token, err)
	}
	if p == nil {
		return tokenResult{reason: "not_found_or_ambiguous"}, nil
	}
	if !allowNoAbstract && !p.HasAbstract() {
		return tokenResult{reason: "no_abstract"}, nil
	}
	key, _, err := store.UpsertPaper(*p)
	if errors.Is(err, storage.ErrIdentityConflict) {
		return tokenResult{reason: "identity_conflict"}, nil
	}
	if err != nil {
		return tokenResult{}, fmt.Errorf("manuscript: 入库 %s 失败: %w", token, err)
	}
	// 取实际合并后的记录，避免稀疏反查覆盖已核实作者、期刊或页码。
	full, err := store.GetByCiteKey(key)
	if err != nil {
		return tokenResult{}, err
	}
	if full == nil {
		return tokenResult{}, fmt.Errorf("manuscript: 无法读取已合并文献 %s", key)
	}
	return tokenResult{paper: full}, nil
}

// previewMark 预览模式内联标记：有 DOI 用 [@doi:{DOI} — {标题}]，否则 [@标题]。
func previewMark(p model.Paper) string {
	title := cleanTitle(p.Title)
	if p.DOI != "" {
		return "[@doi:" + p.DOI + " — " + title + "]"
	}
	return "[@" + title + "]"
}

// previewBibliography 草稿视图的核对清单：编号 + 题名 + 作者 + 年份 + DOI。
func previewBibliography(papers []model.Paper) []string {
	out := make([]string, 0, len(papers))
	for i, p := range papers {
		parts := []string{cleanTitle(p.Title)}
		if a := authorsAPA(p.Authors); a != "" {
			parts = append(parts, strings.TrimSuffix(a, "."))
		}
		if p.Year > 0 {
			parts = append(parts, strconv.Itoa(p.Year))
		}
		if p.DOI != "" {
			parts = append(parts, p.DOI)
		}
		out = append(out, "["+strconv.Itoa(i+1)+"] "+strings.Join(parts, ". ")+".")
	}
	return out
}

// authorsAPA 按 APA 7 列至多 20 位作者；超过时列前 19 位、省略号和末位。
func authorsAPA(as []model.Author) string {
	const maxAuthors = 20
	parts := make([]string, 0, len(as))
	for _, a := range as {
		if name := authorAPA(a); name != "" {
			parts = append(parts, name)
		}
	}
	if len(parts) > maxAuthors {
		return strings.Join(parts[:maxAuthors-1], ", ") + ", … " + parts[len(parts)-1]
	}
	if len(parts) <= 1 {
		return strings.Join(parts, "")
	}
	return strings.Join(parts[:len(parts)-1], ", ") + ", & " + parts[len(parts)-1]
}

// authorAPA 单作者：Family, G. M.
func authorAPA(a model.Author) string {
	f := strings.TrimSpace(a.Family)
	g := strings.TrimSpace(a.Given)
	switch {
	case f != "" && g != "":
		return f + ", " + initials(g)
	case f != "":
		return f
	case g != "":
		return g
	}
	return ""
}

// initials 将名字转为首字母缩写（每个词取首字母大写 + "."，空格分隔）。
func initials(name string) string {
	fields := strings.Fields(name)
	if len(fields) == 0 {
		return ""
	}
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		r := []rune(f)
		if len(r) == 0 {
			continue
		}
		out = append(out, strings.ToUpper(string(r[0]))+".")
	}
	return strings.Join(out, " ")
}

// cleanTitle 清理题名：折叠空白、去首尾空格。
func cleanTitle(t string) string {
	return strings.Join(strings.Fields(t), " ")
}

// 手稿产物逻辑名（map key，FR-REF-11）。实际落盘文件名为 {base}_{时间戳}.{ext}。
const (
	ManuscriptFormatted = "formatted.md" // 正文 + 文末参考文献列表
	ManuscriptBib       = "refs.bib"
	ManuscriptRIS       = "refs.ris"
	ManuscriptRestore   = "restore.json" // 投稿版 → 草稿的还原映射
	manuscriptFilePerm  = 0o600
)

// ManuscriptStamp 生成产物文件名时间戳（精确到毫秒，所有产物共用同一值）。
// 毫秒级避免 AI 重试或并发调用在同一秒内静默覆盖上一批产物。
func ManuscriptStamp(t time.Time) string {
	return fmt.Sprintf("%s_%03d", t.Format("20060102_150405"), t.Nanosecond()/int(time.Millisecond))
}

// RefListHeading 文末文献节标题：英文模式用 References，其余用 参考文献。
func RefListHeading(lang string) string {
	if strings.EqualFold(strings.TrimSpace(lang), "en") {
		return "References"
	}
	return "参考文献"
}

// formattedContent 构建最终文稿：正文 + 文末参考文献列表（FR-REF-09/11）。
// 无论何种样式（含 preview）均追加列表；无引用论文时仅返回正文。
func formattedContent(res *ManuscriptResult, heading string) string {
	if len(res.Bibliography) == 0 {
		return res.Text
	}
	return res.Text + "\n\n# " + heading + "\n\n" + strings.Join(res.Bibliography, "\n\n")
}

// RestoreDraft 用还原映射把投稿版正文还原为草稿正文（丢弃文末参考文献）。
//
// 校验投稿版 SHA256，确保映射与正文来自同一次生成；内容被改动过则拒绝还原，
// 避免按失效的字节偏移改错位置。正文之外的参考文献列表不在还原范围内。
func RestoreDraft(formatted []byte, m *RestoreMap) ([]byte, error) {
	if m == nil {
		return nil, fmt.Errorf("restore: 缺少还原映射")
	}
	if m.Version != RestoreMapVersion {
		return nil, fmt.Errorf("restore: 映射版本 %d 不受支持（当前 %d）", m.Version, RestoreMapVersion)
	}
	if !strings.EqualFold(sha256Hex(string(formatted)), m.FormattedSHA256) {
		return nil, fmt.Errorf("restore: 投稿版内容已变化（SHA256 不匹配），无法精确还原；请用草稿重新生成投稿版")
	}
	if m.BodyBytes < 0 || m.BodyBytes > len(formatted) {
		return nil, fmt.Errorf("restore: 映射的正文长度 %d 超出投稿版大小 %d", m.BodyBytes, len(formatted))
	}
	body := formatted[:m.BodyBytes]
	var out bytes.Buffer
	if m.HadBOM {
		out.WriteString("\uFEFF")
	}
	last := 0
	for _, s := range m.Spans {
		if s.Start < last || s.End < s.Start || s.End > len(body) {
			return nil, fmt.Errorf("restore: 映射区间非法 [%d,%d)", s.Start, s.End)
		}
		out.Write(body[last:s.Start])
		out.WriteString(s.Raw)
		last = s.End
	}
	out.Write(body[last:])
	return out.Bytes(), nil
}

// sha256Hex 返回字符串内容的 SHA256 十六进制摘要。
func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// WriteManuscriptOutputs 落盘 {base}_{ts}.md（正文+文末引用列表）/ {base}_{ts}.bib / {base}_{ts}.ris
// / {base}_{ts}.restore.json（投稿版还原映射）。
//
// 返回 逻辑名 → 绝对路径 映射（ManuscriptFormatted/ManuscriptBib/ManuscriptRIS/ManuscriptRestore）；
// 不含 docx（由调用方按需经 PandocToDocx 转换）。
func WriteManuscriptOutputs(outDir, base, ts string, res *ManuscriptResult, heading string) (map[string]string, error) {
	content := formattedContent(res, heading)
	outputs := []manuscriptOutput{
		{name: base + "_" + ts + ".md", data: []byte(content)},
		{name: base + "_" + ts + ".bib", data: []byte(BibTeXFromPapers(res.Papers))},
		{name: base + "_" + ts + ".ris", data: []byte(RISFromPapers(res.Papers))},
	}
	files := map[string]string{
		ManuscriptFormatted: filepath.Join(outDir, outputs[0].name),
		ManuscriptBib:       filepath.Join(outDir, outputs[1].name),
		ManuscriptRIS:       filepath.Join(outDir, outputs[2].name),
	}
	if res.Restore != nil {
		// 映射与正文同批写入：哈希锚定正文，restore 时据此拒绝已改动的投稿版。
		m := *res.Restore
		m.FormattedSHA256 = sha256Hex(content)
		data, err := json.MarshalIndent(m, "", "  ")
		if err != nil {
			return nil, fmt.Errorf("manuscript: 生成还原映射: %w", err)
		}
		outputs = append(outputs, manuscriptOutput{name: base + "_" + ts + ".restore.json", data: append(data, '\n')})
		files[ManuscriptRestore] = filepath.Join(outDir, outputs[len(outputs)-1].name)
	}
	if err := writeOutputFiles(outDir, outputs); err != nil {
		return nil, err
	}
	return files, nil
}

// WritePreviewOutput 额外写出 preview 版本 md（{base}_{ts}.preview.md）。
// 供 --preview 时与正常 formatted.md 并存输出，便于人工核查引用指向。
func WritePreviewOutput(outDir, base, ts string, res *ManuscriptResult, heading string) (string, error) {
	name := base + "_" + ts + ".preview.md"
	if err := writeOutputFiles(outDir, []manuscriptOutput{{name: name, data: []byte(formattedContent(res, heading))}}); err != nil {
		return "", err
	}
	return filepath.Join(outDir, name), nil
}

type manuscriptOutput struct {
	name string
	data []byte
}

type stagedOutput struct {
	manuscriptOutput
	path, temp, backup string
	backedUp           bool
	committed          bool
}

// writeOutputFiles 先在同目录写齐临时文件，再逐个原子替换；任一步失败都回滚已提交文件。
// 已有普通文件先移到同目录备份，避免跨平台 Rename 覆盖语义差异造成数据丢失。
func writeOutputFiles(outDir string, outputs []manuscriptOutput) error {
	staged := make([]stagedOutput, len(outputs))
	if err := preflightOutputs(outDir, outputs, staged); err != nil {
		return err
	}
	if err := stageOutputFiles(outDir, staged); err != nil {
		return err
	}
	return commitOutputFiles(staged)
}

func preflightOutputs(outDir string, outputs []manuscriptOutput, staged []stagedOutput) error {
	for i, out := range outputs {
		path := filepath.Join(outDir, out.name)
		info, err := os.Lstat(path)
		switch {
		case err == nil && !info.Mode().IsRegular():
			return fmt.Errorf("manuscript: 写入 %s 失败: 目标不是普通文件", out.name)
		case err != nil && !os.IsNotExist(err):
			return fmt.Errorf("manuscript: 检查 %s 失败: %w", out.name, err)
		}
		staged[i].manuscriptOutput = out
		staged[i].path = path
	}
	return nil
}

func cleanupOutputTemps(staged []stagedOutput) {
	for _, out := range staged {
		if out.temp != "" {
			_ = os.Remove(out.temp)
		}
	}
}

func stageOutputFiles(outDir string, staged []stagedOutput) error {
	for i := range staged {
		f, err := os.CreateTemp(outDir, "."+staged[i].name+".*.tmp")
		if err != nil {
			cleanupOutputTemps(staged)
			return fmt.Errorf("manuscript: 创建 %s 临时文件失败: %w", staged[i].name, err)
		}
		staged[i].temp = f.Name()
		if err = f.Chmod(manuscriptFilePerm); err == nil {
			_, err = f.Write(staged[i].data)
		}
		if err == nil {
			err = f.Sync()
		}
		closeErr := f.Close()
		if err == nil {
			err = closeErr
		}
		if err != nil {
			cleanupOutputTemps(staged)
			return fmt.Errorf("manuscript: 写入 %s 临时文件失败: %w", staged[i].name, err)
		}
	}
	return nil
}

func commitOutputFiles(staged []stagedOutput) error {
	for i := range staged {
		out := &staged[i]
		if _, err := os.Lstat(out.path); err == nil {
			out.backup = out.temp + ".bak"
			if err := os.Rename(out.path, out.backup); err != nil {
				rollbackOutputs(staged)
				cleanupOutputTemps(staged)
				return fmt.Errorf("manuscript: 备份 %s 失败: %w", out.name, err)
			}
			out.backedUp = true
		} else if !os.IsNotExist(err) {
			rollbackOutputs(staged)
			cleanupOutputTemps(staged)
			return fmt.Errorf("manuscript: 检查 %s 失败: %w", out.name, err)
		}
		if err := os.Rename(out.temp, out.path); err != nil {
			rollbackOutputs(staged)
			cleanupOutputTemps(staged)
			return fmt.Errorf("manuscript: 提交 %s 失败: %w", out.name, err)
		}
		out.temp = ""
		out.committed = true
	}
	for _, out := range staged {
		if out.backedUp {
			_ = os.Remove(out.backup)
		}
	}
	return nil
}

// rollbackOutputs 恢复已备份目标并删除本次新提交的文件；恢复失败时保留备份供人工恢复。
func rollbackOutputs(staged []stagedOutput) {
	for i := len(staged) - 1; i >= 0; i-- {
		out := &staged[i]
		if out.committed {
			_ = os.Remove(out.path)
		}
		if out.backedUp {
			_ = os.Rename(out.backup, out.path)
		}
	}
}

//go:embed assets/reference.docx
var referenceDocx []byte

// PandocToDocx 调用 pandoc 将 markdown 转为 docx（FR-REF-11）。
// 使用内置 reference.docx 模板：黑色全网格表格、表头加粗，全文纯黑（中文宋体/英文 Times New Roman）；
// 同时禁用语法高亮，避免 pandoc 注入彩色代码样式。可执行文件固定为 pandoc，参数为本地文件路径；
// 调用方负责 LookPath 预检与降级提示。
func PandocToDocx(src, dst string) error {
	ref, err := os.CreateTemp("", "litkit-reference-*.docx")
	if err != nil {
		return fmt.Errorf("pandoc: create reference doc: %w", err)
	}
	refPath := ref.Name()
	defer func() {
		_ = ref.Close()
		_ = os.Remove(refPath)
	}()
	if _, err := ref.Write(referenceDocx); err != nil {
		return fmt.Errorf("pandoc: write reference doc: %w", err)
	}
	if err := ref.Close(); err != nil {
		return fmt.Errorf("pandoc: close reference doc: %w", err)
	}
	// #nosec G204 -- 可执行文件固定为 pandoc，参数为本地文件路径，无 shell 注入面。
	cmd := exec.Command("pandoc", src, "--no-highlight", "--reference-doc", refPath, "-o", dst)
	// 子进程不继承 LITKIT_* 配置（其中可能含 API key），避免密钥外泄给 pandoc。
	cmd.Env = envWithoutLitkit(os.Environ())
	out, err := cmd.CombinedOutput()
	if err != nil {
		if len(out) > 0 {
			return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
		}
		return err
	}
	return nil
}

// envWithoutLitkit 过滤掉 LITKIT_ 前缀的环境变量（子进程不应得知本工具凭据）。
// Windows 环境变量名大小写不敏感，故判断前缀时统一转大写。
func envWithoutLitkit(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if strings.HasPrefix(strings.ToUpper(kv), "LITKIT_") {
			continue
		}
		out = append(out, kv)
	}
	return out
}
