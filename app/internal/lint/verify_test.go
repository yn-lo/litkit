package lint

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"litkit/internal/model"
	"litkit/internal/storage"
)

// runContent 写临时 md 文件并执行验证（ParseSource + Run 集成）。
func runContent(t *testing.T, content string, spec *ManuscriptSpec, opts Options) FileReport {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "doc.md")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	src, err := ParseSource(path)
	if err != nil {
		t.Fatalf("ParseSource: %v", err)
	}
	return Run(src, spec, opts)
}

// violationsOf 过滤出指定规则的违规。
func violationsOf(fr FileReport, id string) []Violation {
	var out []Violation
	for _, v := range fr.Violations {
		if v.RuleID == id {
			out = append(out, v)
		}
	}
	return out
}

func bodyHas(src *Source, want string) bool {
	for _, ln := range src.Body {
		if ln == want {
			return true
		}
	}
	return false
}

func zhChapter() Options {
	return Options{Lang: "zh", Mode: ModeChapter, PaperType: PaperTypeEmpirical}
}
func zhDraft() Options { return Options{Lang: "zh", Mode: ModeDraft, PaperType: PaperTypeEmpirical} }
func zhFinal() Options { return Options{Lang: "zh", Mode: ModeFinal, PaperType: PaperTypeEmpirical} }

func TestParseSource(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "doc.md")
	content := "# 标题\n\n正文一行。\n\n```go\ncode line\n```\n\n| 表头 | 值 |\n|---|---|\n\n# 参考文献\n\n[1] 某文献\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	src, err := ParseSource(path)
	if err != nil {
		t.Fatalf("ParseSource: %v", err)
	}
	if !src.HasRefs {
		t.Error("应检测到参考文献段")
	}
	if !bodyHas(src, "# 标题") || !bodyHas(src, "正文一行。") {
		t.Errorf("Body 应含标题与正文行，got %v", src.Body)
	}
	if bodyHas(src, "code line") {
		t.Error("Body 不应含代码块内容")
	}
	if bodyHas(src, "[1] 某文献") {
		t.Error("Body 不应含参考文献内容")
	}
	for _, ln := range src.Body {
		if strings.HasPrefix(strings.TrimSpace(ln), "|") {
			t.Errorf("Body 不应含表格行：%q", ln)
		}
	}
}

func TestParseSource_BOMAndRefsHeading(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "doc.md")
	// 含 UTF-8 BOM；参考文献标题带附加文字（包含匹配）
	content := "\uFEFF# 标题\n\n正文。\n\n# 主要参考文献（References）\n\n[1] 某文献\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	src, err := ParseSource(path)
	if err != nil {
		t.Fatalf("ParseSource: %v", err)
	}
	if !bodyHas(src, "# 标题") {
		t.Errorf("应去除 BOM，首行为标题，got %v", src.Body)
	}
	if !src.HasRefs || bodyHas(src, "[1] 某文献") {
		t.Errorf("含参考文献字样的标题应被识别并排除，got HasRefs=%v Body=%v", src.HasRefs, src.Body)
	}
}

func TestParseSource_ReferencesHeadingRequiresKnownTitle(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "doc.md")
	content := "# References to methods\n\n正文,内容。\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	src, err := ParseSource(path)
	if err != nil {
		t.Fatal(err)
	}
	if src.HasRefs || !bodyHas(src, "正文,内容。") {
		t.Fatalf("普通 references 标题不应开始参考文献段: HasRefs=%v Body=%v", src.HasRefs, src.Body)
	}
}

// TestR18_noWordFalsePositive 「代表1种」「发表3篇」中的表1/表3 不是图表引用。
func TestR18_noWordFalsePositive(t *testing.T) {
	fr := runContent(t, "# 标题\n\n本研究代表1种新方法，发表3篇论文。\n", DefaultSpec(), zhChapter())
	if got := violationsOf(fr, "R1.8"); len(got) != 0 {
		t.Errorf("构词不应误报图表引用，got %+v", got)
	}
}

// TestR18_referenceContext 正常图表引用仍应检出缺失题注。
func TestR18_referenceContext(t *testing.T) {
	fr := runContent(t, "# 标题\n\n结果如表1所示。\n", DefaultSpec(), zhChapter())
	if got := violationsOf(fr, "R1.8"); len(got) != 1 {
		t.Errorf("「如表1所示」应报 1 条缺失题注，got %+v", got)
	}
}

func TestRule_R0_1(t *testing.T) {
	pos := "This is an English sentence with many words here and more words overall.\nAnother English line with plenty of words to push the ratio high enough.\n"
	fr := runContent(t, pos, DefaultSpec(), zhChapter())
	if got := violationsOf(fr, "R0.1"); len(got) != 1 {
		t.Errorf("英文占比高应违规 1 条，got %d", len(got))
	}
	neg := "这是一段中文内容，用于测试全文中文规则是否通过。\n"
	fr = runContent(t, neg, DefaultSpec(), zhChapter())
	if got := violationsOf(fr, "R0.1"); len(got) != 0 {
		t.Errorf("纯中文不应违规，got %v", got)
	}
}

func TestRule_R0_2(t *testing.T) {
	fr := runContent(t, "# This Is An English Heading\n", DefaultSpec(), zhChapter())
	got := violationsOf(fr, "R0.2")
	if len(got) != 1 || got[0].Line != 1 {
		t.Errorf("英文标题应在第 1 行违规，got %v", got)
	}
	fr = runContent(t, "# 中文标题\n", DefaultSpec(), zhChapter())
	if got := violationsOf(fr, "R0.2"); len(got) != 0 {
		t.Errorf("中文标题不应违规，got %v", got)
	}
}

func TestRule_R1_1(t *testing.T) {
	fr := runContent(t, "##### 五级标题\n", DefaultSpec(), zhChapter())
	got := violationsOf(fr, "R1.1")
	if len(got) != 1 || got[0].Line != 1 {
		t.Errorf("五级标题应在第 1 行违规，got %v", got)
	}
	fr = runContent(t, "## 二级标题\n", DefaultSpec(), zhChapter())
	if got := violationsOf(fr, "R1.1"); len(got) != 0 {
		t.Errorf("二级标题不应违规，got %v", got)
	}
}

func TestRule_R1_2(t *testing.T) {
	spec := DefaultSpec()
	longTitle := "# " + strings.Repeat("标", spec.Heading.MaxLength+1) + "\n"
	fr := runContent(t, longTitle, spec, zhChapter())
	if got := violationsOf(fr, "R1.2"); len(got) == 0 {
		t.Error("超长标题应违规")
	}
	fr = runContent(t, "# 结果。\n", DefaultSpec(), zhChapter())
	got := violationsOf(fr, "R1.2")
	if len(got) != 1 || got[0].Line != 1 {
		t.Errorf("末尾标点应在第 1 行违规，got %v", got)
	}
	fr = runContent(t, "# 结果\n", DefaultSpec(), zhChapter())
	if got := violationsOf(fr, "R1.2"); len(got) != 0 {
		t.Errorf("规范标题不应违规，got %v", got)
	}
}

func TestRule_R1_4(t *testing.T) {
	fr := runContent(t, "这是正文含**加粗**内容。\n", DefaultSpec(), zhDraft())
	got := violationsOf(fr, "R1.4")
	if len(got) != 1 || got[0].Line != 1 {
		t.Errorf("加粗应在第 1 行违规，got %v", got)
	}
	fr = runContent(t, "这是普通正文。\n", DefaultSpec(), zhDraft())
	if got := violationsOf(fr, "R1.4"); len(got) != 0 {
		t.Errorf("无加粗不应违规，got %v", got)
	}
}

func TestRule_R2_1(t *testing.T) {
	cases := []struct {
		content string
		want    int // 期望 R2.1 违规数
	}{
		{"结果显示 p=0.030 显著。\n", 1},   // 小写 p
		{"结果显示 P=0.3 显著。\n", 1},     // 小数位不足
		{"结果显示 P=.030 显著。\n", 1},    // 缺前导零
		{"结果显示 P=0.0003 显著。\n", 0},  // 保留实际数值，不改写为 P<0.001
		{"结果显示 P=0.0014 显著。\n", 0},  // 不四舍五入
		{"结果显示 P<0.03 显著。\n", 1},    // 少于最少小数位，补零但不改数值
		{"结果显示 P<=.0003 显著。\n", 1},  // 仅补前导零
		{"结果显示 P<=0.0003 显著。\n", 0}, // 合法边界表达
		{"结果显示 P=0.030 显著。\n", 0},   // 正确（默认 3 位）
		{"结果显示 P<0.001 显著。\n", 0},   // 正确
		{"结果显示 P=0.006 显著。\n", 0},   // 正确（3 位）
		{"结果显示 P=0.03 显著。\n", 1},    // 默认 3 位，仅 2 位违规
		{"结果显示 P>0.0001 显著。\n", 0},  // 大于类保留原语义，不折叠、不补位
		{"结果显示 P≥0.0001 显著。\n", 0},  // 大于类同理
		{"结果显示 P>0.05 显著。\n", 0},    // 大于类不强制小数位
		{"结果显示 p>0.05 显著。\n", 1},    // 大写规范仍适用于大于类
	}
	for _, c := range cases {
		fr := runContent(t, c.content, DefaultSpec(), zhDraft())
		if got := len(violationsOf(fr, "R2.1")); got != c.want {
			t.Errorf("%q 期望 %d 条违规，got %d：%v", c.content, c.want, got, violationsOf(fr, "R2.1"))
		}
	}
}

