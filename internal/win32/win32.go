// Package win32 Win32/GDI 的最小封装（对应 sys_win.py 及 ui.py/bubble.py/tray.py 里的 ctypes 调用）。
//
// 新版 x/sys 已移除窗口/钩子相关声明，所以这里自己声明。所有函数走 LazyProc.Call。
package win32

import (
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

type (
	HWND      uintptr
	HDC       uintptr
	HBITMAP   uintptr
	HRGN      uintptr
	HICON     uintptr
	HMENU     uintptr
	HBRUSH    uintptr
	HFONT     uintptr
	HINSTANCE uintptr
	HANDLE    uintptr
)

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")
	gdi32    = windows.NewLazySystemDLL("gdi32.dll")
	shell32  = windows.NewLazySystemDLL("shell32.dll")
	dwmapi   = windows.NewLazySystemDLL("dwmapi.dll")

	// ---- kernel32
	pGetModuleHandleW   = kernel32.NewProc("GetModuleHandleW")
	pCreateMutexW       = kernel32.NewProc("CreateMutexW")
	pGlobalAlloc        = kernel32.NewProc("GlobalAlloc")
	pGlobalLock         = kernel32.NewProc("GlobalLock")
	pGlobalUnlock       = kernel32.NewProc("GlobalUnlock")
	pGlobalSize         = kernel32.NewProc("GlobalSize")
	pGlobalFree         = kernel32.NewProc("GlobalFree")
	pGetCurrentThreadId = kernel32.NewProc("GetCurrentThreadId")

	// ---- user32：DPI / 显示器 / 光标
	pSetProcessDpiAwarenessContext = user32.NewProc("SetProcessDpiAwarenessContext")
	pSetProcessDPIAware            = user32.NewProc("SetProcessDPIAware")
	pGetDC                         = user32.NewProc("GetDC")
	pReleaseDC                     = user32.NewProc("ReleaseDC")
	pGetSystemMetrics              = user32.NewProc("GetSystemMetrics")
	pGetCursorPos                  = user32.NewProc("GetCursorPos")
	pMonitorFromPoint              = user32.NewProc("MonitorFromPoint")
	pGetMonitorInfoW               = user32.NewProc("GetMonitorInfoW")
	pGetCursorInfo                 = user32.NewProc("GetCursorInfo")
	pLoadCursorW                   = user32.NewProc("LoadCursorW")
	pSetCursor                     = user32.NewProc("SetCursor")

	// ---- user32：输入
	pSendInput        = user32.NewProc("SendInput")
	pGetAsyncKeyState = user32.NewProc("GetAsyncKeyState")

	// ---- user32：剪贴板
	pOpenClipboard              = user32.NewProc("OpenClipboard")
	pCloseClipboard             = user32.NewProc("CloseClipboard")
	pEmptyClipboard             = user32.NewProc("EmptyClipboard")
	pIsClipboardFormatAvailable = user32.NewProc("IsClipboardFormatAvailable")
	pGetClipboardData           = user32.NewProc("GetClipboardData")
	pSetClipboardData           = user32.NewProc("SetClipboardData")
	pEnumClipboardFormats       = user32.NewProc("EnumClipboardFormats")
	pGetClipboardSequenceNumber = user32.NewProc("GetClipboardSequenceNumber")

	// ---- user32：钩子与消息
	pSetWindowsHookExW   = user32.NewProc("SetWindowsHookExW")
	pUnhookWindowsHookEx = user32.NewProc("UnhookWindowsHookEx")
	pCallNextHookEx      = user32.NewProc("CallNextHookEx")
	pGetMessageW         = user32.NewProc("GetMessageW")
	pPeekMessageW        = user32.NewProc("PeekMessageW")
	pTranslateMessage    = user32.NewProc("TranslateMessage")
	pDispatchMessageW    = user32.NewProc("DispatchMessageW")
	pPostThreadMessageW  = user32.NewProc("PostThreadMessageW")
	pPostMessageW        = user32.NewProc("PostMessageW")
	pFindWindowW         = user32.NewProc("FindWindowW")
	pSendMessageW        = user32.NewProc("SendMessageW")
	pDefWindowProcW      = user32.NewProc("DefWindowProcW")
	pTrackMouseEvent     = user32.NewProc("TrackMouseEvent")

	// ---- user32：窗口
	pRegisterClassExW           = user32.NewProc("RegisterClassExW")
	pCreateWindowExW            = user32.NewProc("CreateWindowExW")
	pDestroyWindow              = user32.NewProc("DestroyWindow")
	pShowWindow                 = user32.NewProc("ShowWindow")
	pSetWindowPos               = user32.NewProc("SetWindowPos")
	pGetWindowRect              = user32.NewProc("GetWindowRect")
	pGetClientRect              = user32.NewProc("GetClientRect")
	pGetWindowLongPtrW          = user32.NewProc("GetWindowLongPtrW")
	pSetWindowLongPtrW          = user32.NewProc("SetWindowLongPtrW")
	pSetWindowRgn               = user32.NewProc("SetWindowRgn")
	pSetLayeredWindowAttributes = user32.NewProc("SetLayeredWindowAttributes")
	pUpdateLayeredWindow        = user32.NewProc("UpdateLayeredWindow")
	pInvalidateRect             = user32.NewProc("InvalidateRect")
	pUpdateWindow               = user32.NewProc("UpdateWindow")
	pBeginPaint                 = user32.NewProc("BeginPaint")
	pEndPaint                   = user32.NewProc("EndPaint")
	pSetTimer                   = user32.NewProc("SetTimer")
	pKillTimer                  = user32.NewProc("KillTimer")
	pSetForegroundWindow        = user32.NewProc("SetForegroundWindow")
	pGetForegroundWindow        = user32.NewProc("GetForegroundWindow")
	pTrackPopupMenu             = user32.NewProc("TrackPopupMenu")
	pSetWindowTextW             = user32.NewProc("SetWindowTextW")

	pShell_NotifyIconW     = shell32.NewProc("Shell_NotifyIconW")
	pDwmSetWindowAttribute = dwmapi.NewProc("DwmSetWindowAttribute")

	// ---- gdi32
	pCreateCompatibleDC = gdi32.NewProc("CreateCompatibleDC")
	pDeleteDC           = gdi32.NewProc("DeleteDC")
	pSelectObject       = gdi32.NewProc("SelectObject")
	pDeleteObject       = gdi32.NewProc("DeleteObject")
	pCreateDIBSection   = gdi32.NewProc("CreateDIBSection")
	pCreateRoundRectRgn = gdi32.NewProc("CreateRoundRectRgn")
	pBitBlt             = gdi32.NewProc("BitBlt")
	pGetDeviceCaps      = gdi32.NewProc("GetDeviceCaps")
)

