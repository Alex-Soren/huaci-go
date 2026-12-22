package ui

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"huaci/internal/config"
	"huaci/internal/theme"
	"huaci/internal/translate"
	"huaci/internal/win32"
)

// TestUIDump 导出整套界面的预览图，改外观时前后对比用：翻译面板的几种状态和提示条（连投影一起，
// 浮在一块模拟的桌面上）、设置页、图标。浅色、深色各一套，100% 和 150% 各一套。
// 设置 HUACI_DUMP_DIR 才写。全程离屏，不建窗口、不抢焦点。
func TestUIDump(t *testing.T) {
	dir := os.Getenv("HUACI_DUMP_DIR")
	if dir == "" {
		t.Skip("设置 HUACI_DUMP_DIR 才导出")
	}
	t.Logf("系统缩放 %.2f；系统外观 %v；界面字族 %q；图标字体 %q；气泡字族 %q",
		win32.DPIScale(), theme.System(), win32.PickUIFamily(), iconFontFamily(), pickBubbleFamily())
	cfg := config.Defaults()
	cfg.LLM.APIKey = "sk-0123456789abcdef0123456789abcdef"

	// 模拟的桌面：左边一页白纸、右边一块深色，投影在浅底和深底上都要看得出来
	desktop := func(w, h int) *image.NRGBA {
		img := image.NewNRGBA(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				switch {
				case x%w < w/2:
					img.SetNRGBA(x, y, color.NRGBA{0xEA, 0xEE, 0xF3, 255})
				default:
					img.SetNRGBA(x, y, color.NRGBA{0x2C, 0x34, 0x40, 255})
				}
			}
		}
		return img
	}

	for _, ap := range []theme.Appearance{theme.Light, theme.Dark} {
		theme.Set(ap)
		name := map[theme.Appearance]string{theme.Light: "light", theme.Dark: "dark"}[ap]
		for _, sc := range []float64{1, 1.5} {
			s := Scale{S: sc}
			ov := NewOverlay(cfg.BubbleStyle, cfg.PanelWidth)
			ov.Scale = s
			p := newPanel(ov)
			p.motion = true

			save := func(state string, prep func()) {
				p.pinned, p.copyDone, p.speaking, p.hover = false, false, 0, -1
				p.pinTint, p.copyTint, p.speakTint, p.hoverSwap, p.swapGlow = 0, 0, 0, false, 0
				p.hoverOrig, p.hoverTrans, p.origTint, p.origGlow, p.transGlow = false, false, 0, 0, 0
				p.glow = [cellCount]float32{}
				prep()
				h := p.layout()
				c := win32.NewCanvas(p.width, h)
				if c == nil {
					t.Fatal(errNoCanvas)
				}
				p.paint(c)
				px := c.Pixels()
				if p.state == stateLoading {
					p.shimmerT = time.Now().Add(-600 * time.Millisecond) // 让高光扫到中间
					p.shimmer(px, p.width, h)
				}
				body, shade, W, H := p.fl.layer(c, px)
				c.Free()
				m := p.fl.margin
				img := desktop(p.width+4*m, h+4*m)
				over(img, m, m, shade, W, H)
				over(img, 2*m, 2*m, body, p.width, h)
				// 鼠标停着的那个按钮下面有提示
				if text := p.tipTextFor(); text != "" {
					a := p.tipAnchorFor()
					tip := newTooltip(s)
					tip.place(text, [4]int{a[0] + 2*m, a[1] + 2*m, a[2] + 2*m, a[3] + 2*m}, p.tipAbove())
					tc := win32.NewCanvas(tip.w, tip.h)
					tip.paint(tc)
					tb, ts, TW, TH := tip.fl.layer(tc, tc.Pixels())
					tc.Free()
					over(img, tip.x-m, tip.y-m, ts, TW, TH)
					over(img, tip.x+tip.fl.margin, tip.y+tip.fl.margin, tb, tip.w, tip.h)
				}
				path := filepath.Join(dir, fmt.Sprintf("panel_%s_%s_%v.png", state, name, sc))
				writePNG(t, path, img)
				t.Logf("%s/%v 倍 %s：%d×%d", name, sc, state, p.width, h)
			}

			save("loading", func() { p.prepareLoading(400, 300, "", "zh-CN") })

			short := PanelResult{Src: "en", Target: "zh-CN", Label: "Google", CanSwap: true, SpeakLang: "zh-CN", OrigLang: "en",
				Usage: &translate.Usage{Total: 1234}, Elapsed: 0.42}
			save("short", func() {
				short.Text = "敏捷的棕色狐狸跳过了懒狗。"
				p.prepareResult(400, 300, short, "The quick brown fox jumps over the lazy dog.")
			})

			long := short
			long.Text = "设计不只是看上去的样子和感觉。设计是它运作的方式。\n" +
				"这句话出自史蒂夫·乔布斯，意思是：一个产品好不好，不能只看外观，" +
				"更要看它用起来顺不顺手、能不能真的解决问题。很多看起来漂亮的东西，" +
				"如果用起来别扭，那就算不上好的设计。"
			save("long", func() {
				p.prepareResult(400, 300, long, "Design is not just what it looks like and feels like. Design is how it works.")
				p.pinned = true
				p.pinTint = 1
				p.hover, p.glow[cellCopy], p.copyDone, p.copyTint = cellCopy, 1, true, 1
				p.hoverSwap, p.swapGlow = true, 1
				// 正在读原文：原文旁边的喇叭变成"静音"
				p.speaking, p.origTint, p.hoverOrig, p.origGlow = 2, 1, true, 1
			})

			// 正在读译文：译文旁边那个喇叭变成"静音"，鼠标停在上面出提示
			save("speaking", func() {
				short.Text = "The debug mode will show extra information on the panel."
				short.Src, short.Target, short.SpeakLang, short.OrigLang = "zh-CN", "en", "en", "zh-CN"
				p.prepareResult(400, 300, short, "而调试模式会把额外的信息显示在面板上。")
				p.speaking, p.speakTint, p.hoverTrans, p.transGlow = 1, 1, true, 1
			})

			save("error", func() { p.prepareError(400, 300, "连不上翻译服务，请检查网络或代理设置。") })

			// 提示条
			toast := newToast(s)
			toast.text, toast.color = "已复制到剪贴板", theme.Current().Text
			toast.measure()
			c := win32.NewCanvas(toast.w, toast.h)
			toast.paint(c)
			body, shade, W, H := toast.fl.layer(c, c.Pixels())
			c.Free()
			m := toast.fl.margin
			img := desktop(toast.w+4*m, toast.h+4*m)
			over(img, m, m, shade, W, H)
			over(img, 2*m, 2*m, body, toast.w, toast.h)
			writePNG(t, filepath.Join(dir, fmt.Sprintf("toast_%s_%v.png", name, sc)), img)

			// 设置页：平常的样子、键盘焦点落在分段选择器上、焦点落在输入框里
			get := func() config.Config { return cfg }
			st := NewSettings(s, get, nil, nil)
			st.flip("tray")
			dump := func(kind string) {
				path := filepath.Join(dir, fmt.Sprintf("settings_%s_%s_%v.png", kind, name, sc))
				writePNG(t, path, mustPNG(t, path, st.DumpPNG(path)))
			}
			dump("plain")
			if sc == 1.5 {
				for i, sp := range st.stops {
					if it := st.stopItem(sp); it != nil && it.kind == itSeg && it.group == "provider" {
						st.focusStop, st.kbFocus = i, true
					}
				}
				dump("focus")
				st.focusStop = -1
				st.edits["vision_key"], st.focusEdit = win32.HWND(1), win32.HWND(1)
				dump("focusedit")
				st.focusEdit, st.edits["vision_key"] = 0, 0
			}

			// 图标：三种状态各一行
			if sc == 1 {
				T := theme.Current()
				glyphs := []rune{GlyphVolume, GlyphMute, GlyphPin, GlyphPinned, GlyphCopy, GlyphCheck, GlyphSettings, GlyphClose, GlyphSwap}
				cols := []win32.Color{T.Text2, T.Text, T.AccentInk, T.Success, T.Danger}
				sheet := image.NewNRGBA(image.Rect(0, 0, len(glyphs)*40+24, len(cols)*40+24))
				for i := 0; i < len(sheet.Pix); i += 4 {
					sheet.Pix[i], sheet.Pix[i+1], sheet.Pix[i+2], sheet.Pix[i+3] = byte(T.Raised>>16), byte(T.Raised>>8), byte(T.Raised), 255
				}
				for r, col := range cols {
					for g, glyph := range glyphs {
						bm := GlyphIcon(glyph, col, 20)
						if bm == nil {
							t.Fatalf("%U 画不出来", glyph)
						}
						over(sheet, 24+g*40, 24+r*40, bm.Pixels(), 20, 20)
					}
				}
				writePNG(t, filepath.Join(dir, fmt.Sprintf("icons_%s.png", name)), sheet)
			}
		}
	}
	theme.Set(theme.System())
}

// over 把一块预乘 BGRA 贴到图上（source-over）。
func over(img *image.NRGBA, ox, oy int, pixels []uint32, w, h int) {
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			p := pixels[y*w+x]
			a := int(p >> 24)
			if a == 0 {
				continue
			}
			i := img.PixOffset(ox+x, oy+y)
			if a == 255 {
				img.Pix[i], img.Pix[i+1], img.Pix[i+2] = byte(p>>16), byte(p>>8), byte(p)
				continue
			}
			for c, sh := 0, uint(16); c < 3; c, sh = c+1, sh-8 {
				img.Pix[i+c] = byte(int(uint8(p>>sh)) + int(img.Pix[i+c])*(255-a)/255)
			}
		}
	}
}

func writePNG(t *testing.T, path string, img image.Image) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Error(err)
		return
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Error(err)
		return
	}
	t.Logf("wrote %s", path)
}

// mustPNG 读回 DumpPNG 存下的图。
func mustPNG(t *testing.T, path string, err error) image.Image {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	return img
}
