package ui

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"huaci/internal/logging"
	"huaci/internal/theme"
	"huaci/internal/translate"
	"huaci/internal/usage"
	"huaci/internal/win32"
)

// Panel 翻译结果面板：一块带投影的浮窗（见 float.go）。
//
// 布局自上而下：
//
//	头部：语言对 + ⇄（换向重翻），右边一排操作（固定 / 复制 / 设置 / 关闭）
//	译文：左侧一道强调竖线，第一行左边一个小喇叭（朗读译文），是整块面板的主角
//	原文：凹进去的一块，字号小一点、颜色淡一点，第一行左边也有一个小喇叭（朗读原文）（最多 3 行）
//
// 两个喇叭长得一样、排在同一列上：哪一段旁边就是读哪一段的。中译英时点译文旁边那个，读出来的是英文。
//
//	页脚：引擎 · tokens · 耗时 · 提示 | 今日 N
//
// 出现时淡入并向上浮几像素；从"正在翻译"变成结果时窗口是长出来的（高度渐变），不是闪一下换个大小。
// 这些动效由一个 16ms 的定时器推着走，系统关了"动画效果"就全都不做。
type Panel struct {
	ov  *Overlay
	sc  Scale
	win *win32.Window // 主体
	fl  *floater      // 主体 + 投影
	tip *tooltip      // 图标按钮上的提示（第一次要用时才建）

	width, padX, barW, gap, availTrans, availOrig int
	motion                                        bool // 系统允许做动效

	pinned         bool
	hover          int // 操作栏里悬停的格子；-1 没有
	hoverSwap      bool
	hoverOrig      bool
	hoverTrans     bool
	dragging       bool
	dragX0, dragY0 int
	winX0, winY0   int

	fullText, origText string    // 折行前的完整译文、原文（朗读和复制用）
	last               *swapInfo // 用于一键换向

	state                  panelState
	body                   string
	font                   *win32.Font
	lines                  []string // 正文折行后的全部行
	scroll                 int
	scrollable             bool
	maxN                   int  // 最多显示几行：出结果时按面板所在的那块屏算一次，之后不再变
	wheelAcc               int  // 滚轮增量的零头，攒够一格再滚
	emptyResult            bool // 译文是空的，正文里显示的是占位符
	origLines              []string
	origFont               *win32.Font
	footL, footR           string
	meta                   string
	barColor               win32.Color
	copyDone, copyDisabled bool
	speaking               int // 0 没在读，1 译文，2 原文
	result                 *PanelResult

	// 几何位置：画的时候算好，点击时用
	cells          [cellCount][4]int // 操作栏各格的位置
	swapRect       [4]int            // ⇄ 画出来的位置
	swapHit        [4]int            // ⇄ 的点击区，比画出来的大一圈
	speakOrigRect  [4]int            // 原文左边的小喇叭
	speakTransRect [4]int            // 译文左边的小喇叭
	headB          int               // 头部的底边；在这以上按住是拖动窗口
	transY, transH int
	origRect       [4]int // 原文那一块（凹进去的面）
	footY          int
	skel           [][4]int // 加载时的占位条
	textX          int      // 译文的左边

	rect    [4]int // 主体应该出现的位置（动画的终点）
	visible bool

	// 动效的当前值，由 tick() 推向各自的目标
	animOn           bool
	lastTick         time.Time
	alpha            float32 // 整体透明度 0-255
	visX, visY, visH float32 // 窗口此刻显示的位置和高度
	glow             [cellCount]float32
	swapGlow         float32
	origGlow         float32
	transGlow        float32
	pinTint          float32
	speakTint        float32
	origTint         float32 // 正在读原文：原文那块的淡底
	copyTint         float32
	shimmerT         time.Time
	presentErr       error // 第一次"贴不上屏"的错误，只记一次
}

type panelState int

const (
	stateLoading panelState = iota
	stateResult
	stateError
)

type swapInfo struct {
	x, y    int
	text    string
	target  string
	fromOCR bool
}

// PanelResult 显示结果需要的数据。由主程序从 translate.Result 整理而来。
type PanelResult struct {
	Src, Target string
	Label       string // 引擎的显示名
	FromOCR     bool   // 原文来自截屏识别：换向重翻时保留这个标记
	CanSwap     bool   // 是否允许换向（视觉模型直接看图翻的没法换）
	Text        string
	Usage       *translate.Usage
	Elapsed     float64
	Truncated   bool
	Same        bool
	AutoSpeak   bool   // 出结果后自动朗读译文
	SpeakLang   string // 译文用什么语言读
	OrigLang    string // 原文用什么语言读
}

const (
	timerCopy = 3
	timerAnim = 4
)

// 操作栏的格子，从左到右。朗读不在这里：喇叭放在译文、原文各自的旁边。
const (
	cellPin      = iota // 固定
	cellCopy            // 复制
	cellSettings        // 打开设置
	cellClose           // 关闭
	cellCount
)

func newPanel(ov *Overlay) *Panel {
	cfg := ov.cfg.Load()
	p := &Panel{ov: ov, sc: ov.Scale, hover: -1, motion: win32.MotionEnabled()}
	p.width = p.sc.Px(float64(cfg.PanelWidth))
	p.padX = p.sc.Px(theme.PadL)
	p.barW = p.sc.Px(3)
	p.gap = p.sc.Px(10)
	p.measure() // textX / availTrans：按状态算，之后每次排版、折行前都会重算
	p.availOrig = p.width - 2*p.padX - 2*p.sc.Px(10)
	p.font = p.sc.Font(theme.SizeTranslation, false)
	p.origFont = p.sc.Font(theme.SizeBody, false)
	p.win = p.newWindow()
	p.fl = newFloater(p.win, p.sc.Px(theme.RadiusPopover), p.sc.Px(theme.ShadowBlur), p.sc.Px(theme.ShadowOffsetY))
	return p
}