// 常量（与 sys_win.py / ui.py / bubble.py 保持一致）
const (
	WM_MOUSEMOVE     = 0x0200
	WM_LBUTTONDOWN   = 0x0201
	WM_LBUTTONUP     = 0x0202
	WM_RBUTTONDOWN   = 0x0204
	WM_RBUTTONUP     = 0x0205
	WM_LBUTTONDBLCLK = 0x0203
	WM_KEYDOWN       = 0x0100
	WM_KEYUP         = 0x0101
	WM_SYSKEYDOWN    = 0x0104
	WM_SYSKEYUP      = 0x0105
	WM_MOUSEWHEEL    = 0x020A
	WM_MOUSELEAVE    = 0x02A3
	WM_PAINT         = 0x000F
	WM_ERASEBKGND    = 0x0014
	WM_TIMER         = 0x0113
	WM_CLOSE         = 0x0010
	WM_QUIT          = 0x0012
	WM_DESTROY       = 0x0002
	WM_NCCREATE      = 0x0081
	WM_CREATE        = 0x0001
	WM_NCHITTEST     = 0x0084
	WM_SETCURSOR     = 0x0020
	WM_APP           = 0x8000
	WM_NULL          = 0x0000

	GWL_STYLE       = -16
	GWL_EXSTYLE     = -20
	GWLP_USERDATA   = -21
	GWLP_HWNDPARENT = -8

	WS_POPUP            = 0x80000000
	WS_VISIBLE          = 0x10000000
	WS_CAPTION          = 0x00C00000
	WS_SYSMENU          = 0x00080000
	WS_MINIMIZEBOX      = 0x00020000
	WS_CLIPCHILDREN     = 0x02000000
	WS_EX_TOOLWINDOW    = 0x00000080
	WS_EX_TOPMOST       = 0x00000008
	WS_EX_LAYERED       = 0x00080000
	WS_EX_TRANSPARENT   = 0x00000020
	WS_EX_NOACTIVATE    = 0x08000000
	WS_EX_APPWINDOW     = 0x00040000
	WS_EX_CONTROLPARENT = 0x00010000

	SW_HIDE           = 0
	SW_SHOWNA         = 8
	SW_SHOWNOACTIVATE = 4
	SW_SHOW           = 5

	HWND_TOPMOST   = ^HWND(0)
	HWND_NOTOPMOST = ^HWND(1)
	HWND_TOP       = 0
	HWND_MESSAGE   = ^HWND(2)

	SWP_NOSIZE     = 0x0001
	SWP_NOMOVE     = 0x0002
	SWP_NOZORDER   = 0x0004
	SWP_NOACTIVATE = 0x0010
	SWP_SHOWWINDOW = 0x0040
	SWP_HIDEWINDOW = 0x0080

	ULW_ALPHA    = 0x02
	AC_SRC_OVER  = 0x00
	AC_SRC_ALPHA = 0x01
	LWA_ALPHA    = 0x02

	VK_CONTROL, VK_SHIFT, VK_MENU, VK_LWIN, VK_RWIN, VK_ESCAPE = 0x11, 0x10, 0x12, 0x5B, 0x5C, 0x1B
	VK_RETURN                                                  = 0x0D
	VK_TAB                                                     = 0x09
	VK_SPACE, VK_LEFT, VK_UP, VK_RIGHT, VK_DOWN                = 0x20, 0x25, 0x26, 0x27, 0x28
	VK_LBUTTON                                                 = 0x01 // 鼠标左键（WaitMouseButtonFree 用 GetAsyncKeyState 查它）
	VK_T, VK_O, VK_Q, VK_S                                     = 0x54, 0x4F, 0x51, 0x53

	WH_MOUSE_LL, WH_KEYBOARD_LL = 14, 13
	KEYEVENTF_KEYUP             = 0x0002
	INPUT_KEYBOARD              = 1

	CF_UNICODETEXT = 13
	GMEM_MOVEABLE  = 0x0002
	SRCCOPY        = 0x00CC0020
	CAPTUREBLT     = 0x40000000

	MONITOR_DEFAULTTONEAREST = 2
	SM_CXSCREEN, SM_CYSCREEN = 0, 1

	IDC_ARROW, IDC_IBEAM, IDC_CROSS = 32512, 32513, 32515
	IDC_HAND                        = 32649
)

