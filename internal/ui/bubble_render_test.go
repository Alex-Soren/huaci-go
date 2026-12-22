package ui

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"

	"testing"
)

// composite 把预乘 BGRA 贴到纯色背景上，用来做预览图。
func composite(pixels []uint32, w, h int, bg color.NRGBA) *image.NRGBA {
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i, p := range pixels {
		a := int(p >> 24)
		// 0xAARRGGBB 的预乘值；叠到不透明背景上 = 预乘源色 + 背景 × (1 - alpha)
		r, g, b := int(uint8(p>>16)), int(uint8(p>>8)), int(uint8(p))
		mix := func(premul, dst int) uint8 { return uint8(premul + dst*(255-a)/255) }
		out.Pix[i*4], out.Pix[i*4+1], out.Pix[i*4+2], out.Pix[i*4+3] =
			mix(r, int(bg.R)), mix(g, int(bg.G)), mix(b, int(bg.B)), 255
	}
	return out
}

func TestBubbleRenderShapes(t *testing.T) {
	for _, style := range BubbleStyles {
		b := RenderBubble(style, 1.0)
		if b.CH < 16 || b.CW < b.CH || b.Pad != bubblePadPx {
			t.Errorf("%s：尺寸不对 cw=%d ch=%d pad=%d", style, b.CW, b.CH, b.Pad)
		}
		if b.W != b.CW+2*b.Pad || b.H != b.CH+2*b.Pad || len(b.Pixels) != b.W*b.H {
			t.Errorf("%s：画布尺寸与像素数不对 %d×%d len=%d", style, b.W, b.H, len(b.Pixels))
		}
		// 中心不透明、四角全透明（说明是圆角 + 带留白）
		if a := b.Pixels[(b.Pad+b.CH/2)*b.W+(b.Pad+b.CW/2)] >> 24; a < 230 {
			t.Errorf("%s：芯片中心应不透明，alpha=%d", style, a)
		}
		if p := b.Pixels[0]; p>>24 != 0 {
			t.Errorf("%s：左上角应是透明，实际 %08x", style, p)
		}
		// 边缘应有半透明像素（抗锯齿/投影）
		translucent := 0
		for _, p := range b.Pixels {
			if a := p >> 24; a > 0 && a < 230 {
				translucent++
			}
		}
		if translucent < b.CW {
			t.Errorf("%s：半透明像素只有 %d 个，边缘可能是硬锯齿", style, translucent)
		}
	}
	// 圆点造型是正圆
	dot := RenderBubble("dot_light", 1.0)
	if dot.CW != dot.CH {
		t.Errorf("圆点造型宽高应相等：%d×%d", dot.CW, dot.CH)
	}
	// 1.5 倍缩放下各尺寸同比放大
	big := RenderBubble("pill_light", 1.5)
	small := RenderBubble("pill_light", 1.0)
	if r := float64(big.CH) / float64(small.CH); r < 1.45 || r > 1.55 {
		t.Errorf("缩放后高度应同比放大：%.2f", r)
	}
	// 缓存命中：同一个键返回同一份数据
	if &RenderBubble("pill_light", 1.0).Pixels[0] != &small.Pixels[0] {
		t.Error("应命中缓存")
	}
}

// TestBubbleDump 导出预览图，供人工检查外观。设置 HUACI_DUMP_DIR 才会写文件。
func TestBubbleDump(t *testing.T) {
	dir := os.Getenv("HUACI_DUMP_DIR")
	if dir == "" {
		t.Skip("设置 HUACI_DUMP_DIR 才导出")
	}
	var all []BubbleImage
	for _, style := range BubbleStyles {
		for _, sc := range []float64{4.0, 1.0} {
			all = append(all, RenderBubble(style, sc))
		}
	}
	const rowH = 420
	W := 40
	for _, b := range all {
		W += b.W + 24
	}
	light := image.NewNRGBA(image.Rect(0, 0, W, rowH))
	dark := image.NewNRGBA(image.Rect(0, 0, W, rowH))
	for i := 0; i < len(light.Pix); i += 4 {
		light.Pix[i], light.Pix[i+1], light.Pix[i+2], light.Pix[i+3] = 236, 238, 242, 255
		dark.Pix[i], dark.Pix[i+1], dark.Pix[i+2], dark.Pix[i+3] = 28, 30, 36, 255
	}
	x := 24
	for _, b := range all {
		l := composite(b.Pixels, b.W, b.H, color.NRGBA{236, 238, 242, 255})
		d := composite(b.Pixels, b.W, b.H, color.NRGBA{28, 30, 36, 255})
		for yy := 0; yy < b.H; yy++ {
			for xx := 0; xx < b.W; xx++ {
				light.Set(x+xx, (rowH-b.H)/2+yy, l.At(xx, yy))
				dark.Set(x+xx, (rowH-b.H)/2+yy, d.At(xx, yy))
			}
		}
		x += b.W + 24
	}
	f, err := os.Create(filepath.Join(dir, "bubble_preview.png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	out := image.NewNRGBA(image.Rect(0, 0, W, rowH*2))
	for y := 0; y < rowH*2; y++ {
		for xx := 0; xx < W; xx++ {
			if y < rowH {
				out.Set(xx, y, light.At(xx, y))
			} else {
				out.Set(xx, y, dark.At(xx, y-rowH))
			}
		}
	}
	if err := png.Encode(f, out); err != nil {
		t.Fatal(err)
	}
	t.Logf("wrote %s", f.Name())
}