// newWindow 面板每次显示都新建窗口（关掉时销毁）。WS_EX_NOACTIVATE 在创建时就带上：
// 窗口上屏那一瞬间就会抢焦点，事后再设就晚了。
func (p *Panel) newWindow() *win32.Window {
	return &win32.Window{
		OnRender:     p.render,
		OnMouseDown:  p.mouseDown,
		OnMouseUp:    p.mouseUp,
		OnMouseMove:  p.mouseMove,
		OnMouseLeave: p.mouseLeave,
		OnWheel:      p.wheel,
		OnTimer:      p.timer,
	}
}

// Visible 面板是否显示着。
func (p *Panel) Visible() bool { return p.visible }

// Pinned 面板是否被钉住。
func (p *Panel) Pinned() bool { return p.pinned }

// Handle 主体窗口的句柄；面板没显示时为 0。
func (p *Panel) Handle() win32.HWND { return p.win.Handle() }

// CellRect 操作栏第 i 格在窗口里的位置（客户区坐标）。端到端测试往窗口里投鼠标消息时用。
func (p *Panel) CellRect(i int) [4]int {
	if i < 0 || i >= len(p.cells) {
		return [4]int{}
	}
	return p.cells[i]
}

// SpeakRect 喇叭在窗口里的位置（客户区坐标）：which 为 1 是译文的、2 是原文的；没有就是全零。
// 端到端测试往窗口里投鼠标消息时用。
func (p *Panel) SpeakRect(which int) [4]int {
	switch which {
	case 1:
		return p.speakTransRect
	case 2:
		return p.speakOrigRect
	}
	return [4]int{}
}

// SpeakRect 喇叭在窗口里的位置（客户区坐标）：which 为 1 是译文的、2 是原文的；没有就是全零。
// 端到端测试往窗口里投鼠标消息时用。
// maxLines 最多显示多少行：面板所在那块屏的高度的 58%——不同分辨率的机器自动适配。
//
// 出结果时按面板要出现的位置算一次（anchor），之后一直用这个值。多显示器的屏幕高度不一样时，
// 鼠标挪到另一块屏上再滚轮，要是每次现算，上限会变，滚动位置就成了负数。
func (p *Panel) maxLines() int {
	if p.maxN > 0 {
		return p.maxN
	}
	return p.linesIn(win32.WorkAreaCursor())
}

// anchor 记下面板要出现的位置：按那块屏算行数上限。
func (p *Panel) anchor(x, y int) {
	p.maxN = p.linesIn(win32.WorkAreaAt(x, y))
}

func (p *Panel) linesIn(_, t, _, b int) int {
	lineH := p.lineH()
	if lineH <= 0 {
		lineH = 24
	}
	return clamp(int(float64(b-t)*0.58)/lineH, 8, 40)
}

// lineH 译文一行的步进：字体的行高再多留一点行距，读起来才不挤。
func (p *Panel) lineH() int { return p.font.LineH() + p.sc.Px(4) }

// setBody 整段折行；超出可视高度就让滚轮滚，不再截断。返回是否需要滚动。
func (p *Panel) setBody(text string, keepFull bool) bool {
	if keepFull {
		p.fullText = text
	}
	p.font = p.sc.FontForText(text, theme.SizeTranslation, false)
	p.measure()
	p.lines, _ = WrapText(text, FontMeasure(p.font), p.availTrans, 0)
	p.scroll = 0
	p.scrollable = len(p.lines) > p.maxLines()
	return p.scrollable
}

// setOrig 原文最多显示 3 行，多出的以省略号结尾。
func (p *Panel) setOrig(text string) {
	p.origFont = p.sc.FontForText(text, theme.SizeBody, false)
	// 有小喇叭时整块给喇叭让出一格宽度，这样各行左边缘对齐
	avail := p.availOrig
	if p.result != nil && p.result.OrigLang != "" {
		avail -= p.sc.Px(14) + p.sc.Px(8)
	}
	p.origLines, _ = WrapText(text, FontMeasure(p.origFont), avail, 3)
}

// ---------------------------------------------------------------- 三种状态
func (p *Panel) renderLoading(x, y int, srcHint, target string) {
	p.prepareLoading(x, y, srcHint, target)
	p.settle(x, y)
}

func (p *Panel) prepareLoading(x, y int, srcHint, target string) {
	p.anchor(x, y)
	p.state = stateLoading
	p.fullText, p.last, p.result = "", nil, nil
	p.emptyResult = false
	p.speaking = 0
	p.barColor = theme.Current().AccentInk
	p.body = ""
	p.lines, p.origLines = nil, nil
	p.footL, p.footR = "", ""
	p.copyDisabled, p.copyDone = true, false
	if srcHint == "" {
		srcHint = "自动识别"
	}
	p.meta = translate.LangDisplay(srcHint) + " → " + translate.LangDisplay(target)
}

func (p *Panel) renderResult(x, y int, res PanelResult, original string) {
	p.prepareResult(x, y, res, original)
	p.settle(x, y)
}