type POINT struct{ X, Y int32 }

type RECT struct{ Left, Top, Right, Bottom int32 }

type MONITORINFO struct {
	Size      uint32
	RcMonitor RECT
	RcWork    RECT
	Flags     uint32
}

type CURSORINFO struct {
	Size   uint32
	Flags  uint32
	Cursor HANDLE
	Pt     POINT
}

type MSG struct {
	Hwnd    HWND
	Message uint32
	_       uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      POINT
}

// packPoint 按值传 POINT：x64 上整个结构体占一个寄存器，低 32 位是 x、高 32 位是 y。
func packPoint(x, y int32) uintptr {
	return uintptr(uint32(x)) | uintptr(uint32(y))<<32
}

// 已知的"非文本"光标：箭头、手型、各种缩放、等待、禁止……（同 sys_win.py）
var nonTextCursorIDs = []uintptr{32512, 32514, 32515, 32516, 32642, 32643, 32644,
	32645, 32646, 32648, 32649, 32650, 32651, 32652, 32653}

var (
	nonTextCursorsOnce sync.Once
	nonTextCursors     map[HANDLE]bool
	hInstanceOnce      sync.Once
	hInstanceValue     HINSTANCE
)

// HInstance 进程模块句柄。64 位下必须按完整宽度取，否则会被截断、钩子装不上。
func HInstance() HINSTANCE {
	hInstanceOnce.Do(func() {
		r, _, _ := pGetModuleHandleW.Call(0)
		hInstanceValue = HINSTANCE(r)
	})
	return hInstanceValue
}

