// Package app 主程序的编排（对应 app.py）：把钩子事件、热键、工作协程和各个浮窗串起来。
package app

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"huaci/internal/capture"
	"huaci/internal/config"
	"huaci/internal/httpx"
	"huaci/internal/logging"
	"huaci/internal/selectx"
	"huaci/internal/theme"
	"huaci/internal/translate"
	"huaci/internal/tts"
	"huaci/internal/ui"
	"huaci/internal/usage"
	"huaci/internal/win32"
)

const wmEvent = win32.WM_APP + 1 // 有新事件在队列里，叫醒 UI 线程

// 取词失败时给用户看的几句话。按原因分开说，别都笼统地说"没读到"。
var (
	msgNoCopy  = "程序没有响应复制\n可能这个程序不允许复制，或者没有划到文字"
	msgNotText = "选中的不是文字\n可能是图片或文件，试试 Ctrl+Alt+S 截屏翻译"
	msgNoText  = "没读到选中的文字\n可能是图片文字，或该程序不允许复制"
)

// App 应用对象。字段分三类：任何线程都能原子访问的、只归 UI 线程的、只归钩子线程的。
type App struct {
	cfg  atomic.Pointer[config.Config]
	busy atomic.Int32 // 在途请求的代号；0 = 空闲。取消时马上让出位子，旧请求的结果靠代号丢弃
	demo bool
	shot string // 演示模式下：把结果面板存成这个 PNG 后退出

	ov       *ui.Overlay
	hooks    *win32.GlobalHooks
	q        chan any
	msgWin   atomic.Pointer[win32.Window] // 隐藏的控制窗口：接收"有新事件"的投递。别的线程会读，所以用原子的
	settings *ui.Settings
	sel      atomic.Pointer[capture.Selector] // 正在框选的截屏层；nil 表示没在框选

	// 只在钩子线程里访问
	swallowUp bool
	lastDrag  time.Time
	dragAt    atomic.Int64 // 上一次划完的时刻（Unix 毫秒）：取词失败时记进日志，看"划完到点气泡隔了多久"

	// 只在 UI 线程访问
	bubbleGen int // 气泡自动隐藏的代数，用来作废过期的定时
	uiGen     int // 面板每关一次加一：带着旧代号的结果直接丢弃，按 Esc 就等于取消
	speakGen  int // 朗读每换一次加一：过期的"退到本地语音"提示不再弹
	tray      *win32.Tray
	onQuit    func()
	onResult  func(translate.Result)
}

// 队列里的事件
type (
	evDrag    struct{ x, y int }
	evDown    struct{ x, y int }
	evBubble  struct{}
	evEsc     struct{}
	evHotkey  struct{ name string }
	evLoading struct{ x, y, gen int }
	evResult  struct {
		x, y, gen int
		res       translate.Result
		orig      string
		fromOCR   bool // 原文来自截屏识别：换向重翻时要带着这个标记
	}
	evError struct {
		x, y, gen int
		msg       string
	}
	evBubbleTick struct{ gen int }
	evIntro      struct{}
	evDemo       struct{}
	evShot       struct{}
	evSpeak      struct{ which int } // 点了喇叭：1 译文、2 原文
	evToast      struct{ text string }
	evTTSState   struct{ playing bool }
)

// Options 启动选项。
type Options struct {
	Demo     bool                   // 演示模式：不装钩子，直接显示一颗气泡和一个结果
	OnQuit   func()                 // 退出前的清理（托盘等）
	Shot     string                 // 演示模式下：结果面板存成这个 PNG 后退出（自动截图用）
	OnResult func(translate.Result) // 每个翻译结果出来时回调（UI 线程）；出错时 OK=false、Error 带原因
}

// New 建应用。配置之后用 SetConfig 替换。
func New(cfg config.Config, opt Options) *App {
	a := &App{demo: opt.Demo, onQuit: opt.OnQuit, onResult: opt.OnResult, shot: opt.Shot, q: make(chan any, 256)}
	c := cfg
	a.cfg.Store(&c)
	httpx.SetManualProxy(cfg.Proxy)
	a.ov = ui.NewOverlay(cfg.BubbleStyle, cfg.PanelWidth)
	a.ov.OnBubbleClick = func() { a.translateNow() }
	a.ov.OnSwap = a.swapDirection
	a.ov.OnSpeak = func(which int) { a.push(evSpeak{which}) }
	a.ov.OnSettings = func() { a.OpenSettings() }
	// 关掉面板就别再读了
	a.ov.OnPanelHidden = func() { a.stopSpeak() }
	// 面板上的关闭和按 Esc 一样算取消
	a.ov.OnPanelClose = func() { a.hidePanel() }
	// 朗读结束的通知来自别的线程，转成事件交给 UI 线程
	tts.OnStateChange = func(playing bool) { a.push(evTTSState{playing}) }
	return a
}

