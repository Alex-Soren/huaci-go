package win32

import (
	"errors"
	"fmt"
	"image"
	"runtime"
	"sync"
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ---------------------------------------------------------------- 窗口相关的过程和类型
var (
	pSetCapture        = user32.NewProc("SetCapture")
	pGetFocus          = user32.NewProc("GetFocus")
	pGetWindowThread   = user32.NewProc("GetWindowThreadProcessId")
	pAttachThreadInput = user32.NewProc("AttachThreadInput")
	pBringWindowToTop  = user32.NewProc("BringWindowToTop")
	pReleaseCapture    = user32.NewProc("ReleaseCapture")
	pFillRect          = user32.NewProc("FillRect")
	pCreateSolidBrush  = gdi32.NewProc("CreateSolidBrush")
	pSetTextColor      = gdi32.NewProc("SetTextColor")
	pSetBkMode         = gdi32.NewProc("SetBkMode")
)

const (
	WM_COMMAND      = 0x0111
	WM_CTLCOLOREDIT = 0x0133
	TME_LEAVE       = 0x00000002

	WS_CHILD   = 0x40000000
	WS_TABSTOP = 0x00010000

	ES_LEFT        = 0x0000
	ES_MULTILINE   = 0x0004
	ES_AUTOHSCROLL = 0x0080
	ES_PASSWORD    = 0x0020
	ES_READONLY    = 0x0800

	HTCLIENT    = 1
	TRANSPARENT = 1

	ButtonLeft  = 1
	ButtonRight = 2
)

type WNDCLASSEX struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   HINSTANCE
	Icon       HICON
	Cursor     HANDLE
	Background HBRUSH
	MenuName   *uint16
	ClassName  *uint16
	IconSm     HICON
}

type CREATESTRUCT struct {
	CreateParams uintptr
	Instance     HINSTANCE
	Menu         HMENU
	Parent       HWND
	Cy, Cx       int32
	Y, X         int32
	Style        int32
	Name         *uint16
	Class        *uint16
	ExStyle      int32
}

type PAINTSTRUCT struct {
	Hdc       HDC
	Erase     int32
	RcPaint   RECT
	Restore   int32
	IncUpdate int32
	Reserved  [32]byte
}

type TRACKMOUSEEVENT struct {
	Size      uint32
	Flags     uint32
	Track     HWND
	HoverTime int32
}

// Window 一个自绘窗口。所有回调都在 UI 线程里执行。
type Window struct {
	hwnd    HWND
	hwndAlt atomic.Uint32 // hwnd 的原子副本：别的线程 PostMsg 时只读它，不和 Destroy 抢
	visible bool
	inside  bool
	cursor  uintptr // 鼠标在窗口上时显示的光标资源 ID

	// ---- 事件处理，按需赋值
	OnPaint      func(c *Canvas)           // 重绘；不设就只清成背景色
	OnPaintDC    func(dc HDC, dirty *RECT) // 直接在窗口 DC 上画（大窗口用，不走双缓冲）；dirty 是需要重绘的区域
	OnRender     func()                    // 自己画、自己贴上屏的窗口（逐像素透明的分层窗口）；设了就不走 OnPaint
	OnMouseDown  func(x, y, button int)    // 客户区坐标
	OnMouseUp    func(x, y, button int)
	OnMouseMove  func(x, y int)
	OnMouseLeave func()
	OnWheel      func(delta int, x, y int) // delta 以 120 为一格；x/y 是屏幕坐标
	OnKeyDown    func(vk uint32) (handled bool)
	OnTimer      func(id uintptr)
	OnCtlColor   func(dc HDC, child HWND) HBRUSH // 给子控件（编辑框）配上色
	OnCommand    func(child HWND, code uint32)   // 子控件的 WM_COMMAND
	OnMessage    func(msg uint32, wParam, lParam uintptr) (result uintptr, handled bool)
	OnDestroy    func()

	Background Color // OnPaint 为空时用它填背景
}

const (
	classWnd    = "HuaciWindow"
	classCross  = "HuaciCrossWnd"
	classShadow = "HuaciShadow"
)

var (
	classesMu  sync.Mutex
	classes    = map[string]bool{}
	wndProcCb  uintptr
	wndProcOne sync.Once
)

func registerClass(name string, cursorID uintptr) error {
	classesMu.Lock()
	defer classesMu.Unlock()
	if classes[name] {
		return nil
	}
	wndProcOne.Do(func() { wndProcCb = windows.NewCallback(globalWndProc) })
	cn, _ := windows.UTF16PtrFromString(name)
	cur, _, _ := pLoadCursorW.Call(0, cursorID)
	wc := WNDCLASSEX{
		Size: uint32(unsafe.Sizeof(WNDCLASSEX{})), WndProc: wndProcCb,
		Instance: HInstance(), Cursor: HANDLE(cur), ClassName: cn,
	}
	r, _, err := pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	if r == 0 {
		return fmt.Errorf("RegisterClassEx(%s): %v", name, err)
	}
	classes[name] = true
	return nil
}

var errNoWindow = errors.New("窗口还没创建")

// CreateWindow 建一个顶层窗口（先不显示）。
//
// WS_EX_NOACTIVATE 要在第一次显示之前就设好（直接放进 exStyle）：窗口上屏那一瞬间就会抢焦点。
func CreateWindow(exStyle uint32, style uint32, x, y, w, h int, bg Color, win *Window) error {
	return createWindow(classWnd, IDC_ARROW, exStyle, style, x, y, w, h, bg, win)
}