func (p *Panel) prepareResult(x, y int, res PanelResult, original string) {
	p.anchor(x, y)
	p.state = stateResult
	p.last = nil
	if res.CanSwap {
		p.last = &swapInfo{x: x, y: y, text: original, target: res.Target, fromOCR: res.FromOCR}
	}
	p.meta = translate.LangDisplay(res.Src) + " → " + translate.LangDisplay(res.Target)
	p.barColor = theme.Current().AccentInk
	body := strings.TrimSpace(res.Text)
	p.emptyResult = body == ""
	if body == "" {
		body = "（空）" // 占位符：别拿它去朗读
	}
	p.body = body
	scrollable := p.setBody(body, true)
	p.origText = strings.Join(strings.Fields(original), " ")
	resCopy := res
	p.result = &resCopy
	p.setOrig(p.origText)

	bits := []string{res.Label}
	if res.Usage != nil && res.Usage.Total > 0 {
		bits = append(bits, comma(res.Usage.Total)+" tokens")
	}
	if res.Elapsed > 0 {
		bits = append(bits, fmt.Sprintf("%.2fs", res.Elapsed))
	}
	if scrollable {
		bits = append(bits, "滚轮查看全部")
	}
	if res.Truncated {
		bits = append(bits, "原文过长")
	}
	if res.Same {
		bits = append(bits, "译文≈原文")
	}
	p.footL = strings.Join(bits, " · ") + "    Esc 关闭"
	if today := usage.Today(); today > 0 {
		p.footR = "今日 " + comma(today)
	} else {
		p.footR = ""
	}
	p.copyDisabled, p.copyDone = false, false
}

func (p *Panel) renderError(x, y int, msg string) {
	p.prepareError(x, y, msg)
	p.settle(x, y)
}

func (p *Panel) prepareError(x, y int, msg string) {
	p.anchor(x, y)
	p.state = stateError
	p.meta = "出错了"
	p.barColor = theme.Current().Danger
	p.fullText, p.last, p.result = "", nil, nil
	p.emptyResult = false
	p.speaking = 0
	p.body = msg
	p.setBody(msg, false)
	p.origLines = nil
	p.footL, p.footR = "Esc 关闭", ""
	p.copyDisabled, p.copyDone = true, false
}

// hide 关掉面板。钉住状态、拖过的位置都不保留，下次是新面板。
func (p *Panel) hide() {
	p.stopAnim()
	p.cancelTip()
	p.win.KillTimer(timerCopy)
	p.fl.destroy()
	p.win = p.newWindow()
	p.fl = newFloater(p.win, p.sc.Px(theme.RadiusPopover), p.sc.Px(theme.ShadowBlur), p.sc.Px(theme.ShadowOffsetY))
	p.visible, p.pinned, p.dragging = false, false, false
	p.hover, p.hoverSwap, p.hoverOrig, p.hoverTrans, p.speaking = -1, false, false, false, 0
	p.last, p.result = nil, nil
	p.glow = [cellCount]float32{}
	p.swapGlow, p.origGlow, p.transGlow, p.pinTint, p.speakTint, p.copyTint, p.origTint = 0, 0, 0, 0, 0, 0, 0
	p.speakOrigRect, p.speakTransRect = [4]int{}, [4]int{}
}

// ---------------------------------------------------------------- 布局
// layout 按内容算出各部分的位置和窗口高度。
func (p *Panel) layout() int {
	s := p.sc
	p.measure()
	headTop, headH := s.Px(14), s.Px(32)

	// 操作栏：四个 32×32 的格子拼成的胶囊，贴在右边
	barW := headH * cellCount
	barX := p.width - p.padX - barW
	for i := range p.cells {
		p.cells[i] = [4]int{barX + i*headH, headTop, barX + (i+1)*headH, headTop + headH}
	}

	// 语言对后面的 ⇄：画出来 12px，点击区 24px
	fMeta := s.Font(theme.SizeMeta, false)
	ic, hit := s.Px(14), s.Px(24)
	sx := p.padX + fMeta.Width(p.meta) + s.Px(8)
	p.swapRect = [4]int{sx, headTop + (headH-ic)/2, sx + ic, headTop + (headH+ic)/2}
	p.swapHit = [4]int{sx + ic/2 - hit/2, headTop + headH/2 - hit/2, sx + ic/2 + hit/2, headTop + headH/2 + hit/2}
	p.headB = headTop + headH

	p.transY = p.headB + s.Px(8)
	p.skel = nil
	switch p.state {
	case stateLoading:
		// 占位条照着结果的布局摆：两条译文、一条原文
		sh, g, pad := s.Px(14), s.Px(10), s.Px(10)
		p.transH = 2*sh + g
		oy := p.transY + p.transH + s.Px(theme.PadM)
		p.origRect = [4]int{p.padX, oy, p.width - p.padX, oy + 2*pad + sh}
		avail := float64(p.availTrans)
		p.skel = [][4]int{
			{p.textX, p.transY + s.Px(3), p.textX + int(avail*0.9), p.transY + s.Px(3) + sh},
			{p.textX, p.transY + s.Px(3) + sh + g, p.textX + int(avail*0.56), p.transY + s.Px(3) + sh + g + sh},
			{p.origRect[0] + pad, p.origRect[1] + pad, p.origRect[0] + pad + int(avail*0.6), p.origRect[1] + pad + sh},
		}
	default:
		shown := min(len(p.lines), p.maxLines())
		p.transH = max(0, shown*p.lineH()-(p.lineH()-p.font.LineH()))
	}

	bottom := p.transY + p.transH
	p.speakOrigRect, p.speakTransRect = [4]int{}, [4]int{} // 只有结果里才有喇叭，别的状态每次排版都清掉
	if p.state == stateResult {                            // 译文第一行左边的小喇叭，和原文块的那个排在同一列
		sic := s.Px(14)
		x := p.padX + s.Px(10)
		p.speakTransRect = [4]int{x, p.transY + (p.lineH()-sic)/2, x + sic, p.transY + (p.lineH()+sic)/2}
	}
	if p.state != stateLoading {
		p.origRect = [4]int{}
	} else {
		bottom = p.origRect[3] // 占位的原文块
	}
	if len(p.origLines) > 0 {
		pad := s.Px(10)
		y := bottom + s.Px(theme.PadM)
		p.origRect = [4]int{p.padX, y, p.width - p.padX, y + 2*pad + len(p.origLines)*p.origFont.LineH()}
		if p.origSpeakable() {
			sic := s.Px(14)
			p.speakOrigRect = [4]int{p.padX + pad, y + pad + (p.origFont.LineH()-sic)/2,
				p.padX + pad + sic, y + pad + (p.origFont.LineH()+sic)/2}
		}
		bottom = p.origRect[3]
	}
	p.footY = 0
	if p.footL != "" || p.footR != "" {
		p.footY = bottom + s.Px(theme.PadM)
		bottom = p.footY + fMeta.LineH()
	}
	return bottom + s.Px(theme.PadL)
}

