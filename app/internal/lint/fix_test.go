package lint

import (
	"strings"
	"testing"
)

// fixContent 对内容应用全部可修规则的自动修正（使用默认规范）。
func fixContent(content string) (string, FixReport) {
	return ApplyFixes(content, DefaultSpec(), FixableRules())
}

// TestFix_R12_HeadingWithTrailingSpace 行尾带空白的标题也必须能修复（verify 已报违规）。
func TestFix_R12_HeadingWithTrailingSpace(t *testing.T) {
	got, rep := fixContent("## 方法。 \n")
	if strings.Contains(got, "。") {
		t.Errorf("标题末尾标点应被移除，got %q", got)
	}
	if rep.Applied["R1.2"] != 1 {
		t.Errorf("R1.2 应修正 1 行，got %v", rep.Applied)
	}
}

func TestFix_R31_HalfWidthPunct(t *testing.T) {
	got, rep := fixContent("中文,内容。中文;分号。\n")
	if !strings.Contains(got, "中文，内容。中文；分号。") {
		t.Errorf("半角标点应转全角，got %q", got)
	}
	if rep.Applied["R3.1"] != 1 {
		t.Errorf("R3.1 应修正 1 行，got %v", rep.Applied)
	}
	if !strings.Contains(got, "中文，内容") {
		t.Errorf("逗号应转全角，got %q", got)
	}
}

func TestFix_R31_QuestionExclaim(t *testing.T) {
	got, rep := fixContent("此为疑问?或强调!\n")
	if !strings.Contains(got, "此为疑问？或强调！") {
		t.Errorf("问号/感叹号应转全角，got %q", got)
	}
	if rep.Applied["R3.1"] != 1 {
		t.Errorf("R3.1 应修正 1 行，got %v", rep.Applied)
	}
}

func TestFix_R35_HalfWidthParen(t *testing.T) {
	got, _ := fixContent("标准偏差(SD)为5。结果(见表1)正确。\n")
	if !strings.Contains(got, "标准偏差（SD）为5。结果（见表1）正确。") {
		t.Errorf("半角括号应转全角，got %q", got)
	}
	// 独立英文括注不动
	got, _ = fixContent("结果 (SD) 为 5。\n")
	if !strings.Contains(got, "结果 (SD) 为 5。") {
		t.Errorf("独立英文括注不应改动，got %q", got)
	}
}

func TestFix_R36_Ellipsis(t *testing.T) {
	got, rep := fixContent("结果尚不明确...请复核。\n")
	if !strings.Contains(got, "结果尚不明确……请复核。") {
		t.Errorf("三点省略号应转全角省略号，got %q", got)
	}
	if rep.Applied["R3.6"] != 1 {
		t.Errorf("R3.6 应修正 1 行，got %v", rep.Applied)
	}
}

func TestFix_R32_StraightQuote(t *testing.T) {
	got, rep := fixContent("他说\"你好\"。\n")
	if !strings.Contains(got, "他说“你好”。") {
		t.Errorf("直引号应转弯引号，got %q", got)
	}
	if rep.Applied["R3.2"] != 1 {
		t.Errorf("R3.2 应修正 1 行，got %v", rep.Applied)
	}
}

func TestFix_R21_PValue(t *testing.T) {
	cases := []struct{ in, want string }{
		{"结果显示 p=.03 显著。\n", "结果显示 P=0.030 显著。\n"},
		{"结果显示 p=0.3 显著。\n", "结果显示 P=0.300 显著。\n"},
		{"结果显示 P=0.0003 显著。\n", "结果显示 P=0.0003 显著。\n"}, // 不改变运算符与实际数值
		{"结果显示 P<0.0003 显著。\n", "结果显示 P<0.0003 显著。\n"},
		{"结果显示 P<=.0003 显著。\n", "结果显示 P<=0.0003 显著。\n"},
		{"结果显示 P≤.0003 显著。\n", "结果显示 P≤0.0003 显著。\n"},
		{"结果显示 p=0.0014 显著。\n", "结果显示 P=0.0014 显著。\n"}, // 不四舍五入
		{"结果显示 p<0.03 显著。\n", "结果显示 P<0.030 显著。\n"},    // 仅补足最少小数位
		{"结果显示 P>0.0001 显著。\n", "结果显示 P>0.0001 显著。\n"}, // 大于类保留原语义
		{"结果显示 P≥0.0001 显著。\n", "结果显示 P≥0.0001 显著。\n"}, // 大于类同理
		{"结果显示 p>.0001 显著。\n", "结果显示 P>0.0001 显著。\n"},  // 仅规范大写+前导零，保位数
	}
	for _, c := range cases {
		got, _ := fixContent(c.in)
		if got != c.want {
			t.Errorf("%q → %q，期望 %q", c.in, got, c.want)
		}
	}
}