// CreateShadowWindow 建一块投影窗口：浮窗底下那块带投影的分层窗口（见 ui/float.go）。
// 单独一个窗口类名，好把它和真正的界面窗口区分开（端到端测试按类名数窗口）。
func CreateShadowWindow(exStyle uint32, style uint32, x, y, w, h int, win *Window) error {
	return createWindow(classShadow, IDC_ARROW, exStyle, style, x, y, w, h, 0, win)
}

// CreateCrossWindow 建一个鼠标为十字光标的顶层窗口（截屏框选用）。
func CreateCrossWindow(exStyle uint32, style uint32, x, y, w, h int, bg Color, win *Window) error {
	return createWindow(classCross, IDC_CROSS, exStyle, style, x, y, w, h, bg, win)
}

func createWindow(className string, cursorID uintptr, exStyle uint32, style uint32, x, y, w, h int, bg Color, win *Window) error {
	if err := registerClass(className, cursorID); err != nil {
		return err
	}
	win.Background = bg
	cn, _ := windows.UTF16PtrFromString(className)
	title, _ := windows.UTF16PtrFromString("huaci")
	hwnd, _, err := pCreateWindowExW.Call(uintptr(exStyle), uintptr(unsafe.Pointer(cn)), uintptr(unsafe.Pointer(title)),
		uintptr(style), uintptr(int32(x)), uintptr(int32(y)), uintptr(int32(w)), uintptr(int32(h)),
		0, 0, uintptr(HInstance()), uintptr(unsafe.Pointer(win)))
	if hwnd == 0 {
		return fmt.Errorf("CreateWindowEx: %v", err)
	}
	if win.hwnd == 0 { // WM_NCCREATE 没来（理论上不会），兜底登记
		win.hwnd = HWND(hwnd)
		win.hwndAlt.Store(uint32(hwnd))
		SetWindowLongPtr(win.hwnd, GWLP_USERDATA, uintptr(unsafe.Pointer(win)))
	}
	return nil
}

// CreateChild 建一个子控件（比如编辑框）。字体和样式由调用方再设。
func CreateChild(exStyle uint32, class, text string, style uint32, x, y, w, h int, parent HWND) (HWND, error) {
	cn, _ := windows.UTF16PtrFromString(class)
	tx, _ := windows.UTF16PtrFromString(text)
	hwnd, _, err := pCreateWindowExW.Call(uintptr(exStyle), uintptr(unsafe.Pointer(cn)), uintptr(unsafe.Pointer(tx)),
		uintptr(style)|WS_CHILD, uintptr(int32(x)), uintptr(int32(y)), uintptr(int32(w)), uintptr(int32(h)),
		uintptr(parent), 0, uintptr(HInstance()), 0)
	if hwnd == 0 {
		return 0, fmt.Errorf("CreateWindowEx(%s): %v", class, err)
	}
	return HWND(hwnd), nil
}

// Handle 窗口句柄。
func (w *Window) Handle() HWND { return w.hwnd }

// SetCursor 鼠标在窗口上时显示哪种光标（IDC_ARROW / IDC_HAND / IDC_IBEAM …）。
func (w *Window) SetCursor(cursorID uintptr) {
	w.cursor = cursorID
	if w.hwnd != 0 && w.inside {
		h, _, _ := pLoadCursorW.Call(0, cursorID)
		_, _, _ = pSetCursor.Call(h)
	}
}

// Show 显示窗口但不激活。
func (w *Window) Show() error {
	if w.hwnd == 0 {
		return errNoWindow
	}
	_, _, _ = pShowWindow.Call(uintptr(w.hwnd), SW_SHOWNOACTIVATE)
	w.visible = true
	return nil
}

// Hide 隐藏窗口。
func (w *Window) Hide() {
	if w.hwnd != 0 {
		_, _, _ = pShowWindow.Call(uintptr(w.hwnd), SW_HIDE)
	}
	w.visible = false
}

// Visible 窗口是否显示着。
func (w *Window) Visible() bool { return w.visible }

// Destroy 销毁窗口。之后这个 Window 对象不能再使用。
func (w *Window) Destroy() {
	w.hwndAlt.Store(0) // 先让别的线程别再往这个窗口投递
	if w.hwnd != 0 {
		_, _, _ = pDestroyWindow.Call(uintptr(w.hwnd))
	}
	w.hwnd, w.visible = 0, false
}

// Update 立刻重绘窗口（不等消息循环排到 WM_PAINT）。窗口刚上屏、不想先闪一下空白时用。
func (w *Window) Update() {
	if w.hwnd != 0 {
		_, _, _ = pUpdateWindow.Call(uintptr(w.hwnd))
	}
}

// Invalidate 请求重绘。
func (w *Window) Invalidate() {
	if w.hwnd != 0 {
		_, _, _ = pInvalidateRect.Call(uintptr(w.hwnd), 0, 1)
	}
}

// SetTimer 启动周期定时器。
func (w *Window) SetTimer(id uintptr, intervalMS int) {
	if w.hwnd == 0 {
		return // 窗口没了的话 SetTimer(NULL, …) 会变成一个杀不掉的线程定时器
	}
	_, _, _ = pSetTimer.Call(uintptr(w.hwnd), id, uintptr(intervalMS), 0)
}

// KillTimer 停掉定时器。
func (w *Window) KillTimer(id uintptr) {
	if w.hwnd != 0 {
		_, _, _ = pKillTimer.Call(uintptr(w.hwnd), id)
	}
}

var pIsDialogMessageW = user32.NewProc("IsDialogMessageW")

// IsDialogMessage 让窗口有了对话框式的键盘导航（Tab 在带 WS_TABSTOP 的子控件之间跳）。处理了返回 true。
func IsDialogMessage(hwnd HWND, msg *MSG) bool {
	r, _, _ := pIsDialogMessageW.Call(uintptr(hwnd), uintptr(unsafe.Pointer(msg)))
	return r != 0
}