func TestRule_R3_1(t *testing.T) {
	fr := runContent(t, "中文,内容\n", DefaultSpec(), zhDraft())
	got := violationsOf(fr, "R3.1")
	if len(got) != 1 || got[0].Line != 1 {
		t.Errorf("半角逗号应在第 1 行违规，got %v", got)
	}
	fr = runContent(t, "中文，内容\n", DefaultSpec(), zhDraft())
	if got := violationsOf(fr, "R3.1"); len(got) != 0 {
		t.Errorf("全角逗号不应违规，got %v", got)
	}
	// 半角问号/感叹号紧跟汉字也应报
	fr = runContent(t, "此为疑问?或强调!\n", DefaultSpec(), zhDraft())
	if got := violationsOf(fr, "R3.1"); len(got) != 1 {
		t.Errorf("半角问号/感叹号应报 R3.1，got %v", got)
	}
	fr = runContent(t, "此为疑问？或强调！\n", DefaultSpec(), zhDraft())
	if got := violationsOf(fr, "R3.1"); len(got) != 0 {
		t.Errorf("全角问号/感叹号不应违规，got %v", got)
	}
}

func TestRule_R3_5_HalfWidthParen(t *testing.T) {
	// 半角括号紧邻汉字：报
	fr := runContent(t, "标准偏差(SD)为5。\n", DefaultSpec(), zhDraft())
	if got := violationsOf(fr, "R3.5"); len(got) != 1 {
		t.Errorf("紧邻汉字的半角括号应报 R3.5，got %v", got)
	}
	// 半角括号内含汉字：报
	fr = runContent(t, "结果(见表1)正确。\n", DefaultSpec(), zhDraft())
	if got := violationsOf(fr, "R3.5"); len(got) != 1 {
		t.Errorf("内含汉字的半角括号应报 R3.5，got %v", got)
	}
	// 全角括号：不报
	if got := violationsOf(runContent(t, "结果（见表1）正确。\n", DefaultSpec(), zhDraft()), "R3.5"); len(got) != 0 {
		t.Errorf("全角括号不应违规，got %v", got)
	}
	// 纯英文/数字括注（不与汉字邻接）：不报
	if got := violationsOf(runContent(t, "结果 (SD) 为 5。\n", DefaultSpec(), zhDraft()), "R3.5"); len(got) != 0 {
		t.Errorf("独立英文括注不应违规，got %v", got)
	}
}

func TestRule_R3_6_Ellipsis(t *testing.T) {
	// 中文句内三点省略号：报
	fr := runContent(t, "结果尚不明确...\n", DefaultSpec(), zhDraft())
	if got := violationsOf(fr, "R3.6"); len(got) != 1 {
		t.Errorf("中文句内三点省略号应报 R3.6，got %v", got)
	}
	// 全角省略号：不报
	if got := violationsOf(runContent(t, "结果尚不明确……\n", DefaultSpec(), zhDraft()), "R3.6"); len(got) != 0 {
		t.Errorf("全角省略号不应违规，got %v", got)
	}
	// 网址：不报
	if got := violationsOf(runContent(t, "详见 https://example.com 说明。\n", DefaultSpec(), zhDraft()), "R3.6"); len(got) != 0 {
		t.Errorf("网址不应报 R3.6，got %v", got)
	}
}

func TestRule_R3_2(t *testing.T) {
	fr := runContent(t, "他说\"你好\"。\n", DefaultSpec(), zhDraft())
	got := violationsOf(fr, "R3.2")
	if len(got) != 1 || got[0].Line != 1 {
		t.Errorf("直引号应在第 1 行违规，got %v", got)
	}
	fr = runContent(t, "他说“你好”。\n", DefaultSpec(), zhDraft())
	if got := violationsOf(fr, "R3.2"); len(got) != 0 {
		t.Errorf("弯引号不应违规，got %v", got)
	}
}

func TestRule_R5_1(t *testing.T) {
	fr := runContent(t, "已有研究表明该结论成立 (Smith, 2020)。\n", DefaultSpec(), zhDraft())
	if got := violationsOf(fr, "R5.1"); len(got) != 1 {
		t.Errorf("(Author, 2024) 模式应违规，got %v", got)
	}
	fr = runContent(t, "已有研究表明该结论成立[1]。\n", DefaultSpec(), zhDraft())
	if got := violationsOf(fr, "R5.1"); len(got) != 1 {
		t.Errorf("[数字] 模式应违规，got %v", got)
	}
	fr = runContent(t, "已有研究表明该结论成立[@smith2020]\n", DefaultSpec(), zhDraft())
	if got := violationsOf(fr, "R5.1"); len(got) != 0 {
		t.Errorf("[@] 不应违规，got %v", got)
	}
}

// TestRule_R5_2 待引证占位符：chapter/draft 为合法中间态（写作中证据不足的显式出口），
// 仅 final 模式判违规（终稿必须补齐）。
func TestRule_R5_2(t *testing.T) {
	const content = "此处需要补充证据[待引证]。\n"
	for _, opts := range []Options{zhChapter(), zhDraft()} {
		fr := runContent(t, content, DefaultSpec(), opts)
		if got := violationsOf(fr, "R5.2"); len(got) != 0 {
			t.Errorf("%s 模式下 [待引证] 应视为合法中间态，got %v", opts.Mode, got)
		}
	}
	fr := runContent(t, content, DefaultSpec(), zhFinal())
	got := violationsOf(fr, "R5.2")
	if len(got) != 1 || got[0].Line != 1 {
		t.Errorf("final 模式下待引证占位符应在第 1 行违规，got %v", got)
	}
	fr = runContent(t, "此处证据充分[@key2021]。\n", DefaultSpec(), zhFinal())
	if got := violationsOf(fr, "R5.2"); len(got) != 0 {
		t.Errorf("无占位符不应违规，got %v", got)
	}
}

// TestRule_R5_4 待办标记：[TODO]/[TBD] 是作者备忘，draft 起即违规，
// 与 [待引证] 的分模式语义区分开（拆分前二者共用 R5.2）。
func TestRule_R5_4(t *testing.T) {
	for _, marker := range []string{"[TODO]", "[TBD]"} {
		fr := runContent(t, "此处"+marker+"待处理。\n", DefaultSpec(), zhDraft())
		got := violationsOf(fr, "R5.4")
		if len(got) != 1 || got[0].Line != 1 {
			t.Errorf("%s 应在第 1 行违规，got %v", marker, got)
		}
		if got := violationsOf(fr, "R5.2"); len(got) != 0 {
			t.Errorf("%s 不应触发 R5.2，got %v", marker, got)
		}
	}
	fr := runContent(t, "此处证据充分[@key2021]。\n", DefaultSpec(), zhDraft())
	if got := violationsOf(fr, "R5.4"); len(got) != 0 {
		t.Errorf("无待办标记不应违规，got %v", got)
	}
}

func TestRule_R6_1(t *testing.T) {
	// 违规：标点后紧跟引用
	fr := runContent(t, "结论成立。[@smith2020]\n", DefaultSpec(), zhDraft())
	got := violationsOf(fr, "R6.1")
	if len(got) != 1 || got[0].Line != 1 {
		t.Errorf("标点后引用应在第 1 行违规，got %v", got)
	}
	// 正确：引用在标点前
	fr = runContent(t, "结论成立[@smith2020]。\n", DefaultSpec(), zhDraft())
	if got := violationsOf(fr, "R6.1"); len(got) != 0 {
		t.Errorf("引用在标点前不应违规，got %v", got)
	}
}

func TestRule_R7_1(t *testing.T) {
	fr := runContent(t, "# 方法：实验设计\n", DefaultSpec(), zhChapter())
	got := violationsOf(fr, "R7.1")
	if len(got) != 1 || got[0].Line != 1 {
		t.Errorf("标题冒号应在第 1 行违规，got %v", got)
	}
	fr = runContent(t, "# 方法与实验设计\n", DefaultSpec(), zhChapter())
	if got := violationsOf(fr, "R7.1"); len(got) != 0 {
		t.Errorf("无冒号不应违规，got %v", got)
	}
}

func TestRule_R7_2(t *testing.T) {
	fr := runContent(t, "本研究首次证实了该假设。\n", DefaultSpec(), zhDraft())
	got := violationsOf(fr, "R7.2")
	if len(got) != 1 || got[0].Line != 1 {
		t.Errorf("夸大词应在第 1 行违规，got %v", got)
	}
	fr = runContent(t, "本研究验证了该假设。\n", DefaultSpec(), zhDraft())
	if got := violationsOf(fr, "R7.2"); len(got) != 0 {
		t.Errorf("客观表述不应违规，got %v", got)
	}
}

// TestRule_R7_2_customBoastWords 自定义词表覆盖默认词表。
func TestRule_R7_2_customBoastWords(t *testing.T) {
	spec := DefaultSpec()
	spec.BoastWords = []string{"自定义夸大词"} // 仅含自定义词
	// 默认词表中的"首次证实"不应再触发
	fr := runContent(t, "本研究首次证实了该假设。\n", spec, zhDraft())
	if got := violationsOf(fr, "R7.2"); len(got) != 0 {
		t.Errorf("自定义词表应覆盖默认，'首次证实'不应违规，got %v", got)
	}
	// 自定义词应触发
	fr = runContent(t, "这是自定义夸大词的表述。\n", spec, zhDraft())
	if got := violationsOf(fr, "R7.2"); len(got) != 1 {
		t.Errorf("自定义夸大词应违规，got %v", got)
	}
}