func TestFix_R14_Bold(t *testing.T) {
	got, _ := fixContent("正文含**加粗**内容。\n")
	if !strings.Contains(got, "正文含加粗内容。") {
		t.Errorf("加粗标记应删除保留内容，got %q", got)
	}
}

func TestFix_R71_HeadingColon(t *testing.T) {
	got, _ := fixContent("# 方法：实验设计\n")
	if !strings.Contains(got, "# 方法实验设计") {
		t.Errorf("标题冒号应删除，got %q", got)
	}
}

func TestFix_R71_EnglishMainTitleColonKept(t *testing.T) {
	spec := &ManuscriptSpec{Lang: LangEN}
	got, rep := ApplyFixes("# Precision Medicine: A New Era\n\n## Methods: Design\n", spec, FixableRules())
	if !strings.Contains(got, "# Precision Medicine: A New Era") {
		t.Errorf("英文主标题冒号应保留，got %q", got)
	}
	if !strings.Contains(got, "## Methods Design") {
		t.Errorf("其他标题冒号应删除，got %q", got)
	}
	if rep.Applied["R7.1"] != 1 {
		t.Errorf("仅非主标题应修正 1 行，got %v", rep.Applied)
	}
}

func TestFix_R12_HeadingEndPunct(t *testing.T) {
	got, _ := fixContent("# 结果。\n")
	if !strings.Contains(got, "# 结果\n") {
		t.Errorf("标题末尾标点应删除，got %q", got)
	}
}

func TestFix_R61_CitePosition(t *testing.T) {
	got, _ := fixContent("结论成立。[@smith2020]\n")
	if !strings.Contains(got, "结论成立[@smith2020]。") {
		t.Errorf("引用应移到标点前，got %q", got)
	}
}

func TestFix_R33_NumberRange(t *testing.T) {
	cases := []struct{ in, want string }{
		{"约占10-16%左右。\n", "约占10%～16%左右。\n"},
		{"体重10kg～15kg。\n", "体重10～15kg。\n"},
		{"1988年～1998年。\n", "1988—1998年。\n"},
		{"创伤后24—48小时。\n", "创伤后24～48小时。\n"},
		{"剂量为5 mg/kg/d。\n", "剂量为5 mg/(kg·d)。\n"},
		{"剂量为10mg～1g。\n", "剂量为10mg～1g。\n"},             // 两端单位不同：语义独立，不合并
		{"功率为10mW～15MW。\n", "功率为10mW～15MW。\n"},         // SI 前缀大小写不可忽略
		{"文件路径 foo/bar/baz。\n", "文件路径 foo/bar/baz。\n"}, // 斜线路径不是复合单位
	}
	for _, c := range cases {
		got, _ := fixContent(c.in)
		if got != c.want {
			t.Errorf("%q → %q，期望 %q", c.in, got, c.want)
		}
	}
}

func TestFix_PreservesMarkdownSyntax(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"fence", "```json\n{\"中文\":\"内容\"}\n```\n中文,正文。\n", "```json\n{\"中文\":\"内容\"}\n```\n中文，正文。\n"},
		{"tilde", "~~~text\n中文,原样。\n~~~\n中文,正文。\n", "~~~text\n中文,原样。\n~~~\n中文，正文。\n"},
		{"long_fence", "````text\n```\n中文,原样。\n````\n中文,正文。\n", "````text\n```\n中文,原样。\n````\n中文，正文。\n"},
		{"inline", "中文,`\"内容\" mg/kg/d`。\n", "中文，`\"内容\" mg/kg/d`。\n"},
		{"double_backtick", "中文,``中文,`内容`。``。\n", "中文，``中文,`内容`。``。\n"},
		{"url", "中文,见 https://example.com/foo/bar/baz。\n", "中文，见 https://example.com/foo/bar/baz。\n"},
		{"link", "中文,[文字](../foo/bar/baz \"中文标题\")。\n", "中文，[文字](../foo/bar/baz \"中文标题\")。\n"},
		{"nested_link", "中文,[文字](../foo/bar/baz(1))。\n", "中文，[文字](../foo/bar/baz(1))。\n"},
		{"reference", "[链接]: ../foo/bar/baz \"中文标题\"\n中文,正文。\n", "[链接]: ../foo/bar/baz \"中文标题\"\n中文，正文。\n"},
		{"html", "中文,<img src=\"../foo/bar/baz\" alt=\"内容\">。\n", "中文，<img src=\"../foo/bar/baz\" alt=\"内容\">。\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := fixContent(tc.in)
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
			again, rep := fixContent(got)
			if again != got || rep.Total() != 0 {
				t.Fatalf("重复修复应幂等: %q, applied=%v", again, rep.Applied)
			}
		})
	}
}

