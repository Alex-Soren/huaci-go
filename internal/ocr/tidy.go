package ocr

import (
	"image"
	"regexp"
	"strings"

	"github.com/disintegration/gift"
)

var cjkPunct = "，。、；：！？）】」』》"

func isCJK(r rune) bool {
	switch {
	case r >= 0x3400 && r <= 0x4dbf, r >= 0x4e00 && r <= 0x9fff,
		r >= 0x3040 && r <= 0x30ff, r >= 0xac00 && r <= 0xd7af:
		return true
	}
	return false
}

// Tidy Windows OCR 会把中文按字拆开并加空格（"这 里 真 正"），这里合回去
// （对应 Python 版 ocr.tidy）。
//
// 规则：
//  1. 汉字/假名/谚文 与 汉字或中文闭合标点 之间的空格、制表符去掉；
//  2. 中文开括号 与 汉字 之间的空格去掉；
//  3. 每行去首尾空白，行内多个空格压成一个（英文仍然要保留词间空格），空行丢掉。
func Tidy(text string) string {
	if text == "" {
		return ""
	}
	runes := []rune(text)
	var b strings.Builder
	for i := 0; i < len(runes); {
		r := runes[i]
		if r != ' ' && r != '\t' {
			b.WriteRune(r)
			i++
			continue
		}
		// 一串空白：看它前后紧挨的字符决定去留
		j := i
		for j < len(runes) && (runes[j] == ' ' || runes[j] == '\t') {
			j++
		}
		var prev, next rune
		if i > 0 {
			prev = runes[i-1]
		}
		if j < len(runes) {
			next = runes[j]
		}
		drop := (isCJK(prev) && (isCJK(next) || strings.ContainsRune(cjkPunct, next))) ||
			(strings.ContainsRune("，。、；：！？（【「『《", prev) && isCJK(next))
		if !drop {
			b.WriteString(string(runes[i:j]))
		}
		i = j
	}
	var lines []string
	for _, ln := range strings.Split(b.String(), "\n") {
		ln = strings.TrimSpace(ln)
		ln = reSpaces.ReplaceAllString(ln, " ")
		if ln != "" {
			lines = append(lines, ln)
		}
	}
	return strings.Join(lines, "\n")
}

var reSpaces = regexp.MustCompile(`[ \t]{2,}`)

// Upscale 用兰索斯插值把图放大 n 倍（同 Python 版的 LANCZOS）。
func Upscale(img *image.RGBA, n int) *image.RGBA {
	if n <= 1 {
		return img
	}
	b := img.Bounds()
	out := image.NewRGBA(image.Rect(0, 0, b.Dx()*n, b.Dy()*n))
	gift.New(gift.Resize(b.Dx()*n, b.Dy()*n, gift.LanczosResampling)).Draw(out, img)
	return out
}