// TestRule_R7_2_aiTraitWords 奠定/破局 为 AI 痕迹词（zh 词表）；英文模板以英文词覆盖（lay/laid the foundation、breakthrough）。
func TestRule_R7_2_aiTraitWords(t *testing.T) {
	// zh 稿：命中中文痕迹词
	fr := runContent(t, "本研究为该领域奠定了坚实基础。\n", DefaultSpec(), zhDraft())
	if got := violationsOf(fr, "R7.2"); len(got) != 1 {
		t.Errorf("zh 稿含'奠定'应触发 R7.2，got %v", got)
	}
	fr = runContent(t, "该方法实现了行业的破局。\n", DefaultSpec(), zhDraft())
	if got := violationsOf(fr, "R7.2"); len(got) != 1 {
		t.Errorf("zh 稿含'破局'应触发 R7.2，got %v", got)
	}
	// en 稿：英文痕迹词命中
	enSpec := SpecForType(PaperTypeEmpirical, LangEN)
	enOpts := Options{Lang: "en", Mode: ModeDraft, PaperType: PaperTypeEmpirical}
	for _, content := range []string{
		"This study lays the foundation for the field.\n",
		"This study laid the foundation for the field.\n",
		"This method is a breakthrough in the field.\n",
	} {
		fr := runContent(t, content, enSpec, enOpts)
		if got := violationsOf(fr, "R7.2"); len(got) != 1 {
			t.Errorf("en 稿 %q 应触发 R7.2，got %v", content, got)
		}
	}
	// 客观表述不触发
	fr = runContent(t, "本研究验证了该假设。\n", DefaultSpec(), zhDraft())
	if got := violationsOf(fr, "R7.2"); len(got) != 0 {
		t.Errorf("客观表述不应触发 R7.2，got %v", got)
	}
}

// TestRule_R7_3_customForbiddenTerms 自定义禁用字词：词组与单个符号均可，逐条可带自定义违规提示。
func TestRule_R7_3_customForbiddenTerms(t *testing.T) {
	spec := DefaultSpec()
	spec.ForbiddenTerms = []ForbiddenTerm{
		{Term: "半角逗号", Note: "中文正文应用全角逗号"},
		{Term: "Ⓡ", Note: "禁用注册商标符号"},
	}
	fr := runContent(t, "该结果使用半角逗号,  及符号Ⓡ。\n", spec, zhDraft())
	got := violationsOf(fr, "R7.3")
	if len(got) != 1 {
		t.Fatalf("自定义禁用字词应在 1 行违规，got %d", len(got))
	}
	if got[0].Line != 1 || got[0].Problem != "中文正文应用全角逗号" {
		t.Errorf("应符合自定义违规提示，got %+v", got[0])
	}
	// 未配置自定义提示时用默认文案
	spec2 := DefaultSpec()
	spec2.ForbiddenTerms = []ForbiddenTerm{{Term: "严禁词"}}
	fr = runContent(t, "这是严禁词的表述。\n", spec2, zhDraft())
	got = violationsOf(fr, "R7.3")
	if len(got) != 1 || !strings.Contains(got[0].Problem, "严禁词") {
		t.Errorf("无自定义提示应报默认文案，got %v", got)
	}
	// 空列表不触发
	fr = runContent(t, "任意正文。\n", DefaultSpec(), zhDraft())
	if got := violationsOf(fr, "R7.3"); len(got) != 0 {
		t.Errorf("forbidden_terms 为空不应违规，got %v", got)
	}
}

func TestRule_R9_1(t *testing.T) {
	fr := runContent(t, "【注意】此处待修改。\n", DefaultSpec(), zhChapter())
	got := violationsOf(fr, "R9.1")
	if len(got) != 1 || got[0].Line != 1 {
		t.Errorf("用户标记应在第 1 行违规，got %v", got)
	}
	fr = runContent(t, "此处待修改。\n", DefaultSpec(), zhChapter())
	if got := violationsOf(fr, "R9.1"); len(got) != 0 {
		t.Errorf("无标记不应违规，got %v", got)
	}
}

// ---- R4.3 破折号滥用 / R4.4 段长均匀 / R4.6 提纲挈领开头（final 模式微规则）----

func TestRule_R4_3(t *testing.T) {
	// 超过 emDashLimit(4) 处双破折号 → 违规
	pos := "研究一——评估了机制，二——观察了结局，三——分析了关联，四——比较了分组，五——验证了结论。\n"
	fr := runContent(t, pos, DefaultSpec(), zhFinal())
	got := violationsOf(fr, "R4.3")
	if len(got) != 1 || got[0].Line != 1 {
		t.Errorf("5 处破折号应在第 1 行违规，got %v", got)
	}
	// 少处破折号不违规
	neg := "本文——仅作为补充说明——展开讨论。\n"
	if got := violationsOf(runContent(t, neg, DefaultSpec(), zhFinal()), "R4.3"); len(got) != 0 {
		t.Errorf("少处破折号不应违规，got %v", got)
	}
	// 单片破折号「—」用于年份范围不误报
	rangeOk := "跨度 1988—1998年，合计数据见下。\n"
	if got := violationsOf(runContent(t, rangeOk, DefaultSpec(), zhFinal()), "R4.3"); len(got) != 0 {
		t.Errorf("一字线年份范围不应误报 R4.3，got %v", got)
	}
}

// uniformParas 构造 len 段字数相近的内容段（各段间用空行分隔，规避 R8.3 不干扰本规则判断）。
func uniformParas(n int) string {
	out := ""
	for i := 0; i < n; i++ {
		if i > 0 {
			out += "\n"
		}
		out += fmt.Sprintf("这是用于测试段落长度均匀性的第%d段正文内容，字数彼此接近相差微小。\n", i+1)
	}
	return out
}

func TestRule_R4_4(t *testing.T) {
	// 3 段以上字数高度一致 → 违规
	fr := runContent(t, uniformParas(3), DefaultSpec(), zhFinal())
	if got := violationsOf(fr, "R4.4"); len(got) != 1 {
		t.Errorf("等长段落应报 R4.4，got %v", got)
	}
	// 段数不足 3 不判断
	short := uniformParas(2)
	if got := violationsOf(runContent(t, short, DefaultSpec(), zhFinal()), "R4.4"); len(got) != 0 {
		t.Errorf("少于 3 段不应报 R4.4，got %v", got)
	}
	// 段长差异明显不违规
	diff := "短段落短。\n\n" + strings.Repeat("这是一个明显更长且内容更充实的段落正文，用于拉开与短段落的字数差距，避免被判定为等长均匀分段，从而不应触发机械化分布判断。", 3) + "\n"
	if got := violationsOf(runContent(t, diff, DefaultSpec(), zhFinal()), "R4.4"); len(got) != 0 {
		t.Errorf("段长差异明显不应违规，got %v", got)
	}
}

func TestRule_R4_6(t *testing.T) {
	// 命中中文套路开场 → 违规
	fr := runContent(t, "本文将探讨该机制的重要作用。\n", DefaultSpec(), zhFinal())
	got := violationsOf(fr, "R4.6")
	if len(got) != 1 || got[0].Line != 1 {
		t.Errorf("中文开场陈词应在第 1 行违规，got %v", got)
	}
	// 命中英文套路开场 → 违规
	fr = runContent(t, "In this paper, we investigate the effect.\n",
		SpecForType(PaperTypeEmpirical, LangEN),
		Options{Lang: "en", Mode: ModeFinal, PaperType: PaperTypeEmpirical})
	if got := violationsOf(fr, "R4.6"); len(got) != 1 {
		t.Errorf("英文开场陈词应违规，got %v", got)
	}
	// 直入论点不违规
	fr = runContent(t, "本研究测量了该蛋白的表达水平。\n", DefaultSpec(), zhFinal())
	if got := violationsOf(fr, "R4.6"); len(got) != 0 {
		t.Errorf("直入论点不应违规，got %v", got)
	}
}

func TestRule_R5_3(t *testing.T) {
	spec := DefaultSpec()
	spec.Citation.Count = []int{2, 5}
	// 总数不足
	fr := runContent(t, "引用一篇[@a]。\n", spec, zhFinal())
	if got := violationsOf(fr, "R5.3"); len(got) == 0 {
		t.Error("引用总数不足应违规")
	}
	// 连续引用聚集：4 个连续引用（中间仅空白）违规
	fr = runContent(t, "[@a][@b][@c][@d]\n", spec, zhFinal())
	got := violationsOf(fr, "R5.3")
	if len(got) != 1 || got[0].Line != 1 {
		t.Errorf("连续 4 个引用应在第 1 行违规，got %v", got)
	}
	// 连续 3 个引用允许（聚集上限为 3）
	fr = runContent(t, "[@a][@b][@c]\n", spec, zhFinal())
	if got := violationsOf(fr, "R5.3"); len(got) != 0 {
		t.Errorf("连续 3 个引用不应违规，got %v", got)
	}
	// 同行 4 个引用但被文字隔开（分散）：不按聚集论处
	fr = runContent(t, "A[@a]，B[@b]，C[@c]，D[@d]。\n", spec, zhFinal())
	if got := violationsOf(fr, "R5.3"); len(got) != 0 {
		t.Errorf("分散引用不应按聚集违规，got %v", got)
	}
	// 合规
	fr = runContent(t, "[@a][@b]\n\n[@c]\n", spec, zhFinal())
	if got := violationsOf(fr, "R5.3"); len(got) != 0 {
		t.Errorf("引用密度合规不应违规，got %v", got)
	}
	// 同一 key 引用 3 处仅计 1 篇：去重后 1 < 2，总数不足违规（无行号）
	fr = runContent(t, "第一处[@a]，第二处[@a]。\n\n第三处[@a]。\n", spec, zhFinal())
	got = violationsOf(fr, "R5.3")
	if len(got) != 1 || got[0].Line != 0 {
		t.Errorf("同一 key 应去重计 1 篇而总数不足违规，got %v", got)
	}
}

