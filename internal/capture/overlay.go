package capture

import (
	"errors"
	"fmt"
	"image"

	"huaci/internal/win32"
)

// 框选层的配色。
var (
	accent      = win32.MustHex("#2F6FEB")
	white       = win32.RGB(255, 255, 255)
	black       = win32.RGB(0, 0, 0)
	pillFill    = win32.MustHex("#2C2C2E") // 和深色外观的浮窗同一个底：框选时屏幕压暗了，不管系统是深是浅都用深色的
	pillBorder  = win32.MustHex("#55555A")
	headingText = "拖动框选要翻译的区域    Esc 取消"
	dimAlpha    = 115 // 选区外面蒙一层黑的透明度（115/255 ≈ 45%，剩下约 55% 的亮度）
	headingBias = 17.0
	headingBold = true
)

// minBox 比 8×8 还小的框当作手滑，直接取消。
const minBox = 8

// Selector 全屏框选。先抓一张冻结帧，再在它上面拖框。
//
// 为什么要先拍：如果先蒙一层半透明灰罩、拖完再实时截图，只要蒙层还没完全消失就会被一起拍进去，
// OCR 直接读不出字。现在是先抓一张"冻结帧"，框选期间屏幕怎么变都无所谓，裁剪永远基于这张图。
//
// 画法：窗口里是原样的冻结帧，选区外面现蒙一层半透明黑，选区里面保持原来的亮度（和外面一比就跳出来了），
// 再加上边框、四角的把手和尺寸提示。
//
// 所有方法都只能在 UI 线程上调用。回调在 UI 线程上触发，触发时窗口已经收掉。
type Selector struct {
	win   *win32.Window
	dib   *win32.DIB   // 冻结帧：从屏幕直接抓进来的位图，框选一结束就放掉
	dim   *win32.DIB   // 1×1 的黑色，用来给选区外面蒙一层
	start *image.Point // 按下的位置；nil 表示没在拖
	last  image.Point  // 当前鼠标位置

	// 右键按下时先不收窗口，等它松开再收：窗口一销毁鼠标捕获就没了，
	// 那一下"松开"会漏给下面的程序（资源管理器会当成一次右键，弹出菜单）。
	cancelUp bool
	done     bool
	onDone   func(img *image.RGBA)
	onCancel func()
}

// NewSelector 抓取冻结帧并建框选窗口（先不显示）。
func NewSelector(onDone func(*image.RGBA), onCancel func()) (*Selector, error) {
	vx, vy, vw, vh := win32.VirtualScreen()
	s := &Selector{onDone: onDone, onCancel: onCancel}

	// 1) 先冻结画面（此时还没有任何遮挡）：直接从屏幕抓进位图，整屏只占这一份内存
	s.dib = win32.CaptureScreen(vx, vy, vw, vh)
	if s.dib == nil {
		return nil, errors.New("截图失败")
	}
	// 2) 再备一块 1×1 的黑色当蒙层
	s.dim = win32.NewDIB(1, 1)
	if s.dim == nil {
		s.closeResources()
		return nil, errors.New("建框选层失败")
	}
	s.dim.Bits()[0] = 0xFF000000

	// 3) 盖住整个虚拟桌面的窗口：无边框、置顶、十字光标
	s.win = &win32.Window{
		OnPaintDC:   s.paintDC,
		OnMouseDown: s.mouseDown,
		OnMouseUp:   s.mouseUp,
		OnMouseMove: s.mouseMove,
		OnMessage: func(msg uint32, wParam, lParam uintptr) (uintptr, bool) {
			if msg == win32.WM_CLOSE { // Alt+F4 也算取消，不然程序会卡在"框选中"
				s.Cancel()
				return 0, true
			}
			return 0, false
		},
		OnDestroy: s.onDestroy,
		OnKeyDown: func(vk uint32) bool {
			if vk == win32.VK_ESCAPE {
				s.Cancel()
				return true
			}
			return false
		},
	}
	if err := win32.CreateCrossWindow(
		win32.WS_EX_TOPMOST|win32.WS_EX_TOOLWINDOW,
		win32.WS_POPUP, vx, vy, vw, vh, black, s.win); err != nil {
		s.closeResources()
		return nil, fmt.Errorf("建框选层失败：%v", err)
	}
	return s, nil
}