// measure 译文（或错误信息）的文字从哪里开始、能占多宽。
//
// 结果里第一行左边要放小喇叭：整段文字给喇叭让出一格，各行左边缘才对得齐，也让它和下面原文块的文字
// 排在同一列上。出错时没有喇叭，文字紧挨着那道竖线。加载中的占位条照结果的排法摆，出结果时就不跳。
func (p *Panel) measure() {
	p.textX = p.padX + p.barW + p.gap
	if p.state != stateError {
		p.textX = p.padX + p.sc.Px(10) + p.sc.Px(14) + p.sc.Px(8)
	}
	p.availTrans = p.width - p.padX - p.textX
}

// measure 译文（或错误信息）的文字从哪里开始、能占多宽。
//
// 结果里第一行左边要放小喇叭：整段文字给喇叭让出一格，各行左边缘才对得齐，也让它和下面原文块的文字
// 排在同一列上。出错时没有喇叭，文字紧挨着那道竖线。加载中的占位条照结果的排法摆，出结果时就不跳。
// settle 按内容定尺寸，放在触发点旁边，避开屏幕边缘。
func (p *Panel) settle(x, y int) {
	h := p.layout()
	l, t, r, b := win32.WorkAreaAt(x, y)
	gap := p.sc.Px(6)
	px, py := x+gap, y+gap
	if px+p.width > r-p.sc.Px(8) {
		px = r - p.width - p.sc.Px(8)
	}
	if py+h > b-p.sc.Px(8) {
		py = y - h - gap - p.sc.Px(10) // 下面放不下就翻到上面
	}
	px, py = max(l+p.sc.Px(8), px), max(t+p.sc.Px(8), py)
	p.rect = [4]int{px, py, px + p.width, py + h}

	if !p.fl.live() {
		if !p.fl.create(px, py, p.width, h) {
			logging.Log("面板窗口创建失败")
			return
		}
		// 第一次出现：从全透明、稍低一点的位置浮上来
		p.visX, p.visY, p.visH = float32(px), float32(py), float32(h)
		p.alpha = 0
		if p.motion {
			p.visY += float32(p.sc.Px(5))
		}
	}
	// 已经开着（正在翻译 → 出结果）：窗口从现在显示着的位置和高度长到 rect，visX / visY / visH 保持当前值
	p.visible = true
	p.shimmerT = time.Now()
	p.cancelTip() // 位置、尺寸变了，之前那条提示不能再留着
	p.startAnim()
	p.render()
	p.ov.publish(func(hs *HitState) { hs.Panel = &p.rect; hs.PanelPinned = p.pinned })
}

// ---------------------------------------------------------------- 绘制
// render 画一帧并贴上屏：窗口此刻的高度是 visH（展开动画中比最终高度小），
// 内容按最终布局画，画布外的部分自然就裁掉了。
func (p *Panel) render() {
	if !p.fl.live() {
		return
	}
	h := int(math.Round(float64(p.visH)))
	if h < 1 {
		h = 1
	}
	c := win32.NewCanvas(p.width, h)
	if c == nil {
		return
	}
	defer c.Free()
	p.paint(c)
	px := c.Pixels()
	if p.state == stateLoading {
		p.shimmer(px, p.width, h)
	}
	x, y := int(math.Round(float64(p.visX))), int(math.Round(float64(p.visY)))
	if err := p.fl.presentPixels(c, px, x, y, clamp(int(p.alpha+0.5), 0, 255)); err != nil && p.presentErr == nil {
		p.presentErr = err
		logging.Log("面板贴不上屏：%v", err)
	}
}