// PostMsg 异步投递一条消息给自己。
func (w *Window) PostMsg(msg uint32, wParam, lParam uintptr) {
	// 读原子副本：窗口正在销毁的那一刻，别的线程也可能来投递
	if h := w.hwndAlt.Load(); h != 0 {
		_, _, _ = pPostMessageW.Call(uintptr(h), uintptr(msg), wParam, lParam)
	}
}

// Rect 窗口在屏幕上的位置。
func (w *Window) Rect() (left, top, right, bottom int) {
	if w.hwnd == 0 {
		return 0, 0, 0, 0
	}
	var r RECT
	_, _, _ = pGetWindowRect.Call(uintptr(w.hwnd), uintptr(unsafe.Pointer(&r)))
	return int(r.Left), int(r.Top), int(r.Right), int(r.Bottom)
}

// ClientSize 客户区大小。
func (w *Window) ClientSize() (width, height int) {
	var r RECT
	if w.hwnd == 0 {
		return 0, 0
	}
	_, _, _ = pGetClientRect.Call(uintptr(w.hwnd), uintptr(unsafe.Pointer(&r)))
	return int(r.Right - r.Left), int(r.Bottom - r.Top)
}

// MoveWindow 移动并（可选）调整大小，不激活、不改 Z 序。
func (w *Window) MoveWindow(x, y, width, height int, resize bool) {
	if w.hwnd == 0 {
		return
	}
	flags := uintptr(SWP_NOACTIVATE | SWP_NOZORDER)
	if !resize {
		flags |= SWP_NOSIZE
	}
	_, _, _ = pSetWindowPos.Call(uintptr(w.hwnd), 0, uintptr(int32(x)), uintptr(int32(y)),
		uintptr(int32(width)), uintptr(int32(height)), flags)
}

// SetRegionRound 把窗口裁成圆角矩形。
func (w *Window) SetRegionRound(width, height, radius int) {
	if w.hwnd == 0 {
		return
	}
	rgn, _, _ := pCreateRoundRectRgn.Call(0, 0, uintptr(width+1), uintptr(height+1), uintptr(radius), uintptr(radius))
	if rgn != 0 {
		_, _, _ = pSetWindowRgn.Call(uintptr(w.hwnd), rgn, 1)
	}
}

// SetLayeredAlpha 给分层窗口设置整体透明度（需要 WS_EX_LAYERED）。0-255。
func (w *Window) SetLayeredAlpha(alpha int) {
	if w.hwnd != 0 {
		_, _, _ = pSetLayeredWindowAttributes.Call(uintptr(w.hwnd), 0, uintptr(alpha), LWA_ALPHA)
	}
}

// DarkTitleBar 标题栏用深色（Win10 1809+ / Win11）。
func (w *Window) DarkTitleBar() { w.TitleBarDark(true) }

// TitleBarDark 标题栏跟随深色（true）或浅色（false）外观。
func (w *Window) TitleBarDark(dark bool) {
	if w.hwnd != 0 {
		v := int32(0)
		if dark {
			v = 1
		}
		_, _, _ = pDwmSetWindowAttribute.Call(uintptr(w.hwnd), 20, uintptr(unsafe.Pointer(&v)), unsafe.Sizeof(v))
	}
}

// Activate 显示、提到前台并给焦点（只有正常的、可激活的窗口才用）。
//
// 后台进程直接调 SetForegroundWindow 会被系统拒绝（它不是最后一个收到输入的进程）。
// 先把自己的线程输入附加到当前前台线程上再调就行了——Tk 的 focus_force 内部就是这么做的。
func (w *Window) Activate() {
	if w.hwnd == 0 {
		return
	}
	_, _, _ = pShowWindow.Call(uintptr(w.hwnd), SW_SHOW)
	cur, _, _ := pGetCurrentThreadId.Call()
	fg, _, _ := pGetForegroundWindow.Call()
	var fgThread uintptr
	if fg != 0 {
		fgThread, _, _ = pGetWindowThread.Call(fg, 0)
	}
	attached := false
	if fgThread != 0 && fgThread != cur {
		r, _, _ := pAttachThreadInput.Call(cur, fgThread, 1)
		attached = r != 0
	}
	_, _, _ = pBringWindowToTop.Call(uintptr(w.hwnd))
	_, _, _ = pSetForegroundWindow.Call(uintptr(w.hwnd))
	if attached {
		_, _, _ = pAttachThreadInput.Call(cur, fgThread, 0)
	}
}

// SetText 改窗口标题。
func (w *Window) SetText(title string) {
	if w.hwnd == 0 {
		return
	}
	t, _ := windows.UTF16PtrFromString(title)
	_, _, _ = pSetWindowTextW.Call(uintptr(w.hwnd), uintptr(unsafe.Pointer(t)))
}

// ---------------------------------------------------------------- 顶层函数
// GetWindowLongPtr 读窗口的 long 型属性。
func GetWindowLongPtr(hwnd HWND, index int) uintptr {
	r, _, _ := pGetWindowLongPtrW.Call(uintptr(hwnd), uintptr(int32(index)))
	return r
}

// SetWindowLongPtr 设置窗口的 long 型属性，返回旧值。
func SetWindowLongPtr(hwnd HWND, index int, value uintptr) uintptr {
	r, _, _ := pSetWindowLongPtrW.Call(uintptr(hwnd), uintptr(int32(index)), value)
	runtime.KeepAlive(hwnd)
	return r
}

