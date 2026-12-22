package win32

import (
	"os"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"huaci/internal/logging"
)

// 系统托盘图标：一个藏在屏幕外的小窗口 + Shell_NotifyIcon。全部在 UI 线程上用。
//
// 窗口不能用 HWND_MESSAGE（纯消息窗口）：shell 的托盘点击回调对它不生效——图标能出现，点它却没反应
// （Python 版踩过）。

var (
	pCreatePopupMenu = user32.NewProc("CreatePopupMenu")
	pAppendMenuW     = user32.NewProc("AppendMenuW")
	pDestroyMenu     = user32.NewProc("DestroyMenu")
	pShellRect       = shell32.NewProc("Shell_NotifyIconGetRect")
	pLoadIconW       = user32.NewProc("LoadIconW")
)

// 托盘相关常量（与 tray.py 一致）。
const (
	wmTray        = WM_APP + 0x10
	nimAdd        = 0x0
	nimDelete     = 0x2
	nifMessage    = 0x1
	nifIcon       = 0x2
	nifTip        = 0x4
	mfString      = 0x0
	mfSeparator   = 0x800
	mfChecked     = 0x8
	tpmReturnCmd  = 0x0100
	tpmRightBtn   = 0x0002
	tpmNonotify   = 0x0080
	trayUID       = 1
	trayIDSetting = 1
	trayIDToggle  = 2
	trayIDQuit    = 3
	trayIDAuto    = 4
)

// NOTIFYICONDATAW Shell_NotifyIcon 的参数。
type NOTIFYICONDATAW struct {
	CbSize           uint32
	HWnd             HWND
	UID              uint32
	UFlags           uint32
	UCallbackMessage uint32
	HIcon            HICON
	SzTip            [128]uint16
	DwState          uint32
	DwStateMask      uint32
	SzInfo           [256]uint16
	UVersion         uint32 // 和 uTimeout 共用一个位置
	SzInfoTitle      [64]uint16
	DwInfoFlags      uint32
	GuidItem         GUID
	HBalloonIcon     HICON
}

// NOTIFYICONIDENTIFIER 问 shell"我的图标在屏幕哪儿"。
type NOTIFYICONIDENTIFIER struct {
	CbSize uint32
	HWnd   HWND
	UID    uint32
	Guid   GUID
}

// TrayAction 托盘菜单的动作。
type TrayAction string

const (
	TraySettings TrayAction = "settings" // 打开设置（左键/双击也是它）
	TrayToggle   TrayAction = "toggle"   // 暂停/恢复划词
	TrayAuto     TrayAction = "autostart"
	TrayQuit     TrayAction = "quit"
)

// Tray 托盘图标 + 右键菜单。
type Tray struct {
	ico      []byte // .ico 文件内容
	onAction func(TrayAction)

	win   *Window
	hIcon HICON
	nid   NOTIFYICONDATAW
	added bool

	paused   bool // "暂停划词"那一项打勾：划词现在是停着的
	autostar bool // "开机自启"那一项打勾

	// PromoteHook 把图标标记成"常显"，返回是否改了东西（改了就要重新加一遍图标）。默认写注册表，测试里可以换掉。
	PromoteHook func() bool
}

// NewTray 建托盘对象（还没上屏）。
func NewTray(ico []byte, tooltip string, onAction func(TrayAction)) *Tray {
	t := &Tray{ico: ico, onAction: onAction, PromoteHook: func() bool { return PromoteTrayIcon(exePath()) }}
	r := []rune(tooltip)
	for i := 0; i < len(r) && i < len(t.nid.SzTip)-1; i++ {
		t.nid.SzTip[i] = uint16(r[i])
	}
	return t
}

// Start 建窗口、加图标。返回是否成功。
func (t *Tray) Start() bool {
	if t.win != nil {
		return true
	}
	t.win = &Window{OnMessage: t.onMessage}
	// 屏幕外 1×1 的小 popup 窗口，不要 HWND_MESSAGE
	if err := CreateWindow(WS_EX_TOOLWINDOW, WS_POPUP, -32000, -32000, 1, 1, RGB(0, 0, 0), t.win); err != nil {
		logging.Log("托盘窗口创建失败：%v", err)
		t.win = nil
		return false
	}
	if t.hIcon = IconFromICO(t.ico, 0); t.hIcon == 0 {
		h, _, _ := pLoadIconW.Call(0, 32512) // IDI_APPLICATION
		t.hIcon = HICON(h)
	}
	if !t.add() {
		t.Stop()
		return false
	}
	t.Promote()
	return true
}

// Promote 把图标标记成"始终显示"（Win11 默认会把新面孔塞进"^"折叠区）；改了注册表就重新加一遍图标让它马上生效。
//
// 这一项有时要等图标加完之后 shell 才建出来，所以启动一会儿后还要再调一次。
func (t *Tray) Promote() {
	if t.Alive() && t.PromoteHook != nil && t.PromoteHook() {
		t.remove()
		t.add()
	}
}

// Stop 收掉图标和窗口。
func (t *Tray) Stop() {
	t.remove()
	if t.win != nil {
		t.win.Destroy()
		t.win = nil
	}
	DestroyIcon(t.hIcon)
	t.hIcon = 0
}

// Alive 图标在不在。
func (t *Tray) Alive() bool { return t.win != nil && t.added }

// SetPaused 更新"暂停划词"那一项的勾（暂停时打勾）。
func (t *Tray) SetPaused(paused bool) { t.paused = paused }

// Paused 现在是不是"划词已暂停"的状态。
func (t *Tray) Paused() bool { return t.paused }

