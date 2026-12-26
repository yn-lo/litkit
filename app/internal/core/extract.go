// extract.go 从手稿正文中提取引用句（FR-LINT-08 输入构造）。
//
// 引用句抽取规则：
//   - 以 [@citeKey] 占位符为锚点，向前后找句末标点确定句子边界
//   - 多语种句末标点：.  。  ！  ？  ？  ；  ．
//   - 一句多引：同一句含多个 [@citeKey] → 每个 citeKey 各一条 PaperRef，共享 sentence_hash
//   - 保护代码和文献表，纳入表格及附录。
//
// 与 manuscript.go 共用占位符分组逻辑。

package core

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"unicode"
	"unicode/utf8"

	"litkit/internal/util/textutil"
)

// CiteSentence 引用句信息。
type CiteSentence struct {
	CiteKey      string // 被引论文 cite_key（3 字母）
	SentenceHash string // 引用句 sha256 前缀指纹
	Sentence     string // 引用句原文
	Line         int    // 在正文中的行号（1 起）
}

// isSentenceEnd 判断 rune 是否为句末标点。
func isSentenceEnd(r rune) bool {
	switch r {
	case '。', '．', '！', '？', '!', '?', '；', ';':
		return true
	case '.':
		return true // 句点，调用方做上下文判断
	}
	return false
}

// ExtractCiteSentences 用与核验、排版相同的正文范围提取引用句。
func ExtractCiteSentences(body string) []CiteSentence {
	lines, _, _ := textutil.CitationLines(strings.Split(body, "\n"))
	// 软换行仍属同一段，标题和表格行各自独立，永远保留原始行号。
	var result []CiteSentence
	seen := map[string]bool{}
	for start := 0; start < len(lines); {
		end := start + 1
		if !separateLine(lines[start]) {
			for end < len(lines) && !separateLine(lines[end]) {
				end++
			}
		}
		block := strings.Join(lines[start:end], "\n")
		result = append(result, extractBlock(block, start, seen)...)
		start = end
	}
	return result
}

func separateLine(line string) bool {
	t := strings.TrimSpace(line)
	return t == "" || t[0] == '#' || t[0] == '|'
}

func extractBlock(body string, offset int, seen map[string]bool) []CiteSentence {
	var result []CiteSentence
	matches := textutil.CitationRE.FindAllStringSubmatchIndex(body, -1)
	for _, m := range matches {
		citeKeys := textutil.CiteKeys(body[m[2]:m[3]])
		if len(citeKeys) == 0 {
			continue
		}

		sentStart := 0
		for end := m[0]; end > sentStart; {
			r, size := utf8.DecodeLastRuneInString(body[sentStart:end])
			if sentenceEnd(body, r, end) {
				sentStart = end
				break
			}
			end -= size
		}

		sentEnd := len(body)
		for pos := m[1]; pos < sentEnd; {
			r, size := utf8.DecodeRuneInString(body[pos:sentEnd])
			pos += size
			if sentenceEnd(body, r, pos) {
				sentEnd = pos
				break
			}
		}

		sentence := strings.TrimSpace(body[sentStart:sentEnd])
		if sentence == "" {
			continue
		}

		// hash 去掉末尾标点，保持稳定
		hashInput := sentence
		runes := []rune(sentence)
		if len(runes) > 0 && isSentenceEnd(runes[len(runes)-1]) {
			hashInput = strings.TrimSpace(string(runes[:len(runes)-1]))
		}

		sum := sha256.Sum256([]byte(hashInput))
		hash := hex.EncodeToString(sum[:])[:16]

		// 计算行号：统计锚点前的换行数
		lineNo := offset + 1 + strings.Count(body[:m[0]], "\n")

		for _, citeKey := range citeKeys {
			citeKey = strings.TrimSpace(citeKey)
			key := strings.ToLower(citeKey) + ":" + hash
			if !seen[key] {
				seen[key] = true
				result = append(result, CiteSentence{CiteKey: citeKey, SentenceHash: hash, Sentence: sentence, Line: lineNo})
			}
		}
	}
	return result
}

// 左右扫描使用同一判定。小数、缩写和标识符里的点不截断定量结果。
func sentenceEnd(body string, r rune, end int) bool {
	if r != '.' && r != '．' {
		return isSentenceEnd(r)
	}
	if end == len(body) {
		return true
	}
	next, _ := utf8.DecodeRuneInString(body[end:])
	if unicode.IsDigit(next) {
		return false
	}
	if r == '．' {
		return true
	}
	if !unicode.IsSpace(next) {
		return false
	}
	before := body[:end]
	for _, abbr := range []string{"et al.", "e.g.", "i.e.", "vs.", "Dr.", "Fig."} {
		if strings.HasSuffix(before, abbr) {
			return false
		}
	}
	return true
}