// AddExStyle 给窗口加上扩展样式位。
func AddExStyle(hwnd HWND, add uint32) {
	SetWindowLongPtr(hwnd, GWL_EXSTYLE, GetWindowLongPtr(hwnd, GWL_EXSTYLE)|uintptr(add))
}

// MakeNoActivate 让窗口点击时不夺走前台焦点（划词的原程序才不会丢失选区）。
func MakeNoactivate(hwnd HWND) {
	AddExStyle(hwnd, WS_EX_NOACTIVATE|WS_EX_TOOLWINDOW)
}

// SetTopmost 置顶或取消置顶。
func SetTopmost(hwnd HWND, on bool) {
	after := uintptr(HWND_NOTOPMOST)
	if on {
		after = uintptr(HWND_TOPMOST)
	}
	_, _, _ = pSetWindowPos.Call(uintptr(hwnd), after, 0, 0, 0, 0, SWP_NOMOVE|SWP_NOSIZE|SWP_NOACTIVATE)
}

// ---------------------------------------------------------------- 窗口过程
func windowFrom(hwnd HWND) *Window {
	p := GetWindowLongPtr(hwnd, GWLP_USERDATA)
	if p == 0 {
		return nil
	}
	return (*Window)(toPointer(p))
}

func defWndProc(hwnd HWND, msg uint32, wParam, lParam uintptr) uintptr {
	r, _, _ := pDefWindowProcW.Call(uintptr(hwnd), uintptr(msg), wParam, lParam)
	return r
}

func lparamXY(lParam uintptr) (int, int) {
	return int(int16(uint16(lParam))), int(int16(uint16(lParam >> 16)))
}

// globalWndProc 所有自绘窗口共用的窗口过程：按 HWND 找到对应的 Window，再分发。
func globalWndProc(hwnd HWND, msg uint32, wParam, lParam uintptr) uintptr {
	if msg == WM_NCCREATE {
		cs := (*CREATESTRUCT)(toPointer(lParam))
		win := (*Window)(toPointer(cs.CreateParams))
		win.hwnd = hwnd
		win.hwndAlt.Store(uint32(hwnd))
		SetWindowLongPtr(hwnd, GWLP_USERDATA, cs.CreateParams)
		return defWndProc(hwnd, msg, wParam, lParam)
	}
	w := windowFrom(hwnd)
	if w == nil {
		return defWndProc(hwnd, msg, wParam, lParam)
	}
	if w.OnMessage != nil {
		if r, handled := w.OnMessage(msg, wParam, lParam); handled {
			return r
		}
	}
	switch msg {
	case WM_ERASEBKGND:
		return 1
	case WM_PAINT:
		var ps PAINTSTRUCT
		_, _, _ = pBeginPaint.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&ps)))
		if w.OnPaintDC != nil {
			// 整屏大小的窗口不走双缓冲（每次重绘都重新分配一张几十 MB 的位图太慢），直接画到窗口 DC 上
			w.OnPaintDC(ps.Hdc, &ps.RcPaint)
		} else {
			w.paint(ps.Hdc)
		}
		runtime.KeepAlive(w)
		_, _, _ = pEndPaint.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&ps)))
		return 0
	case WM_SETCURSOR:
		if uint16(lParam) == HTCLIENT && w.cursor != 0 {
			h, _, _ := pLoadCursorW.Call(0, w.cursor)
			_, _, _ = pSetCursor.Call(h)
			return 1
		}
	case WM_MOUSEMOVE:
		x, y := lparamXY(lParam)
		if !w.inside {
			w.inside = true
			tme := TRACKMOUSEEVENT{Size: uint32(unsafe.Sizeof(TRACKMOUSEEVENT{})), Flags: TME_LEAVE, Track: hwnd}
			_, _, _ = pTrackMouseEvent.Call(uintptr(unsafe.Pointer(&tme)))
		}
		if w.OnMouseMove != nil {
			w.OnMouseMove(x, y)
		}
	case WM_MOUSELEAVE:
		w.inside = false
		if w.OnMouseLeave != nil {
			w.OnMouseLeave()
		}
	case WM_LBUTTONDOWN, WM_RBUTTONDOWN:
		x, y := lparamXY(lParam)
		button := ButtonLeft
		if msg == WM_RBUTTONDOWN {
			button = ButtonRight
		}
		_, _, _ = pSetCapture.Call(uintptr(hwnd))
		if w.OnMouseDown != nil {
			w.OnMouseDown(x, y, button)
		}
		return 0
	case WM_LBUTTONUP, WM_RBUTTONUP:
		x, y := lparamXY(lParam)
		button := ButtonLeft
		if msg == WM_RBUTTONUP {
			button = ButtonRight
		}
		_, _, _ = pReleaseCapture.Call()
		if w.OnMouseUp != nil {
			w.OnMouseUp(x, y, button)
		}
		return 0
	case WM_MOUSEWHEEL:
		x, y := lparamXY(lParam) // 屏幕坐标
		if w.OnWheel != nil {
			w.OnWheel(int(int16(uint16(wParam>>16))), x, y)
		}
		return 0
	case WM_KEYDOWN:
		if w.OnKeyDown != nil && w.OnKeyDown(uint32(wParam)) {
			return 0
		}
	case WM_TIMER:
		if w.OnTimer != nil {
			w.OnTimer(wParam)
		}
		return 0
	case WM_CTLCOLOREDIT:
		if w.OnCtlColor != nil {
			return uintptr(w.OnCtlColor(HDC(wParam), HWND(lParam)))
		}
	case WM_COMMAND:
		if w.OnCommand != nil {
			w.OnCommand(HWND(lParam), uint32(wParam>>16))
		}
	case WM_DESTROY:
		w.hwnd, w.visible = 0, false
		w.hwndAlt.Store(0)
		if w.OnDestroy != nil {
			w.OnDestroy()
		}
		return 0
	}
	return defWndProc(hwnd, msg, wParam, lParam)
}