// SetAutostart 更新"开机自启"那一项的勾。
func (t *Tray) SetAutostart(on bool) { t.autostar = on }

func (t *Tray) add() bool {
	if t.win == nil || t.hIcon == 0 {
		return false
	}
	t.nid.CbSize = uint32(unsafe.Sizeof(t.nid))
	t.nid.HWnd = t.win.Handle()
	t.nid.UID = trayUID
	t.nid.UFlags = nifMessage | nifIcon | nifTip
	t.nid.UCallbackMessage = wmTray
	t.nid.HIcon = t.hIcon
	r, _, _ := pShell_NotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&t.nid)))
	if r == 0 {
		logging.Log("托盘：Shell_NotifyIcon(NIM_ADD) 失败")
		return false
	}
	t.added = true
	return true
}

func (t *Tray) remove() {
	if !t.added {
		return
	}
	pShell_NotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&t.nid)))
	t.added = false
}

// Rect 图标在屏幕上的位置；拿不到返回 false。
func (t *Tray) Rect() (left, top, right, bottom int, ok bool) {
	if !t.Alive() {
		return
	}
	id := NOTIFYICONIDENTIFIER{HWnd: t.win.Handle(), UID: trayUID}
	id.CbSize = uint32(unsafe.Sizeof(id))
	var r RECT
	hr, _, _ := pShellRect.Call(uintptr(unsafe.Pointer(&id)), uintptr(unsafe.Pointer(&r)))
	if int32(uint32(hr)) < 0 {
		return
	}
	return int(r.Left), int(r.Top), int(r.Right), int(r.Bottom), true
}

// ---------------------------------------------------------------- 消息
func (t *Tray) onMessage(msg uint32, wParam, lParam uintptr) (uintptr, bool) {
	switch msg {
	case wmTray:
		switch uint32(lParam) {
		case WM_LBUTTONUP, WM_LBUTTONDBLCLK:
			t.fire(TraySettings)
		case WM_RBUTTONUP:
			t.showMenu()
		}
		return 0, true
	case WM_CLOSE:
		t.remove()
		t.win.Destroy()
		t.win = nil
		return 0, true
	}
	return 0, false
}

func (t *Tray) fire(action TrayAction) {
	if t.onAction != nil {
		t.onAction(action)
	}
}

// showMenu 在鼠标处弹右键菜单，选中的动作直接回调。
func (t *Tray) showMenu() {
	menu, _, _ := pCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	defer pDestroyMenu.Call(menu)
	toggleText := "暂停划词"
	if t.paused {
		toggleText = "恢复划词"
	}
	t.item(menu, trayIDSetting, 0, "打开设置")
	t.item(menu, trayIDToggle, flags(t.paused), toggleText)
	t.item(menu, trayIDAuto, flags(t.autostar), "开机自启")
	t.item(menu, 0, mfSeparator, "")
	t.item(menu, trayIDQuit, 0, "退出划词译")

	pt := POINT{}
	pGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	// 菜单要在前台窗口上弹才会在点别处时自己收起来
	pSetForegroundWindow.Call(uintptr(t.win.Handle()))
	hwnd := t.win.Handle()
	cmd, _, _ := pTrackPopupMenu.Call(menu, tpmReturnCmd|tpmRightBtn|tpmNonotify,
		uintptr(int32(pt.X)), uintptr(int32(pt.Y)), 0, uintptr(hwnd), 0)
	if t.win == nil { // 菜单开着的时候程序被退掉了（热键、--quit）：窗口已经没了
		return
	}
	pPostMessageW.Call(uintptr(hwnd), WM_NULL, 0, 0)
	switch cmd {
	case trayIDSetting:
		t.fire(TraySettings)
	case trayIDToggle:
		t.fire(TrayToggle)
	case trayIDAuto:
		t.fire(TrayAuto)
	case trayIDQuit:
		t.fire(TrayQuit)
	}
}

func (t *Tray) item(menu uintptr, id uintptr, flag uintptr, text string) {
	s, _ := windows.UTF16PtrFromString(text)
	pAppendMenuW.Call(menu, mfString|flag, id, uintptr(unsafe.Pointer(s)))
}

func flags(checked bool) uintptr {
	if checked {
		return mfChecked
	}
	return 0
}

func exePath() string {
	p, err := os.Executable()
	if err != nil {
		return ""
	}
	return p
}

// ---------------------------------------------------------------- 常显（IsPromoted）
// PromoteTrayIcon 把本程序的托盘项标记成"始终显示"（Win11 默认会把新图标塞进折叠区）。返回是否改了注册表。
//
// 这一项有时要等图标加完之后 shell 才建出来，所以启动后隔一会儿还要再调一次。
func PromoteTrayIcon(exe string) bool {
	if exe == "" {
		return false
	}
	root, err := registry.OpenKey(registry.CURRENT_USER, `Control Panel\NotifyIconSettings`, registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		return false
	}
	defer root.Close()
	names, err := root.ReadSubKeyNames(-1)
	if err != nil {
		return false
	}
	want := strings.ToLower(exe)
	changed := false
	for _, name := range names {
		k, err := registry.OpenKey(root, name, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		path, _, perr := k.GetStringValue("ExecutablePath")
		uid, _, _ := k.GetIntegerValue("UID")
		cur, _, _ := k.GetIntegerValue("IsPromoted")
		k.Close()
		if perr != nil || uid != trayUID || strings.ToLower(path) != want || cur == 1 {
			continue
		}
		if w, err := registry.OpenKey(root, name, registry.SET_VALUE); err == nil {
			if w.SetDWordValue("IsPromoted", 1) == nil {
				changed = true
			}
			w.Close()
		}
	}
	return changed
}
