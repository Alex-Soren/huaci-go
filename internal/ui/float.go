package ui

import (
	"math"

	"huaci/internal/theme"
	"huaci/internal/win32"
)

// 带投影的浮窗（翻译面板、提示条）由两个窗口叠成：
//   - 主体：逐像素透明的分层窗口（UpdateLayeredWindow），圆角是抗锯齿的。四个角上透明度为 0 的像素
//     不接鼠标，和"裁掉四角"的效果一样。
//   - 投影：垫在主体下面的另一块分层窗口，带 WS_EX_TRANSPARENT，永远不接鼠标。
//
// 投影不能和主体画在同一个窗口里：分层窗口里只要透明度不为 0 就接鼠标，
// 那样面板四周一圈看不见的投影会吞掉下面程序的点击。
//
// 窗口的尺寸、位置都在 UpdateLayeredWindow 时一并设定；拖动时两个窗口一起挪。

// floater 一对"投影 + 主体"窗口。
type floater struct {
	Body  *win32.Window // 鼠标、定时器都挂在它上面；由使用方建好、挂好事件后交进来
	Shade *win32.Window // 投影

	radius int // 主体的圆角
	blur   int // 投影的模糊半径
	offset int // 投影向下偏移
	margin int // 投影伸到主体外面的距离（四周留白）

	shadowScale        float32  // 投影浓淡的系数（1 是面板的）
	noShade            bool     // 不要投影：只建主体一个窗口（悬停提示这种小东西用）
	bufBody, bufShade  []uint32 // 上屏用的预乘像素，按尺寸复用
	shadow             []uint8  // 投影的透明度图，主体的尺寸变了才重算
	shadowW, shadowH   int      // 投影图的尺寸
	shadowBW, shadowBH int      // shadow 是按哪个主体尺寸算的
}

// newFloater 建一对浮窗窗口（还没创建）。radius 是主体的圆角，blur / offset 是投影的模糊半径和向下偏移。
func newFloater(body *win32.Window, radius, blur, offset int) *floater {
	return &floater{Body: body, Shade: &win32.Window{}, radius: radius, blur: blur, offset: offset,
		margin: 3*blur + offset + 4, shadowScale: 1}
}

// create 建窗口。先建投影再建主体，后建的在上层。
func (f *floater) create(x, y, w, h int) bool {
	m := f.margin
	ex := uint32(win32.WS_EX_NOACTIVATE | win32.WS_EX_TOOLWINDOW | win32.WS_EX_TOPMOST | win32.WS_EX_LAYERED)
	if !f.noShade {
		if err := win32.CreateShadowWindow(ex|win32.WS_EX_TRANSPARENT, win32.WS_POPUP, x-m, y-m, w+2*m, h+2*m, f.Shade); err != nil {
			return false
		}
	}
	if err := win32.CreateWindow(ex, win32.WS_POPUP, x, y, w, h, 0, f.Body); err != nil {
		f.Shade.Destroy()
		return false
	}
	if !f.noShade {
		f.Shade.Show()
	}
	f.Body.Show()
	return true
}

// live 主体窗口建出来了没有。
func (f *floater) live() bool { return f.Body.Handle() != 0 }

// destroy 销毁两个窗口。之后要换一对新的 Window 对象才能再用。
func (f *floater) destroy() {
	f.Body.Destroy()
	f.Shade.Destroy()
}

// moveTo 把两个窗口一起挪到 (x, y)（主体的左上角）。
func (f *floater) moveTo(x, y int) {
	f.Body.MoveWindow(x, y, 0, 0, false)
	f.Shade.MoveWindow(x-f.margin, y-f.margin, 0, 0, false)
}

// present 把画好的主体贴上屏：主体的左上角放到 (x, y)，整体透明度 alpha（0-255），下面垫上投影。
func (f *floater) present(c *win32.Canvas, x, y, alpha int) error {
	return f.presentPixels(c, c.Pixels(), x, y, alpha)
}

// presentPixels 同 present，像素由调用方从画布上读出来（可以先改一改，比如加载时扫高光）再交过来。
// 两个窗口里有一个贴不上去就返回错误（只记第一次，之后每次都会失败，不用刷屏）。
func (f *floater) presentPixels(c *win32.Canvas, pixels []uint32, x, y, alpha int) error {
	body, shade, W, H := f.layer(c, pixels)
	w, h := c.Size()
	if body == nil {
		return errNoCanvas
	}
	if err := f.Body.UpdateLayeredAlpha(body[:w*h], w, h, x, y, alpha); err != nil {
		return err
	}
	if shade != nil {
		if err := f.Shade.UpdateLayeredAlpha(shade, W, H, x-f.margin, y-f.margin, alpha); err != nil {
			return err
		}
	}
	return nil
}

