package ui

import (
	"image"
	"image/color"
	"math"
	"strconv"
	"sync"

	"github.com/disintegration/gift"

	"huaci/internal/win32"
)

// 划词气泡：真正的逐像素透明窗口（UpdateLayeredWindow）。
//
// 在 4 倍画布上绘制再降采样，所以边缘和字形都是平滑的。气泡不吃鼠标：窗口带 WS_EX_TRANSPARENT，
// "点了气泡"由全局鼠标钩子按坐标判定并吞掉那一下。

const (
	bubbleSS    = 4  // 超采样倍数
	bubblePadPx = 12 // 投影留白（逻辑像素）
)

type bubbleSpec struct {
	shape    string // pill | circle
	light    bool
	glyph    string
	fs       float64 // 字号（逻辑像素）
	h        float64 // 高度（逻辑像素）
	padX     float64
	tracking float64 // 字距
}

// 每种造型的参数（同 bubble.SPECS）
var bubbleSpecs = map[string]bubbleSpec{
	"pill_light": {shape: "pill", light: true, glyph: "翻译", fs: 13, h: 32, padX: 17, tracking: 0.9},
	"pill":       {shape: "pill", light: false, glyph: "翻译", fs: 13, h: 32, padX: 17, tracking: 0.9},
	"dot_light":  {shape: "circle", light: true, glyph: "文A", fs: 12, h: 28},
	"dot":        {shape: "circle", light: false, glyph: "文A", fs: 12, h: 28},
}

// BubbleStyles 全部造型名。
var BubbleStyles = []string{"pill_light", "pill", "dot_light", "dot"}

// 气泡字体候选（同 bubble._FONT_CANDIDATES），取第一个装了的
var bubbleFamilies = []string{"Noto Sans SC", "Source Han Sans CN", "DengXian", "Microsoft YaHei UI", "SimHei"}

var (
	bubbleFamilyOnce sync.Once
	bubbleFamily     string
)

func pickBubbleFamily() string {
	bubbleFamilyOnce.Do(func() {
		bubbleFamily = "Microsoft YaHei UI"
		for _, name := range bubbleFamilies {
			if win32.FamilyInstalled(name) {
				bubbleFamily = name
				return
			}
		}
	})
	return bubbleFamily
}

// bubbleFont 气泡字形用的字体：灰度抗锯齿，用来生成蒙版。
func bubbleFont(px float64) *win32.Font {
	return win32.GetMaskFont(pickBubbleFamily(), int(math.Round(px)), false)
}

// BubbleImage 渲染好的一颗气泡。Pixels 是预乘 BGRA（内存顺序 B、G、R、A）。
type BubbleImage struct {
	Pixels      []uint32
	W, H        int
	Pad, CW, CH int // 投影留白、芯片宽高（物理像素）
}

// inRound 点 (cx, cy) 是否落在 (0,0)-(w,h)、圆角半径 r 的圆角矩形里。
func inRound(cx, cy, w, h, r float64) bool {
	if cx < 0 || cy < 0 || cx > w || cy > h {
		return false
	}
	if (cx < r || cx > w-r) && (cy < r || cy > h-r) {
		qx, qy := r, r
		if cx > w-r {
			qx = w - r
		}
		if cy > h-r {
			qy = h - r
		}
		return (cx-qx)*(cx-qx)+(cy-qy)*(cy-qy) <= r*r
	}
	return true
}

// overPremul 把预乘的源色叠到预乘的目标像素上（source-over）。image.RGBA 存的就是预乘值。
func overPremul(px []byte, i int, r, g, b, a uint32) {
	if a == 255 {
		px[i], px[i+1], px[i+2], px[i+3] = uint8(r), uint8(g), uint8(b), 255
		return
	}
	if a == 0 {
		return
	}
	k := 255 - a
	px[i] = uint8(r + uint32(px[i])*k/255)
	px[i+1] = uint8(g + uint32(px[i+1])*k/255)
	px[i+2] = uint8(b + uint32(px[i+2])*k/255)
	px[i+3] = uint8(a + uint32(px[i+3])*k/255)
}

// overStraight 源色给的是直通色（0-255）和透明度，这里先预乘再叠。
func overStraight(px []byte, i int, r, g, b, a uint32) {
	overPremul(px, i, r*a/255, g*a/255, b*a/255, a)
}