// Overlay 界面宿主（托盘等模块要用）。
func (a *App) Overlay() *ui.Overlay { return a.ov }

// Config 当前配置的快照。
func (a *App) Config() config.Config { return *a.cfg.Load() }

// SetConfig 换一份配置并写盘（设置窗口保存后调用）。
func (a *App) SetConfig(cfg config.Config) {
	cfg = config.Normalize(cfg) // 和写进文件的保持一致
	c := cfg
	a.cfg.Store(&c)
	httpx.SetManualProxy(cfg.Proxy)
	a.ov.SetConfig(cfg.BubbleStyle, cfg.PanelWidth)
	a.syncTray()
	if err := config.Save(cfg); err != nil {
		logging.Log("写配置失败：%v", err)
	}
}

// push 入队并叫醒 UI 线程。队列满了就丢最旧的，绝不阻塞钩子线程。
func (a *App) push(ev any) {
	select {
	case a.q <- ev:
	default:
		select {
		case <-a.q: // 丢掉最旧的一条
		default:
		}
		select {
		case a.q <- ev:
		default:
		}
	}
	if w := a.msgWin.Load(); w != nil {
		w.PostMsg(wmEvent, 0, 0)
	}
}

// ---------------------------------------------------------------- 钩子线程
func (a *App) onHook(ev win32.HookEvent) bool {
	if ev.Type != "key" {
		// 普通按键不记：调试日志会记下你在所有程序里按过的每一个键，这种东西不该落在文件里。
		// 热键被吞掉时下面会另外记一条。
		logging.Debug("event %+v", ev)
	}
	// 框选截屏期间鼠标都归框选窗口管，这里一概不理（划词会弹出气泡、点击会把面板关掉）
	if ev.Type != "key" && a.ov.Hit().Capturing {
		a.swallowUp = false
		return false
	}
	switch ev.Type {
	case "down":
		// 点在气泡上：把这次按下吃掉，等松开了再当作"点了气泡"（见 "up"）。
		// 不吃掉的话点击会穿透到下面的源窗口，源窗口一收到按下就会清掉选区，Ctrl+C 就复制不到了。
		// 不在按下那一刻就翻译：手指还压着的时候就把 Ctrl+C 发出去，程序可能正忙着处理刚划出来的选区。
		if r := a.ov.BubbleRect(); r != nil && ui.PointIn(r, ev.X, ev.Y) {
			a.swallowUp = true
			return true
		}
		a.swallowUp = false
		a.push(evDown{ev.X, ev.Y})
	case "up":
		if a.swallowUp {
			a.swallowUp = false
			// 按下、松开都在气泡上，中间没有拖动，才算点了气泡。
			// 从气泡上开始拖动的不算（那多半是想划新的文字，只是起点落在了气泡上）。
			if r := a.ov.BubbleRect(); ev.Drag < 5 && r != nil && ui.PointIn(r, ev.X, ev.Y) {
				a.push(evBubble{})
			}
			return true
		}
	case "drag_end":
		cfg := a.cfg.Load()
		if !cfg.Bubble {
			return false
		}
		if cfg.BubbleNeedIBeam && !ev.Text {
			return false // 不是在文本区域开始的拖拽（拖窗口/滚动条）
		}
		if time.Since(a.lastDrag) < 50*time.Millisecond {
			return false
		}
		a.lastDrag = time.Now()
		a.dragAt.Store(time.Now().UnixMilli())
		a.push(evDrag{ev.X, ev.Y})
	case "key":
		if ev.Vk == win32.VK_ESCAPE {
			a.push(evEsc{})
			return false // Esc 不吞，前台程序照常收到
		}
		return a.hotkey(ev)
	}
	return false
}

