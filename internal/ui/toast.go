package ui

import (
	"time"

	"huaci/internal/logging"
	"huaci/internal/theme"
	"huaci/internal/win32"
)

// Toast 屏幕底部居中的提示条：淡入、停留、淡出。和面板一样是带投影的浮窗（见 float.go）。
type Toast struct {
	sc  Scale
	fl  *floater
	win *win32.Window

	text  string
	color win32.Color
	w, h  int
	x, y  int

	motion     bool
	alpha      float32
	phase      int
	since      time.Time
	holdFor    time.Duration
	presentErr error // 第一次"贴不上屏"的错误，只记一次
}

const (
	timerToast = 13
	phaseIn    = iota
	phaseHold
	phaseOut
)

const (
	toastInMS  = 140
	toastOutMS = 160
)

// newToast 建一个常驻对象；窗口每次显示时新建。
func newToast(sc Scale) *Toast {
	t := &Toast{sc: sc, motion: win32.MotionEnabled()}
	t.win = t.newWindow()
	t.fl = newFloater(t.win, sc.Px(theme.RadiusToast), sc.Px(theme.ShadowBlur), sc.Px(theme.ShadowOffsetY))
	return t
}

func (t *Toast) newWindow() *win32.Window {
	return &win32.Window{OnRender: t.render, OnTimer: t.timer}
}

// Show 在鼠标所在屏幕的底部居中弹一条提示。color 为 0 时用正文色。
func (t *Toast) Show(text string, holdMS int, color win32.Color) {
	t.Hide()
	t.text, t.color = text, color
	if t.color == 0 {
		t.color = theme.Current().Text
	}
	t.measure()
	// 鼠标所在屏幕的底部居中，离任务栏一点距离
	l, _, r, b := win32.WorkAreaCursor()
	t.x = (l+r)/2 - t.w/2
	t.y = b - t.h - t.sc.Px(56)
	if !t.fl.create(t.x, t.y, t.w, t.h) {
		return
	}
	t.holdFor = time.Duration(max(200, holdMS)) * time.Millisecond
	t.since = time.Now()
	if t.motion {
		t.phase, t.alpha = phaseIn, 0
		t.render()
		t.win.SetTimer(timerToast, theme.FrameMS)
	} else {
		t.phase, t.alpha = phaseHold, 255
		t.render()
		t.win.SetTimer(timerToast, int(t.holdFor/time.Millisecond))
	}
}

// measure 按文字长短定提示条的尺寸。
func (t *Toast) measure() {
	f := t.sc.Font(theme.SizeBody, false)
	t.w = max(t.sc.Px(200), f.Width(t.text)+2*t.sc.Px(theme.PadL))
	t.h = f.LineH() + 2*t.sc.Px(9)
}

// Hide 立刻收掉提示。
func (t *Toast) Hide() {
	if t.win != nil {
		t.win.KillTimer(timerToast)
	}
	if t.fl != nil {
		t.fl.destroy()
	}
	t.win = t.newWindow()
	t.fl = newFloater(t.win, t.sc.Px(theme.RadiusToast), t.sc.Px(theme.ShadowBlur), t.sc.Px(theme.ShadowOffsetY))
}

func (t *Toast) timer(id uintptr) {
	if id != timerToast {
		return
	}
	d := time.Since(t.since)
	switch t.phase {
	case phaseIn:
		if d >= toastInMS*time.Millisecond {
			t.phase, t.since = phaseHold, time.Now()
			t.win.KillTimer(timerToast)
			t.win.SetTimer(timerToast, int(t.holdFor/time.Millisecond))
		} else {
			t.alpha = 255 * easeOut(float32(d)/float32(toastInMS*time.Millisecond))
			t.render()
		}
	case phaseHold:
		if !t.motion {
			t.Hide()
			return
		}
		t.phase, t.since = phaseOut, time.Now()
		t.win.KillTimer(timerToast)
		t.win.SetTimer(timerToast, theme.FrameMS)
	case phaseOut:
		if d >= toastOutMS*time.Millisecond {
			t.Hide()
			return
		}
		t.alpha = 255 * (1 - float32(d)/float32(toastOutMS*time.Millisecond))
		t.render()
	}
}

// easeOut 先快后慢的缓动。
func easeOut(t float32) float32 { return 1 - (1-t)*(1-t)*(1-t) }

func (t *Toast) render() {
	if !t.fl.live() {
		return
	}
	c := win32.NewCanvas(t.w, t.h)
	if c == nil {
		return
	}
	defer c.Free()
	t.paint(c)
	if err := t.fl.present(c, t.x, t.y, clamp(int(t.alpha+0.5), 0, 255)); err != nil && t.presentErr == nil {
		t.presentErr = err
		logging.Log("提示条贴不上屏：%v", err)
	}
}

func (t *Toast) paint(c *win32.Canvas) {
	c.Clear(theme.Current().Raised)
	f := t.sc.Font(theme.SizeBody, false)
	c.Text(t.text, f, t.color, t.sc.Px(theme.PadL), (t.h-f.LineH())/2)
}

// paintAt 把提示条的字画在画布的 (ox, oy) 处（底色由调用方铺）。
func (t *Toast) paintAt(c *win32.Canvas, ox, oy int) {
	f := t.sc.Font(theme.SizeBody, false)
	c.Text(t.text, f, t.color, ox+t.sc.Px(theme.PadL), oy+(t.h-f.LineH())/2)
}

// Toast 弹一条提示（对应 Overlay.toast）。
func (o *Overlay) Toast(text string) { o.ToastFor(text, 1800, 0) }

// HideToast 收掉提示条（退出时用）。
func (o *Overlay) HideToast() {
	if o.toast != nil {
		o.toast.Hide()
	}
}

// ToastFor 弹一条提示，指定停留时长（毫秒）和颜色。
func (o *Overlay) ToastFor(text string, holdMS int, color win32.Color) {
	if o.toast == nil {
		o.toast = newToast(o.Scale)
	}
	o.toast.Show(text, holdMS, color)
}
