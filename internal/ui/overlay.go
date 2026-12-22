package ui

import (
	"errors"
	"strings"
	"sync/atomic"

	"huaci/internal/logging"
	"huaci/internal/theme"

	"huaci/internal/win32"
)

// HitState 界面上各个浮窗的位置。UI 线程更新，钩子线程只读（原子指针，无锁）：
// 钩子要靠它判断"这一下点击是不是落在气泡上"。
type HitState struct {
	Bubble      *[4]int // 气泡芯片的矩形；nil = 没显示
	Panel       *[4]int // 翻译面板的矩形；nil = 没显示
	PanelPinned bool    // 面板被钉住：点别处也不关
	Capturing   bool    // 正在框选截屏：忽略会碍事的热键
}

// Bubble 划词气泡：分层窗口，逐像素透明，点击穿透。
type Bubble struct {
	win  *win32.Window
	dead bool
}

func newBubble() *Bubble {
	b := &Bubble{}
	b.win = &win32.Window{}
	err := win32.CreateWindow(
		win32.WS_EX_LAYERED|win32.WS_EX_TRANSPARENT|win32.WS_EX_TOOLWINDOW|win32.WS_EX_NOACTIVATE|win32.WS_EX_TOPMOST,
		win32.WS_POPUP, 0, 0, 1, 1, 0, b.win)
	if err != nil {
		b.dead = true
		logging.Log("气泡窗口创建失败：%v", err)
	}
	return b
}

// Show 显示气泡。(x, y) 是芯片左上角的屏幕坐标。返回芯片矩形。
func (b *Bubble) Show(style string, sc Scale, x, y int) *[4]int {
	if b.dead { // 上次没建起来：再试一次，别一次失败就永远不弹了
		b.dead, b.win = false, &win32.Window{}
	}
	img := RenderBubble(style, sc.S)
	// 内容大小可能变了（换了造型或缩放），窗口每次都重建，和 Python 版一样
	if b.win != nil && b.win.Handle() != 0 {
		b.win.Destroy()
	}
	b.win = &win32.Window{}
	if err := win32.CreateWindow(
		win32.WS_EX_LAYERED|win32.WS_EX_TRANSPARENT|win32.WS_EX_TOOLWINDOW|win32.WS_EX_NOACTIVATE|win32.WS_EX_TOPMOST,
		win32.WS_POPUP, x-img.Pad, y-img.Pad, img.W, img.H, 0, b.win); err != nil {
		b.dead = true
		logging.Log("气泡窗口创建失败：%v", err)
		return nil
	}
	if err := b.win.UpdateLayered(img.Pixels, img.W, img.H, x-img.Pad, y-img.Pad); err != nil {
		b.dead = true
		logging.Log("气泡贴图失败：%v", err)
		return nil
	}
	// 贴图只是把内容交给窗口，还要显式显示一次（同 Python 版：UpdateLayeredWindow 之后 ShowWindow）
	if err := b.win.Show(); err != nil {
		b.dead = true
		logging.Log("气泡窗口显示失败：%v", err)
		return nil
	}
	logging.Debug("气泡已显示：芯片 %d×%d，窗口 %d×%d，位置 (%d,%d)", img.CW, img.CH, img.W, img.H, x, y)
	return &[4]int{x, y, x + img.CW, y + img.CH}
}

// Hide 隐藏气泡。
func (b *Bubble) Hide() {
	if b.win != nil {
		b.win.Destroy()
	}
}

// Overlay 所有浮窗的宿主，由主程序驱动（对应 ui.Overlay）。
type Overlay struct {
	Scale Scale
	cfg   atomic.Pointer[overlayConfig]

	hit atomic.Pointer[HitState]

	bubble *Bubble
	panel  *Panel
	toast  *Toast

	// OnBubbleClick 点了气泡（由主程序赋值）
	OnBubbleClick func()
	// OnSwap 点了面板上的语言对：换向重翻。参数是触发点、原文、当前目标语言、原文是否来自截屏识别
	OnSwap func(x, y int, text, target string, fromOCR bool)
	// OnSpeak 点了面板上的喇叭：which 为 1 是译文、2 是原文
	OnSpeak func(which int)
	// OnSettings 点了面板上的齿轮：打开设置
	OnSettings func()
	// OnPanelClose 用户点了面板上的关闭。不设的话只是收起面板；主程序用它把这次翻译算作取消
	OnPanelClose func()
	// OnHide 面板被关掉时通知主程序（比如停掉朗读）
	OnPanelHidden func()
}

type overlayConfig struct {
	BubbleStyle string
	PanelWidth  int
}

// NewOverlay 建界面宿主。cfg 变化时调用 SetConfig。
func NewOverlay(bubbleStyle string, panelWidth int) *Overlay {
	o := &Overlay{Scale: NewScale()}
	o.cfg.Store(&overlayConfig{BubbleStyle: bubbleStyle, PanelWidth: panelWidth})
	o.hit.Store(&HitState{})
	return o
}

// SetConfig 换一份界面相关的配置（气泡造型、面板宽度）。
func (o *Overlay) SetConfig(bubbleStyle string, panelWidth int) {
	o.cfg.Store(&overlayConfig{BubbleStyle: bubbleStyle, PanelWidth: panelWidth})
}

// Hit 当前各浮窗的位置（给钩子线程用）。
func (o *Overlay) Hit() *HitState { return o.hit.Load() }

func (o *Overlay) publish(f func(*HitState)) {
	old := o.hit.Load()
	next := *old
	f(&next)
	o.hit.Store(&next)
}

