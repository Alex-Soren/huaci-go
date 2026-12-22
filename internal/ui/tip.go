package ui

import (
	"huaci/internal/theme"
	"huaci/internal/translate"
	"huaci/internal/win32"
)

// Tooltip 鼠标在图标按钮上停一会儿后出现在它旁边的小提示：一小块深色的墨底、浅色的字，
// 没有描边也没有投影（小东西上描边和投影只会显得毛糙）。是逐像素透明的分层窗口（见 float.go），
// 不抢焦点、不接鼠标。

const (
	tipDelayMS = 500 // 停留多久才出现
	timerTip   = 6
)

type tooltip struct {
	sc    Scale
	win   *win32.Window
	fl    *floater
	text  string
	w, h  int
	x, y  int
	shown bool
}

func newTooltip(sc Scale) *tooltip {
	t := &tooltip{sc: sc}
	t.win = &win32.Window{OnRender: t.render}
	t.fl = t.newFloater()
	return t
}

func (t *tooltip) newFloater() *floater {
	f := newFloater(t.win, t.sc.Px(6), 1, 0)
	f.noShade = true
	return f
}

// show 显示 text。anchor 是控件的矩形（屏幕坐标）：提示出现在它的上边或下边、水平居中，
// 快出屏就往里挪、换到另一侧。above 为 true 时优先浮到控件上面（头部那排按钮用，不盖住下面的译文）。
func (t *tooltip) show(text string, anchor [4]int, above bool) {
	t.place(text, anchor, above)
	if t.text == "" {
		t.hide()
		return
	}
	if !t.fl.live() && !t.fl.create(t.x, t.y, t.w, t.h) {
		return
	}
	t.shown = true
	t.render()
}

// hide 收掉提示。下次显示时窗口重新建（投影窗口和主体一起）。
func (t *tooltip) hide() {
	if !t.shown {
		return
	}
	t.shown = false
	t.fl.destroy()
	t.win = &win32.Window{OnRender: t.render}
	t.fl = t.newFloater()
}

// place 只算尺寸和位置，不碰窗口（导出预览图时也用它）。
func (t *tooltip) place(text string, anchor [4]int, above bool) {
	t.text = text
	if text == "" {
		return
	}
	f := t.sc.Font(theme.SizeMeta, false)
	t.w, t.h = f.Width(text)+2*t.sc.Px(10), f.LineH()+2*t.sc.Px(5)
	l, top, r, b := win32.WorkAreaAt(anchor[0], anchor[1])
	t.x = clamp((anchor[0]+anchor[2])/2-t.w/2, l+4, max(l+4, r-t.w-4))
	gap := t.sc.Px(6)
	over := anchor[1] - gap - t.h // 浮到上面时的位置
	below := anchor[3] + gap      // 放到下面时的位置
	switch {
	case above && over >= top+4:
		t.y = over
	case below+t.h <= b-4:
		t.y = below
	case over >= top+4:
		t.y = over
	default:
		t.y = max(top+4, min(below, b-4-t.h))
	}
}

func (t *tooltip) render() {
	if !t.fl.live() {
		return
	}
	c := win32.NewCanvas(t.w, t.h)
	if c == nil {
		return
	}
	defer c.Free()
	t.paint(c)
	t.fl.present(c, t.x, t.y, 255)
}

func (t *tooltip) paint(c *win32.Canvas) {
	T := theme.Current()
	if T.IsDark { // 深色界面上一圈很淡的边，把它和面板分开；浅色界面上不用描边
		c.FillRoundRect(0, 0, t.w, t.h, t.sc.Px(6), T.Hairline)
		c.FillRoundRect(1, 1, t.w-2, t.h-2, t.sc.Px(6)-1, T.TipBg)
	} else {
		c.FillRoundRect(0, 0, t.w, t.h, t.sc.Px(6), T.TipBg)
	}
	f := t.sc.Font(theme.SizeMeta, false)
	c.Text(t.text, f, T.TipText, t.sc.Px(10), (t.h-f.LineH())/2)
}

// ---------------------------------------------------------------- 面板里的用法
// tipTextFor 此刻悬停着的控件该提示什么；没悬停在控件上返回空串。
func (p *Panel) tipTextFor() string {
	switch {
	case p.hoverSwap:
		return "换向重翻"
	case p.hoverTrans && p.transSpeakable():
		if p.speaking == 1 {
			return "正在读译文（" + translate.LangDisplay(p.result.Target) + "），点一下停"
		}
		return "朗读译文（" + translate.LangDisplay(p.result.Target) + "）"
	case p.hoverOrig && p.origSpeakable():
		if p.speaking == 2 {
			return "正在读原文（" + translate.LangDisplay(p.result.OrigLang) + "），点一下停"
		}
		return "朗读原文（" + translate.LangDisplay(p.result.OrigLang) + "）"
	}
	if p.hover < 0 {
		return ""
	}
	switch p.hover {
	case cellPin:
		if p.pinned {
			return "已固定，点一下取消"
		}
		return "固定：点别处也不关"
	case cellCopy:
		switch {
		case p.copyDone:
			return "已复制"
		case p.copyDisabled:
			return ""
		}
		return "复制译文"
	case cellSettings:
		return "设置"
	case cellClose:
		return "关闭"
	}
	return ""
}

// tipAnchorFor 悬停着的控件在屏幕上的矩形。
func (p *Panel) tipAnchorFor() [4]int {
	var r [4]int
	switch {
	case p.hoverSwap:
		r = p.swapRect
	case p.hoverOrig && p.origSpeakable():
		r = p.speakOrigRect
	case p.hoverTrans && p.transSpeakable():
		r = p.speakTransRect
	case p.hover >= 0:
		r = p.cells[p.hover]
	}
	x, y := int(p.visX), int(p.visY)
	return [4]int{x + r[0], y + r[1], x + r[2], y + r[3]}
}

// tipAbove 悬停的是不是头部那排（语言对的 ⇄ 和右边那组按钮）：是的话提示浮到面板上面，不盖译文。
// 两个小喇叭的提示放到喇叭下面（放不下再翻到上面）。
func (p *Panel) tipAbove() bool {
	return p.hoverSwap || p.hover >= 0
}

// armTip 鼠标刚停到一个控件上：停够 tipDelayMS 再出提示。
func (p *Panel) armTip() {
	p.cancelTip()
	if !p.fl.live() || p.tipTextFor() == "" {
		return
	}
	p.win.SetTimer(timerTip, tipDelayMS)
}

// refreshTip 提示正显示着的话，按现在的状态换一句话（比如点了一下开始朗读）。
func (p *Panel) refreshTip() {
	if p.tip != nil && p.tip.shown {
		p.tip.show(p.tipTextFor(), p.tipAnchorFor(), p.tipAbove())
	}
}

// cancelTip 收掉提示、取消还没出来的那个。
func (p *Panel) cancelTip() {
	if p.win.Handle() != 0 {
		p.win.KillTimer(timerTip)
	}
	if p.tip != nil {
		p.tip.hide()
	}
}

// tipFired 停够时间了：出提示。
func (p *Panel) tipFired() {
	p.win.KillTimer(timerTip)
	text := p.tipTextFor()
	if text == "" {
		return
	}
	if p.tip == nil {
		p.tip = newTooltip(p.sc)
	}
	p.tip.show(text, p.tipAnchorFor(), p.tipAbove())
}