// paint 双缓冲：先画到内存位图，再一次性贴到窗口上，不闪。
func (w *Window) paint(dc HDC) {
	if w.OnRender != nil { // 分层窗口的内容由 UpdateLayeredWindow 上屏，往窗口 DC 上 BitBlt 没有用
		w.OnRender()
		runtime.KeepAlive(w)
		return
	}
	var r RECT
	_, _, _ = pGetClientRect.Call(uintptr(w.hwnd), uintptr(unsafe.Pointer(&r)))
	cw, ch := int(r.Right-r.Left), int(r.Bottom-r.Top)
	if cw <= 0 || ch <= 0 {
		return
	}
	c := NewCanvas(cw, ch)
	if c == nil { // GDI+ 没起来或者内存不够：铺个背景就回去，别在窗口过程里崩掉
		FillRectGDI(dc, 0, 0, cw, ch, w.Background)
		return
	}
	defer c.Free()
	if w.OnPaint == nil {
		c.Clear(w.Background)
	} else {
		w.OnPaint(c)
	}
	_, _, _ = pBitBlt.Call(uintptr(dc), 0, 0, uintptr(cw), uintptr(ch), uintptr(c.DC()), 0, 0, SRCCOPY)
	runtime.KeepAlive(w)
}

// ---------------------------------------------------------------- 消息循环
// MessageLoop 在当前线程跑 Win32 消息循环，直到 PostQuit。必须由创建窗口的那个线程调用。
// loopThread 正在跑 MessageLoop 的线程；0 表示没有在跑。
var loopThread atomic.Uint32