// layer 把画布上的主体变成逐像素透明的两块预乘像素：主体（画布原尺寸，四角抗锯齿）
// 和投影（四周各多出 margin）。导出预览图时也用它，好连投影一起看。画布的透明度字节不作数
// （GDI 写字后留下的是 0），一律当不透明再按圆角裁。
func (f *floater) layer(c *win32.Canvas, pixels []uint32) (body, shade []uint32, W, H int) {
	w, h := c.Size()
	if w <= 0 || h <= 0 || len(pixels) < w*h {
		return nil, nil, 0, 0
	}
	body = f.bufBody
	if len(body) < w*h {
		body = make([]uint32, w*h)
		f.bufBody = body
	}
	r := f.radius
	for j := 0; j < h; j++ {
		for i := 0; i < w; i++ {
			v := pixels[j*w+i]
			// 只有四个角的方块里要做抗锯齿；别的地方直接当不透明
			if !(i < r || i >= w-r) || !(j < r || j >= h-r) {
				body[j*w+i] = v | 0xFF000000
				continue
			}
			cov := roundedCoverage(i, j, w, h, r)
			switch {
			case cov >= 1:
				body[j*w+i] = v | 0xFF000000
			case cov <= 0:
				body[j*w+i] = 0
			default:
				// 预乘：颜色按覆盖比例缩小，透明度也按比例
				body[j*w+i] = uint32(cov*255+0.5)<<24 | uint32(float64(v>>16&0xFF)*float64(cov)+0.5)<<16 |
					uint32(float64(v>>8&0xFF)*float64(cov)+0.5)<<8 | uint32(float64(v&0xFF)*float64(cov)+0.5)
			}
		}
	}
	if f.noShade {
		return body[:w*h], nil, 0, 0
	}
	shadow := f.shadowFor(w, h)
	if shadow == nil {
		return body, nil, 0, 0
	}
	W, H = f.shadowW, f.shadowH
	shade = f.bufShade
	if len(shade) < W*H {
		shade = make([]uint32, W*H)
		f.bufShade = shade
	}
	peak := int(float32(theme.Current().ShadowAlpha) * f.shadowScale)
	for i, a := range shadow {
		shade[i] = uint32(uint32(a)*uint32(peak)/255) << 24 // 黑色预乘：只有透明度
	}
	return body, shade[:W*H], W, H
}

// roundedCoverage 像素 (i, j) 的中心落在圆角矩形 (0,0)-(w,h)（圆角 r）里的比例，0-1。
// 用的是圆角矩形的有符号距离：边上是直线，四个角上是圆弧。
func roundedCoverage(i, j, w, h, r int) float64 {
	if r <= 0 {
		return 1
	}
	qx := math.Abs(float64(i)+0.5-float64(w)/2) - (float64(w)/2 - float64(r))
	qy := math.Abs(float64(j)+0.5-float64(h)/2) - (float64(h)/2 - float64(r))
	ax, ay := math.Max(qx, 0), math.Max(qy, 0)
	d := math.Sqrt(ax*ax+ay*ay) + math.Min(math.Max(qx, qy), 0) - float64(r)
	switch cov := 0.5 - d; {
	case cov <= 0:
		return 0
	case cov >= 1:
		return 1
	default:
		return cov
	}
}

// shadowFor 主体为 w×h 时的投影：透明度图（0-255），尺寸 (w+2m)×(h+2m)。尺寸没变就用上次算的。
//
// 投影 = 主体形状向下挪 ShadowOffsetY、再高斯模糊。高斯用三次盒式模糊逼近（可分离、滑动窗口），
// 主体这么大的图只要一两毫秒；展开动画里每帧高度都不一样，也扛得住。
func (f *floater) shadowFor(w, h int) []uint8 {
	if f.shadow != nil && f.shadowBW == w && f.shadowBH == h {
		return f.shadow
	}
	m := f.margin
	W, H := w+2*m, h+2*m
	if W <= 0 || H <= 0 {
		return nil
	}
	mask := make([]float32, W*H)
	tmp := make([]float32, W*H)
	cx, cy := float64(w)/2, float64(h)/2+float64(f.offset)
	hw, hh := float64(w)/2-float64(f.radius), float64(h)/2-float64(f.radius)
	for j := 0; j < H; j++ {
		qy := math.Abs(float64(j-m)+0.5-cy) - hh
		for i := 0; i < W; i++ {
			qx := math.Abs(float64(i-m)+0.5-cx) - hw
			ax, ay := math.Max(qx, 0), math.Max(qy, 0)
			d := math.Sqrt(ax*ax+ay*ay) + math.Min(math.Max(qx, qy), 0) - float64(f.radius)
			switch cov := 0.5 - d; {
			case cov <= 0:
			case cov >= 1:
				mask[j*W+i] = 1
			default:
				mask[j*W+i] = float32(cov)
			}
		}
	}
	for n := 0; n < 3; n++ {
		boxBlurH(mask, tmp, W, H, f.blur)
		boxBlurV(tmp, mask, W, H, f.blur)
	}
	out := make([]uint8, W*H)
	for i, v := range mask {
		out[i] = uint8(v*255 + 0.5)
	}
	f.shadow, f.shadowW, f.shadowH, f.shadowBW, f.shadowBH = out, W, H, w, h
	return out
}

// boxBlurH 横向盒式模糊，半径 r（窗口宽 2r+1），边缘夹紧。
func boxBlurH(src, dst []float32, w, h, r int) {
	if r <= 0 {
		copy(dst, src)
		return
	}
	k := float32(2*r + 1)
	for j := 0; j < h; j++ {
		row, out := src[j*w:j*w+w], dst[j*w:j*w+w]
		sum := float32(0)
		for i := -r; i <= r; i++ {
			sum += row[clampInt(i, 0, w-1)]
		}
		for i := 0; i < w; i++ {
			out[i] = sum / k
			sum += row[clampInt(i+r+1, 0, w-1)] - row[clampInt(i-r, 0, w-1)]
		}
	}
}

// boxBlurV 纵向盒式模糊，同 boxBlurH。
func boxBlurV(src, dst []float32, w, h, r int) {
	if r <= 0 {
		copy(dst, src)
		return
	}
	k := float32(2*r + 1)
	for i := 0; i < w; i++ {
		sum := float32(0)
		for j := -r; j <= r; j++ {
			sum += src[clampInt(j, 0, h-1)*w+i]
		}
		for j := 0; j < h; j++ {
			dst[j*w+i] = sum / k
			sum += src[clampInt(j+r+1, 0, h-1)*w+i] - src[clampInt(j-r, 0, h-1)*w+i]
		}
	}
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