func (a *App) hotkey(ev win32.HookEvent) bool {
	capturing := a.ov.Hit().Capturing
	// Ctrl+Alt+S：截屏翻译（图片、视频里选不中文字的场景）
	if ev.Ctrl && ev.Alt && !ev.Shift && ev.Vk == 'S' {
		if capturing {
			return false
		}
		a.push(evHotkey{"ocr"})
		return true
	}
	if !(ev.Ctrl && ev.Shift) || ev.Alt {
		return false
	}
	switch ev.Vk {
	case 'T':
		if capturing { // 框选期间不响应，否则会报"没读到选中的文字"
			return false
		}
		a.push(evHotkey{"translate"})
	case 'O':
		if capturing {
			return false
		}
		a.push(evHotkey{"settings"})
	case 'Q':
		a.push(evHotkey{"quit"})
	default:
		return false
	}
	return true
}

// ---------------------------------------------------------------- UI 线程
func (a *App) drain() {
	for {
		select {
		case ev := <-a.q:
			a.handle(ev)
		default:
			return
		}
	}
}

func (a *App) handle(ev any) {
	logging.Debug("handle %T", ev)
	switch e := ev.(type) {
	case evBubble:
		a.translateNow()
	case evDrag:
		if a.sel.Load() != nil {
			return // 框选刚结束那一瞬间的拖动事件，不弹气泡
		}
		a.ov.HidePanel()
		a.ov.ShowBubble(e.x, e.y)
		a.scheduleBubbleHide()
	case evDown:
		hit := a.ov.Hit()
		if hit.Bubble != nil && !ui.PointIn(hit.Bubble, e.x, e.y) {
			a.ov.HideBubble()
		}
		if hit.Panel != nil && !hit.PanelPinned && !ui.PointIn(hit.Panel, e.x, e.y) {
			a.hidePanel()
		}
	case evEsc:
		if sel := a.sel.Load(); sel != nil {
			sel.Cancel()
			return
		}
		a.hidePanel()
		a.ov.HideBubble()
	case evHotkey:
		switch e.name {
		case "translate":
			a.translateNow()
		case "ocr":
			a.startCapture()
		case "settings":
			a.OpenSettings()
		case "quit":
			a.Quit()
		}
	case evLoading:
		if e.gen == a.uiGen {
			a.ov.ShowLoading(e.x, e.y, "", a.cfg.Load().Target)
		}
	case evResult:
		if e.gen != a.uiGen {
			logging.Debug("结果已被取消，丢弃")
			return
		}
		if e.res.OK {
			pr := PanelResultOf(e.res, a.cfg.Load(), e.orig)
			pr.FromOCR = e.fromOCR
			a.ov.ShowResult(e.x, e.y, pr, e.orig)
			a.notify(e.res)
			if a.shot != "" {
				time.AfterFunc(500*time.Millisecond, func() { a.push(evShot{}) })
			}
			if a.ov.AutoSpeak() {
				a.push(evSpeak{1})
			}
		} else {
			a.ov.ShowError(e.x, e.y, e.res.Error)
			a.notify(e.res)
		}
	case evError:
		if e.gen == a.uiGen {
			a.ov.ShowError(e.x, e.y, e.msg)
			a.notify(translate.Result{OK: false, Error: e.msg})
		}
	case evSpeak:
		a.toggleSpeak(e.which)
	case evTray:
		switch e.action {
		case win32.TraySettings:
			a.OpenSettings()
		case win32.TrayToggle:
			a.ToggleBubble()
		case win32.TrayAuto:
			a.toggleAutostart()
		case win32.TrayQuit:
			a.Quit()
		}
	case evTrayPromote:
		if a.tray != nil {
			a.tray.Promote()
		}
	case evConfig:
		a.SetConfig(e.cfg)
	case evUI:
		e.fn()
	case evTTSState:
		if !e.playing {
			a.ov.SetSpeaking(0)
		}
	case evToast:
		a.ov.Toast(e.text)
	case evBubbleTick:
		if e.gen == a.bubbleGen {
			a.autoHideBubble()
		}
	case evDemo:
		a.ov.ShowBubble(700, 420)
		a.ov.ShowLoading(700, 420, "en", "zh-CN")
		sample := "DeepSeek Harness is a local-first agent runtime. It keeps your workspace, plugins and model routes under one roof."
		gen := a.uiGen
		go func() {
			t0 := time.Now()
			res := translate.Translate(sample, *a.cfg.Load(), false)
			res.Elapsed = time.Since(t0).Seconds()
			a.push(evResult{x: 700, y: 420, gen: gen, res: res, orig: sample})
		}()
	case evIntro:
		a.ov.Toast("划词译已就绪 · 划词点气泡 · Ctrl+Alt+S 截屏翻译")
	case evShot:
		if err := a.ov.DumpPanel(a.shot); err != nil {
			logging.Log("存面板截图失败：%v", err)
		}
		a.Quit()
	}
}

