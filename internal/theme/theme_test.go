package theme

import (
	"fmt"
	"testing"

	"huaci/internal/win32"
)

// 每一对会一起出现的"文字 + 底色"都要过 WCAG AA：小字 4.5:1。
// 带透明度的底色（悬停、分隔线）先叠到它实际压着的那个面上再算。
func TestContrast(t *testing.T) {
	for _, p := range []*Palette{&light, &dark} {
		name := map[bool]string{false: "浅色", true: "深色"}[p.IsDark]
		on := func(base win32.Color, overs ...win32.Color) win32.Color {
			for _, o := range overs {
				base = Blend(base, o)
			}
			return base
		}
		pairs := []struct {
			what string
			fg   win32.Color
			bg   win32.Color
		}{
			{"正文 / 卡片", p.Text, p.Card},
			{"正文 / 窗口", p.Text, p.Window},
			{"正文 / 浮窗", p.Text, p.Raised},
			{"正文 / 输入框", p.Text, p.Field},
			{"正文 / 选中的分段", p.Text, p.SelFill},
			{"次要 / 卡片", p.Text2, p.Card},
			{"次要 / 窗口", p.Text2, p.Window},
			{"次要 / 浮窗（原文）", p.Text2, p.Raised},
			{"次要 / 分段轨道", p.Text2, p.Sunken},
			{"次要 / 悬停行", p.Text2, Blend(p.Card, p.Hover)},
			{"三级 / 卡片", p.Text3, p.Card},
			{"三级 / 窗口", p.Text3, p.Window},
			{"三级 / 浮窗（页脚）", p.Text3, p.Raised},
			{"三级 / 输入框（占位符）", p.Text3, p.Field},
			{"三级 / 悬停行", p.Text3, Blend(p.Card, p.Hover)},
			{"强调文字 / 卡片", p.AccentInk, p.Card},
			{"强调文字 / 浮窗", p.AccentInk, p.Raised},
			{"强调文字 / 激活底", p.AccentInk, on(p.Raised, p.Selected)},
			{"按钮文字 / 强调填充", p.OnAccent, p.Accent},
			{"按钮文字 / 强调填充悬停", p.OnAccent, p.AccentHover},
			{"出错 / 浮窗", p.Danger, p.Raised},
			{"退出 / 窗口", p.Danger, p.Window},
			{"退出 / 窗口悬停", p.Danger, on(p.Window, p.Hover)},
			{"复制成功 / 激活底", p.Success, on(p.Raised, p.Selected)},
			{"正文 / 浮窗悬停格", p.Text, on(p.Raised, p.Hover)},
			{"正文 / 浮窗按下格", p.Text, on(p.Raised, p.Pressed)},
		}
		for _, c := range pairs {
			if r := Contrast(c.fg, c.bg); r < 4.5 {
				t.Errorf("%s：%s 的对比度只有 %.2f:1（%06X on %06X），要 4.5:1", name, c.what, r, c.fg&0xFFFFFF, c.bg&0xFFFFFF)
			}
		}
		// 控件的边界（输入框描边）对底色至少 3:1
		for _, c := range []struct {
			what   string
			stroke win32.Color
			bg     win32.Color
		}{
			{"输入框描边 / 卡片", p.Stroke, p.Card},
			{"输入框描边 / 输入框", p.Stroke, p.Field},
			{"强调填充 / 卡片", p.Accent, p.Card},
			{"强调填充 / 窗口", p.Accent, p.Window},
		} {
			if r := Contrast(c.stroke, c.bg); r < 3 {
				t.Errorf("%s：%s 的对比度只有 %.2f:1，边界要 3:1", name, c.what, r)
			}
		}
		// 三级文字不能用在最挤的地方
		if r := Contrast(p.Text3, p.Sunken); r >= 4.5 {
			t.Logf("%s：三级文字在分段轨道上 %.2f:1", name, r)
		}
	}
}

// 两套外观各自说得通：卡片比窗口高一层，正文和底色明暗相反，凹下去的面和卡片拉得开。
func TestPaletteLayering(t *testing.T) {
	for _, p := range []*Palette{&light, &dark} {
		name := map[bool]string{false: "浅色", true: "深色"}[p.IsDark]
		lum := func(c win32.Color) float64 { return Luminance(c) }
		if lum(p.Card) <= lum(p.Window) {
			t.Errorf("%s：卡片应该比窗口亮一层：%06X / %06X", name, p.Card, p.Window)
		}
		if p.IsDark && lum(p.Text) < lum(p.Card) || !p.IsDark && lum(p.Text) > lum(p.Card) {
			t.Errorf("%s：正文和底色没有明暗对比：%06X on %06X", name, p.Text, p.Card)
		}
		if r := Contrast(p.Sunken, p.Card); r < 1.15 {
			t.Errorf("%s：分段轨道和卡片只差 %.2f:1，看不出是个凹槽", name, r)
		}
		if r := Contrast(p.Selected, p.Sunken); r < 1.2 {
			t.Errorf("%s：选中的分段和轨道只差 %.2f:1，看不出哪格选中了", name, r)
		}
		if p.ShadowAlpha < 30 || p.ShadowAlpha > 200 {
			t.Errorf("%s：投影不透明度 %d 不在合理范围", name, p.ShadowAlpha)
		}
	}
}

// Blend：半透明的黑叠到白上，结果是按比例的灰。
func TestBlend(t *testing.T) {
	if got := Blend(win32.RGB(255, 255, 255), win32.RGBA(0, 0, 0, 51)); got != win32.RGB(204, 204, 204) {
		t.Errorf("Blend = %06X，要 CCCCCC", got&0xFFFFFF)
	}
	if got := Blend(win32.RGB(10, 20, 30), win32.RGBA(200, 100, 50, 255)); got != win32.RGB(200, 100, 50) {
		t.Errorf("不透明的叠加应该直接覆盖：%06X", got&0xFFFFFF)
	}
}

func ExampleContrast() {
	fmt.Printf("%.2f\n", Contrast(win32.MustHex("#000000"), win32.MustHex("#FFFFFF")))
	// Output: 21.00
}