// MessageLoop 当前线程上的消息循环，直到收到 WM_QUIT。
func MessageLoop() {
	runtime.LockOSThread()
	tid, _, _ := pGetCurrentThreadId.Call()
	loopThread.Store(uint32(tid))
	defer loopThread.Store(0)
	var msg MSG
	for {
		r, _, _ := pGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(uint32(r)) <= 0 { // 0 = WM_QUIT，-1 = 出错
			return
		}
		if preTranslateMsg(&msg) {
			continue
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		pDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}
}

// PostQuit 让消息循环退出。在哪个线程上调用都行。
//
// WM_QUIT 是发给线程的：从定时器之类的别的线程里调用时，不能发给"当前线程"，
// 要发给真正在跑 MessageLoop 的那一个；否则循环永远退不出来，进程成了僵尸。
func PostQuit() {
	tid := loopThread.Load()
	if tid == 0 {
		t, _, _ := pGetCurrentThreadId.Call()
		tid = uint32(t)
	}
	pPostThreadMessageW.Call(uintptr(tid), WM_QUIT, 0, 0)
}

// ---------------------------------------------------------------- 子控件（编辑框等）
const (
	WM_SETFONT       = 0x0030
	WM_GETTEXT       = 0x000D
	WM_GETTEXTLENGTH = 0x000E
	WM_SETTEXT       = 0x000C
	EN_SETFOCUS      = 0x0100
	EN_KILLFOCUS     = 0x0200
	EN_CHANGE        = 0x0300
)

// SetControlFont 给子控件设字体。
func SetControlFont(hwnd HWND, f *Font) {
	if hwnd != 0 && f != nil {
		_, _, _ = pSendMessageW.Call(uintptr(hwnd), WM_SETFONT, uintptr(f.handle), 1)
		runtime.KeepAlive(f)
	}
}

// GetControlText 读子控件的文字。
func GetControlText(hwnd HWND) string {
	if hwnd == 0 {
		return ""
	}
	n, _, _ := pSendMessageW.Call(uintptr(hwnd), WM_GETTEXTLENGTH, 0, 0)
	buf := make([]uint16, int(int32(uint32(n)))+1)
	if len(buf) > 1 {
		_, _, _ = pSendMessageW.Call(uintptr(hwnd), WM_GETTEXT, uintptr(len(buf)), uintptr(unsafe.Pointer(&buf[0])))
	}
	return windows.UTF16ToString(buf)
}

// SetControlText 改子控件的文字。
func SetControlText(hwnd HWND, text string) {
	if hwnd == 0 {
		return
	}
	u, _ := windows.UTF16FromString(text)
	_, _, _ = pSendMessageW.Call(uintptr(hwnd), WM_SETTEXT, 0, uintptr(unsafe.Pointer(&u[0])))
	runtime.KeepAlive(u)
}

// MoveControl 移动子控件（不激活、不改 Z 序）。
func MoveControl(hwnd HWND, x, y, w, h int) {
	if hwnd != 0 {
		_, _, _ = pSetWindowPos.Call(uintptr(hwnd), 0, uintptr(int32(x)), uintptr(int32(y)),
			uintptr(int32(w)), uintptr(int32(h)), SWP_NOZORDER|SWP_NOACTIVATE)
	}
}

// ShowControl 显示或隐藏子控件。
func ShowControl(hwnd HWND, show bool) {
	if hwnd != 0 {
		cmd := uintptr(SW_HIDE)
		if show {
			cmd = SW_SHOWNA
		}
		_, _, _ = pShowWindow.Call(uintptr(hwnd), cmd)
	}
}

// ClipControl 把子控件限制在 area 里显示，rect 是控件此刻在父窗口客户区里的位置。
// 滚动的时候输入框露出一半，用它把滚出去的那部分裁掉；整个都在外面就藏起来。
func ClipControl(hwnd HWND, rect, area [4]int) {
	x0, y0 := max(rect[0], area[0]), max(rect[1], area[1])
	x1, y1 := min(rect[2], area[2]), min(rect[3], area[3])
	if x1 <= x0 || y1 <= y0 {
		ShowControl(hwnd, false)
		return
	}
	if x0 == rect[0] && y0 == rect[1] && x1 == rect[2] && y1 == rect[3] {
		_, _, _ = pSetWindowRgn.Call(uintptr(hwnd), 0, 1) // 完整可见：不限制
		return
	}
	rgn, _, _ := pCreateRectRgn.Call(uintptr(int32(x0-rect[0])), uintptr(int32(y0-rect[1])),
		uintptr(int32(x1-rect[0])), uintptr(int32(y1-rect[1])))
	if rgn != 0 {
		_, _, _ = pSetWindowRgn.Call(uintptr(hwnd), rgn, 1) // 成功之后区域归系统管
	}
}

var pCreateRectRgn = gdi32.NewProc("CreateRectRgn")

// ControlWithFocus 当前有键盘焦点的控件。
func ControlWithFocus() HWND {
	h, _, _ := pGetFocus.Call()
	return HWND(h)
}

var pSetFocus = user32.NewProc("SetFocus")

// Focus 把键盘焦点交给 hwnd（可以是顶层窗口自己）。
func Focus(hwnd HWND) {
	if hwnd != 0 {
		r, _, _ := pSetFocus.Call(uintptr(hwnd))
		_ = r
	}
}

var pGetKeyState = user32.NewProc("GetKeyState")

// KeyDown 某个虚拟键此刻是否按着（Shift、Ctrl 这些修饰键用）。
func KeyDown(vk uint32) bool {
	r, _, _ := pGetKeyState.Call(uintptr(vk))
	return int16(uint16(r)) < 0
}

var pWindowFromPoint = user32.NewProc("WindowFromPoint")

// WindowFromPoint 屏幕坐标 (x, y) 处最上面的窗口（不考虑被禁用的、隐藏的，也不考虑分层窗口里全透明的像素）。
// 0 表示取不到。
func WindowFromPoint(x, y int) HWND {
	pt := int64(int32(x)) | int64(int32(y))<<32
	r, _, _ := pWindowFromPoint.Call(uintptr(pt))
	return HWND(r)
}

// WM_SETTINGCHANGE 系统设置变了（含深浅色切换：lParam 指向 "ImmersiveColorSet"）。
const WM_SETTINGCHANGE = 0x001A

// SettingChanged 系统设置变化的消息是不是深浅色切换。
func SettingChanged(lParam uintptr) bool {
	if lParam == 0 {
		return false
	}
	buf := unsafe.Slice((*uint16)(toPointer(lParam)), 64)
	n := 0
	for n < len(buf) && buf[n] != 0 {
		n++
	}
	return windows.UTF16ToString(buf[:n]) == "ImmersiveColorSet"
}

// SolidBrush 建一个纯色画刷（给控件背景用）。COLORREF 的顺序是 0x00BBGGRR。
func SolidBrush(c Color) HBRUSH {
	ref := uintptr(c&0xFF)<<16 | uintptr(c>>8&0xFF)<<8 | uintptr(c>>16&0xFF)
	h, _, _ := pCreateSolidBrush.Call(ref)
	return HBRUSH(h)
}

// DeleteBrush 释放 SolidBrush 建的刷子。
func DeleteBrush(b HBRUSH) {
	if b != 0 {
		_, _, _ = pDeleteObject.Call(uintptr(b))
	}
}

// PreTranslateFunc 消息循环在分发前先问一下：返回 true 表示这条消息已经被处理掉。
type PreTranslateFunc func(msg *MSG) bool

var preTranslate atomic.Pointer[PreTranslateFunc]

// SetPreTranslate 设置消息预处理器（比如让编辑框里的 Esc 也能关掉窗口）；传 nil 取消。
func SetPreTranslate(f PreTranslateFunc) {
	if f == nil {
		preTranslate.Store(nil)
		return
	}
	preTranslate.Store(&f)
}

func preTranslateMsg(msg *MSG) bool {
	if f := preTranslate.Load(); f != nil && *f != nil && (*f)(msg) {
		return true
	}
	return false
}

// colorRef GDI+ 的 0xAARRGGBB 换成 GDI 的 COLORREF（0x00BBGGRR）。直接把 0xRRGGBB 交给 GDI 的话红蓝是反的。
func colorRef(c Color) uintptr {
	return uintptr(c&0xFF)<<16 | uintptr(c>>8&0xFF)<<8 | uintptr(c>>16&0xFF)
}

// SetTextColors 给控件的输出配前景色和背景色（编辑框用：文字浅色、底色深色）。
func SetTextColors(dc HDC, text, bk Color) {
	_, _, _ = pSetTextColor.Call(uintptr(dc), colorRef(text))
	_, _, _ = pSetBkColor.Call(uintptr(dc), colorRef(bk))
	_, _, _ = pSetBkMode.Call(uintptr(dc), OPAQUE)
}

// OPAQUE SetBkMode 的不透明模式。
const OPAQUE = 2

// ---------------------------------------------------------------- 直接画到窗口 DC 上
var (
	pCreatePen = gdi32.NewProc("CreatePen")
	pRectangle = gdi32.NewProc("Rectangle")
)

// PS_SOLID 实线画笔。
const PS_SOLID = 0

// Rect 用 GDI 画一个矩形框（空心）。画完恢复 DC 原来的画笔。
func Rect(dc HDC, left, top, right, bottom, width int, color Color) {
	ref := uintptr(color&0xFF)<<16 | uintptr(color>>8&0xFF)<<8 | uintptr(color>>16&0xFF)
	pen, _, _ := pCreatePen.Call(PS_SOLID, uintptr(width), ref)
	if pen == 0 {
		return
	}
	old, _, _ := pSelectObject.Call(uintptr(dc), pen)
	nullBrush, _, _ := pGetStockObject.Call(5 /* NULL_BRUSH */)
	oldBrush, _, _ := pSelectObject.Call(uintptr(dc), nullBrush)
	_, _, _ = pRectangle.Call(uintptr(dc), uintptr(int32(left)), uintptr(int32(top)), uintptr(int32(right)), uintptr(int32(bottom)))
	pSelectObject.Call(uintptr(dc), oldBrush)
	pSelectObject.Call(uintptr(dc), old)
	_, _, _ = pDeleteObject.Call(pen)
}

var pGetStockObject = gdi32.NewProc("GetStockObject")

// FillRectGDI 用纯色填充矩形。
func FillRectGDI(dc HDC, left, top, right, bottom int, color Color) {
	ref := uintptr(color&0xFF)<<16 | uintptr(color>>8&0xFF)<<8 | uintptr(color>>16&0xFF)
	brush, _, _ := pCreateSolidBrush.Call(ref)
	if brush == 0 {
		return
	}
	var r struct {
		Left, Top, Right, Bottom int32
	}
	r.Left, r.Top, r.Right, r.Bottom = int32(left), int32(top), int32(right), int32(bottom)
	_, _, _ = pFillRect.Call(uintptr(dc), uintptr(unsafe.Pointer(&r)), brush)
	_, _, _ = pDeleteObject.Call(brush)
}

// DIB 一块自上而下的 32 位位图和它的内存 DC，可以直接 BitBlt 到别的 DC 上。
type DIB struct {
	dc   HDC
	bmp  HBITMAP
	old  uintptr
	W, H int
	bits []uint32 // BGRA，每行 W 个；指向位图自己的内存
}

// NewDIB 建一块空的 32 位位图，像素由调用方用 NewDIBFromPixels 填，或者拿 Bits 自己写。
func NewDIB(w, h int) *DIB {
	screen, _, _ := pGetDC.Call(0)
	if screen == 0 {
		return nil
	}
	defer pReleaseDC.Call(0, screen)
	d := &DIB{W: w, H: h}
	r, _, _ := pCreateCompatibleDC.Call(screen)
	d.dc = HDC(r)
	bi := BITMAPINFOHEADER{Size: uint32(unsafe.Sizeof(BITMAPINFOHEADER{})), Width: int32(w), Height: int32(-h),
		Planes: 1, BitCount: 32}
	var bits uintptr
	r, _, _ = pCreateDIBSection.Call(uintptr(d.dc), uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	d.bmp = HBITMAP(r)
	if d.bmp == 0 || bits == 0 {
		d.Free()
		return nil
	}
	d.bits = unsafe.Slice((*uint32)(toPointer(bits)), w*h)
	r, _, _ = pSelectObject.Call(uintptr(d.dc), uintptr(d.bmp))
	d.old = r
	return d
}

// NewDIBFromPixels 用像素建位图。每个像素按 GDI+ 的 0xAARRGGBB 给（内存里正好是 B、G、R、A）。
func NewDIBFromPixels(pixels []uint32, w, h int) *DIB {
	d := NewDIB(w, h)
	if d == nil {
		return nil
	}
	copy(d.bits, pixels)
	return d
}

// Bits 位图的像素，每个是 0xAARRGGBB（内存里是 B、G、R、A），自上而下，每行 W 个。Free 之后不能再用了。
func (d *DIB) Bits() []uint32 { return d.bits }

// DC 可以 BitBlt 的内存 DC。
func (d *DIB) DC() HDC { return d.dc }

// Free 释放位图。
func (d *DIB) Free() {
	if d == nil {
		return
	}
	if d.old != 0 {
		pSelectObject.Call(uintptr(d.dc), d.old)
	}
	if d.bmp != 0 {
		pDeleteObject.Call(uintptr(d.bmp))
	}
	if d.dc != 0 {
		pDeleteDC.Call(uintptr(d.dc))
	}
	d.dc, d.bmp, d.old, d.bits = 0, 0, 0, nil
}

// BitBltTo 把 DIB 上 (sx, sy, w, h) 的一块画到目标 DC 的 (dx, dy)。
func (d *DIB) BitBltTo(dst HDC, dx, dy, sx, sy, w, h int) {
	_, _, _ = pBitBlt.Call(uintptr(dst), uintptr(int32(dx)), uintptr(int32(dy)), uintptr(w), uintptr(h),
		uintptr(d.dc), uintptr(int32(sx)), uintptr(int32(sy)), SRCCOPY)
}

// CaptureScreen 把屏幕上的一块直接抓进一张位图（物理像素，含多显示器）。
// 不经过中间图像：整屏的截图有几十 MB，少拷一份就少占一份内存。
func CaptureScreen(x, y, w, h int) *DIB {
	d := NewDIB(w, h)
	if d == nil {
		return nil
	}
	screen, _, _ := pGetDC.Call(0)
	if screen == 0 {
		d.Free()
		return nil
	}
	// CAPTUREBLT：分层窗口（比如我们自己的气泡）也要抓进来
	r, _, _ := pBitBlt.Call(uintptr(d.dc), 0, 0, uintptr(w), uintptr(h),
		uintptr(screen), uintptr(int32(x)), uintptr(int32(y)), SRCCOPY|CAPTUREBLT)
	pReleaseDC.Call(0, screen)
	if r == 0 {
		d.Free()
		return nil
	}
	return d
}

// TrimWorkingSet 把进程暂时不用的内存页交还给系统（任务管理器里的"内存"占用会马上降下来）。
// 申请着的内存并没有少，下次用到时再换回来。干完一件占内存的大活之后调一下。
func TrimWorkingSet() {
	_, _, _ = pSetProcessWorkingSetSize.Call(^uintptr(0), ^uintptr(0), ^uintptr(0))
}

var pSetProcessWorkingSetSize = kernel32.NewProc("SetProcessWorkingSetSize")

// ToRGBA 把位图拷成一张通用图像。
func (d *DIB) ToRGBA() *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, d.W, d.H))
	bits := d.Bits()
	for i, p := 0, 0; i < len(bits); i, p = i+1, p+4 {
		v := bits[i]
		out.Pix[p], out.Pix[p+1], out.Pix[p+2], out.Pix[p+3] = byte(v>>16), byte(v>>8), byte(v), 255
	}
	return out
}