// bounds 冻结帧的范围（也是窗口客户区的范围）。
func (s *Selector) bounds() image.Rectangle { return image.Rect(0, 0, s.dib.W, s.dib.H) }

// px 按系统缩放换算像素：框选层上的字号、边框在高分屏上也要跟着变大。
func (s *Selector) px(v float64) int { return int(v*win32.DPIScale() + 0.5) }

// Show 显示框选层。先把第一帧画好再上屏，免得闪一下黑。
func (s *Selector) Show() {
	s.win.Activate()
	s.win.Update()
}

// Handle 框选窗口的句柄；没在框选时为 0。
func (s *Selector) Handle() win32.HWND { return s.win.Handle() }

// Cancel 取消框选并收掉窗口。重复调用没有效果。
func (s *Selector) Cancel() {
	if s.done {
		return
	}
	s.close()
	if s.onCancel != nil {
		s.onCancel()
	}
}

// onDestroy 窗口没走 close() 就被销毁时的兜底：别让程序卡在"框选中"，整屏的位图也要放掉。
func (s *Selector) onDestroy() {
	if s.done {
		return
	}
	s.done = true
	s.closeResources()
	if s.onCancel != nil {
		s.onCancel()
	}
}

func (s *Selector) close() {
	s.done = true
	s.win.Destroy()
	s.closeResources()
}

func (s *Selector) closeResources() {
	if s.dib != nil {
		s.dib.Free()
		s.dib = nil
	}
	if s.dim != nil {
		s.dim.Free()
		s.dim = nil
	}
}

// ---------------------------------------------------------------- 绘制
// paintDC 先把要重绘的区域从冻结帧上原样贴回来（上一次画的东西就都没了），
// 再给选区外面蒙一层黑，最后画边框和提示。
func (s *Selector) paintDC(dc win32.HDC, dirty *win32.RECT) {
	r := s.bounds()
	if dirty != nil {
		r = r.Intersect(image.Rect(int(dirty.Left), int(dirty.Top), int(dirty.Right), int(dirty.Bottom)))
	}
	s.dib.BitBltTo(dc, r.Min.X, r.Min.Y, r.Min.X, r.Min.Y, r.Dx(), r.Dy())
	if s.start == nil {
		s.dim.StretchBlendTo(dc, r.Min.X, r.Min.Y, r.Dx(), r.Dy(), dimAlpha)
		s.paintHeading(dc)
		return
	}
	box := s.boxAt(s.last)
	if box.Empty() {
		s.dim.StretchBlendTo(dc, r.Min.X, r.Min.Y, r.Dx(), r.Dy(), dimAlpha)
		return
	}
	for _, d := range outside(box, r) {
		s.dim.StretchBlendTo(dc, d.Min.X, d.Min.Y, d.Dx(), d.Dy(), dimAlpha)
	}
	s.paintFrame(dc, box)
	s.paintTip(dc, box, s.tipRect(box))
}

// outside r 里不在 box 里面的部分，拆成互不重叠的最多四块（左右上下各一条）。
func outside(box, r image.Rectangle) []image.Rectangle {
	var out []image.Rectangle
	add := func(x0, y0, x1, y1 int) {
		if c := r.Intersect(image.Rect(x0, y0, x1, y1)); !c.Empty() {
			out = append(out, c)
		}
	}
	add(r.Min.X, box.Min.Y, box.Min.X, box.Max.Y) // 左
	add(box.Max.X, box.Min.Y, r.Max.X, box.Max.Y) // 右
	add(r.Min.X, r.Min.Y, r.Max.X, box.Min.Y)     // 上
	add(r.Min.X, box.Max.Y, r.Max.X, r.Max.Y)     // 下
	return out
}