func (p *Panel) paint(c *win32.Canvas) {
	T := theme.Current()
	s := p.sc
	c.Clear(T.Raised)
	p.paintHeader(c, T)
	switch p.state {
	case stateLoading:
		c.FillRoundRect(p.origRect[0], p.origRect[1], p.origRect[2]-p.origRect[0], p.origRect[3]-p.origRect[1], s.Px(8), T.Inset)
		for _, r := range p.skel {
			c.FillRoundRect(r[0], r[1], r[2]-r[0], r[3]-r[1], s.Px(4), T.Skeleton)
		}
	case stateError:
		c.FillRoundRect(p.padX, p.transY+s.Px(3), p.barW, max(1, p.transH-s.Px(6)), s.Px(2), p.barColor)
		p.paintLines(c, T.Text)
	default:
		// 正在读译文：译文这一块垫一层强调色的淡底，一眼看得出在读哪一段
		if p.speakTint > 0.02 && p.transH > 0 {
			c.FillRoundRect(p.padX-s.Px(8), p.transY-s.Px(4), p.width-2*p.padX+2*s.Px(8), p.transH+2*s.Px(8), s.Px(8), scaleAlpha(T.Selected, p.speakTint))
		}
		c.FillRoundRect(p.padX, p.transY+s.Px(3), p.barW, max(1, p.transH-s.Px(6)), s.Px(2), p.barColor)
		paintable := T.Text
		if p.emptyResult {
			paintable = T.Text3
		}
		p.paintLines(c, paintable)
		p.paintSpeaker(c, T, p.speakTransRect, p.hoverTrans, p.transGlow, p.speaking == 1, p.transSpeakable())
		if p.scrollable {
			p.paintScrollbar(c, T)
		}
		if len(p.origLines) > 0 {
			c.FillRoundRect(p.origRect[0], p.origRect[1], p.origRect[2]-p.origRect[0], p.origRect[3]-p.origRect[1], s.Px(8), T.Inset)
			if p.origTint > 0.02 { // 正在读原文：这一块染上强调色的淡底
				c.FillRoundRect(p.origRect[0], p.origRect[1], p.origRect[2]-p.origRect[0], p.origRect[3]-p.origRect[1], s.Px(8), scaleAlpha(T.Selected, p.origTint))
			}
			p.paintOrig(c, T)
		}
	}
	if p.footY > 0 {
		f := s.Font(theme.SizeMeta, false)
		c.Text(p.footL, f, T.Text3, p.padX, p.footY)
		c.TextRight(p.footR, f, T.Text3, p.padX, p.footY, p.width-2*p.padX, f.LineH())
	}
}

func (p *Panel) paintHeader(c *win32.Canvas, T *theme.Palette) {
	s := p.sc
	f := s.Font(theme.SizeMeta, false)
	col := T.Text2
	if p.state == stateError {
		col = T.Danger
	}
	top, h := p.cells[0][1], p.cells[0][3]-p.cells[0][1]
	c.Text(p.meta, f, col, p.padX, top+(h-f.LineH())/2)
	if p.last != nil {
		if p.swapGlow > 0.02 {
			c.FillRoundRect(p.swapHit[0], p.swapHit[1], p.swapHit[2]-p.swapHit[0], p.swapHit[3]-p.swapHit[1],
				(p.swapHit[3]-p.swapHit[1])/2, scaleAlpha(T.Hover, p.swapGlow))
		}
		ic := p.swapRect[2] - p.swapRect[0]
		if bm := GlyphIcon(GlyphSwap, theme.Mix(T.Text3, T.AccentInk, float64(q(p.swapGlow))), ic); bm != nil {
			c.DrawBitmap(bm, p.swapRect[0], p.swapRect[1])
		}
	}
	p.paintActions(c, T)
}

// paintLines 译文正文（或错误信息），按滚动位置取要显示的行。
func (p *Panel) paintLines(c *win32.Canvas, color win32.Color) {
	lineH := p.lineH()
	p.scroll = clamp(p.scroll, 0, max(0, len(p.lines)-p.maxLines())) // 保险：怎么算都不能让下标变成负的
	shown := min(len(p.lines)-p.scroll, p.maxLines())
	for i := 0; i < shown; i++ {
		c.Text(p.lines[p.scroll+i], p.font, color, p.textX, p.transY+i*lineH+(lineH-p.font.LineH())/2)
	}
}

// paintScrollbar 正文比可视高度长时，贴着右边一条细滚动条：看得见还剩多少。
func (p *Panel) paintScrollbar(c *win32.Canvas, T *theme.Palette) {
	total, shown := len(p.lines), min(len(p.lines), p.maxLines())
	if total <= shown || p.transH <= 0 {
		return
	}
	s := p.sc
	thumb := max(s.Px(28), p.transH*shown/total)
	y := p.transY + (p.transH-thumb)*p.scroll/(total-shown)
	c.FillRoundRect(p.width-s.Px(8), p.transY, s.Px(3), p.transH, s.Px(2), scaleAlpha(T.Hairline, 1.6))
	c.FillRoundRect(p.width-s.Px(8), y, s.Px(3), thumb, s.Px(2), T.Text3.WithAlpha(150))
}

// paintOrig 原文那一块：凹进去的面上，第一行左边是小喇叭。
func (p *Panel) paintOrig(c *win32.Canvas, T *theme.Palette) {
	pad := p.sc.Px(10)
	x := p.origRect[0] + pad
	if p.origSpeakable() {
		x += p.sc.Px(14) + p.sc.Px(8)
	}
	for i, ln := range p.origLines {
		c.Text(ln, p.origFont, T.Text2, x, p.origRect[1]+pad+i*p.origFont.LineH())
	}
	// 原文左边的小喇叭
	if !p.origSpeakable() {
		return
	}
	p.paintSpeaker(c, T, p.speakOrigRect, p.hoverOrig, p.origGlow, p.speaking == 2, true)
}