var (
	msimg32     = windows.NewLazySystemDLL("msimg32.dll")
	pAlphaBlend = msimg32.NewProc("AlphaBlend")
	pRoundRect  = gdi32.NewProc("RoundRect")
)

// StretchBlendTo 把整张位图拉伸盖到目标 DC 的 (x, y, w, h) 上，按 opacity（0–255）做半透明混合。
// 位图是纯色的时候，效果就是给这块区域"蒙一层"这种颜色。
func (d *DIB) StretchBlendTo(dst HDC, x, y, w, h, opacity int) {
	// BLENDFUNCTION 是按值传的 4 字节结构体，要打包成一个整数交过去；传指针的话只会得到"参数不正确"
	blend := BLENDFUNCTION{BlendOp: AC_SRC_OVER, SourceConstantAlpha: byte(opacity)}
	_, _, _ = pAlphaBlend.Call(uintptr(dst), uintptr(int32(x)), uintptr(int32(y)), uintptr(int32(w)), uintptr(int32(h)),
		uintptr(d.dc), 0, 0, uintptr(d.W), uintptr(d.H), uintptr(*(*uint32)(unsafe.Pointer(&blend))))
}

// RoundRectGDI 画一个圆角矩形：里面填 fill，边上是 width 像素的 border。
func RoundRectGDI(dc HDC, left, top, right, bottom, radius, width int, fill, border Color) {
	brush, _, _ := pCreateSolidBrush.Call(colorRef(fill))
	pen, _, _ := pCreatePen.Call(PS_SOLID, uintptr(width), colorRef(border))
	if brush == 0 || pen == 0 {
		return
	}
	oldBrush, _, _ := pSelectObject.Call(uintptr(dc), uintptr(brush))
	oldPen, _, _ := pSelectObject.Call(uintptr(dc), uintptr(pen))
	_, _, _ = pRoundRect.Call(uintptr(dc), uintptr(int32(left)), uintptr(int32(top)), uintptr(int32(right)),
		uintptr(int32(bottom)), uintptr(int32(2*radius)), uintptr(int32(2*radius)))
	pSelectObject.Call(uintptr(dc), oldPen)
	pSelectObject.Call(uintptr(dc), oldBrush)
	pDeleteObject.Call(uintptr(pen))
	pDeleteObject.Call(uintptr(brush))
}

