package win32

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"unsafe"

	"github.com/go-ole/go-ole"
	"github.com/go-ole/go-ole/oleutil"
	"golang.org/x/sys/windows"
)

// 系统集成：系统文件夹的路径、.lnk 快捷方式、给"第二个实例"用的控制窗口、锁屏检测。
//
// 快捷方式用 WScript.Shell 的 COM 对象来写（和原来的几个 VBS 脚本同一套），不依赖 Python 或 PowerShell。

var (
	ole32                 = windows.NewLazySystemDLL("ole32.dll")
	pCoTaskMemFree        = ole32.NewProc("CoTaskMemFree")
	pSHGetKnownFolderPath = shell32.NewProc("SHGetKnownFolderPath")
)

// 常用系统文件夹的 ID。以注册表里的 FolderDescriptions 为准：
// HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\Explorer\FolderDescriptions
var (
	FolderStartup  = ParseGUID("B97D20BB-F46A-4C97-BA10-5E3608430854") // 「启动」
	FolderPrograms = ParseGUID("A77F5D77-2E2B-44C3-A6A2-ABA601054A51") // 开始菜单的「程序」
)

// SpecialFolder 取系统文件夹的路径。
func SpecialFolder(id GUID) (string, error) {
	var p *uint16
	r, _, _ := pSHGetKnownFolderPath.Call(uintptr(unsafe.Pointer(&id)), 0, 0, uintptr(unsafe.Pointer(&p)))
	if int32(uint32(r)) < 0 || p == nil {
		return "", fmt.Errorf("找不到系统文件夹：0x%x", uint32(r))
	}
	defer pCoTaskMemFree.Call(uintptr(unsafe.Pointer(p)))
	return windows.UTF16PtrToString(p), nil
}

// Shortcut 一个 .lnk 的内容。空着的项不动。
type Shortcut struct {
	Target  string
	Args    string
	WorkDir string
	Desc    string
	Icon    string // "路径,序号"
	Hotkey  string // 比如 CTRL+ALT+H
}

// SaveShortcut 写一个 .lnk。
func SaveShortcut(path string, sc Shortcut) error {
	return withShell(func(sh *ole.IDispatch) error {
		v, err := oleutil.CallMethod(sh, "CreateShortcut", path)
		if err != nil {
			return fmt.Errorf("建不了快捷方式 %s：%v", path, err)
		}
		defer v.Clear()
		lnk := v.ToIDispatch()
		for _, kv := range [][2]string{
			{"TargetPath", sc.Target}, {"Arguments", sc.Args}, {"WorkingDirectory", sc.WorkDir},
			{"Description", sc.Desc}, {"IconLocation", sc.Icon}, {"Hotkey", sc.Hotkey},
		} {
			if kv[1] == "" {
				continue
			}
			r, err := oleutil.PutProperty(lnk, kv[0], kv[1])
			if err != nil {
				return fmt.Errorf("写不了快捷方式的 %s：%v", kv[0], err)
			}
			r.Clear()
		}
		if _, err := oleutil.CallMethod(lnk, "Save"); err != nil {
			return fmt.Errorf("存不了快捷方式：%v", err)
		}
		return nil
	})
}

// LoadShortcut 读一个 .lnk 的内容。
func LoadShortcut(path string) (Shortcut, error) {
	var sc Shortcut
	err := withShell(func(sh *ole.IDispatch) error {
		v, err := oleutil.CallMethod(sh, "CreateShortcut", path)
		if err != nil {
			return fmt.Errorf("读不了快捷方式 %s：%v", path, err)
		}
		defer v.Clear()
		lnk := v.ToIDispatch()
		get := func(name string) (string, error) {
			r, err := oleutil.GetProperty(lnk, name)
			if err != nil {
				return "", err
			}
			defer r.Clear()
			return r.ToString(), nil
		}
		if sc.Target, err = get("TargetPath"); err != nil {
			return err
		}
		if sc.Args, err = get("Arguments"); err != nil {
			return err
		}
		if sc.WorkDir, err = get("WorkingDirectory"); err != nil {
			return err
		}
		if sc.Desc, err = get("Description"); err != nil {
			return err
		}
		if sc.Icon, err = get("IconLocation"); err != nil {
			return err
		}
		if sc.Hotkey, err = get("Hotkey"); err != nil {
			return err
		}
		return nil
	})
	return sc, err
}