func TestRule_R33_UnitCase(t *testing.T) {
	fr := runContent(t, "功率为10mW～15MW。\n", DefaultSpec(), zhDraft())
	if got := violationsOf(fr, "R3.3"); len(got) != 0 {
		t.Fatalf("不同大小写单位不应视为重复: %v", got)
	}
}

func TestFix_ComposesAcrossRules(t *testing.T) {
	// 多行分别命中不同规则（引号挡在汉字与标点之间时 R3.1 不检测，属规则本身范围）
	got, rep := fixContent("他说\"你好\"。\n中文,朋友。\n")
	if !strings.Contains(got, "他说“你好”。") || !strings.Contains(got, "中文，朋友。") {
		t.Errorf("多规则应组合修正，got %q", got)
	}
	if rep.Applied["R3.1"] != 1 || rep.Applied["R3.2"] != 1 {
		t.Errorf("应同时修正 R3.1/R3.2，got %v", rep.Applied)
	}
}

func TestFix_UnfixableRulesNotIncluded(t *testing.T) {
	// 不可修规则（如 R7.2 自我夸大）不应出现在 FixableRules
	for _, r := range FixableRules() {
		if r.ID == "R7.2" || r.ID == "R1.5" {
			t.Errorf("不可修规则 %s 不应在 FixableRules", r.ID)
		}
	}
}

// TestFix_VerifyClosedLoop 每个可修规则都应满足 verify → fix → verify 闭环。
func TestFix_VerifyClosedLoop(t *testing.T) {
	cases := []struct{ rule, content string }{
		{"R1.2", "# 结果。\n"},
		{"R1.4", "正文含**加粗**内容。\n"},
		{"R2.1", "结果显示 p=.03 显著。\n"},
		{"R3.1", "中文,内容。\n"},
		{"R3.2", "他说\"你好\"。\n"},
		{"R3.3", "约占10-16%左右。\n"},
		{"R3.5", "标准偏差(SD)为5。\n"},
		{"R3.6", "结果尚不明确...请复核。\n"},
		{"R6.1", "结论成立。[@smith2020]\n"},
		{"R7.1", "# 方法：实验设计\n"},
	}
	for _, tc := range cases {
		t.Run(tc.rule, func(t *testing.T) {
			opts := Options{Lang: LangZH, Mode: ModeFinal, PaperType: PaperTypeEmpirical, Only: []string{tc.rule}}
			if got := violationsOf(runContent(t, tc.content, DefaultSpec(), opts), tc.rule); len(got) == 0 {
				t.Fatal("修复前应检出违规")
			}
			fixed, _ := fixContent(tc.content)
			if got := violationsOf(runContent(t, fixed, DefaultSpec(), opts), tc.rule); len(got) != 0 {
				t.Fatalf("修复后仍有违规: %v", got)
			}
		})
	}
}

// TestFix_ProtectedMarkdownMatchesVerify 受保护区域不得出现 verify 报错但 fix 不处理的死循环。
func TestFix_ProtectedMarkdownMatchesVerify(t *testing.T) {
	cases := []struct{ rule, content string }{
		{"R1.2", "# `结果。`\n"},
		{"R1.4", "正文 `**加粗**`。\n"},
		{"R2.1", "结果显示 `p=.03` 显著。\n"},
		{"R3.1", "正文 `结果,显著`。\n"},
		{"R3.2", "他说`\"你好\"`。\n"},
		{"R3.3", "范围为 `10-16%`。\n"},
		{"R3.5", "`结果(见表1)`。\n"},
		{"R3.6", "`结果...`。\n"},
		{"R6.1", "`结论。[@a]`\n"},
		{"R7.1", "# `方法：设计`\n"},
	}
	for _, tc := range cases {
		t.Run(tc.rule, func(t *testing.T) {
			opts := Options{Lang: LangZH, Mode: ModeFinal, PaperType: PaperTypeEmpirical, Only: []string{tc.rule}}
			if got := violationsOf(runContent(t, tc.content, DefaultSpec(), opts), tc.rule); len(got) != 0 {
				t.Fatalf("受保护 Markdown 不应报违规: %v", got)
			}
			fixed, rep := fixContent(tc.content)
			if fixed != tc.content || rep.Total() != 0 {
				t.Fatalf("受保护 Markdown 不应被修改: %q, applied=%v", fixed, rep.Applied)
			}
		})
	}
}