// ---------------------------------------------------------------- DPI
// SetDPIAware 尽量声明 Per-Monitor V2 DPI 感知；老系统退化为系统级感知。要在任何窗口创建之前调用。
func SetDPIAware() {
	if r, _, _ := pSetProcessDpiAwarenessContext.Call(^uintptr(3)); r != 0 { // -4 = PER_MONITOR_AWARE_V2
		return
	}
	pSetProcessDPIAware.Call()
}

// DPIScale 主屏缩放比例（1.0 = 96 DPI，1.5 = 150%）。
func DPIScale() float64 {
	dc, _, _ := pGetDC.Call(0)
	if dc == 0 {
		return 1.0
	}
	defer pReleaseDC.Call(0, dc)
	dpi, _, _ := pGetDeviceCaps.Call(dc, 88) // LOGPIXELSX
	s := float64(int32(uint32(dpi))) / 96.0
	if s < 1 {
		s = 1
	}
	return s
}

// ---------------------------------------------------------------- 单实例
// AcquireSingleInstance 命名互斥量；返回 false 表示已经有同名实例在跑。
func AcquireSingleInstance(name string) bool {
	p, _ := windows.UTF16PtrFromString(name)
	h, _, err := pCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(p)))
	if h == 0 {
		return true // 拿不到互斥量也不拦着启动
	}
	if err == windows.ERROR_ALREADY_EXISTS {
		// 句柄要关掉：只要还有一个句柄开着，互斥量对象就活着，正主退出后别人也拿不到
		windows.CloseHandle(windows.Handle(h))
		return false
	}
	return true
}

// ---------------------------------------------------------------- 光标与显示器
// CursorPos 当前鼠标屏幕坐标（物理像素）。
func CursorPos() (int, int) {
	var pt POINT
	pGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	return int(pt.X), int(pt.Y)
}

// IsTextCursor 鼠标下方是否是"可以划选文字"的区域（光标不是箭头/手型/缩放等）。
func IsTextCursor() bool {
	var ci CURSORINFO
	ci.Size = uint32(unsafe.Sizeof(ci))
	if r, _, _ := pGetCursorInfo.Call(uintptr(unsafe.Pointer(&ci))); r == 0 || ci.Cursor == 0 {
		return false
	}
	nonTextCursorsOnce.Do(func() {
		nonTextCursors = map[HANDLE]bool{}
		for _, id := range nonTextCursorIDs {
			if h, _, _ := pLoadCursorW.Call(0, id); h != 0 {
				nonTextCursors[HANDLE(h)] = true
			}
		}
	})
	return !nonTextCursors[ci.Cursor]
}

func systemMetric(index uintptr) int {
	v, _, _ := pGetSystemMetrics.Call(index)
	return int(int32(uint32(v)))
}