// headingRect 顶部标题胶囊的位置（水平居中）。
func (s *Selector) headingRect() image.Rectangle {
	f := s.headingFont()
	tw, th := win32.TextWidth(headingText, f), f.LineH()
	padX, padY := s.px(18), s.px(10)
	w, _ := s.win.ClientSize()
	x := (w - tw - 2*padX) / 2
	y := s.px(26)
	return image.Rect(x, y, x+tw+2*padX, y+th+2*padY)
}

func (s *Selector) headingFont() *win32.Font { return win32.GetFont(s.px(headingBias), headingBold) }

func (s *Selector) paintHeading(dc win32.HDC) {
	r := s.headingRect()
	s.drawPill(dc, r, headingText, s.headingFont(), white, false)
}

// paintFrame 选框：里面一圈蓝边，外面一圈白边（深色浅色背景上都看得清），四角各一个白色把手。
func (s *Selector) paintFrame(dc win32.HDC, box image.Rectangle) {
	win32.Rect(dc, box.Min.X-1, box.Min.Y-1, box.Max.X+1, box.Max.Y+1, 1, white)
	win32.Rect(dc, box.Min.X, box.Min.Y, box.Max.X, box.Max.Y, s.px(2), accent)
	h := s.px(7)
	for _, c := range [][2]int{{box.Min.X, box.Min.Y}, {box.Max.X - 1, box.Min.Y}, {box.Min.X, box.Max.Y - 1}, {box.Max.X - 1, box.Max.Y - 1}} {
		x, y := c[0]-h/2, c[1]-h/2
		win32.FillRectGDI(dc, x-1, y-1, x+h+1, y+h+1, accent)
		win32.FillRectGDI(dc, x, y, x+h, y+h, white)
	}
}

// framePad 边框和把手伸到选框外面的距离，再多留两个像素。算重绘范围时用。
func (s *Selector) framePad() int { return s.px(7)/2 + 3 }

// paintTip 选框左下角下面的"W × H"胶囊。
func (s *Selector) paintTip(dc win32.HDC, box, tip image.Rectangle) {
	if tip.Empty() {
		return
	}
	s.drawPill(dc, tip, fmt.Sprintf("%d × %d", box.Dx(), box.Dy()), s.tipFont(), white, true)
}

// drawPill 画一颗带字的胶囊：顶上的标题和"W × H"的提示都是它。centered 为 true 时字居中（提示），
// 否则靠左留 18 像素（标题）。
//
// 不直接往窗口的 DC 上画：GDI 的圆角没有抗锯齿，150% 缩放下那一圈是锯齿。改成在画布上画——
// 先把这一块的冻结帧铺进去当底，再用 GDI+ 画圆角和描边、用 GDI 画字（底是不透明的，ClearType 才干净），
// 最后整块贴回窗口。
func (s *Selector) drawPill(dc win32.HDC, r image.Rectangle, text string, f *win32.Font, ink win32.Color, centered bool) {
	w, h := r.Dx(), r.Dy()
	c := win32.NewCanvas(w, h)
	if c == nil { // GDI+ 没起来：退回 GDI 直接画，锯齿就锯齿
		win32.RoundRectGDI(dc, r.Min.X, r.Min.Y, r.Max.X, r.Max.Y, h/2, 1, pillFill, pillBorder)
		x := r.Min.X + s.px(18)
		if centered {
			x = r.Min.X + (w-win32.TextWidth(text, f))/2
		}
		win32.TextOut(dc, text, f, ink, x, r.Min.Y+(h-f.LineH())/2)
		return
	}
	defer c.Free()
	s.dib.BitBltTo(c.DC(), 0, 0, r.Min.X, r.Min.Y, w, h)
	c.RoundRect(0, 0, w, h, h/2, 1, pillBorder, pillFill)
	x := s.px(18)
	if centered {
		x = (w - f.Width(text)) / 2
	}
	c.Text(text, f, ink, x, (h-f.LineH())/2)
	c.BlitTo(dc, r.Min.X, r.Min.Y)
}

func (s *Selector) tipFont() *win32.Font { return win32.GetFont(s.px(13), false) }

