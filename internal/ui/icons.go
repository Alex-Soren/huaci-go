package ui

import (
	"image"
	"sync"

	"huaci/internal/win32"
)

// 图标全部取系统自带的图标字体：Win11 的 Segoe Fluent Icons、Win10 的 Segoe MDL2 Assets。
// 它和界面字体是一套设计，16px 下的粗细正好和旁边的字相配；字形画成蒙版再按需要着色。
// 用到的码位两种字体里都有。

var (
	iconFontOnce sync.Once
	iconFamily   string
	glyphCache   sync.Map // iconKey → *win32.Bitmap
)

type iconKey struct {
	name  string
	color win32.Color
	px    int
}

func iconFontFamily() string {
	iconFontOnce.Do(func() {
		iconFamily = "Segoe MDL2 Assets"
		if win32.FamilyInstalled("Segoe Fluent Icons") {
			iconFamily = "Segoe Fluent Icons"
		}
	})
	return iconFamily
}

// 常用的图标码位。
const (
	GlyphClose    rune = 0xE711 // ✕
	GlyphCheck    rune = 0xE73E // ✓
	GlyphSettings rune = 0xE713 // 齿轮
	GlyphPin      rune = 0xE718 // 图钉：没固定
	GlyphPinned   rune = 0xE840 // 图钉：已固定（实心的）
	GlyphCopy     rune = 0xE8C8 // 复制
	GlyphSwap     rune = 0xE8AB // ⇄ 换向
	GlyphVolume   rune = 0xE767 // 喇叭
	GlyphMute     rune = 0xE74F // 喇叭加叉：正在读，再点一下停
)

// GlyphIcon 取一个字体图标：glyph 是图标字体里的码位，边长 px 像素。画不出来时返回 nil。
func GlyphIcon(glyph rune, col win32.Color, px int) *win32.Bitmap {
	if px < 1 {
		px = 1
	}
	key := iconKey{string(glyph), col, px}
	if v, ok := glyphCache.Load(key); ok {
		return v.(*win32.Bitmap)
	}
	f := win32.GetMaskFont(iconFontFamily(), px, false)
	// 字形在自己的行框里是居中的；行框比图标高，所以往上挪一点让它落在正中
	mask := win32.TextMask(string(glyph), f, px, px, 0, -(f.LineH()-px)/2)
	if mask == nil {
		return nil
	}
	pixels := make([]uint32, px*px)
	r, g, b := uint32(col>>16&0xFF), uint32(col>>8&0xFF), uint32(col&0xFF)
	for i, a := range mask {
		aa := uint32(a)
		// 预乘的 0xAARRGGBB（在内存里依次是 B、G、R、A）；红蓝写反的话强调色会变成橙色
		pixels[i] = aa<<24 | (r*aa/255)<<16 | (g*aa/255)<<8 | (b * aa / 255)
	}
	bm := win32.NewBitmapFromPixels(pixels, px, px)
	if bm != nil {
		glyphCache.Store(key, bm)
	}
	return bm
}

// GlyphImage 同 GlyphIcon，但返回通用图像（测试和导出预览用）。
func GlyphImage(glyph rune, col win32.Color, px int) (image.Image, bool) {
	bm := GlyphIcon(glyph, col, px)
	if bm == nil {
		return nil, false
	}
	return bm.ToImage(), true
}