// WorkAreaAt 点 (x, y) 所在显示器的可用区域（去掉任务栏）。
func WorkAreaAt(x, y int) (left, top, right, bottom int) {
	var mi MONITORINFO
	mi.Size = uint32(unsafe.Sizeof(mi))
	hm, _, _ := pMonitorFromPoint.Call(packPoint(int32(x), int32(y)), MONITOR_DEFAULTTONEAREST)
	if r, _, _ := pGetMonitorInfoW.Call(hm, uintptr(unsafe.Pointer(&mi))); hm == 0 || r == 0 {
		return 0, 0, systemMetric(SM_CXSCREEN), systemMetric(SM_CYSCREEN)
	}
	return int(mi.RcWork.Left), int(mi.RcWork.Top), int(mi.RcWork.Right), int(mi.RcWork.Bottom)
}

// WorkAreaCursor 鼠标所在显示器的可用区域。
func WorkAreaCursor() (int, int, int, int) {
	x, y := CursorPos()
	return WorkAreaAt(x, y)
}

// VirtualScreen 整个桌面（含多显示器）的边界：(x, y, width, height)。
func VirtualScreen() (x, y, w, h int) {
	return systemMetric(76), systemMetric(77), systemMetric(78), systemMetric(79)
}

// ---------------------------------------------------------------- 模拟按键
type keybdInput struct {
	WVk, WScan    uint16
	DwFlags, Time uint32
	DwExtraInfo   uintptr
}

// INPUT 的联合体大小以 MOUSEINPUT 为准（x64 上 32 字节），所以末尾补 8 字节。
type INPUT struct {
	Type uint32
	_    uint32
	Ki   keybdInput
	_    [8]byte
}

// SendCtrlKey 模拟按下 Ctrl + key（'C'、'Q' 等）。
// 返回 SendInput 收下的输入条数：4 是正常，0 是系统没收（多半是对面窗口权限更高，UIPI 拦下了）。
func SendCtrlKey(key byte) int {
	vk := uintptr(key)
	if key >= 'a' && key <= 'z' {
		vk = uintptr(key - 'a' + 'A')
	}
	in := func(v uintptr, up bool) INPUT {
		flags := uint32(0)
		if up {
			flags = KEYEVENTF_KEYUP
		}
		return INPUT{Type: INPUT_KEYBOARD, Ki: keybdInput{WVk: uint16(v), DwFlags: flags}}
	}
	arr := []INPUT{in(VK_CONTROL, false), in(vk, false), in(vk, true), in(VK_CONTROL, true)}
	r, _, _ := pSendInput.Call(uintptr(len(arr)), uintptr(unsafe.Pointer(&arr[0])), unsafe.Sizeof(arr[0]))
	return int(r)
}

func keyDown(vk uintptr) bool {
	r, _, _ := pGetAsyncKeyState.Call(vk)
	return int16(uint16(r)) < 0
}

// ModifiersFree Ctrl / Shift / Alt / Win 是否都已松开。
func ModifiersFree() bool {
	return !keyDown(VK_CONTROL) && !keyDown(VK_SHIFT) && !keyDown(VK_MENU) &&
		!keyDown(VK_LWIN) && !keyDown(VK_RWIN)
}

// WaitModifiersFree 等用户松开修饰键。热键是在"按下"那一刻触发的，此时 Ctrl/Shift 还按着，
// 这时发 Ctrl+C 会变成 Ctrl+Shift+C，多数程序不认。
func WaitModifiersFree(timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if ModifiersFree() {
			return true
		}
		time.Sleep(8 * time.Millisecond)
	}
	return false
}

// WaitMouseButtonFree 等用户松开鼠标左键。点气泡是松开那一刻触发的，但保险起见取词前再确认一下：
// 鼠标还按着的时候发过去的 Ctrl+C，有的程序不当回事。
func WaitMouseButtonFree(timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if !keyDown(VK_LBUTTON) {
			return true
		}
		time.Sleep(8 * time.Millisecond)
	}
	return false
}

