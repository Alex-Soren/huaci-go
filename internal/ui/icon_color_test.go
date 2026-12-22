package ui

import (
	"image"
	"image/color"
	"testing"

	"huaci/internal/theme"
	"huaci/internal/win32"
)

// opaquePixel 找图里最不透明的那个像素。
func opaquePixel(t *testing.T, img image.Image) color.NRGBA {
	t.Helper()
	var best color.NRGBA
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
			if c.A > best.A {
				best = c
			}
		}
	}
	if best.A < 200 {
		t.Fatalf("图里没有不透明的像素：%+v", best)
	}
	return best
}

// 图标要是给的那个颜色。像素打包时红蓝写反的话，蓝色会变成橙色（灰色看不出，所以拿强调色和红色测）。
// 每个用到的码位都要画得出东西：画不出来的话按钮上就是一个空格。
func TestGlyphIcons(t *testing.T) {
	for _, g := range []struct {
		glyph rune
		want  color.NRGBA
	}{{GlyphPin, color.NRGBA{0x0A, 0x84, 0xFF, 255}}, {GlyphMute, color.NRGBA{0xFF, 0x45, 0x3A, 255}}} {
		bm := GlyphIcon(g.glyph, win32.RGB(uint8(g.want.R), uint8(g.want.G), uint8(g.want.B)), 24)
		if bm == nil {
			t.Fatalf("字形 %U 画不出来", g.glyph)
		}
		got := opaquePixel(t, bm.ToImage())
		if abs(int(got.R)-int(g.want.R)) > 2 || abs(int(got.G)-int(g.want.G)) > 2 || abs(int(got.B)-int(g.want.B)) > 2 {
			t.Errorf("GlyphIcon(%U) 画出来是 #%02X%02X%02X，应为 #%02X%02X%02X", g.glyph, got.R, got.G, got.B, g.want.R, g.want.G, g.want.B)
		}
	}
	for _, glyph := range []rune{GlyphClose, GlyphCheck, GlyphSettings, GlyphPin, GlyphPinned, GlyphCopy, GlyphSwap, GlyphVolume, GlyphMute} {
		for _, px := range []int{16, 24, 32} {
			img, ok := GlyphImage(glyph, theme.Current().Text, px)
			if !ok {
				t.Fatalf("%U 在 %dpx 下画不出来（字体 %s）", glyph, px, iconFontFamily())
			}
			b := img.Bounds()
			if b.Empty() || b.Dx() != px || b.Dy() != px {
				t.Errorf("%U：尺寸 %dx%d，要 %d×%d", glyph, b.Dx(), b.Dy(), px, px)
			}
			if got := opaquePixel(t, img); got.A < 180 { // 细笔画在小字号下没有哪个像素是完全盖住的
				t.Errorf("%U：最不透明的像素 alpha 只有 %d，像是画空了", glyph, got.A)
			}
		}
	}
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