// origSpeakable 结果里有原文（不是视觉模型那种"没有原文"的占位）才能读原文。
func (p *Panel) origSpeakable() bool {
	return p.state == stateResult && p.result != nil && p.result.OrigLang != ""
}

// transSpeakable 有译文可读：空结果的占位符（"（空）"）不读。
func (p *Panel) transSpeakable() bool {
	return p.state == stateResult && p.result != nil && p.fullText != "" && !p.emptyResult
}

// paintSpeaker 一个小喇叭。正在读的那一个换成"静音"图标（点一下就是停），没有东西可读的画成灰色。
// 译文、原文的两个喇叭都走这里，长得才一样。
func (p *Panel) paintSpeaker(c *win32.Canvas, T *theme.Palette, r [4]int, hover bool, glow float32, playing, enabled bool) {
	if r[2] <= r[0] {
		return
	}
	col := T.Text3
	switch {
	case playing:
		col = T.AccentInk
	case !enabled:
		col = T.TextDisabled
	case hover:
		col = T.Text
	}
	if glow > 0.02 {
		hit := p.sc.Px(24)
		cx, cy := (r[0]+r[2])/2, (r[1]+r[3])/2
		c.FillRoundRect(cx-hit/2, cy-hit/2, hit, hit, hit/2, scaleAlpha(T.Hover, glow))
	}
	g := GlyphVolume
	if playing {
		g = GlyphMute
	}
	if bm := GlyphIcon(g, col, r[2]-r[0]); bm != nil {
		c.DrawBitmap(bm, r[0], r[1])
	}
}

// paintActions 固定 / 复制 / 设置 / 关闭 四合一的分组按钮。
func (p *Panel) paintActions(c *win32.Canvas, T *theme.Palette) {
	x0, y := p.cells[0][0], p.cells[0][1]
	cell, h := p.cells[0][2]-p.cells[0][0], p.cells[0][3]-p.cells[0][1]
	w := cell * len(p.cells)
	// 胶囊：比面板底色低一层的底 + 一圈描边（先画描边色，再在里面盖上底色）
	c.FillRoundRect(x0, y, w, h, h/2, T.Hairline)
	c.FillRoundRect(x0+1, y+1, w-2, h-2, h/2-1, theme.Blend(T.Raised, T.Inset))

	ic := p.sc.Px(16)
	for i := range p.cells {
		cx := p.cells[i][0]
		tint := float32(0)
		switch i {
		case cellPin:
			tint = p.pinTint
		case cellCopy:
			tint = p.copyTint
		}
		if g := p.glow[i]; g > 0.02 {
			c.FillRoundRect(cx+2, y+2, cell-4, h-4, (h-4)/2, scaleAlpha(T.Hover, g))
		}
		if tint > 0.02 {
			c.FillRoundRect(cx+2, y+2, cell-4, h-4, (h-4)/2, scaleAlpha(T.Selected, tint))
		}
		base := theme.Mix(T.Text2, T.Text, float64(q(p.glow[i])))
		draw := func(g rune, col win32.Color) {
			if bm := GlyphIcon(g, col, ic); bm != nil {
				c.DrawBitmap(bm, cx+(cell-ic)/2, y+(h-ic)/2)
			}
		}
		switch i {
		case cellSettings:
			draw(GlyphSettings, base)
		case cellPin: // 固定：空心的图钉 → 实心的图钉
			if p.pinTint < 0.98 {
				draw(GlyphPin, scaleAlpha(base, 1-q(p.pinTint)))
			}
			if p.pinTint > 0.02 {
				draw(GlyphPinned, scaleAlpha(T.AccentInk, q(p.pinTint)))
			}
		case cellCopy: // 复制
			switch {
			case p.copyDone:
				draw(GlyphCheck, T.Success)
			case p.copyDisabled:
				draw(GlyphCopy, T.TextDisabled)
			default:
				draw(GlyphCopy, base)
			}
		default: // 关闭
			draw(GlyphClose, base)
		}
	}
}

// scaleAlpha 带透明度的颜色，透明度再乘一个系数（0-1）。
func scaleAlpha(col win32.Color, f float32) win32.Color {
	a := int(uint32(col>>24)) * clamp(int(f*16+0.5), 0, 16) / 16
	return col.WithAlpha(uint8(clamp(a, 0, 255)))
}

// q 把 0-1 的连续量分成 16 档：图标按颜色缓存，分档之后缓存里最多十几份。
func q(v float32) float32 { return float32(clamp(int(v*16+0.5), 0, 16)) / 16 }

// shimmer 加载中的占位条上扫过一道高光，每 1.2 秒从左到右走一遍。直接改读出来的像素。
func (p *Panel) shimmer(px []uint32, w, h int) {
	if !p.motion || len(px) < w*h {
		return
	}
	T := theme.Current()
	period := 1200 * time.Millisecond
	phase := float64(time.Since(p.shimmerT)%period) / float64(period)
	bw := float64(p.sc.Px(28))
	bx := -2*bw + phase*float64(w+4*p.sc.Px(28))
	for i, r := range p.skel {
		bg := T.Raised
		if i == 2 {
			bg = theme.Blend(T.Raised, T.Inset) // 原文那一条在凹面里，底色不一样
		}
		base := theme.Blend(bg, T.Skeleton)
		hi := theme.Blend(base, T.Shimmer)
		rw, rh, rad := r[2]-r[0], r[3]-r[1], p.sc.Px(4)
		for y := max(r[1], 0); y < r[3] && y < h; y++ {
			for x := r[0]; x < r[2]; x++ {
				if roundedCoverage(x-r[0], y-r[1], rw, rh, rad) < 0.5 {
					continue
				}
				d := (float64(x) - bx) / bw
				t := math.Exp(-d * d) // 高光的截面是钟形
				if t < 0.02 {
					continue
				}
				px[y*w+x] = uint32(theme.Mix(base, hi, t)) | 0xFF000000
			}
		}
	}
}

