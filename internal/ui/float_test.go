package ui

import (
	"testing"

	"huaci/internal/theme"
	"huaci/internal/win32"
)

// 浮窗的投影：主体外面一圈有影子，最浓的地方正好是调色板里定的那个浓度，离得越远越淡；
// 主体的四个角是透明的。这一条盯着的是"投影窗口在屏幕上什么都没有"那种错（系数忘了设、缓冲全是 0）。
func TestFloaterShadow(t *testing.T) {
	sc := Scale{S: 1}
	f := newFloater(&win32.Window{}, sc.Px(theme.RadiusPopover), sc.Px(theme.ShadowBlur), sc.Px(theme.ShadowOffsetY))
	const w, h = 200, 120
	c := win32.NewCanvas(w, h)
	if c == nil {
		t.Fatal(errNoCanvas)
	}
	defer c.Free()
	c.Clear(theme.Current().Raised)
	c.Text("投影", sc.Font(theme.SizeTranslation, false), theme.Current().Text, 20, 20)
	body, shade, W, H := f.layer(c, c.Pixels())
	m := f.margin
	if W != w+2*m || H != h+2*m || len(shade) != W*H || len(body) < w*h {
		t.Fatalf("尺寸不对：主体 %d，投影 %d×%d（留白 %d）", len(body), W, H, m)
	}

	// 主体：中间不透明，四个角全透明
	at := func(pix []uint32, pw, x, y int) uint32 { return pix[y*pw+x] }
	if a := at(body, w, w/2, h/2) >> 24; a != 255 {
		t.Errorf("主体中间应当不透明，实际 alpha=%d", a)
	}
	for _, p := range [][2]int{{0, 0}, {w - 1, 0}, {0, h - 1}, {w - 1, h - 1}} {
		if v := at(body, w, p[0], p[1]); v != 0 {
			t.Errorf("主体角上 (%d,%d) 应当全透明，实际 %08x", p[0], p[1], v)
		}
	}

	// 投影：底边正下方要比更远的地方浓，最浓处等于调色板里的浓度
	peak := 0
	for _, v := range shade {
		if int(v>>24) > peak {
			peak = int(v >> 24)
		}
	}
	if peak != theme.Current().ShadowAlpha {
		t.Errorf("投影最浓处 alpha=%d，应当是 %d：投影会看不见或者过重", peak, theme.Current().ShadowAlpha)
	}
	if theme.Current().ShadowAlpha == 0 {
		t.Fatal("调色板里的投影浓度是 0")
	}
	cx := m + w/2
	under := int(at(shade, W, cx, m+h+4) >> 24)
	far := int(at(shade, W, cx, m+h+m-2) >> 24)
	top := int(at(shade, W, cx, m-2) >> 24)
	if under <= far {
		t.Errorf("底边下方 4 像素 (%d) 应当比投影边缘 (%d) 浓", under, far)
	}
	if under < peak/3 {
		t.Errorf("底边下方 4 像素的投影只有 %d，太淡了（最浓 %d）", under, peak)
	}
	if under <= top {
		t.Errorf("投影是向下偏的：底边下方 (%d) 应当比顶边上方 (%d) 浓", under, top)
	}

	// 缩放系数：提示条用更淡的投影
	f.shadowScale = 0.5
	f.shadow = nil // 让它重算
	_, shade, _, _ = f.layer(c, c.Pixels())
	peak = 0
	for _, v := range shade {
		if int(v>>24) > peak {
			peak = int(v >> 24)
		}
	}
	if want := theme.Current().ShadowAlpha / 2; peak != want && peak != want+1 {
		t.Errorf("系数 0.5 时投影最浓处 alpha=%d，应当在 %d 附近", peak, want)
	}
}

// roundedCoverage：中心是 1，角外是 0，边上介于两者之间（抗锯齿）。
func TestRoundedCoverage(t *testing.T) {
	if roundedCoverage(10, 10, 40, 40, 8) != 1 || roundedCoverage(0, 0, 40, 40, 8) != 0 {
		t.Error("中心和角外的覆盖度不对")
	}
	if c := roundedCoverage(0, 20, 40, 40, 8); c != 1 {
		t.Errorf("左边中点应当在形状里，实际 %v", c)
	}
	mid := false
	for x := 0; x < 8; x++ {
		if c := roundedCoverage(x, x, 40, 40, 8); c > 0 && c < 1 {
			mid = true
		}
	}
	if !mid {
		t.Error("角上应当有半透明的过渡")
	}
}

// 阴影图按主体尺寸缓存：同一个尺寸不重算，换了尺寸才重算。
func TestShadowCache(t *testing.T) {
	f := newFloater(&win32.Window{}, 12, 8, 6)
	a := f.shadowFor(200, 100)
	b := f.shadowFor(200, 100)
	if &a[0] != &b[0] {
		t.Error("同一个尺寸应当复用上次算的投影")
	}
	c1 := f.shadowFor(200, 140)
	if &c1[0] == &a[0] || len(c1) == len(a) {
		t.Error("高度变了应当重算")
	}
}