// ---------------------------------------------------------------- 剪贴板
func openClipboard(retries int) bool {
	for i := 0; i < retries; i++ {
		if r, _, _ := pOpenClipboard.Call(0); r != 0 {
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return false
}

func closeClipboard() { pCloseClipboard.Call() }

// ClipboardSeq 剪贴板序号，内容每变一次就加一。
func ClipboardSeq() uint32 {
	r, _, _ := pGetClipboardSequenceNumber.Call()
	return uint32(r)
}

// ClipboardText 读剪贴板文本；没有文本内容时 ok 为 false。剪贴板被占用时短暂重试。
func ClipboardText() (text string, ok bool) {
	if !openClipboard(20) {
		return "", false
	}
	defer closeClipboard()
	return ClipboardTextLocked()
}

// ClipboardTextLocked 同 ClipboardText，但要求调用方已经打开剪贴板。
func ClipboardTextLocked() (text string, ok bool) {
	if r, _, _ := pIsClipboardFormatAvailable.Call(CF_UNICODETEXT); r == 0 {
		return "", false
	}
	h, _, _ := pGetClipboardData.Call(CF_UNICODETEXT)
	if h == 0 {
		return "", false
	}
	p, _, _ := pGlobalLock.Call(h)
	if p == 0 {
		return "", false
	}
	defer pGlobalUnlock.Call(h)
	n, _ := globalSizeUint16(h)
	return utf16ToString(unsafe.Slice((*uint16)(toPointer(p)), n)), true
}

func globalSizeUint16(h uintptr) (int, bool) {
	size, _, err := pGlobalSize.Call(h)
	if size == 0 && err != windows.ERROR_SUCCESS {
		return 0, false
	}
	if size > 64<<20 { // 文本不该这么大，防御异常句柄
		return 0, false
	}
	return int(size) / 2, true
}

func utf16ToString(u []uint16) string {
	for i, v := range u {
		if v == 0 {
			u = u[:i]
			break
		}
	}
	return windows.UTF16ToString(u)
}

// SetClipboardText 写剪贴板文本。
func SetClipboardText(text string) bool {
	u, err := windows.UTF16FromString(text)
	if err != nil { // 文本里夹着 NUL（接口返回了垃圾）：去掉再放
		u, err = windows.UTF16FromString(strings.ReplaceAll(text, "\x00", ""))
		if err != nil || len(u) == 0 {
			return false
		}
	}
	return SetClipboardBytes(CF_UNICODETEXT, utf16Bytes(u))
}

func utf16Bytes(u []uint16) []byte {
	return unsafe.Slice((*byte)(unsafe.Pointer(&u[0])), len(u)*2)
}

// SetClipboardBytes 以单一格式覆盖剪贴板（自己打开、清空、关闭）。
func SetClipboardBytes(format uint32, data []byte) bool {
	if !openClipboard(20) {
		return false
	}
	defer closeClipboard()
	pEmptyClipboard.Call()
	return PutClipboardData(format, data)
}

// PutClipboardData 在已打开并清空的剪贴板上写入一种格式。
func PutClipboardData(format uint32, data []byte) bool {
	if len(data) == 0 {
		data = []byte{0, 0}
	}
	h, _, _ := pGlobalAlloc.Call(GMEM_MOVEABLE, uintptr(len(data)))
	if h == 0 {
		return false
	}
	p, _, _ := pGlobalLock.Call(h)
	if p == 0 {
		pGlobalFree.Call(h)
		return false
	}
	copy(unsafe.Slice((*byte)(toPointer(p)), len(data)), data)
	pGlobalUnlock.Call(h)
	r, _, _ := pSetClipboardData.Call(uintptr(format), h)
	if r == 0 {
		pGlobalFree.Call(h)
		return false
	}
	return true // 成功后内存归系统所有
}

// ClipboardTextAndFormats 打开剪贴板读一遍：文字（没有的话 ok 为 false）和里面全部的格式编号。
// 取词时用来在"读不到文字"的时候留下证据——剪贴板里到底是图片、文件，还是别的程序的私有格式。
func ClipboardTextAndFormats() (text string, ok bool, formats []uint32) {
	if !openClipboard(20) {
		return "", false, nil
	}
	defer closeClipboard()
	text, ok = ClipboardTextLocked()
	return text, ok, ClipboardFormats()
}

// ClipboardFormats 当前剪贴板里的全部格式编号（需已打开剪贴板）。
func ClipboardFormats() []uint32 {
	var out []uint32
	var cur uintptr
	for {
		next, _, _ := pEnumClipboardFormats.Call(cur)
		if next == 0 {
			return out
		}
		out = append(out, uint32(next))
		cur = next
	}
}

// ClipboardDataBytes 读出指定格式的原始字节；不是可复制的内存块时返回 false（需已打开剪贴板）。
func ClipboardDataBytes(format uint32) ([]byte, bool) {
	h, _, _ := pGetClipboardData.Call(uintptr(format))
	if h == 0 {
		return nil, false
	}
	size, _, err := pGlobalSize.Call(h)
	if size == 0 && err != windows.ERROR_SUCCESS {
		return nil, false
	}
	if size == 0 || size > 256<<20 {
		return nil, false
	}
	p, _, _ := pGlobalLock.Call(h)
	if p == 0 {
		return nil, false
	}
	buf := make([]byte, size)
	copy(buf, unsafe.Slice((*byte)(toPointer(p)), size))
	pGlobalUnlock.Call(h)
	return buf, true
}

// OpenClipboard / CloseClipboard 供需要一次性备份多种格式的调用方使用。
func OpenClipboard(retries int) bool { return openClipboard(retries) }

// CloseClipboard 关闭剪贴板。
func CloseClipboard() { closeClipboard() }

// EmptyClipboard 清空剪贴板（需已打开）。
func EmptyClipboard() { pEmptyClipboard.Call() }

// HasClipboardFormat 是否有某格式（需已打开）。
func HasClipboardFormat(format uint32) bool {
	r, _, _ := pIsClipboardFormatAvailable.Call(uintptr(format))
	return r != 0
}

// toPointer 把系统回调/调用返回的 uintptr 还原成指针。
// vet 会把直接转换报成"可能的误用"，这是 unsafe 包文档推荐的写法。
//
//go:noinline
func toPointer(v uintptr) unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(&v)) }

