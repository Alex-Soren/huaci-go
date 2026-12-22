package translate

import (
	"strings"
	"unicode"

	"huaci/internal/config"
)

// LangName 语言代码 → 显示名（对应 translate.LANG_NAME）。
var LangName = map[string]string{
	"auto":  "自动识别",
	"zh":    "中文",
	"zh-CN": "简体中文",
	"zh-TW": "繁體中文",
	"en":    "English",
	"ja":    "日本語",
	"ko":    "한국어",
	"fr":    "Français",
	"de":    "Deutsch",
	"es":    "Español",
	"ru":    "Русский",
}

// LangDisplay 显示名；没有登记的语言原样返回代码。
func LangDisplay(code string) string {
	if code == "" {
		return ""
	}
	if n, ok := LangName[code]; ok {
		return n
	}
	return code
}

func isCJK(r rune) bool {
	switch {
	case r >= 0x3400 && r <= 0x4dbf, // 扩展 A
		r >= 0x4e00 && r <= 0x9fff, // 基本汉字
		r >= 0x3040 && r <= 0x30ff, // 假名
		r >= 0xac00 && r <= 0xd7af: // 谚文
		return true
	}
	return false
}

func isKana(r rune) bool { return r >= 0x3040 && r <= 0x30ff }

func isHangul(r rune) bool {
	return r >= 0xac00 && r <= 0xd7af || r >= 0x1100 && r <= 0x11ff || r >= 0x3130 && r <= 0x318f
}

// countCJK 返回 CJK 字符数和非空白字符数。
func countCJK(text string) (cjk, letters int) {
	for _, r := range text {
		if unicode.IsSpace(r) {
			continue
		}
		letters++
		if isCJK(r) {
			cjk++
		}
	}
	return cjk, letters
}

// CJKRatio CJK 字符在非空白字符中的占比。
func CJKRatio(text string) float64 {
	cjk, letters := countCJK(text)
	if letters == 0 {
		return 0
	}
	return float64(cjk) / float64(letters)
}

const wordPunct = ",.!?;:，。！？；："

// IsWordLike 一个词或极短短语（没有句读），适合词典式解释。
func IsWordLike(text string) bool {
	t := strings.TrimSpace(text)
	n := []rune(t)
	if len(n) == 0 || len(n) > 24 {
		return false
	}
	for _, r := range t {
		if unicode.IsSpace(r) || strings.ContainsRune(wordPunct, r) {
			return false
		}
	}
	return true
}

// LooksUntranslated 译文和原文几乎一样——多半是原文本身就不是可识别的文字
// （比如日本网站用形近汉字替换假名，复制出来全是汉字）。
func LooksUntranslated(src, out string) bool {
	strip := func(s string) []rune {
		var b strings.Builder
		for _, r := range s {
			if !unicode.IsSpace(r) {
				b.WriteRune(r)
			}
		}
		r := []rune(b.String())
		if len(r) > 400 {
			r = r[:400]
		}
		return r
	}
	a, b := strip(src), strip(out)
	if len(a) < 8 || len(b) < 8 {
		return false
	}
	big, small := len(a), len(b)
	if small > big {
		big, small = small, big
	}
	if float64(big)/float64(small) > 2.0 {
		return false
	}
	return 2*float64(lcs(a, b))/float64(len(a)+len(b)) > 0.82
}

// lcs 最长公共子序列长度。Python 版用的是 difflib 的"最长匹配块"递归，结果总是 ≤ LCS，
// 这里用 LCS 是一个略宽松的近似。
func lcs(a, b []rune) int {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for i := 1; i <= len(a); i++ {
		for j := 1; j <= len(b); j++ {
			if a[i-1] == b[j-1] {
				cur[j] = prev[j-1] + 1
			} else if prev[j] >= cur[j-1] {
				cur[j] = prev[j]
			} else {
				cur[j] = cur[j-1]
			}
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}

// ScriptOf 粗判文字种类：ja / ko / zh / auto。
//
// 必须单独认日语和韩语——否则它们的汉字/谚文会被 cjk_ratio 当成中文，
// 触发"中文→英文"的自动互换，最后把日文音译成一串乱码。
func ScriptOf(text string) string {
	t := strings.TrimSpace(text)
	if t == "" {
		return "auto"
	}
	var hangul, kana, letters int
	for _, r := range t {
		if unicode.IsSpace(r) {
			continue
		}
		letters++
		switch {
		case isHangul(r):
			hangul++
		case isKana(r):
			kana++
		}
	}
	n := letters
	if n == 0 {
		n = 1
	}
	if float64(hangul)/float64(n) > 0.15 {
		return "ko"
	}
	if kana >= 2 && float64(kana)/float64(n) > 0.04 {
		return "ja"
	}
	if CJKRatio(t) > 0.5 {
		return "zh"
	}
	return "auto"
}

// PickTargets 返回 (src_hint, target)。只有"中文原文"才自动翻成英文。
func PickTargets(text string, cfg config.Config) (src, target string) {
	target = cfg.Target
	if target == "" {
		target = "zh-CN"
	}
	src = ScriptOf(text)
	if cfg.AutoSwap && strings.HasPrefix(target, "zh") {
		if src == "zh" {
			return "zh", "en"
		}
	}
	// 日语 / 韩语保持目标语言，不互换
	return src, target
}
