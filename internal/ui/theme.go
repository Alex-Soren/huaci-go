package ui

// Package ui 界面层：划词气泡、翻译面板、提示条、设置窗口（对应 ui.py 和 bubble.py）。
//
// 几个关键决定：
//   - 气泡/面板带 WS_EX_NOACTIVATE：点击不抢焦点，源程序的选区才不会丢。
//   - 译文自己按像素宽度折行再画：系统控件的自动折行会把一整段中文当成"一个单词"，
//     而且报的行数不准，面板高度会算错。
//   - 颜色、字号、间距、圆角都取自 internal/theme，跟随系统的深浅色。
//   - 面板和提示条是逐像素透明的分层窗口，带投影（见 float.go）。

import (
	"math"
	"unicode"

	"huaci/internal/theme"
	"huaci/internal/win32"
)

// Scale 逻辑像素 → 物理像素的换算。
type Scale struct{ S float64 }

// NewScale 按系统的显示缩放建换算器。系统的「文本大小」也一起算进去：
// 字放大了，间距、圆角、投影跟着一起放大，排版才不会挤坏（相当于整个界面换了一个缩放比例）。
func NewScale() Scale {
	s := win32.DPIScale() * win32.TextScale()
	if s < 1 {
		s = 1
	}
	return Scale{S: s}
}

// Px 逻辑像素换算成物理像素。四舍五入的规则和 Python 的 round 一致（恰好一半时取偶数），
// 这样 100% 缩放下的字号等尺寸和 Python 版完全相同。
func (sc Scale) Px(v float64) int { return pyRound(v * sc.S) }

func pyRound(v float64) int {
	f := math.Floor(v)
	switch d := v - f; {
	case d < 0.5:
		return int(f)
	case d > 0.5:
		return int(f + 1)
	}
	if int(f)%2 == 0 {
		return int(f)
	}
	return int(f + 1)
}

// Font 取界面字体：字号按缩放换算。
func (sc Scale) Font(px float64, bold bool) *win32.Font {
	return win32.GetFont(sc.Px(px), bold)
}

// FontMeasure 把字体的量宽函数适配成折行用的 Measure。
func FontMeasure(f *win32.Font) Measure {
	return func(s string) float64 { return float64(f.Width(s)) }
}

// PointIn 点是否落在矩形里。nil 表示没有矩形。
func PointIn(rect *[4]int, x, y int) bool {
	if rect == nil {
		return false
	}
	return (*rect)[0] <= x && x <= (*rect)[2] && (*rect)[1] <= y && y <= (*rect)[3]
}

// Init 初始化界面层依赖的底层设施（GDI+）。要在创建任何窗口之前调用一次。
func Init() error {
	theme.Refresh() // 跟随系统的深浅色
	return win32.StartGDIPlus()
}

// ScriptKind 粗判一段文字的主要文字种类：latin（纯西文）/ ko / ja / 其它（中文或混排，返回空串）。
func ScriptKind(text string) string {
	var hangul, kana, cjk, other int
	for _, r := range text {
		switch {
		case isHangulRune(r):
			hangul, cjk = hangul+1, cjk+1
		case r >= 0x3040 && r <= 0x30FF:
			kana, cjk = kana+1, cjk+1
		case r >= 0x3400 && r <= 0x9FFF: // 汉字（含扩展 A）
			cjk++
		case unicode.IsLetter(r):
			other++
		}
	}
	letters := cjk + other
	if letters == 0 || cjk == 0 {
		if other > 0 {
			return "latin"
		}
		return ""
	}
	if float64(hangul)/float64(letters) > 0.15 {
		return "ko"
	}
	if kana >= 2 && float64(kana)/float64(letters) > 0.04 {
		return "ja"
	}
	return ""
}

func isHangulRune(r rune) bool {
	return r >= 0xAC00 && r <= 0xD7AF || r >= 0x1100 && r <= 0x11FF || r >= 0x3130 && r <= 0x318F
}

// FontForText 按文字的种类选字族：纯西文用 Segoe UI（它的拉丁字母比中文字体里带的好看），
// 韩文用 Malgun Gothic，日文假名用 Yu Gothic UI，中文和混排用界面默认字族。
// 一个字族画不了所有文字，而一行里换字体会很乱，所以整块文字统一选一个。
func (sc Scale) FontForText(text string, px float64, bold bool) *win32.Font {
	family := win32.PickUIFamily()
	switch ScriptKind(text) {
	case "latin":
		if win32.FamilyInstalled("Segoe UI") {
			family = "Segoe UI"
		}
	case "ko":
		if win32.FamilyInstalled("Malgun Gothic") {
			family = "Malgun Gothic"
		}
	case "ja":
		if win32.FamilyInstalled("Yu Gothic UI") {
			family = "Yu Gothic UI"
		}
	}
	return win32.GetFamilyFont(family, sc.Px(px), bold, win32.QualityClearType)
}