// notify 把结果交给回调（测试和演示模式靠它知道流程走完了）。
func (a *App) notify(res translate.Result) {
	if a.onResult != nil {
		a.onResult(res)
	}
}

// hidePanel 关掉面板，并让在途的翻译结果作废。
func (a *App) hidePanel() {
	// 正在翻的那次已经作废，不必等它超时：位子马上让出来，可以立刻重试（它的结果会被代号丢弃）
	a.busy.CompareAndSwap(int32(a.uiGen), 0)
	a.bumpGen()
	a.ov.HidePanel()
}

// busyWith 登记一次在途的请求（gen 是它的代号）。已经有请求在途就返回 false。
func (a *App) busyWith(gen int) bool { return a.busy.CompareAndSwap(0, int32(gen)) }

// unbusy 请求结束。只有位子上登记的还是自己时才复位：中间被取消过的话，位子已经是别人的了。
func (a *App) unbusy(gen int) { a.busy.CompareAndSwap(int32(gen), 0) }

// stopSpeak 停掉朗读，并让还没到的朗读提示作废。
func (a *App) stopSpeak() {
	a.bumpSpeakGen()
	tts.Stop()
	a.ov.SetSpeaking(0)
}

// bumpGen 让在途的结果作废。
func (a *App) bumpGen() { a.uiGen++ }

// scheduleBubbleHide 6 秒后自动隐藏气泡。
func (a *App) scheduleBubbleHide() {
	a.bubbleGen++
	gen := a.bubbleGen
	time.AfterFunc(6*time.Second, func() { a.push(evBubbleTick{gen}) })
}

// autoHideBubble 鼠标停在气泡上就先不收、离开后再计时
// （Python 版停在气泡上时定时器不会重新排，气泡会一直留着）。
func (a *App) autoHideBubble() {
	r := a.ov.BubbleRect()
	if r == nil {
		return
	}
	cx, cy := win32.CursorPos()
	if ui.PointIn(r, cx, cy) {
		a.scheduleBubbleHide()
		return
	}
	a.ov.HideBubble()
}

// toggleSpeak 点喇叭：正在读这一块就停，否则开始读。朗读要联网，放到后台去做。
func (a *App) toggleSpeak(which int) {
	if a.ov.SpeakingNow() == which {
		a.bumpSpeakGen()
		tts.Stop()
		a.ov.SetSpeaking(0)
		return
	}
	text, lang, ok := a.ov.SpeakInfo(which)
	if !ok {
		return
	}
	a.bumpSpeakGen()
	gen := a.speakGen
	a.ov.SetSpeaking(which)
	cfg := a.cfg.Load().TTS
	go func() {
		res, err := tts.Speak(context.Background(), text, lang, cfg)
		if err != nil {
			if errors.Is(err, tts.ErrStopped) {
				return // 中途停掉了或者换了别的朗读：界面早就处理过了
			}
			logging.Log("朗读失败：%v", err)
			if gen == a.speakGenNow() { // 旧的朗读失败，别把新朗读的图标清掉
				a.push(evTTSState{false})
				a.push(evToast{"朗读失败：" + err.Error()})
			}
			return
		}
		// 读的时候被换掉了：Speak 内部已经先停掉上一次，这里不用再管
		if res.Used != "" && gen == a.speakGenNow() {
			a.push(evToast{res.Used})
		}
	}()
}

func (a *App) speakGenNow() int { return int(atomicSpeakGen.Load()) }

// atomicSpeakGen speakGen 的原子副本，给后台协程读。
var atomicSpeakGen atomic.Int32