// SetCapturing 标记是否正在框选截屏。这期间钩子线程会忽略划词和会碍事的热键。
func (o *Overlay) SetCapturing(on bool) {
	o.publish(func(h *HitState) { h.Capturing = on })
}

// ---------------------------------------------------------------- 小气泡
// bubbleStyle 气泡用哪个造型。配置里的 bubble_style 只决定形状（pill 胶囊 / dot 圆点），
// 深色还是浅色跟着外观走：深色界面旁边浮一颗浅色的气泡很突兀。
func (o *Overlay) bubbleStyle() string {
	shape := "pill"
	if strings.HasPrefix(o.cfg.Load().BubbleStyle, "dot") {
		shape = "dot"
	}
	if theme.Current().IsDark {
		return shape
	}
	return shape + "_light"
}

// ShowBubble 划词后在 (x, y) 附近弹出气泡（x, y 是抬起点）。
func (o *Overlay) ShowBubble(x, y int) {
	if o.bubble == nil {
		o.bubble = newBubble()
	}
	style := o.bubbleStyle()
	img := RenderBubble(style, o.Scale.S)
	l, t, r, b := win32.WorkAreaAt(x, y)
	bx := clamp(x+o.Scale.Px(10), l+4, max(l+4, r-img.CW-4))
	by := clamp(y+o.Scale.Px(14), t+4, max(t+4, b-img.CH-4))
	rect := o.bubble.Show(style, o.Scale, bx, by)
	o.publish(func(h *HitState) { h.Bubble = rect }) // 没弹出来就是 nil，钩子不会以为那儿有个气泡
}

// HideBubble 隐藏气泡。
func (o *Overlay) HideBubble() {
	o.publish(func(h *HitState) { h.Bubble = nil })
	if o.bubble != nil {
		o.bubble.Hide()
	}
}

// BubbleVisible 气泡是否显示着。
func (o *Overlay) BubbleVisible() bool { return o.hit.Load().Bubble != nil }

// BubbleRect 气泡芯片的矩形；没显示时为 nil。
func (o *Overlay) BubbleRect() *[4]int { return o.hit.Load().Bubble }

// ---------------------------------------------------------------- 翻译面板
func (o *Overlay) ensurePanel() *Panel {
	if o.panel == nil {
		o.panel = newPanel(o)
	}
	return o.panel
}

// ShowLoading 在 (x, y) 附近弹出面板，显示"正在翻译"。
func (o *Overlay) ShowLoading(x, y int, srcHint, target string) {
	o.HideBubble()
	o.ensurePanel().renderLoading(x, y, srcHint, target)
}

// ShowResult 在面板里显示翻译结果。original 是原文。
func (o *Overlay) ShowResult(x, y int, res PanelResult, original string) {
	o.ensurePanel().renderResult(x, y, res, original)
}

// ShowError 在面板里显示错误。
func (o *Overlay) ShowError(x, y int, msg string) {
	o.ensurePanel().renderError(x, y, msg)
}

// closePanel 用户点了面板上的关闭：主程序可以让它和按 Esc 一样算取消。
func (o *Overlay) closePanel() {
	if o.OnPanelClose != nil {
		o.OnPanelClose()
		return
	}
	o.HidePanel()
}

// HidePanel 关掉面板。
func (o *Overlay) HidePanel() {
	if o.panel != nil && o.panel.Visible() {
		o.panel.hide()
		if o.OnPanelHidden != nil {
			o.OnPanelHidden()
		}
	}
	o.publish(func(h *HitState) { h.Panel = nil; h.PanelPinned = false })
}

// PanelVisible 面板是否显示着。
func (o *Overlay) PanelVisible() bool {
	return o.panel != nil && o.panel.Visible()
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// DumpPanel 把当前显示着的面板画出来存成 PNG（演示模式自动截图用）。
func (o *Overlay) DumpPanel(path string) error {
	if o.panel == nil || !o.panel.Visible() {
		return errNoPanel
	}
	return o.panel.DumpPNG(path)
}

var errNoPanel = errors.New("面板没有显示")

// SetSpeaking 更新"正在读哪一块"：0 没在读，1 译文，2 原文。
func (o *Overlay) SetSpeaking(which int) {
	if o.panel != nil {
		o.panel.SetSpeaking(which)
	}
}

// SpeakInfo 面板当前要朗读的文字和语言：which 为 1 是译文、2 是原文。
func (o *Overlay) SpeakInfo(which int) (text, lang string, ok bool) {
	if o.panel == nil || !o.panel.Visible() {
		return "", "", false
	}
	return o.panel.SpeakInfo(which)
}

// AutoSpeak 面板这份结果是否要求自动朗读。
func (o *Overlay) AutoSpeak() bool {
	return o.panel != nil && o.panel.Visible() && o.panel.AutoSpeak()
}

// SpeakingNow 面板正在读哪一块：0 没在读，1 译文，2 原文。
func (o *Overlay) SpeakingNow() int {
	if o.panel == nil {
		return 0
	}
	return o.panel.Speaking()
}

// Panel 面板对象（托盘等模块要读它的状态时用）。
func (o *Overlay) Panel() *Panel { return o.panel }

// SetBubbleRect 只登记"气泡在这儿"，不建窗口（测试钩子的点击判定时用）。
func (o *Overlay) SetBubbleRect(r *[4]int) { o.publish(func(h *HitState) { h.Bubble = r }) }

// Repaint 配色换了（设置里改了外观、系统切了深浅色）：把开着的面板重画一遍。
func (o *Overlay) Repaint() {
	if o.panel != nil && o.panel.Visible() {
		o.panel.cancelTip()
		o.panel.redraw()
	}
}