// tipRect 尺寸提示所在的位置：贴着选框左下角的下面；下面放不下就放到上面，上面也放不下就放到选框里面。
func (s *Selector) tipRect(box image.Rectangle) image.Rectangle {
	if box.Empty() {
		return image.Rectangle{}
	}
	f := s.tipFont()
	tw := win32.TextWidth(fmt.Sprintf("%d × %d", box.Dx(), box.Dy()), f)
	padX, padY, gap := s.px(12), s.px(6), s.px(8)
	w, h := tw+2*padX, f.LineH()+2*padY
	W, H := s.win.ClientSize()
	x, y := box.Min.X, box.Max.Y+gap
	if y+h > H {
		y = box.Min.Y - gap - h
	}
	if y < 0 {
		y = box.Min.Y + gap
	}
	x = max(0, min(x, W-w))
	return image.Rect(x, y, x+w, y+h)
}

// boxAt 鼠标在 p 时的选框：按下点和 p 围成，限制在屏幕内。
func (s *Selector) boxAt(p image.Point) image.Rectangle {
	return frameRect(*s.start, p).Intersect(s.bounds())
}

// frameRect 两个角围成的选框（规范化成左上-右下）。
func frameRect(a, b image.Point) image.Rectangle {
	return image.Rectangle{a, b}.Canon()
}

// inflate 向外扩 n 个像素。
func inflate(r image.Rectangle, n int) image.Rectangle {
	return image.Rect(r.Min.X-n, r.Min.Y-n, r.Max.X+n, r.Max.Y+n)
}

// ---------------------------------------------------------------- 鼠标
func (s *Selector) mouseDown(x, y int, button int) {
	if button != win32.ButtonLeft { // 右键取消
		s.cancelUp = true
		return
	}
	s.start = &image.Point{x, y}
	s.last = image.Point{x, y}
	s.win.Invalidate() // 标题让位给选框
}

func (s *Selector) mouseMove(x, y int) {
	if s.start == nil {
		return
	}
	pt := image.Point{x, y}
	dirty := s.dirtyBetween(s.last, pt)
	s.last = pt
	s.win.InvalidateRect(dirty.Min.X, dirty.Min.Y, dirty.Max.X, dirty.Max.Y)
}

// dirtyBetween 鼠标从 a 挪到 b，哪些像素要重画：旧框、新框（连边框和把手）、新旧提示围出来的那一块。
// 要把两个框整体算进来，不能只看两个鼠标位置——往回拖的时候，选框远离鼠标的那条边也要缩回去。
func (s *Selector) dirtyBetween(a, b image.Point) image.Rectangle {
	return inflate(s.boxAt(a), s.framePad()).
		Union(inflate(s.boxAt(b), s.framePad())).
		Union(inflate(s.tipRect(s.boxAt(a)), 3)).
		Union(inflate(s.tipRect(s.boxAt(b)), 3))
}

func (s *Selector) mouseUp(x, y int, _ int) {
	if s.cancelUp {
		s.Cancel()
		return
	}
	if s.start == nil {
		return
	}
	s.last = image.Point{x, y}
	box := s.boxAt(s.last)
	s.start = nil
	if box.Dx() < minBox || box.Dy() < minBox {
		s.Cancel() // 手滑
		return
	}
	crop := s.crop(box)
	s.close()
	if s.onDone != nil {
		s.onDone(crop)
	}
}

// crop 从冻结帧上裁下 box 那一块，转成通用图像。
func (s *Selector) crop(box image.Rectangle) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, box.Dx(), box.Dy()))
	bits, w := s.dib.Bits(), s.dib.W
	for y := 0; y < box.Dy(); y++ {
		row, line := out.Pix[y*out.Stride:], bits[(box.Min.Y+y)*w+box.Min.X:]
		for x := 0; x < box.Dx(); x++ {
			v := line[x]
			row[x*4], row[x*4+1], row[x*4+2], row[x*4+3] = byte(v>>16), byte(v>>8), byte(v), 255
		}
	}
	return out
}