func TestFix_BOMPreserved(t *testing.T) {
	// 含 BOM 的文件：标题行规则（R1.2/R7.1）也应生效，BOM 保留
	in := "\uFEFF# 方法：设计。\n正文。\n"
	got, rep := fixContent(in)
	if !strings.HasPrefix(got, "\uFEFF") {
		t.Error("BOM 应保留")
	}
	if !strings.Contains(got, "# 方法设计\n") {
		t.Errorf("标题冒号与末尾标点应删除，got %q", got)
	}
	if rep.Applied["R7.1"] != 1 || rep.Applied["R1.2"] != 1 {
		t.Errorf("标题行规则应生效，got %v", rep.Applied)
	}
}

func TestFixPreservesStudyAndAnchors(t *testing.T) {
	for input, want := range map[string]string{
		"# 3:1随机分配研究，时间 08:30，比例 1 ： 2":      "# 3:1随机分配研究，时间 08:30，比例 1 ： 2",
		"## 2.2 参照方案 [@doi:10.1111/abc.123]": "## 2.2 参照方案 [@doi:10.1111/abc.123]",
		"研究,见[@title:病例,结果(P=.04)]。":         "研究，见[@title:病例,结果(P=.04)]。",
		"甲未见差异。[@abc]报告存在差异。":                "甲未见差异。[@abc]报告存在差异。",
		"甲未见差异。[@abc]\n报告存在差异。":              "甲未见差异。[@abc]\n报告存在差异。",
		"结论。[@abc] [@xyz]":                   "结论[@abc] [@xyz]。",
		"结论。[@abc] [@xyz]后有正文。":              "结论。[@abc] [@xyz]后有正文。",
	} {
		out, _ := fixContent(input)
		if out != want {
			t.Errorf("%q → %q, want %q", input, out, want)
		}
		if next, rep := fixContent(out); next != out || rep.Total() > 0 {
			t.Errorf("non-idempotent fix: %q → %q", out, next)
		}
	}
	r := runContent(t, "甲未见差异。[@abc]报告存在差异。", DefaultSpec(), zhDraft())
	if v := violationsOf(r, "R6.1"); len(v) != 1 || v[0].Fixable || v[0].Level != LevelWarning {
		t.Errorf("ambiguous citation needs review: %+v", v)
	}
}

func TestFixQuantitativeIdentifiers(t *testing.T) {
	for _, input := range []string{
		"# 1:2 随机分组 13:45 PMID: 12345，DOI: 10.1111/a.b",
		"doi:10.1111/10-16%abc，[@pmid:123]。",
		"# 标题 [@title:方法：结果] [@arxiv:1234.12345]",
		"甲。[@x]乙。[@y]",
	} {
		out, _ := fixContent(input)
		if out != input {
			t.Errorf("changed %q to %q", input, out)
		}
	}
	out, _ := fixContent("# 标题!\n# 方案。。\n")
	if next, _ := fixContent(out); next != out {
		t.Errorf("non-idempotent %q → %q", out, next)
	}
}

func TestFixPreservesLeadingDecimals(t *testing.T) {
	const input = "置信区间为.25至.73，效应量.52。"
	if got, rep := fixContent(input); got != input || rep.Total() != 0 {
		t.Errorf("changed evidence to %q", got)
	}
	if vs := violationsOf(runContent(t, input, DefaultSpec(), zhDraft()), "R3.1"); len(vs) != 0 {
		t.Errorf("decimal punctuation: %+v", vs)
	}
	if got, _ := fixContent("风险比为.82,数据见表.结果可信."); got != "风险比为.82,数据见表。结果可信。" {
		t.Error(got)
	}
}