// bumpSpeakGen 让在途的朗读结果提示作废。
func (a *App) bumpSpeakGen() {
	a.speakGen++
	atomicSpeakGen.Store(int32(a.speakGen))
}

// translateNow 翻译当前选中的文字。
func (a *App) translateNow() {
	if a.busy.Load() != 0 {
		a.ov.HideBubble() // 正忙：至少把气泡收走，别留一个点了没反应的气泡
		return
	}
	x, y := win32.CursorPos()
	a.stopSpeak() // 新的一翻开始，上一段的朗读就停
	a.ov.HideBubble()
	a.bumpGen() // 新请求：旧请求即使还在路上也不再显示
	gen := a.uiGen
	a.busyWith(gen)
	// 先复制选区、再弹面板：顺序反过来的话，面板上屏可能抢焦点，Ctrl+C 就打到自己身上了
	go a.work(x, y, gen)
}

func (a *App) work(x, y, gen int) {
	defer a.unbusy(gen)
	text, err := selectx.CopySelection(a.cfg.Load().RestoreClipboard)
	switch {
	case errors.Is(err, selectx.ErrNoCopy):
		// 记下是哪个程序没理 Ctrl+C、离划完隔了多久：日志里光有"剪贴板没变"没法接着查
		logging.Log("取词失败：程序没有响应 Ctrl+C。前台程序：%s；离划完过了 %d 毫秒",
			win32.ForegroundProgram(), time.Now().UnixMilli()-a.dragAt.Load())
		a.push(evError{x, y, gen, msgNoCopy})
		return
	case errors.Is(err, selectx.ErrNotText):
		a.push(evError{x, y, gen, msgNotText})
		return
	case errors.Is(err, selectx.ErrBlank), text == "" && err == nil:
		a.push(evError{x, y, gen, msgNoText})
		return
	case err != nil:
		a.push(evError{x, y, gen, err.Error()})
		return
	}
	a.push(evLoading{x, y, gen})
	t0 := time.Now()
	res := translate.Translate(text, *a.cfg.Load(), false)
	res.Elapsed = time.Since(t0).Seconds()
	a.countUsage(res)
	logging.Debug("翻译 %d 字 -> %s (%s→%s, %s)", len([]rune(text)), res.Provider, res.Src, res.Target, res.Error)
	a.push(evResult{x: x, y: y, gen: gen, res: res, orig: text})
}

// swapDirection 点面板上的语言对：反过来翻一次（关掉 auto_swap，避免又换回去）。
func (a *App) swapDirection(x, y int, text, target string, fromOCR bool) {
	if a.busy.Load() != 0 || text == "" {
		return
	}
	cfg := *a.cfg.Load()
	if strings.HasPrefix(target, "en") {
		cfg.Target = "zh-CN"
	} else {
		cfg.Target = "en"
	}
	cfg.AutoSwap = false
	a.stopSpeak()
	a.bumpGen()
	gen := a.uiGen
	a.ov.ShowLoading(x, y, "", cfg.Target)
	a.busyWith(gen)
	go func() {
		defer a.unbusy(gen)
		t0 := time.Now()
		res := translate.Translate(text, cfg, fromOCR)
		res.Elapsed = time.Since(t0).Seconds()
		a.countUsage(res)
		a.push(evResult{x: x, y: y, gen: gen, res: res, orig: text, fromOCR: fromOCR})
	}()
}

func (a *App) countUsage(res translate.Result) {
	if res.Usage != nil && res.Usage.Total > 0 {
		usage.Add(res.Usage.Total)
	}
}

// PanelResultOf 把翻译结果整理成面板要的数据。
func PanelResultOf(res translate.Result, cfg *config.Config, original string) ui.PanelResult {
	origLang := ""
	if res.Provider != translate.Vision {
		origLang = speakLangOf(res.Src, original)
	}
	return ui.PanelResult{
		Src:       res.Src,
		Target:    res.Target,
		Label:     translate.ProviderLabel(res.Provider, cfg.LLM.Model),
		Text:      res.Text,
		Usage:     res.Usage,
		Elapsed:   res.Elapsed,
		Truncated: res.Truncated,
		Same:      res.Same,
		CanSwap:   res.Provider != translate.Vision,
		AutoSpeak: cfg.TTS.AutoPlay,
		SpeakLang: res.Target,
		OrigLang:  origLang,
	}
}

