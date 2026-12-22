package ui

import (
	"strings"
	"unicode"
)

// Measure 量一段文字的像素宽度。
type Measure func(s string) float64

var cjkRanges = [][2]rune{
	{0x2E80, 0x303F}, {0x3040, 0x30FF}, {0x3400, 0x4DBF}, {0x4E00, 0x9FFF},
	{0xAC00, 0xD7AF}, {0xF900, 0xFAFF}, {0xFE30, 0xFE4F}, {0xFF00, 0xFF60},
	{0xFFE0, 0xFFE6},
}

// 不能出现在行首的字符：标点悬挂，宁可上一行稍微超出
const noStart = "，。、；：！？）」』】》〉·…%〕”’,.;:!?)]}\"'·"

// 不能出现在行尾的字符：开括号、开引号
const noEnd = "（「『【《〈〔([{\"'"

func isWrapCJK(r rune) bool {
	for _, rg := range cjkRanges {
		if r >= rg[0] && r <= rg[1] {
			return true
		}
	}
	return false
}

// units 把一段文字切成折行单元：中文/全角标点逐字，英文按词，空格单独。
func units(para string) []string {
	r := []rune(para)
	var out []string
	for i := 0; i < len(r); {
		c := r[i]
		switch {
		case c == ' ':
			out = append(out, " ")
			i++
		case isWrapCJK(c):
			out = append(out, string(c))
			i++
		default:
			j := i
			for j < len(r) && r[j] != ' ' && !isWrapCJK(r[j]) {
				j++
			}
			out = append(out, string(r[i:j]))
			i = j
		}
	}
	return out
}

func rstripSpace(s string) string { return strings.TrimRightFunc(s, unicode.IsSpace) }

// WrapText 按像素宽度折行，返回 (行列表, 是否被截断)。不溢出、标点不落行首。
//
// maxLines <= 0 表示不限行数。
func WrapText(text string, measure Measure, width, maxLines int) ([]string, bool) {
	if width < 40 {
		width = 40
	}
	var lines []string
	normalized := strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	for _, para := range strings.Split(normalized, "\n") {
		var cur strings.Builder
		curw := 0.0
		for _, u := range units(para) {
			if u == " " {
				if cur.Len() > 0 {
					cur.WriteString(" ")
					curw += measure(" ")
				}
				continue
			}
			w := measure(u)
			first, _ := utf8First(u)
			switch {
			case cur.Len() == 0:
				if strings.ContainsRune(noStart, first) && len(lines) > 0 {
					lines[len(lines)-1] += u // 行首的标点挂到上一行末尾
					continue
				}
				cur.WriteString(u)
				curw = w
			case curw+w <= float64(width):
				cur.WriteString(u)
				curw += w
			case strings.ContainsRune(noStart, first):
				cur.WriteString(u) // 标点悬挂，允许轻微溢出
				curw += w
			default:
				// 行尾不能是开括号：挪到下一行开头
				tail := ""
				cs := []rune(cur.String())
				for len(cs) > 1 && strings.ContainsRune(noEnd, cs[len(cs)-1]) {
					tail = string(cs[len(cs)-1]) + tail
					cs = cs[:len(cs)-1]
				}
				lines = append(lines, rstripSpace(string(cs)))
				cur.Reset()
				cur.WriteString(tail)
				cur.WriteString(u)
				curw = measure(cur.String())
			}
		}
		lines = append(lines, rstripSpace(cur.String()))
	}
	if maxLines > 0 && len(lines) > maxLines {
		lines = lines[:maxLines]
		last := []rune(lines[len(lines)-1])
		for len(last) > 0 && measure(string(last)+"…") > float64(width) {
			last = last[:len(last)-1]
		}
		lines[len(lines)-1] = string(last) + "…"
		var kept []string
		for _, ln := range lines {
			if ln != "" {
				kept = append(kept, ln)
			}
		}
		if len(kept) == 0 {
			kept = []string{"…"}
		}
		return kept, true
	}
	return lines, false
}

func utf8First(s string) (rune, int) {
	for i, r := range s {
		return r, i
	}
	return 0, 0
}