// fillRound 填充圆角矩形，范围 [x0,y0]-[x1,y1]（含端点）。col 是直通色。
func fillRound(img *image.RGBA, x0, y0, x1, y1 int, r float64, col color.NRGBA) {
	if x1 < x0 || y1 < y0 {
		return
	}
	w, h := float64(x1-x0+1), float64(y1-y0+1)
	if r > w/2 {
		r = w / 2
	}
	if r > h/2 {
		r = h / 2
	}
	cr, cg, cb, ca := uint32(col.R), uint32(col.G), uint32(col.B), uint32(col.A)
	for y := y0; y <= y1; y++ {
		if y < 0 || y >= img.Bounds().Dy() {
			continue
		}
		for x := x0; x <= x1; x++ {
			if x < 0 || x >= img.Bounds().Dx() {
				continue
			}
			if inRound(float64(x-x0)+0.5, float64(y-y0)+0.5, w, h, r) {
				overStraight(img.Pix, img.PixOffset(x, y), cr, cg, cb, ca)
			}
		}
	}
}

// outlineRound 在圆角矩形的内侧描一圈边（宽 bw 像素）。col 是直通色。
func outlineRound(img *image.RGBA, x0, y0, x1, y1 int, r float64, bw int, col color.NRGBA) {
	w, h := float64(x1-x0+1), float64(y1-y0+1)
	cr, cg, cb, ca := uint32(col.R), uint32(col.G), uint32(col.B), uint32(col.A)
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			cx, cy := float64(x-x0)+0.5, float64(y-y0)+0.5
			if !inRound(cx, cy, w, h, r) {
				continue
			}
			iw, ih := w-2*float64(bw), h-2*float64(bw)
			if iw <= 0 || ih <= 0 || !inRound(cx-float64(bw), cy-float64(bw), iw, ih, r-float64(bw)) {
				overStraight(img.Pix, img.PixOffset(x, y), cr, cg, cb, ca)
			}
		}
	}
}

// stamp 把一行字以颜色 col 贴到 img 上，文字行框的左上角落在 (x, y)：同一个 y 就是同一条基线。
// 字形先由 GDI 画成 alpha 蒙版，再按颜色合成。
func stamp(img *image.RGBA, s string, f *win32.Font, col win32.Color, x, y int) {
	W, H := img.Bounds().Dx(), img.Bounds().Dy()
	mask := win32.TextMask(s, f, W, H, x, y)
	if mask == nil {
		return
	}
	r, g, b := uint32(col>>16&0xFF), uint32(col>>8&0xFF), uint32(col&0xFF)
	for i, a := range mask {
		if a != 0 {
			overStraight(img.Pix, i*4, r, g, b, uint32(a))
		}
	}
}

// inkBox 扫出蒙版里非零像素的外框：(left, top, w, h)。没有像素时 ok 为 false。
func inkBox(mask []uint8, w, h int) (l, t, bw, bh int, ok bool) {
	l, t = w, h
	r, b := -1, -1
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if mask[y*w+x] != 0 {
				if x < l {
					l = x
				}
				if x > r {
					r = x
				}
				if y < t {
					t = y
				}
				if y > b {
					b = y
				}
			}
		}
	}
	if r < 0 {
		return 0, 0, 0, 0, false
	}
	return l, t, r - l + 1, b - t + 1, true
}

// glyphInk 把 s 的行框左上角放在原点，返回字形墨迹的外框。
func glyphInk(s string, f *win32.Font, w, h int) (l, t, bw, bh int) {
	l, t, bw, bh, _ = inkBox(win32.TextMask(s, f, w, h, 0, 0), w, h)
	return l, t, bw, bh
}

var bubbleCache sync.Map // "style|scale" → BubbleImage

// RenderBubble 画一颗气泡，返回预乘 BGRA 像素和尺寸。结果带缓存。
func RenderBubble(style string, scale float64) BubbleImage {
	key := style + "|" + strconv.FormatFloat(scale, 'g', -1, 64)
	if v, ok := bubbleCache.Load(key); ok {
		return v.(BubbleImage)
	}
	img := renderBubble(style, scale)
	bubbleCache.Store(key, img)
	return img
}