// SetSpeaking 由外部告诉面板：现在在读哪一块（0 没在读，1 译文，2 原文）。
func (p *Panel) SetSpeaking(which int) {
	if p.speaking != which {
		p.speaking = which
		p.redraw()
		p.refreshTip()
	}
}

// SpeakInfo 要朗读的文字和语言：which 为 1 是译文、2 是原文。
func (p *Panel) SpeakInfo(which int) (text, lang string, ok bool) {
	if p.state != stateResult || p.result == nil {
		return "", "", false
	}
	if which == 2 {
		if p.origText == "" || p.result.OrigLang == "" {
			return "", "", false
		}
		return p.origText, p.result.OrigLang, true
	}
	return p.fullText, p.result.SpeakLang, p.fullText != "" && !p.emptyResult // 空译文别把占位符读出来
}

// AutoSpeak 出结果后要不要自动朗读译文。
func (p *Panel) AutoSpeak() bool {
	return p.state == stateResult && p.result != nil && p.result.AutoSpeak
}

// Speaking 现在是否在读：0 没在读，1 译文，2 原文。
func (p *Panel) Speaking() int { return p.speaking }

// ---------------------------------------------------------------- 动效
// redraw 状态变了：重画一帧；有东西还在动的话让定时器接着推。
func (p *Panel) redraw() {
	if !p.fl.live() {
		return
	}
	if p.motion {
		p.startAnim()
	} else {
		p.win.Invalidate()
	}
}

func (p *Panel) startAnim() {
	if p.animOn || !p.fl.live() {
		return
	}
	p.animOn = true
	p.lastTick = time.Now()
	p.win.SetTimer(timerAnim, theme.FrameMS)
}

func (p *Panel) stopAnim() {
	if p.animOn {
		p.animOn = false
		p.win.KillTimer(timerAnim)
	}
}

func (p *Panel) timer(id uintptr) {
	switch id {
	case timerAnim:
		p.tick()
	case timerCopy:
		p.win.KillTimer(timerCopy)
		p.copyDone = false
		p.redraw()
	case timerTip:
		p.tipFired()
	}
}

// tick 动效的一帧：每个在动的量向各自的目标靠近一点，全到位了就停掉定时器。
// 用指数逼近（时间常数 50ms，约 150ms 走完 95%）：起步快、收尾轻，看着像有阻尼的弹簧。
func (p *Panel) tick() {
	if !p.fl.live() {
		return
	}
	now := time.Now()
	dt := now.Sub(p.lastTick).Seconds()
	p.lastTick = now
	if dt <= 0 || dt > 0.1 {
		dt = theme.FrameMS / 1000.0
	}
	k := float32(1 - math.Exp(-dt/0.05))
	if !p.motion {
		k = 1
	}
	busy := false
	busy = approach(&p.alpha, 255, k, 1) || busy
	busy = approach(&p.visX, float32(p.rect[0]), k, 0.3) || busy
	busy = approach(&p.visY, float32(p.rect[1]), k, 0.3) || busy
	busy = approach(&p.visH, float32(p.rect[3]-p.rect[1]), k, 0.3) || busy
	for i := range p.glow {
		busy = approach(&p.glow[i], flag(i == p.hover), k, 0.02) || busy
	}
	busy = approach(&p.swapGlow, flag(p.hoverSwap), k, 0.02) || busy
	busy = approach(&p.origGlow, flag(p.hoverOrig), k, 0.02) || busy
	busy = approach(&p.transGlow, flag(p.hoverTrans), k, 0.02) || busy
	busy = approach(&p.pinTint, flag(p.pinned), k, 0.02) || busy
	busy = approach(&p.speakTint, flag(p.speaking == 1), k, 0.02) || busy
	busy = approach(&p.origTint, flag(p.speaking == 2), k, 0.02) || busy
	busy = approach(&p.copyTint, flag(p.copyDone), k, 0.02) || busy
	if p.state == stateLoading {
		busy = true // 高光一直在扫
	}
	if busy {
		p.render()
		return
	}
	p.stopAnim()
}

// approach 把 v 向 target 推进比例 k；已经到位（差距小于 eps）就直接落上去，返回"还在动"。
func approach(v *float32, target, k, eps float32) bool {
	d := target - *v
	if d < eps && d > -eps {
		*v = target
		return false
	}
	*v += d * k
	return true
}

func flag(b bool) float32 {
	if b {
		return 1
	}
	return 0
}

// ---------------------------------------------------------------- 鼠标
func (p *Panel) cellAt(x, y int) int {
	for i, r := range p.cells {
		if PointIn(&r, x, y) {
			return i
		}
	}
	return -1
}