func TestRule_R5_3_groupedKeys(t *testing.T) {
	spec := DefaultSpec()
	spec.Citation.Count = []int{2, 5}
	fr := runContent(t, "引用一组[@a,b]。\n", spec, zhFinal())
	if got := violationsOf(fr, "R5.3"); len(got) != 0 {
		t.Fatalf("引用组应拆成两篇计数: %v", got)
	}

	spec.Citation.Count = []int{2, 5}
	fr = runContent(t, "同一文献[@a,A]。\n", spec, zhFinal())
	if got := violationsOf(fr, "R5.3"); len(got) != 1 {
		t.Fatalf("citeKey 大小写变体应去重为一篇: %v", got)
	}
}

func TestRule_R5_3_runLimit(t *testing.T) {
	// run_limit=2：连续 3 个引用即违规
	spec := DefaultSpec()
	spec.Citation.Count = []int{2, 10}
	spec.Citation.RunLimit = 2
	fr := runContent(t, "[@a][@b][@c]\n", spec, zhFinal())
	if got := violationsOf(fr, "R5.3"); len(got) != 1 {
		t.Errorf("run_limit=2 时连续 3 个引用应违规，got %v", got)
	}
	// run_limit=0（缺省）→ 默认 3：连续 3 个不违规，连续 4 个违规
	def := DefaultSpec()
	def.Citation.Count = []int{2, 10}
	fr = runContent(t, "[@a][@b][@c]\n", def, zhFinal())
	if got := violationsOf(fr, "R5.3"); len(got) != 0 {
		t.Errorf("默认 run_limit 下连续 3 个引用不应违规，got %v", got)
	}
	fr = runContent(t, "[@a][@b][@c][@d]\n", def, zhFinal())
	if got := violationsOf(fr, "R5.3"); len(got) != 1 {
		t.Errorf("默认 run_limit 下连续 4 个引用应违规，got %v", got)
	}
	// 多段连串：第二段超限也要报（FindAllString 遍历所有连串）
	spec2 := DefaultSpec()
	spec2.Citation.Count = []int{2, 10}
	spec2.Citation.RunLimit = 2
	fr = runContent(t, "[@a][@b]文字[@c][@d][@e]\n", spec2, zhFinal())
	if got := violationsOf(fr, "R5.3"); len(got) != 1 {
		t.Errorf("第二段连串超限应违规，got %v", got)
	}
}

func TestRule_R8_1(t *testing.T) {
	fr := runContent(t, "短文。\n", DefaultSpec(), zhFinal())
	if got := violationsOf(fr, "R8.1"); len(got) != 1 {
		t.Errorf("全文过短应违规，got %v", got)
	}
	fr = runContent(t, strings.Repeat("字", 4000)+"\n", DefaultSpec(), zhFinal())
	if got := violationsOf(fr, "R8.1"); len(got) != 0 {
		t.Errorf("全文字数合规不应违规，got %v", got)
	}
}

func TestRule_R8_2(t *testing.T) {
	pos := "# 摘要\n\n短摘要。\n\n# 引言\n\n正文内容。\n"
	fr := runContent(t, pos, DefaultSpec(), zhFinal())
	got := violationsOf(fr, "R8.2")
	if len(got) != 1 || got[0].Line != 1 {
		t.Errorf("摘要过短应在第 1 行违规，got %v", got)
	}
	neg := "# 摘要\n\n" + strings.Repeat("字", 300) + "\n\n# 引言\n\n正文。\n"
	fr = runContent(t, neg, DefaultSpec(), zhFinal())
	if got := violationsOf(fr, "R8.2"); len(got) != 0 {
		t.Errorf("摘要字数合规不应违规，got %v", got)
	}
}

func TestRule_R8_3(t *testing.T) {
	fr := runContent(t, "短段落。\n", DefaultSpec(), zhFinal())
	got := violationsOf(fr, "R8.3")
	if len(got) != 1 || got[0].Line != 1 {
		t.Errorf("段落过短应在第 1 行违规，got %v", got)
	}
	fr = runContent(t, strings.Repeat("字", 100)+"\n", DefaultSpec(), zhFinal())
	if got := violationsOf(fr, "R8.3"); len(got) != 0 {
		t.Errorf("段落字数合规不应违规，got %v", got)
	}
	// 标题行不应计为段落（R8.3 只检内容段落）
	fr = runContent(t, "## 引言\n\n短段落。\n", DefaultSpec(), zhFinal())
	got = violationsOf(fr, "R8.3")
	if len(got) != 1 || got[0].Line != 3 {
		t.Errorf("标题行不应触发 R8.3，仅内容段落短应违规，got %v", got)
	}
	fr = runContent(t, "## 引言\n\n# 结论\n", DefaultSpec(), zhFinal())
	if got := violationsOf(fr, "R8.3"); len(got) != 0 {
		t.Errorf("纯标题行不应触发 R8.3，got %v", got)
	}
}

func TestRun_modeFilter(t *testing.T) {
	content := "正文含**加粗**内容,中文。\n"
	// chapter 模式不跑 draft 规则（R1.4 加粗 / R3.1 半角）
	fr := runContent(t, content, DefaultSpec(), zhChapter())
	if got := violationsOf(fr, "R1.4"); len(got) != 0 {
		t.Errorf("chapter 不应跑 R1.4，got %v", got)
	}
	if got := violationsOf(fr, "R3.1"); len(got) != 0 {
		t.Errorf("chapter 不应跑 R3.1，got %v", got)
	}
	// draft 模式启用
	fr = runContent(t, content, DefaultSpec(), zhDraft())
	if got := violationsOf(fr, "R1.4"); len(got) == 0 {
		t.Error("draft 应跑 R1.4")
	}
	if got := violationsOf(fr, "R3.1"); len(got) == 0 {
		t.Error("draft 应跑 R3.1")
	}
}

func TestRun_langFilter(t *testing.T) {
	content := "This is English text with many words to trigger the ratio check here.\n"
	// en 模式不跑 zh 专属规则 R0.1
	fr := runContent(t, content, DefaultSpec(), Options{Lang: "en", Mode: ModeChapter, PaperType: PaperTypeEmpirical})
	if got := violationsOf(fr, "R0.1"); len(got) != 0 {
		t.Errorf("en 不应跑 R0.1，got %v", got)
	}
	// zh 模式启用
	fr = runContent(t, content, DefaultSpec(), zhChapter())
	if got := violationsOf(fr, "R0.1"); len(got) == 0 {
		t.Error("zh 应跑 R0.1 并违规")
	}
}

func TestRun_skipAndOnly(t *testing.T) {
	content := "# 标题：冒号\n\n【注意】内容。\n"
	// Only：仅跑 R9.1
	opts := zhChapter()
	opts.Only = []string{"R9.1"}
	fr := runContent(t, content, DefaultSpec(), opts)
	if got := violationsOf(fr, "R9.1"); len(got) == 0 {
		t.Error("Only 应保留 R9.1")
	}
	if got := violationsOf(fr, "R7.1"); len(got) != 0 {
		t.Errorf("Only 应排除 R7.1，got %v", got)
	}
	// Skip：跳过 R9.1
	opts = zhChapter()
	opts.Skip = []string{"R9.1"}
	fr = runContent(t, content, DefaultSpec(), opts)
	if got := violationsOf(fr, "R9.1"); len(got) != 0 {
		t.Errorf("Skip 应排除 R9.1，got %v", got)
	}
	if got := violationsOf(fr, "R7.1"); len(got) == 0 {
		t.Error("Skip 不应影响 R7.1")
	}
}

func TestRun_checkAndSkipCheck(t *testing.T) {
	content := "# 标题：冒号\n\n【注意】内容。\n"
	// --check=todo：仅跑 todo 类别（R9.1）
	opts := zhChapter()
	opts.OnlyCategories = []Category{CatTodo}
	fr := runContent(t, content, DefaultSpec(), opts)
	if got := violationsOf(fr, "R9.1"); len(got) == 0 {
		t.Error("--check=todo 应保留 R9.1")
	}
	if got := violationsOf(fr, "R7.1"); len(got) != 0 {
		t.Errorf("--check=todo 应排除 R7.1（heading 类别），got %v", got)
	}
	// --skip-check=todo：跳过 todo 类别
	opts = zhChapter()
	opts.SkipCategories = []Category{CatTodo}
	fr = runContent(t, content, DefaultSpec(), opts)
	if got := violationsOf(fr, "R9.1"); len(got) != 0 {
		t.Errorf("--skip-check=todo 应排除 R9.1，got %v", got)
	}
	if got := violationsOf(fr, "R7.1"); len(got) == 0 {
		t.Error("--skip-check=todo 不应影响 R7.1")
	}
	// --check=citation,word_counts：仅跑引用+字数类别
	opts = zhFinal()
	opts.OnlyCategories = []Category{CatCitation, CatWordCounts}
	fr = runContent(t, "短文。\n", DefaultSpec(), opts)
	// R8.1（word_counts）应跑
	if got := violationsOf(fr, "R8.1"); len(got) == 0 {
		t.Error("--check=citation,word_counts 应保留 R8.1")
	}
	// R9.1（todo）不应跑
	if got := violationsOf(fr, "R9.1"); len(got) != 0 {
		t.Errorf("--check=citation,word_counts 应排除 R9.1，got %v", got)
	}
}