// pGetClipboardFormatName 取剪贴板格式的名字。
var pGetClipboardFormatName = user32.NewProc("GetClipboardFormatNameW")

// 标准剪贴板格式编号
const (
	CF_DIB     = 8
	CF_DIBV5   = 17
	CF_HDROP   = 15
	CF_TEXT    = 1
	CF_OEMTEXT = 7
)

// ClipboardFormatName 格式的名字；标准格式返回空串（需已打开剪贴板）。
func ClipboardFormatName(format uint32) string {
	buf := make([]uint16, 256)
	n, _, _ := pGetClipboardFormatName.Call(uintptr(format), uintptr(unsafe.Pointer(&buf[0])), 256)
	if n == 0 {
		return ""
	}
	return windows.UTF16ToString(buf[:n])
}

// ClipboardFormatID 按名字查已注册的格式编号；没注册过返回 0（需已打开剪贴板）。
func ClipboardFormatID(name string) uint32 {
	u, _ := windows.UTF16FromString(name)
	r, _, _ := pRegisterClipboardFormatW.Call(uintptr(unsafe.Pointer(&u[0])))
	return uint32(r)
}

var pRegisterClipboardFormatW = user32.NewProc("RegisterClipboardFormatW")

// UTF16FromString2 同 UTF16FromString，但不返回错误（文本里不可能有 NUL）。
func UTF16FromString2(s string) []uint16 {
	u, _ := windows.UTF16FromString(s)
	return u
}
