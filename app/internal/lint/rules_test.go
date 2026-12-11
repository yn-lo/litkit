package lint

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestViolationJSONIncludesRuleID verify 输出必须带规则编号（FR-LINT-05 三要素）。
func TestViolationJSONIncludesRuleID(t *testing.T) {
	b, err := json.Marshal(Violation{RuleID: "R3.1", Line: 3, Problem: "p", Suggestion: "s"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"ruleId":"R3.1"`) {
		t.Fatalf("违规 JSON 缺少 ruleId：%s", b)
	}
}

func mustSpec(lang string) *ManuscriptSpec { return &ManuscriptSpec{Lang: lang} }

// ---- R4.5 AI 高频术语 ----

func TestCheckR45_ChineseAndExempt(t *testing.T) {
	pos := mustParse(t, "综上所述，有必要深入探讨该机制。\n")
	vs := checkR45(pos, mustSpec(LangZH))
	if len(vs) != 2 {
		t.Fatalf("中文黑名单应报 2 处（综上所述/深入探讨），got %d: %+v", len(vs), vs)
	}
	// 配置豁免「综上所述」后只剩 1 处
	exempt := mustSpec(LangZH)
	exempt.StyleExemptTerms = []string{"综上所述"}
	if got := checkR45(pos, exempt); len(got) != 1 {
		t.Fatalf("豁免后应报 1 处，got %d: %+v", len(got), got)
	}
	// 英文文本跑 zh 词表：无中文套路词，应 0
	if got := checkR45(mustParse(t, "This is a delve into things.\n"), mustSpec(LangZH)); len(got) != 0 {
		t.Fatalf("英文字符不应命中中文词表，got %v", got)
	}
}

func TestCheckR45_EnglishFlag(t *testing.T) {
	src := mustParse(t, "This paper delve into multifaceted aspect and leverage the finding.\n")
	vs := checkR45(src, mustSpec(LangEN))
	if len(vs) != 3 {
		t.Fatalf("英文黑名单应报 delve/multifaceted/leverage 3 处，got %d: %+v", len(vs), vs)
	}
	// robust 属带学科义词，默认词表不含，不应误报
	if got := checkR45(mustParse(t, "The robust estimator is used.\n"), mustSpec(LangEN)); len(got) != 0 {
		t.Fatalf("robust 不应被默认黑名单误报，got %v", got)
	}
}

// ---- R4.7 句长突变 ----

func TestCheckR47_UniformSentencesFlag(t *testing.T) {
	uniform := "句长一致。句长一致。句长一致。句长一致。句长一致。句长一致。\n"
	if got := checkR47(mustParse(t, uniform), mustSpec(LangZH)); len(got) != 1 {
		t.Fatalf("连续 6 句等长应报 R4.7，got %d: %+v", len(got), got)
	}
	var varied strings.Builder
	for i := 0; i < 8; i++ {
		varied.WriteString("这是长度明显不一致的一长串句子demo。短。\n")
	}
	if got := checkR47(mustParse(t, varied.String()), mustSpec(LangZH)); len(got) != 0 {
		t.Fatalf("长短交替不应报 R4.7，got %v", got)
	}
}

// ---- R4.8 分号过密 ----

func TestCheckR48_SemicolonDensity(t *testing.T) {
	zh := "甲；乙；丙；丁；戊。\n"
	if got := checkR48(mustParse(t, zh), mustSpec(LangZH)); len(got) != 1 {
		t.Fatalf("中文分号过密应报 R4.8，got %d: %+v", len(got), got)
	}
	enOk := "first clause and second clause are combined. That is all there is.\n"
	if got := checkR48(mustParse(t, enOk), mustSpec(LangEN)); len(got) != 0 {
		t.Fatalf("无分号不应报 R4.8，got %v", got)
	}
	enBad := "a; b; c; d; e; f; g; h; i; j; k; l; m; n.\n"
	if got := checkR48(mustParse(t, enBad), mustSpec(LangEN)); len(got) != 1 {
		t.Fatalf("英文分号过密应报 R4.8，got %d: %+v", len(got), got)
	}
}

// ---- R4.9 摘要禁引用 ----

func TestCheckR49_AbstractNoCitation(t *testing.T) {
	bad := "# 摘要\n\n本文综述了[@foo]\n见相关研究[@foo]\n。\n\n# 引言\n\n正文。\n"
	if got := checkR49(mustParse(t, bad), mustSpec(LangZH)); len(got) != 2 {
		t.Fatalf("摘要内 2 行各含引用应报 R4.9（按行计 2 条），got %d: %+v", len(got), got)
	}
	clean := "# 摘要\n\n本文介绍机制。\n\n# 引言\n\n正文引用[@foo]。\n"
	if got := checkR49(mustParse(t, clean), mustSpec(LangZH)); len(got) != 0 {
		t.Fatalf("引言中的引用不应触发摘要禁引用，got %v", got)
	}
	noAbs := "# 引言\n\n正文引用[@foo]。\n"
	if got := checkR49(mustParse(t, noAbs), mustSpec(LangZH)); len(got) != 0 {
		t.Fatalf("无摘要段不应报 R4.9，got %v", got)
	}
	enAbs := "# Abstract\n\nWe review [@foo].\n"
	if got := checkR49(mustParse(t, enAbs), mustSpec(LangEN)); len(got) != 1 {
		t.Fatalf("英文 Abstract 内引用应报 R4.9，got %d: %+v", len(got), got)
	}
}

// ---- R7.1 标题冒号 ----

func TestCheckR71_EnglishMainTitleColon(t *testing.T) {
	en := mustSpec(LangEN)
	// 英文主标题（一级无编号）惯例允许冒号
	src := mustParse(t, "# Precision Medicine: A New Era\n")
	if got := checkR71(src, en); len(got) != 0 {
		t.Fatalf("英文主标题冒号不应报，got %+v", got)
	}
	// 其他英文标题仍检查
	src = mustParse(t, "# Title\n\n## Methods: Design\n")
	if got := checkR71(src, en); len(got) != 1 {
		t.Fatalf("英文非主标题冒号应报 1 条，got %+v", got)
	}
	// 数字开头的英文主标题不误判为编号标题
	src = mustParse(t, "# 3D Printing in Medicine: A Review\n")
	if got := checkR71(src, en); len(got) != 0 {
		t.Fatalf("数字开头的英文主标题冒号不应报，got %+v", got)
	}
	// 英文带编号标题仍检查
	src = mustParse(t, "# Title\n\n# 1 Introduction: Background\n")
	if got := checkR71(src, en); len(got) != 1 {
		t.Fatalf("英文带编号标题冒号应报 1 条，got %+v", got)
	}
	// 中文主标题仍检查
	src = mustParse(t, "# 方法：实验设计\n")
	if got := checkR71(src, mustSpec(LangZH)); len(got) != 1 {
		t.Fatalf("中文标题冒号应报 1 条，got %+v", got)
	}
}

// ---- R4.10 重复句段 ----

func TestCheckR410_CrossParagraphRepeat(t *testing.T) {
	src := mustParse(t, "# 1 引言\n\n本研究采用术后疼痛恐惧面部评估工具进行测量。\n\n# 2 讨论\n\n如前所述，本研究采用术后疼痛恐惧面部评估工具进行测量。\n")
	vs := checkR410(src, mustSpec(LangZH))
	if len(vs) != 1 {
		t.Fatalf("跨段重复片段应报 1 条，got %d: %+v", len(vs), vs)
	}
	if vs[0].Line != 3 {
		t.Fatalf("应报首次出现行 3，got %d", vs[0].Line)
	}
	if !strings.Contains(vs[0].Problem, "重复出现 2 次") {
		t.Fatalf("应报出现次数 2，got %q", vs[0].Problem)
	}
}

func TestCheckR410_LongestOnly(t *testing.T) {
	// 整句重复：句内子片段的重复由最长段覆盖，只报 1 条
	sent := "本研究采用术后疼痛恐惧面部评估工具进行测量与分析。结果可靠。"
	src := mustParse(t, sent+"\n\n第二部分："+sent+"\n")
	vs := checkR410(src, mustSpec(LangZH))
	if len(vs) != 1 {
		t.Fatalf("整句重复应只报最长 1 条，got %d: %+v", len(vs), vs)
	}
	if !strings.Contains(vs[0].Problem, "重复出现 2 次") {
		t.Fatalf("应报出现次数 2，got %q", vs[0].Problem)
	}
}

func TestCheckR410_ThresholdConfigurable(t *testing.T) {
	src := mustParse(t, "术后疼痛恐惧面部显著影响生活质量。\n\n因此术后疼痛恐惧面部值得关注。\n")
	// 默认 10：8 字片段不报
	if got := checkR410(src, mustSpec(LangZH)); len(got) != 0 {
		t.Fatalf("8 字片段低于默认阈值 10 不应报，got %v", got)
	}
	spec := mustSpec(LangZH)
	spec.RepeatMinLen = 5
	if vs := checkR410(src, spec); len(vs) != 1 {
		t.Fatalf("repeat_min_len=5 时 8 字片段应报 1 条，got %d: %+v", len(vs), vs)
	}
}

func TestCheckR410_TripleOccurrence(t *testing.T) {
	src := mustParse(t, "术前评估包括影像学检查与实验室检验。术后评估包括影像学检查与实验室检验。随访评估包括影像学检查与实验室检验。\n")
	vs := checkR410(src, mustSpec(LangZH))
	if len(vs) != 1 {
		t.Fatalf("同一片段 3 次出现应合并报 1 条，got %d: %+v", len(vs), vs)
	}
	if !strings.Contains(vs[0].Problem, "重复出现 3 次") {
		t.Fatalf("应报出现次数 3，got %q", vs[0].Problem)
	}
}

func TestCheckR410_OccurrenceLines(t *testing.T) {
	// 违规文案须列出各次出现的行号（AI 据此定位，无需全文搜片段）
	src := mustParse(t, "# 1 引言\n\n本研究采用术后疼痛恐惧面部评估工具进行测量。\n\n# 2 讨论\n\n如前所述，本研究采用术后疼痛恐惧面部评估工具进行测量。\n")
	vs := checkR410(src, mustSpec(LangZH))
	if len(vs) != 1 {
		t.Fatalf("应报 1 条，got %d: %+v", len(vs), vs)
	}
	if !strings.Contains(vs[0].Problem, "第 3、7 行") {
		t.Fatalf("应列出现行号 3、7，got %q", vs[0].Problem)
	}
}

func TestCheckR410_CrossLineSpan(t *testing.T) {
	// 硬换行文稿：片段跨行时给行区间，AI 才不会只在一行里找不到该片段
	src := mustParse(t, "医疗器械临床试验质量管理规范\n要求记录器械信息。\n\n医疗器械临床试验质量管理规范要求记录器械信息。\n")
	vs := checkR410(src, mustSpec(LangZH))
	if len(vs) != 1 {
		t.Fatalf("应报 1 条，got %d: %+v", len(vs), vs)
	}
	if !strings.Contains(vs[0].Problem, "第 1-2、4 行") {
		t.Fatalf("跨行片段应给行区间，got %q", vs[0].Problem)
	}
}

func TestCheckR410_NoSelfOverlap(t *testing.T) {
	// 单串自身周期重复（连续同字符分割线）不是重复表述，不应报
	src := mustParse(t, "# 1 引言\n\n术后疼痛恐惧面部评估工具。\n\n————————————\n")
	if vs := checkR410(src, mustSpec(LangZH)); len(vs) != 0 {
		t.Fatalf("单串自重叠不应报重复，got %+v", vs)
	}
}

func TestCheckR410_ExcludeAbstract(t *testing.T) {
	// 摘要需凝练复述正文结论，摘要与正文的相同表述不算冗余
	src := mustParse(t, "# 标题\n\n## 摘要\n\n本研究采用术后疼痛恐惧面部评估工具进行测量。\n\n# 1 引言\n\n本研究采用术后疼痛恐惧面部评估工具进行测量。\n")
	if vs := checkR410(src, mustSpec(LangZH)); len(vs) != 0 {
		t.Fatalf("摘要与正文呼应不应报重复，got %+v", vs)
	}
}

func TestCheckR410_ExcludeReferences(t *testing.T) {
	// 参考文献段（含编号标题变体）不参与重复检查
	src := mustParse(t, "# 标题\n\n# 1 引言\n\n本研究采用术后疼痛恐惧面部评估工具进行测量。\n\n## 6. 参考文献\n\n本研究采用术后疼痛恐惧面部评估工具进行测量。\n")
	if vs := checkR410(src, mustSpec(LangZH)); len(vs) != 0 {
		t.Fatalf("参考文献不应参与重复检查，got %+v", vs)
	}
}