// InvalidateRect 只重绘一块区域（客户区坐标）。
func (w *Window) InvalidateRect(left, top, right, bottom int) {
	if w.hwnd != 0 {
		var r RECT
		r.Left, r.Top, r.Right, r.Bottom = int32(left), int32(top), int32(right), int32(bottom)
		_, _, _ = pInvalidateRect.Call(uintptr(w.hwnd), uintptr(unsafe.Pointer(&r)), 0)
	}
}

var pIsWindowVisible = user32.NewProc("IsWindowVisible")

// ControlVisible 子控件现在显示着没有。
func ControlVisible(hwnd HWND) bool {
	r, _, _ := pIsWindowVisible.Call(uintptr(hwnd))
	return r != 0
}

// InvalidateControl 让一个子控件（不是 *Window 对象的那种，比如编辑框）整个重画。
// 用在配色变了之后叫它按新颜色重新画一遍：父窗口带 WS_CLIPCHILDREN 时，父窗口重绘盖不到子控件。
func InvalidateControl(hwnd HWND) {
	if hwnd != 0 {
		_, _, _ = pInvalidateRect.Call(uintptr(hwnd), 0, 1)
	}
}

var pMapWindowPoints = user32.NewProc("MapWindowPoints")

// ControlRect 子控件在父窗口客户区里的位置 [左, 上, 右, 下]。
func ControlRect(hwnd, parent HWND) [4]int {
	var r RECT
	_, _, _ = pGetWindowRect.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&r)))
	_, _, _ = pMapWindowPoints.Call(0, uintptr(parent), uintptr(unsafe.Pointer(&r)), 2) // 屏幕坐标 → 父窗口客户区
	return [4]int{int(r.Left), int(r.Top), int(r.Right), int(r.Bottom)}
}

// ClientOrigin 窗口客户区左上角的屏幕坐标。
func ClientOrigin(hwnd HWND) (x, y int) {
	pt := POINT{}
	_, _, _ = pMapWindowPoints.Call(uintptr(hwnd), 0, uintptr(unsafe.Pointer(&pt)), 1)
	return int(pt.X), int(pt.Y)
}

// TranslateMessage / DispatchMessage 翻译、分发一条消息。测试里自己泵消息时用。
func TranslateMessage(msg *MSG) { _, _, _ = pTranslateMessage.Call(uintptr(unsafe.Pointer(msg))) }

// DispatchMessage 同上。
func DispatchMessage(msg *MSG) { _, _, _ = pDispatchMessageW.Call(uintptr(unsafe.Pointer(msg))) }