// speakLangOf 这段原文该用什么语言读。引擎没报出来就按文字种类猜。
func speakLangOf(src, text string) string {
	switch src {
	case "", "auto":
		switch translate.ScriptOf(text) {
		case "zh":
			return "zh-CN"
		case "ja", "ko":
			return translate.ScriptOf(text)
		default:
			return "en"
		}
	case "zh":
		return "zh-CN"
	}
	return src
}

// OpenSettings 打开设置窗口。
func (a *App) OpenSettings() {
	// 框选层是置顶的整屏窗口，不先收掉的话设置窗口会被盖在下面
	if sel := a.sel.Load(); sel != nil {
		sel.Cancel()
	}
	openSettings(a)
}

// Quit 退出。
func (a *App) Quit() {
	logging.Debug("退出")
	tts.Stop()
	if a.tray != nil {
		a.tray.Stop()
		a.tray = nil
	}
	if a.onQuit != nil {
		a.onQuit()
	}
	win32.PostQuit()
}

// Run 启动并跑消息循环，直到退出。返回进程退出码。
func (a *App) Run() int {
	runtime.LockOSThread()
	if err := ui.Init(); err != nil {
		logging.Log("%v", err)
	}
	theme.Configure(a.Config().Appearance) // 配色按配置里的外观偏好来（默认跟随系统）
	msgWin := &win32.Window{OnMessage: func(msg uint32, wParam, lParam uintptr) (uintptr, bool) {
		switch msg {
		case wmEvent:
			a.drain()
			return 0, true
		case win32.WM_REMOTE: // 另一个实例发来的：huaci.exe --quit / --settings
			logging.Debug("远程命令 %d", wParam)
			switch wParam {
			case win32.RemoteQuit:
				a.Quit()
			case win32.RemoteSettings:
				a.OpenSettings()
			}
			return 0, true
		}
		return 0, false
	}}
	if err := win32.CreateMsgWindow(msgWin); err != nil {
		logging.Log("建消息窗口失败：%v", err)
	}
	a.msgWin.Store(msgWin)
	msgWin.PostMsg(wmEvent, 0, 0) // 窗口建好之前入队的事件也处理一遍
	if !a.demo {
		a.syncTray()
	}

	if a.demo {
		go a.demoShow()
	} else {
		a.hooks = win32.NewGlobalHooks(a.onHook)
		if err := a.hooks.Start(); err != nil {
			logging.Log("%v", err)
		}
		time.AfterFunc(600*time.Millisecond, func() { a.push(evIntro{}) })
		if msg := config.LoadNotice(); msg != "" {
			time.AfterFunc(900*time.Millisecond, func() { a.push(evToast{msg}) })
		}
	}
	win32.MessageLoop()
	a.shutdown()

	if a.hooks != nil {
		a.hooks.Stop()
	}
	return 0
}

// shutdown 消息循环结束后收掉所有窗口。进程马上就退出的话系统也会回收，但显式收掉更干净：
// 不然在进程还没结束的那一小会儿控制窗口还活着，别的实例会以为它还在运行。
func (a *App) shutdown() {
	if a.tray != nil {
		a.tray.Stop()
		a.tray = nil
	}
	if a.settings != nil {
		a.settings.Hide()
	}
	a.ov.HidePanel()
	a.ov.HideBubble()
	a.ov.HideToast()
	if w := a.msgWin.Load(); w != nil {
		w.Destroy()
	}
}

// demoShow 演示模式：不装钩子，稍后显示一颗气泡和一个翻译结果。
// 窗口只能在 UI 线程里动，所以这里只负责往队列里投一个事件。
func (a *App) demoShow() {
	time.Sleep(400 * time.Millisecond)
	a.push(evDemo{})
}

// AlreadyRunning 已经有一个实例在跑时，弹一句提示就退出（免得用户以为启动失败了）。
func AlreadyRunning(cfg config.Config) int {
	runtime.LockOSThread()
	ui.Init()
	theme.Configure(cfg.Appearance)
	ov := ui.NewOverlay(cfg.BubbleStyle, cfg.PanelWidth)
	ov.ToastFor("划词译已经在运行了", 1500, 0)
	time.AfterFunc(1900*time.Millisecond, win32.PostQuit)
	win32.MessageLoop()
	return 0
}