// withShell 在一个初始化好 COM 的线程上跑 fn，交给它 WScript.Shell。
func withShell(fn func(sh *ole.IDispatch) error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	// 这个线程之前可能被别的代码初始化过：
	//   - S_FALSE：本来就是多线程套间，照常配对；
	//   - RPC_E_CHANGED_MODE：已经是别的套间（比如被拖放之类初始化成了单线程套间），调用会被自动转发，
	//     但这一次并没有初始化成功，不能替别人 Uninit。
	switch err := ole.CoInitializeEx(0, ole.COINIT_MULTITHREADED); {
	case err == nil, isHResult(err, 1):
		defer ole.CoUninitialize()
	case isHResult(err, 0x80010106):
	default:
		return fmt.Errorf("COM 初始化失败：%v", err)
	}
	obj, err := oleutil.CreateObject("WScript.Shell")
	if err != nil {
		return fmt.Errorf("起不了 WScript.Shell：%v", err)
	}
	defer obj.Release()
	sh, err := obj.QueryInterface(ole.IID_IDispatch)
	if err != nil {
		return err
	}
	defer sh.Release()
	return fn(sh)
}

func isHResult(err error, hr uint32) bool {
	var e *ole.OleError
	if errors.As(err, &e) {
		return uint32(e.Code()) == hr
	}
	return false
}

// ---------------------------------------------------------------- 控制窗口
// 第二个实例靠它找到正在运行的那个：类名是固定的，全系统只有这一个。
const classMsg = "HuaciMsgWnd"

const (
	// WM_REMOTE 第二个实例发给运行中实例的命令：wParam 是 RemoteXxx。
	WM_REMOTE = WM_APP + 0x20

	RemoteQuit     = 1 // 退出
	RemoteSettings = 2 // 打开设置
)

// CreateMsgWindow 建"控制窗口"：不显示，只收消息。全系统只该有一个。
func CreateMsgWindow(win *Window) error {
	return createWindow(classMsg, IDC_ARROW, 0, WS_POPUP, 0, 0, 0, 0, RGB(0, 0, 0), win)
}

// FindMsgWindow 找运行中实例的控制窗口；没有返回 0。
func FindMsgWindow() HWND {
	cn, _ := windows.UTF16PtrFromString(classMsg)
	h, _, _ := pFindWindowW.Call(uintptr(unsafe.Pointer(cn)), 0)
	return HWND(h)
}

// SendRemote 给运行中的实例发一条命令。返回有没有找到它。
func SendRemote(cmd uintptr) bool {
	h := FindMsgWindow()
	if h == 0 {
		return false
	}
	pPostMessageW.Call(uintptr(h), WM_REMOTE, cmd, 0)
	return true
}

// SessionLocked 屏幕是不是锁着。
//
// 看的是 LogonUI.exe 在不在：它只在锁屏、登录界面、UAC 弹框这些安全桌面上运行。
// （OpenInputDesktop 在这台 Win11 上锁屏时照样打得开，不能拿它判断。）
//
// 锁屏的时候剪贴板是打不开的（OpenClipboard 报拒绝访问，而且查不到是谁占着），
// 这是系统的行为，不是哪个程序把它占死了。
func SessionLocked() bool {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(snap)
	var pe windows.ProcessEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	for err = windows.Process32First(snap, &pe); err == nil; err = windows.Process32Next(snap, &pe) {
		if strings.EqualFold(windows.UTF16ToString(pe.ExeFile[:]), "LogonUI.exe") {
			return true
		}
	}
	return false
}

// ExePathOr 当前可执行文件的路径，取不到就用 fallback。
func ExePathOr(fallback string) string {
	if p, err := os.Executable(); err == nil && p != "" {
		return p
	}
	return fallback
}