func TestRunFiles_exitHint(t *testing.T) {
	dir := t.TempDir()
	// A 类违规文件
	aPath := filepath.Join(dir, "a.md")
	if err := os.WriteFile(aPath, []byte("【注意】内容。\n"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	rep, err := RunFiles([]string{aPath}, DefaultSpec(), zhChapter())
	if err != nil {
		t.Fatalf("RunFiles: %v", err)
	}
	if rep.ExitHint != "fix_and_rerun" || rep.Passed {
		t.Errorf("A 类违规应 fix_and_rerun，got %s passed=%v", rep.ExitHint, rep.Passed)
	}
	if len(rep.ManualChecklist) == 0 {
		t.Error("应固定输出人工核对清单")
	}
}

func TestRun_typeFilter(t *testing.T) {
	// R2.1 P值格式仅 empirical；review 不应跑
	content := "结果显示 p=0.03 显著。\n" // 小写 p → R2.1 违规
	fr := runContent(t, content, DefaultSpec(), Options{Lang: "zh", Mode: ModeDraft, PaperType: PaperTypeReview})
	if got := violationsOf(fr, "R2.1"); len(got) != 0 {
		t.Errorf("review 不应跑 R2.1（P值格式），got %v", got)
	}
	// empirical 应跑
	fr = runContent(t, content, DefaultSpec(), Options{Lang: "zh", Mode: ModeDraft, PaperType: PaperTypeEmpirical})
	if got := violationsOf(fr, "R2.1"); len(got) == 0 {
		t.Error("empirical 应跑 R2.1")
	}
	// PaperType 空=不过滤（兼容旧调用）
	fr = runContent(t, content, DefaultSpec(), Options{Lang: "zh", Mode: ModeDraft})
	if got := violationsOf(fr, "R2.1"); len(got) == 0 {
		t.Error("PaperType 空=不过滤，应跑 R2.1")
	}
}

func TestRunFiles_autoPaperType(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "doc.md")
	if err := os.WriteFile(path, []byte("结果显示 P=0.03 显著。\n"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	// review spec + 空 PaperType → 自动从 spec 取 review → R2.1 不跑
	reviewSpec := SpecForType(PaperTypeReview, LangZH)
	rep, err := RunFiles([]string{path}, reviewSpec, Options{Lang: "zh", Mode: ModeDraft})
	if err != nil {
		t.Fatalf("RunFiles: %v", err)
	}
	if got := violationsOf(rep.Files[0], "R2.1"); len(got) != 0 {
		t.Errorf("review spec 自动过滤 R2.1，got %v", got)
	}
}

func TestSpecForType_review(t *testing.T) {
	spec := SpecForType(PaperTypeReview, LangZH)
	if spec.WordCount.Total[0] != 3500 || spec.WordCount.Total[1] != 5000 {
		t.Errorf("review 全文应为 3500-5000，got %v", spec.WordCount.Total)
	}
	if spec.Citation.Count[0] != 20 || spec.Citation.Count[1] != 40 {
		t.Errorf("review 引用应为 20-40，got %v", spec.Citation.Count)
	}
	if spec.SectionList()[0] != "引言" || spec.SectionList()[1] != "文献检索方法" {
		t.Errorf("review 章节应含文献检索方法，got %v", spec.SectionList())
	}
}

func TestSpecForType_enDefault(t *testing.T) {
	spec := SpecForType(PaperTypeEmpirical, LangEN)
	if spec.Citation.Style != "apa" {
		t.Errorf("en 默认引用样式应为 apa，got %s", spec.Citation.Style)
	}
}

// ---- R5.6 引用存在性校验（引用防伪，查库）----

func newTestStore(t *testing.T) *storage.Store {
	t.Helper()
	s, err := storage.Open(filepath.Join(t.TempDir(), "litkit.db"))
	if err != nil {
		t.Fatalf("Open store: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestCheckCiteKeys_ReportsMissingAndPresent(t *testing.T) {
	s := newTestStore(t)
	// 入库一篇，得到真实 citeKey
	realKey, _, err := s.UpsertPaper(model.Paper{Title: "Real", DOI: "10.1/real"})
	if err != nil {
		t.Fatalf("UpsertPaper: %v", err)
	}
	content := "正文引用真实文献[@aBc]与缺失文献[" + realKey + "]。\n"
	src := mustParse(t, content)
	violations := CheckCiteKeys(src, s)
	// 只报缺失的 [@aBc]，真实 key 不报
	if len(violations) != 1 {
		t.Fatalf("应只报 1 条缺失违规，got %d: %+v", len(violations), violations)
	}
	if violations[0].RuleID != ruleCiteExists {
		t.Errorf("RuleID 应为 %s，got %s", ruleCiteExists, violations[0].RuleID)
	}
	if !strings.Contains(violations[0].Problem, "aBc") {
		t.Errorf("Problem 应提及缺失 key aBc，got %q", violations[0].Problem)
	}
}

func TestCheckCiteKeys_NilStore_Skips(t *testing.T) {
	src := mustParse(t, "正文引用[@abc]。\n")
	if got := CheckCiteKeys(src, nil); len(got) != 0 {
		t.Errorf("store 为 nil 应跳过，got %v", got)
	}
}

func TestCheckCiteKeys_DedupePerKey(t *testing.T) {
	s := newTestStore(t)
	content := "第一处[@xyz]，第二处[@xyz]。\n"
	src := mustParse(t, content)
	violations := CheckCiteKeys(src, s)
	if len(violations) != 1 {
		t.Fatalf("同一缺失 key 应只报一次，got %d: %+v", len(violations), violations)
	}
}

// TestCheckCiteKeys_PrefixedTokenNotFlagged：doi:/title: 等反查 token 不是 citeKey，
// 不应被误报为"不在库中"（A 类违规会误使 verify 退出 1）。
func TestCheckCiteKeys_PrefixedTokenNotFlagged(t *testing.T) {
	s := newTestStore(t)
	src := mustParse(t, "正文[@doi:10.1/real]与[@title:Smith, J. 2024]。\n")
	if got := CheckCiteKeys(src, s); len(got) != 0 {
		t.Fatalf("带前缀 token 不应报缺失，got %+v", got)
	}
}

// TestCheckCiteKeys_MixedGroupChecksBareKey：混合组中的裸 key 仍要校验，前缀项跳过。
func TestCheckCiteKeys_MixedGroupChecksBareKey(t *testing.T) {
	s := newTestStore(t)
	realKey, _, err := s.UpsertPaper(model.Paper{Title: "Real", DOI: "10.1/mixed"})
	if err != nil {
		t.Fatalf("UpsertPaper: %v", err)
	}
	src := mustParse(t, "混合[@"+realKey+", doi:10.1/x]与缺失[@zzz, doi:10.1/y]。\n")
	violations := CheckCiteKeys(src, s)
	if len(violations) != 1 || !strings.Contains(violations[0].Problem, "zzz") {
		t.Fatalf("应仅报裸 key zzz 缺失，got %+v", violations)
	}
}

func TestRunFilesWithStore_ExitHintPromotesToFix(t *testing.T) {
	s := newTestStore(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "doc.md")
	// 内容本身合规（无 A 违规），但含缺失引用 → 应提升为 fix_and_rerun
	if err := os.WriteFile(path, []byte("这是正文，引用[@missing]文献。\n"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	rep, err := RunFilesWithStore([]string{path}, DefaultSpec(), Options{Lang: "zh", Mode: ModeDraft}, s, nil)
	if err != nil {
		t.Fatalf("RunFilesWithStore: %v", err)
	}
	if rep.ExitHint != "fix_and_rerun" || rep.Passed {
		t.Errorf("缺失引用应 fix_and_rerun，got %s passed=%v", rep.ExitHint, rep.Passed)
	}
	if got := violationsOf(rep.Files[0], ruleCiteExists); len(got) == 0 {
		t.Error("报告应含 R5.6 违规")
	}
}

func TestRunFilesWithStore_NilStore_NoR56(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "doc.md")
	if err := os.WriteFile(path, []byte("这是正文，引用[@missing]文献。\n"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	rep, err := RunFilesWithStore([]string{path}, DefaultSpec(), Options{Lang: "zh", Mode: ModeDraft}, nil, nil)
	if err != nil {
		t.Fatalf("RunFilesWithStore: %v", err)
	}
	if got := violationsOf(rep.Files[0], ruleCiteExists); len(got) != 0 {
		t.Errorf("store 为 nil 不应报 R5.6，got %v", got)
	}
}

// 附加检查（R5.6–R5.9，需 IO）须遵循与纯规则相同的 --rule/--skip 筛选：
// 局部验证（如 --rule R3.1）不应被缺失引用阻断。
func TestRunFilesWithStore_CitationCategories(t *testing.T) {
	s := newTestStore(t)
	src := mustParse(t, "结论[@AAA]。\n")
	for _, tc := range []struct {
		name string
		opts Options
		want bool
	}{
		{"punctuation_only", Options{Lang: "zh", Mode: ModeDraft, OnlyCategories: []Category{CatPunctuation}}, false},
		{"skip_citation", Options{Lang: "zh", Mode: ModeDraft, SkipCategories: []Category{CatCitation}}, false},
		{"citation_only", Options{Lang: "zh", Mode: ModeDraft, OnlyCategories: []Category{CatCitation}}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			report, err := RunFilesWithStore([]string{src.Path}, DefaultSpec(), tc.opts, s, nil)
			if err != nil {
				t.Fatal(err)
			}
			got := violationsOf(report.Files[0], ruleCiteExists)
			if (len(got) > 0) != tc.want {
				t.Fatalf("R5.6 类别筛选失败: %v", got)
			}
		})
	}
}

func TestRunFilesWithStore_ExtraChecksFollowFilters(t *testing.T) {
	s := newTestStore(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "doc.md")
	if err := os.WriteFile(path, []byte("这是正文，引用[@missing]文献。\n"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	// --skip R5.6：缺失引用不报，exitHint 与不查库基线一致（不再被 R5.6 提升）
	base, err := RunFilesWithStore([]string{path}, DefaultSpec(), Options{Lang: "zh", Mode: ModeDraft}, nil, nil)
	if err != nil {
		t.Fatalf("baseline RunFilesWithStore: %v", err)
	}
	rep, err := RunFilesWithStore([]string{path}, DefaultSpec(),
		Options{Lang: "zh", Mode: ModeDraft, Skip: []string{ruleCiteExists}}, s, nil)
	if err != nil {
		t.Fatalf("RunFilesWithStore: %v", err)
	}
	if got := violationsOf(rep.Files[0], ruleCiteExists); len(got) != 0 {
		t.Errorf("skip R5.6 不应报 R5.6，got %v", got)
	}
	if rep.ExitHint != base.ExitHint {
		t.Errorf("skip R5.6 后 exitHint 应与纯规则基线一致（缺失引用不阻断）：got %s，baseline %s",
			rep.ExitHint, base.ExitHint)
	}
	// --rule R3.1（Only）：R5.6 同样不运行，结构规则也被筛掉 → 全部通过
	rep, err = RunFilesWithStore([]string{path}, DefaultSpec(),
		Options{Lang: "zh", Mode: ModeDraft, Only: []string{"R3.1"}}, s, nil)
	if err != nil {
		t.Fatalf("RunFilesWithStore: %v", err)
	}
	if got := violationsOf(rep.Files[0], ruleCiteExists); len(got) != 0 {
		t.Errorf("only R3.1 时不应运行 R5.6，got %v", got)
	}
	if rep.ExitHint != exitPass || !rep.Passed {
		t.Errorf("only R3.1 后应为 pass，got %s passed=%v", rep.ExitHint, rep.Passed)
	}
}

func mustParse(t *testing.T, content string) *Source {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "doc.md")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	src, err := ParseSource(path)
	if err != nil {
		t.Fatalf("ParseSource: %v", err)
	}
	return src
}

// ---- R1.3 标题编号（顺序 + 强制编号 + 层级对齐）----

// reviewRun 以综述类型运行验证（R1.3 仅 review 生效）。
func reviewRun(t *testing.T, content string) FileReport {
	t.Helper()
	return runContent(t, content, SpecForType(PaperTypeReview, LangZH),
		Options{Lang: "zh", Mode: ModeChapter, PaperType: PaperTypeReview})
}

func TestRule_R1_3_SkipTopLevel(t *testing.T) {
	// 章节跳号：1 → 3（漏 2）
	fr := reviewRun(t, "# 大标题\n# 1 引言\n正文。\n# 3 结论\n正文。\n")
	if got := violationsOf(fr, "R1.3"); len(got) == 0 {
		t.Error("章节跳号（1→3）应报 R1.3")
	}
}

func TestRule_R1_3_SkipSubLevel(t *testing.T) {
	// 子级跳号：1.1 → 1.3（漏 1.2）
	fr := reviewRun(t, "# 大标题\n# 1 引言\n正文。\n## 1.1 背景\n正文。\n## 1.3 现状\n正文。\n")
	if got := violationsOf(fr, "R1.3"); len(got) == 0 {
		t.Error("子级跳号（1.1→1.3）应报 R1.3")
	}
}

func TestRule_R1_3_HierarchyJump(t *testing.T) {
	// 层级错乱：1 → 1.1.1（跳两级）
	fr := reviewRun(t, "# 大标题\n# 1 引言\n正文。\n### 1.1.1 深层\n正文。\n")
	if got := violationsOf(fr, "R1.3"); len(got) == 0 {
		t.Error("层级跳变（1→1.1.1）应报 R1.3")
	}
	// 子级出现在错误父级下：1.1 → 2.1
	fr = reviewRun(t, "# 大标题\n# 1 引言\n正文。\n## 1.1 背景\n正文。\n## 2.1 错误子级\n正文。\n")
	if got := violationsOf(fr, "R1.3"); len(got) == 0 {
		t.Error("子级挂错父级（1.1→2.1）应报 R1.3")
	}
}

func TestRule_R1_3_Descending(t *testing.T) {
	// 倒序：1.2 → 1.1
	fr := reviewRun(t, "# 大标题\n# 1 引言\n正文。\n## 1.2 背景\n正文。\n## 1.1 倒序\n正文。\n")
	if got := violationsOf(fr, "R1.3"); len(got) == 0 {
		t.Error("编号倒序（1.2→1.1）应报 R1.3")
	}
}

func TestRule_R1_3_ValidSequence_Passes(t *testing.T) {
	// 合规序列：大标题 → 1 → 1.1 → 1.2 → 2 → 2.1 → 2.1.1
	content := "# 大标题\n# 1 引言\n正文。\n## 1.1 背景\n正文。\n## 1.2 现状\n正文。\n" +
		"# 2 方法\n正文。\n## 2.1 设计\n正文。\n### 2.1.1 流程\n正文。\n"
	if got := violationsOf(reviewRun(t, content), "R1.3"); len(got) != 0 {
		t.Errorf("合规编号序列不应报 R1.3，got %+v", got)
	}
}

func TestRule_R1_3_FirstNumberedChecks(t *testing.T) {
	// 首个编号章节非 1 开头
	fr := reviewRun(t, "# 大标题\n# 5 引言\n正文。\n")
	if got := violationsOf(fr, "R1.3"); len(got) == 0 {
		t.Error("首个顶层编号非 1 应报 R1.3")
	}
	// 首个编号章节为深层，缺少父级
	fr = reviewRun(t, "# 大标题\n## 1.1 背景\n正文。\n")
	if got := violationsOf(fr, "R1.3"); len(got) == 0 {
		t.Error("首个编号为子级应报 R1.3（缺少父级）")
	}
}

func TestRule_R1_3_TitleChecks(t *testing.T) {
	// 首个标题带编号 → 缺大标题
	fr := reviewRun(t, "# 1 引言\n正文。\n")
	if got := violationsOf(fr, "R1.3"); len(got) == 0 {
		t.Error("首个标题带编号应报 R1.3（缺大标题）")
	}
	// 无任何标题 → 缺大标题
	fr = reviewRun(t, "只有正文没有标题。\n")
	if got := violationsOf(fr, "R1.3"); len(got) == 0 {
		t.Error("无任何标题应报 R1.3（缺大标题）")
	}
	// 大标题（无编号）+ 合规编号章节 → 通过
	ok := "# 外科术后疼痛恐惧研究进展\n# 1 引言\n正文。\n# 2 结论\n正文。\n"
	if got := violationsOf(reviewRun(t, ok), "R1.3"); len(got) != 0 {
		t.Errorf("大标题+合规章节不应报 R1.3，got %+v", got)
	}
	// 大标题后的无编号标题仍报未编号（只有第一个无编号标题是大标题）
	fr = reviewRun(t, "# 大标题\n# 引言\n正文。\n")
	if got := violationsOf(fr, "R1.3"); len(got) == 0 {
		t.Error("大标题之后的无编号标题应报 R1.3（未编号）")
	}
}

func TestRule_R1_3_MissingNumbering(t *testing.T) {
	// require_numbering=true 时，大标题之后的无编号标题应报 R1.3（review.md 真实场景）
	content := "# 疼痛恐惧综述\n# 引言\n正文。\n## 概念与理论框架\n正文。\n"
	fr := reviewRun(t, content)
	if got := violationsOf(fr, "R1.3"); len(got) == 0 {
		t.Error("无编号章节标题应报 R1.3（require_numbering）")
	}
}

func TestRule_R1_3_HeadingLevelAlignment(t *testing.T) {
	// 层级与编号深度不对齐：## 配顶层编号 1
	fr := reviewRun(t, "# 大标题\n## 1 引言\n正文。\n")
	if got := violationsOf(fr, "R1.3"); len(got) == 0 {
		t.Error("## 配编号 1（层级不对齐）应报 R1.3")
	}
	// # 配二级编号 1.1
	fr = reviewRun(t, "# 大标题\n# 1.1 背景\n正文。\n")
	if got := violationsOf(fr, "R1.3"); len(got) == 0 {
		t.Error("# 配编号 1.1（层级不对齐）应报 R1.3")
	}
	// 对齐序列通过：大标题 → # 1 → ## 1.1 → ### 1.1.1 → # 2
	ok := "# 大标题\n# 1 引言\n正文。\n## 1.1 背景\n正文。\n### 1.1.1 定义\n正文。\n# 2 方法\n正文。\n"
	if got := violationsOf(reviewRun(t, ok), "R1.3"); len(got) != 0 {
		t.Errorf("对齐编号序列不应报 R1.3，got %+v", got)
	}
}

func TestRule_R1_3_English(t *testing.T) {
	// 英文综述：编号检查与语言无关，跳号同样拦截
	content := "# Title\n# 1 Introduction\nText.\n# 3 Methods\nText.\n"
	fr := runContent(t, content, SpecForType(PaperTypeReview, LangEN),
		Options{Lang: "en", Mode: ModeChapter, PaperType: PaperTypeReview})
	if got := violationsOf(fr, "R1.3"); len(got) == 0 {
		t.Error("英文标题跳号（1→3）应报 R1.3")
	}
	// 英文合规序列不报
	ok := "# Title\n# 1 Introduction\nText.\n# 2 Methods\nText.\n"
	if got := violationsOf(runContent(t, ok, SpecForType(PaperTypeReview, LangEN),
		Options{Lang: "en", Mode: ModeChapter, PaperType: PaperTypeReview}), "R1.3"); len(got) != 0 {
		t.Errorf("英文合规序列不应报 R1.3，got %+v", got)
	}
}

func TestRule_R1_3_AppliesToAllTypes(t *testing.T) {
	// 实证（empirical）与综述共用同一套编号检查
	content := "# 标题\n# 1 引言\n正文。\n# 3 方法\n正文。\n"
	fr := runContent(t, content, SpecForType(PaperTypeEmpirical, LangZH),
		Options{Lang: "zh", Mode: ModeChapter, PaperType: PaperTypeEmpirical})
	if got := violationsOf(fr, "R1.3"); len(got) == 0 {
		t.Error("实证类型也应跑 R1.3（章节跳号 1→3）")
	}
	// 实证合规序列不报
	okContent := "# 标题\n# 1 引言\n正文。\n# 2 方法\n正文。\n"
	fr = runContent(t, okContent, SpecForType(PaperTypeEmpirical, LangZH),
		Options{Lang: "zh", Mode: ModeChapter, PaperType: PaperTypeEmpirical})
	if got := violationsOf(fr, "R1.3"); len(got) != 0 {
		t.Errorf("实证合规序列不应报 R1.3，got %+v", got)
	}
}

// ---- R1.5 章节完整性（spec.Sections 比对）----

// reviewFullContent 覆盖 review-zh 全部章节的合规文稿骨架。
const reviewFullContent = "# 疼痛恐惧研究进展\n" +
	"# 1 引言\n正文。\n" +
	"# 2 文献检索方法\n正文。\n" +
	"# 3 主题分析\n正文。\n" +
	"## 3.1 评估工具\n正文。\n" +
	"# 4 讨论与展望\n正文。\n" +
	"# 5 结论\n正文。\n"

func TestRule_R1_5_MissingSections(t *testing.T) {
	// 只有引言和结论：缺 文献检索方法/主题分析/讨论与展望
	fr := reviewRun(t, "# 标题\n# 1 引言\n正文。\n# 2 结论\n正文。\n")
	got := violationsOf(fr, "R1.5")
	if len(got) != 3 {
		t.Fatalf("应报 3 个缺失章节，got %d: %+v", len(got), got)
	}
	joined := got[0].Problem + got[1].Problem + got[2].Problem
	if !strings.Contains(joined, "文献检索方法") || !strings.Contains(joined, "主题分析") {
		t.Errorf("应指明缺失章节名，got %+v", got)
	}
}

func TestRule_R1_5_AllPresent_Passes(t *testing.T) {
	if got := violationsOf(reviewRun(t, reviewFullContent), "R1.5"); len(got) != 0 {
		t.Errorf("全部章节齐全不应报 R1.5，got %+v", got)
	}
}

// ---- R1.9 章节语义顺序（spec.Sections 顺序）----

func TestRule_R1_9_OrderViolation(t *testing.T) {
	// 编号合法但语义倒挂：讨论出现在结果/主题分析之前，R1.3/R1.5 均放行，唯 R1.9 报
	fr := reviewRun(t, "# 标题\n# 1 引言\n正文。\n# 2 讨论与展望\n正文。\n# 3 主题分析\n正文。\n")
	got := violationsOf(fr, "R1.9")
	if len(got) == 0 {
		t.Fatalf("语义倒挂（讨论先于主题分析）应报 R1.9，got %+v", fr.Violations)
	}
	if !strings.Contains(got[0].Problem, "讨论与展望") || !strings.Contains(got[0].Problem, "主题分析") {
		t.Errorf("应指明颠倒的两个章节名，got %+v", got)
	}
}

// specEmpiricalZH 返回 empirical-zh 默认规范（章节清单 引言/资料与方法/结果/讨论/结论）。
func specEmpiricalZH(t *testing.T) *ManuscriptSpec {
	t.Helper()
	return SpecForType(PaperTypeEmpirical, LangZH)
}

func TestRule_R1_9_ResultsBeforeMethods(t *testing.T) {
	// 结果（1.3）出现在资料与方法（1.2）之前：编号递增合法，顺序语义错误
	fr := runContent(t, "# 标题\n# 1 引言\n正文。\n# 2 结果\n正文。\n# 3 资料与方法\n正文。\n",
		specEmpiricalZH(t), Options{Lang: "zh", Mode: ModeChapter, PaperType: PaperTypeEmpirical})
	if got := violationsOf(fr, "R1.9"); len(got) == 0 {
		t.Fatalf("结果先于资料与方法应报 R1.9，got %+v", fr.Violations)
	}
}

func TestRule_R1_9_CorrectOrder_Passes(t *testing.T) {
	// 合规骨⑤（review 顺序正确）不报 R1.9
	if got := violationsOf(reviewRun(t, reviewFullContent), "R1.9"); len(got) != 0 {
		t.Errorf("顺序正确不应报 R1.9，got %+v", got)
	}
	// 缺章节只由 R1.5 报告，R1.9 不重复报（缺失节相邻对跳过）
	fr := reviewRun(t, "# 标题\n# 1 引言\n正文。\n# 2 结论\n正文。\n")
	if got := violationsOf(fr, "R1.9"); len(got) != 0 {
		t.Errorf("仅缺章节不应报 R1.9，got %+v", got)
	}
	if got := violationsOf(fr, "R1.5"); len(got) != 3 {
		t.Errorf("缺 3 章节应由 R1.5 报告，got %d", len(got))
	}
}

// ---- R1.6 空章节 ----

func TestRule_R1_6_EmptySection(t *testing.T) {
	// 标题下无正文（下一非空行直接是另一个标题）
	fr := reviewRun(t, "# 标题\n# 1 引言\n# 2 结论\n正文。\n")
	if got := violationsOf(fr, "R1.6"); len(got) != 1 {
		t.Fatalf("空章节应报 1 次 R1.6，got %+v", got)
	}
	// 文末标题无正文也算空章节
	fr = reviewRun(t, "# 标题\n# 1 引言\n正文。\n# 2 结论\n")
	if got := violationsOf(fr, "R1.6"); len(got) != 1 {
		t.Fatalf("文末空章节应报 R1.6，got %+v", got)
	}
	// 有正文的章节不报；大标题豁免
	if got := violationsOf(reviewRun(t, "# 标题\n# 1 引言\n正文。\n"), "R1.6"); len(got) != 0 {
		t.Errorf("正常章节不应报 R1.6，got %+v", got)
	}
	// 标题下紧跟子标题（更深层级）：分组标题由子标题承载内容，不判空
	if got := violationsOf(reviewRun(t, "# 标题\n# 1 引言\n# 1.1 背景\n正文。\n"), "R1.6"); len(got) != 0 {
		t.Errorf("标题下紧跟子标题不应报 R1.6，got %+v", got)
	}
	// 子标题本身为空仍应报
	if got := violationsOf(reviewRun(t, "# 标题\n# 1 引言\n# 1.1 背景\n# 2 结果\n正文。\n"), "R1.6"); len(got) != 1 {
		t.Errorf("空子标题应报 R1.6，got %+v", got)
	}
}

// ---- R1.7 空/重复标题 ----

func TestRule_R1_7_EmptyHeading(t *testing.T) {
	fr := reviewRun(t, "# 标题\n#\n# 1 引言\n正文。\n")
	if got := violationsOf(fr, "R1.7"); len(got) == 0 {
		t.Error("空标题（# 后无文字）应报 R1.7")
	}
}

func TestRule_R1_7_DuplicateHeading(t *testing.T) {
	// 重复编号：两个 1.1
	fr := reviewRun(t, "# 标题\n# 1 引言\n## 1.1 背景\n正文。\n## 1.1 重复\n正文。\n")
	if got := violationsOf(fr, "R1.7"); len(got) == 0 {
		t.Error("重复编号标题应报 R1.7")
	}
	// 重复文字：两个"结论"
	fr = reviewRun(t, "# 标题\n# 1 结论\n正文。\n# 2 结论\n正文。\n")
	if got := violationsOf(fr, "R1.7"); len(got) == 0 {
		t.Error("重复文字标题应报 R1.7")
	}
	// 不重复则不报
	if got := violationsOf(reviewRun(t, "# 标题\n# 1 引言\n正文。\n# 2 结论\n正文。\n"), "R1.7"); len(got) != 0 {
		t.Errorf("不重复标题不应报 R1.7，got %+v", got)
	}
}

// ---- R1.8 图表交叉引用 ----

func TestRule_R1_8_FigureTableXref(t *testing.T) {
	// 引用表2但全文无表2定义 → 违规
	fr := reviewRun(t, "# 标题\n# 1 引言\n如表2所示。\n")
	if got := violationsOf(fr, "R1.8"); len(got) == 0 {
		t.Error("引用不存在的表2应报 R1.8")
	}
	// 引用表1且表1定义存在（题注紧邻表格）→ 通过
	ok := "# 标题\n# 1 引言\n如表1所示。\n表1 患者基线资料\n| 项目 | 值 |\n|---|---|\n| A | 1 |\n"
	if got := violationsOf(reviewRun(t, ok), "R1.8"); len(got) != 0 {
		t.Errorf("表1有定义不应报 R1.8，got %+v", got)
	}
	// 引用图1且图1定义存在（题注紧邻图片）→ 通过
	okFig := "# 标题\n# 1 引言\n见图1。\n图1 流程图\n![流程图](fig1.png)\n"
	if got := violationsOf(reviewRun(t, okFig), "R1.8"); len(got) != 0 {
		t.Errorf("图1有定义不应报 R1.8，got %+v", got)
	}
	// 英文：Table 2 无定义 → 违规
	frEn := runContent(t, "# Title\n# 1 Introduction\nAs shown in Table 2.\n",
		SpecForType(PaperTypeReview, LangEN),
		Options{Lang: "en", Mode: ModeChapter, PaperType: PaperTypeReview})
	if got := violationsOf(frEn, "R1.8"); len(got) == 0 {
		t.Error("英文引用不存在的 Table 2 应报 R1.8")
	}
}

// ---- R1.3 book 中文编号体系（yueshu.md 二、标题层次）----

// bookRun 以书籍类型运行验证（R1.3 走中文编号分支）。
func bookRun(t *testing.T, content string) FileReport {
	t.Helper()
	return runContent(t, content, SpecForType(PaperTypeBook, LangZH),
		Options{Lang: "zh", Mode: ModeChapter, PaperType: PaperTypeBook})
}

// bookFullContent 覆盖 7 级标题体系的合规书稿骨架。
const bookFullContent = "# 腹部创伤外科学\n" +
	"# 第一章 腹部创伤外科应用解剖学\n正文内容。\n" +
	"## 第一节 腹壁和腹膜腔的解剖\n正文内容。\n" +
	"### 一、腹壁的解剖特点\n正文内容。\n" +
	"#### （一）腹前外侧腹壁层次\n正文内容。\n" +
	"## 第二节 腹膜腔的解剖\n正文内容。\n" +
	"# 第二章 腹部创伤的临床特点\n正文内容。\n"

func TestRule_R1_3_Book_ValidChineseNumbering(t *testing.T) {
	if got := violationsOf(bookRun(t, bookFullContent), "R1.3"); len(got) != 0 {
		t.Errorf("合规中文编号不应报 R1.3，got %+v", got)
	}
}

func TestRule_R1_3_Book_SkipChapterNumber(t *testing.T) {
	fr := bookRun(t, "# 书名\n# 第一章 概述\n正文。\n# 第三章 跳号\n正文。\n")
	if got := violationsOf(fr, "R1.3"); len(got) == 0 {
		t.Error("章号跳号（第一章→第三章）应报 R1.3")
	}
}

func TestRule_R1_3_Book_BanDotNumbering(t *testing.T) {
	fr := bookRun(t, "# 书名\n# 第一章 概述\n正文。\n## 1.1 背景\n正文。\n")
	if got := violationsOf(fr, "R1.3"); len(got) == 0 {
		t.Error("点分编号（1.1）应报 R1.3（禁用 1.1.1 国际编号）")
	}
}

func TestRule_R1_3_Book_BanPureNumber(t *testing.T) {
	fr := bookRun(t, "# 书名\n# 1 概述\n正文。\n")
	if got := violationsOf(fr, "R1.3"); len(got) == 0 {
		t.Error("纯数字编号（1）应报 R1.3（应改用中文编号体系）")
	}
}

func TestRule_R1_3_Book_MissingNumbering(t *testing.T) {
	fr := bookRun(t, "# 书名\n# 第一章 概述\n正文。\n## 背景\n正文。\n")
	if got := violationsOf(fr, "R1.3"); len(got) == 0 {
		t.Error("无编号标题应报 R1.3")
	}
}

func TestRule_R1_3_Book_HierarchyJump(t *testing.T) {
	fr := bookRun(t, "# 书名\n# 第一章 概述\n正文。\n### 一、跳级\n正文。\n")
	if got := violationsOf(fr, "R1.3"); len(got) == 0 {
		t.Error("层级跳变（#→###）应报 R1.3")
	}
}

func TestRule_R1_3_Book_AutoTopLevel_SectionFile(t *testing.T) {
	// auto（默认）：一节一个文件，首个标题为"第一节"（合法编号），不应误报缺书名
	fr := bookRun(t, "## 第一节 腹壁和腹膜腔的解剖\n正文。\n### 一、腹壁的解剖特点\n正文。\n#### （一）腹前外侧腹壁层次\n正文。\n")
	if got := violationsOf(fr, "R1.3"); len(got) != 0 {
		t.Errorf("节文件（首个标题为第一节）不应报 R1.3，got %+v", got)
	}
}

func TestRule_R1_3_Book_AutoTopLevel_ChapterFile(t *testing.T) {
	// auto（默认）：一章一个文件，首个标题为"第一章"
	fr := bookRun(t, "# 第一章 腹部创伤外科应用解剖学\n正文。\n## 第一节 腹壁和腹膜腔的解剖\n正文。\n")
	if got := violationsOf(fr, "R1.3"); len(got) != 0 {
		t.Errorf("章文件（首个标题为第一章）不应报 R1.3，got %+v", got)
	}
}

func TestRule_R1_3_Book_AutoTopLevel_NoTitle(t *testing.T) {
	// auto：完全无标题仍报缺失
	fr := bookRun(t, "只有正文没有标题。\n")
	if got := violationsOf(fr, "R1.3"); len(got) == 0 {
		t.Error("auto：全文无标题应报 R1.3")
	}
}

func TestRule_R1_3_Book_RequireBookTitle(t *testing.T) {
	spec := SpecForType(PaperTypeBook, LangZH)
	spec.BookTopLevel = "book"
	opts := Options{Lang: "zh", Mode: ModeChapter, PaperType: PaperTypeBook}
	// 首标题带编号 → 缺书名
	fr := runContent(t, "# 第一章 概述\n正文。\n", spec, opts)
	if got := violationsOf(fr, "R1.3"); len(got) == 0 {
		t.Error("book 模式：首个标题带编号应报 R1.3（缺书名）")
	}
	// 书名 + 章 → 通过
	ok := runContent(t, "# 书名\n# 第一章 概述\n正文。\n", spec, opts)
	if got := violationsOf(ok, "R1.3"); len(got) != 0 {
		t.Errorf("book 模式：书名+章不应报 R1.3，got %+v", got)
	}
}

func TestRule_R1_3_Book_RequireChapter(t *testing.T) {
	spec := SpecForType(PaperTypeBook, LangZH)
	spec.BookTopLevel = "chapter"
	opts := Options{Lang: "zh", Mode: ModeChapter, PaperType: PaperTypeBook}
	// 首标题为节级 → 违规（须从篇/章级开始）
	fr := runContent(t, "## 第一节 概述\n正文。\n", spec, opts)
	if got := violationsOf(fr, "R1.3"); len(got) == 0 {
		t.Error("chapter 模式：首个标题为节级应报 R1.3")
	}
	// 首标题为章级 → 通过
	ok := runContent(t, "# 第一章 概述\n正文。\n", spec, opts)
	if got := violationsOf(ok, "R1.3"); len(got) != 0 {
		t.Errorf("chapter 模式：首个标题为章级不应报 R1.3，got %+v", got)
	}
}

// ---- R3.3 数字范围规范（yueshu.md 八、数字）----

func TestRule_R3_3(t *testing.T) {
	cases := []struct {
		content string
		want    int
	}{
		{"约占10-16%左右。\n", 1},     // → 占10%～16%
		{"体重10kg～15kg。\n", 1},    // → 10～15kg
		{"温度3℃～5℃。\n", 1},        // → 3～5℃
		{"1988年～1998年。\n", 1},    // → 1988—1998年
		{"创伤后24—48小时。\n", 1},     // → 24～48小时
		{"剂量为5 mg/kg/d。\n", 1},   // → 5 mg/(kg·d)
		{"占10%～16%。\n", 0},       // 合规
		{"体重10～15kg。\n", 0},      // 合规
		{"温度3～5℃。\n", 0},         // 合规
		{"1988—1998年。\n", 0},     // 合规
		{"创伤后24～48小时。\n", 0},     // 合规
		{"剂量为5 mg/(kg·d)。\n", 0}, // 合规
		{"剂量为10mg～1g。\n", 0},     // 不同单位范围是合法科学表达，不报（也不可自动修）
	}
	for _, c := range cases {
		fr := runContent(t, c.content, DefaultSpec(), zhDraft())
		if got := len(violationsOf(fr, "R3.3")); got != c.want {
			t.Errorf("%q 期望 %d 条 R3.3 违规，got %d：%v", c.content, c.want, got, violationsOf(fr, "R3.3"))
		}
	}
}

// ---- R3.4 计量单位（yueshu.md 五、计量单位）----

func TestRule_R3_4(t *testing.T) {
	cases := []struct {
		content string
		want    int
	}{
		{"每次5毫克。\n", 1},          // 毫克→mg
		{"长约3厘米。\n", 1},          // 厘米→cm
		{"重约2磅。\n", 1},           // 英制：磅
		{"长约2英寸。\n", 1},          // 英制：英寸
		{"每次5 mg。\n", 0},         // 合规
		{"长约3 cm。\n", 0},         // 合规
		{"5～8天。\n", 0},           // 时间单位中文合规（yueshu.md 例外）
		{"剂量为5 mg/(kg·d)。\n", 0}, // 合规
	}
	for _, c := range cases {
		fr := runContent(t, c.content, DefaultSpec(), zhDraft())
		if got := len(violationsOf(fr, "R3.4")); got != c.want {
			t.Errorf("%q 期望 %d 条 R3.4 违规，got %d：%v", c.content, c.want, got, violationsOf(fr, "R3.4"))
		}
	}
}