func (p *Panel) mouseDown(x, y int, button int) {
	if button != win32.ButtonLeft { // 只认左键：右键面板不该触发复制、关闭
		return
	}
	p.cancelTip()
	switch {
	case PointIn(&p.swapHit, x, y) && p.last != nil:
		if p.ov.OnSwap != nil {
			p.ov.OnSwap(p.last.x, p.last.y, p.last.text, p.last.target, p.last.fromOCR)
		}
	case PointIn(&p.speakTransRect, x, y) && p.transSpeakable():
		if p.ov.OnSpeak != nil {
			p.ov.OnSpeak(1)
		}
	case PointIn(&p.speakOrigRect, x, y) && p.origSpeakable():
		if p.ov.OnSpeak != nil {
			p.ov.OnSpeak(2)
		}
	case p.cellAt(x, y) >= 0:
		switch p.cellAt(x, y) {
		case cellPin:
			p.pinned = !p.pinned
			p.ov.publish(func(hs *HitState) { hs.PanelPinned = p.pinned })
		case cellCopy:
			p.copy()
		case cellSettings:
			// 面板是置顶的，留着会盖住设置窗口
			p.ov.closePanel()
			if p.ov.OnSettings != nil {
				p.ov.OnSettings()
			}
			return
		default:
			p.ov.closePanel()
			return
		}
		p.redraw()
	case y < p.headB:
		// 拖头部移动窗口
		p.dragging = true
		p.dragX0, p.dragY0 = win32.CursorPos()
		p.winX0, p.winY0 = p.rect[0], p.rect[1]
	}
}

func (p *Panel) mouseUp(_, _ int, _ int) { p.dragging = false }

func (p *Panel) mouseMove(x, y int) {
	if p.dragging {
		cx, cy := win32.CursorPos()
		nx, ny := p.winX0+cx-p.dragX0, p.winY0+cy-p.dragY0
		p.rect = [4]int{nx, ny, nx + p.width, ny + p.rect[3] - p.rect[1]}
		p.visX, p.visY = float32(nx), float32(ny)
		p.fl.moveTo(nx, ny)
		// 立刻更新命中矩形：拖完之后点在面板外面才关得掉（Python 版这里用的是旧矩形）
		p.ov.publish(func(hs *HitState) { hs.Panel = &p.rect })
		return
	}
	cell, overSwap := p.cellAt(x, y), PointIn(&p.swapHit, x, y) && p.last != nil
	overOrig := PointIn(&p.speakOrigRect, x, y) && p.origSpeakable()
	overTrans := PointIn(&p.speakTransRect, x, y) && p.transSpeakable()
	if cell != p.hover || overSwap != p.hoverSwap || overOrig != p.hoverOrig || overTrans != p.hoverTrans {
		p.hover, p.hoverSwap, p.hoverOrig, p.hoverTrans = cell, overSwap, overOrig, overTrans
		p.redraw()
		p.armTip()
	}
	if cell >= 0 || overSwap || overOrig || overTrans || y < p.headB {
		p.win.SetCursor(win32.IDC_HAND)
	} else {
		p.win.SetCursor(win32.IDC_ARROW)
	}
}

func (p *Panel) mouseLeave() {
	// 只清悬停，不动 dragging：按住拖动的时候光标一步迈出窗口也会收到 WM_MOUSELEAVE，
	// 在这儿结束拖动的话，快速往上拖面板拖到一半就不跟了。拖动由松开鼠标结束。
	p.hover, p.hoverSwap, p.hoverOrig, p.hoverTrans = -1, false, false, false
	p.cancelTip()
	p.redraw()
}

// wheel 滚轮：正文超出可视行数时滚动。
func (p *Panel) wheel(delta int, _, _ int) {
	if !p.scrollable {
		return
	}
	// 触控板、高分辨率滚轮一次给不到 120：零头攒着，攒够一格再滚
	p.wheelAcc += delta
	steps := p.wheelAcc / 120
	p.wheelAcc -= steps * 120
	next := clamp(p.scroll-steps, 0, max(0, len(p.lines)-p.maxLines()))
	if next == p.scroll {
		return
	}
	p.scroll = next
	p.win.Invalidate()
}

// copy 复制完整译文（不是折行后的），图标变对勾 1.3 秒。
func (p *Panel) copy() {
	text := strings.TrimSpace(p.fullText)
	if text == "" {
		return
	}
	if win32.SetClipboardText(text) {
		p.copyDone = true
		p.win.SetTimer(timerCopy, 1300)
		p.redraw()
	}
}

// DumpPNG 把面板按当前内容画出来存成 PNG（调试和预览用）：只有主体，不含投影。
func (p *Panel) DumpPNG(path string) error {
	h := p.layout()
	c := win32.NewCanvas(p.width, h)
	if c == nil {
		return errNoCanvas
	}
	defer c.Free()
	p.paint(c)
	return saveOpaquePNG(path, c.Pixels(), p.width, h)
}

var errNoCanvas = errors.New("建不了画布")

// comma 给数字加千分位：12345 → 12,345（页脚和 Python 版写法一致）。
func comma(n int) string {
	neg := n < 0
	if neg {
		n = -n
	}
	digits := strconv.Itoa(n)
	for i := len(digits) - 3; i > 0; i -= 3 {
		digits = digits[:i] + "," + digits[i:]
	}
	if neg {
		return "-" + digits
	}
	return digits
}

// PresentError 面板第一次贴不上屏的错误（没有就是 nil）。
func (p *Panel) PresentError() error { return p.presentErr }

// WindowRect 主体窗口此刻在屏幕上的位置。
func (p *Panel) WindowRect() [4]int {
	l, t, r, b := p.win.Rect()
	return [4]int{l, t, r, b}
}