func renderBubble(style string, scale float64) BubbleImage {
	spec, ok := bubbleSpecs[style]
	if !ok {
		spec = bubbleSpecs["pill_light"]
	}
	S := bubbleSS
	ch := max(16, int(math.Round(spec.h*scale)))
	font := bubbleFont(spec.fs * scale * float64(S))
	circle := spec.shape == "circle"

	cw := ch
	if !circle {
		tracking := spec.tracking * scale * float64(S)
		runes := []rune(spec.glyph)
		tw := 0
		for _, c := range runes {
			tw += font.Width(string(c))
		}
		tw += int(math.Round(tracking * float64(len(runes)-1)))
		cw = max(ch, int(math.Round(float64(tw)/float64(S)+2*spec.padX*scale)))
	}

	pad := int(math.Round(bubblePadPx * scale))
	W, H := (cw+2*pad)*S, (ch+2*pad)*S
	chS, cwS := float64(ch*S), float64(cw*S)
	r := chS / 2
	if !circle && spec.shape != "pill" {
		r = math.Floor(chS * 0.3)
	}
	bx0, by0 := pad*S, pad*S
	bx1, by1 := (pad+cw)*S-1, (pad+ch)*S-1

	// 投影：往下偏一点，再做高斯模糊
	shadowAlpha := 118
	if spec.light {
		shadowAlpha = 92
	}
	sh := image.NewRGBA(image.Rect(0, 0, W, H))
	fillRound(sh, bx0, by0+int(2.5*scale*float64(S)), bx1, by1+int(3.5*scale*float64(S)), r,
		color.NRGBA{0, 0, 0, uint8(shadowAlpha)})
	img := image.NewRGBA(image.Rect(0, 0, W, H))
	gift.New(gift.GaussianBlur(float32(max(1, int(5*scale*float64(S)))))).Draw(img, sh)

	// 主体：竖向微渐变（纯平涂会显得很"死"，一点点渐变就有材质感）
	var top, bot [3]float64
	bodyAlpha := uint32(232)
	if spec.light {
		top, bot, bodyAlpha = [3]float64{255, 255, 255}, [3]float64{244, 244, 247}, 246
	} else {
		top, bot = [3]float64{38, 38, 41}, [3]float64{18, 18, 20}
	}
	for y := 0; y < ch*S; y++ {
		t := float64(y) / math.Max(1, chS-1)
		cr := uint32(math.Round(top[0] + (bot[0]-top[0])*t))
		cg := uint32(math.Round(top[1] + (bot[1]-top[1])*t))
		cb := uint32(math.Round(top[2] + (bot[2]-top[2])*t))
		for x := 0; x < cw*S; x++ {
			if inRound(float64(x)+0.5, float64(y)+0.5, cwS, chS, r) {
				overStraight(img.Pix, img.PixOffset(bx0+x, by0+y), cr, cg, cb, bodyAlpha)
			}
		}
	}

	// 细高光边
	bw := max(1, int(scale*float64(S)*0.7))
	if spec.light {
		outlineRound(img, bx0, by0, bx1, by1, r, bw, color.NRGBA{0, 0, 0, 36})
	} else {
		outlineRound(img, bx0, by0, bx1, by1, r, bw, color.NRGBA{255, 255, 255, 30})
	}

	// 字形
	var fg, fg2 win32.Color
	if spec.light {
		fg, fg2 = win32.RGBA(28, 28, 30, 244), win32.RGBA(86, 86, 92, 236)
	} else {
		fg, fg2 = win32.RGBA(255, 255, 255, 246), win32.RGBA(192, 192, 198, 234)
	}
	if spec.glyph == "文A" {
		// 大小两个字按墨迹底边对齐
		f2 := bubbleFont(spec.fs * 0.7 * scale * float64(S))
		l1, t1, w1, h1 := glyphInk("文", font, W, H)
		l2, t2, w2, h2 := glyphInk("A", f2, W, H)
		gap := int(1.5 * scale * float64(S))
		total := w1 + gap + w2
		x0 := bx0 + (cw*S-total)/2
		base := by0 + ch*S/2 + int(float64(h1)*0.35) // 中文视觉重心偏上，墨迹底边略低于中心
		stamp(img, "文", font, fg, x0-l1, base-h1-t1)
		stamp(img, "A", f2, fg2, x0+w1+gap-l2, base-h2-t2)
	} else {
		runes := []rune(spec.glyph)
		tracking := spec.tracking * scale * float64(S)
		_, t, _, gh := glyphInk(spec.glyph, font, W, H)
		total := 0
		for _, c := range runes {
			total += font.Width(string(c))
		}
		total += int(math.Round(tracking * float64(len(runes)-1)))
		cur := float64(bx0) + (cwS-float64(total))/2
		// 中文视觉重心偏上，往上收一点才是"正"的
		y := by0 + int((chS-float64(gh))/2) - t - int(0.9*scale*float64(S))
		for _, c := range runes {
			stamp(img, string(c), font, fg, int(math.Round(cur)), y)
			cur += float64(font.Width(string(c))) + tracking
		}
	}

	// 降采样
	out := image.NewRGBA(image.Rect(0, 0, cw+2*pad, ch+2*pad))
	gift.New(gift.Resize(cw+2*pad, ch+2*pad, gift.LanczosResampling)).Draw(out, img)
	w := out.Bounds().Dx()
	pixels := make([]uint32, w*out.Bounds().Dy())
	for i := range pixels {
		p := out.Pix[i*4 : i*4+4]
		// 预乘的 0xAARRGGBB（在内存里依次是 B、G、R、A）
		pixels[i] = uint32(p[3])<<24 | uint32(p[0])<<16 | uint32(p[1])<<8 | uint32(p[2])
	}
	return BubbleImage{Pixels: pixels, W: w, H: out.Bounds().Dy(), Pad: pad, CW: cw, CH: ch}
}
