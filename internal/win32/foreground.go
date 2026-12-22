package win32

import (
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	pGetClassNameW             = windows.NewLazySystemDLL("user32.dll").NewProc("GetClassNameW")
	pGetWindowThreadProcessID  = windows.NewLazySystemDLL("user32.dll").NewProc("GetWindowThreadProcessId")
	pOpenProcess               = windows.NewLazySystemDLL("kernel32.dll").NewProc("OpenProcess")
	pCloseHandle               = windows.NewLazySystemDLL("kernel32.dll").NewProc("CloseHandle")
	pQueryFullProcessImageName = windows.NewLazySystemDLL("kernel32.dll").NewProc("QueryFullProcessImageNameW")
)

// ForegroundProgram 前台窗口是哪个程序的：窗口类名 + 程序文件名，比如 "Chrome_WidgetWin_1 / zcode.exe"。
// 取不到返回空串。取词失败时记进日志用——同是"程序没响应 Ctrl+C"，是浏览器、编辑器还是别的什么，
// 下一步怎么查完全不一样。
func ForegroundProgram() string {
	h, _, _ := pGetForegroundWindow.Call()
	if h == 0 {
		return ""
	}
	cb := make([]uint16, 128)
	n, _, _ := pGetClassNameW.Call(h, uintptr(unsafe.Pointer(&cb[0])), uintptr(len(cb)))
	class := windows.UTF16ToString(cb[:n])
	var pid uint32
	pGetWindowThreadProcessID.Call(h, uintptr(unsafe.Pointer(&pid)))
	name := ""
	if ph, _, _ := pOpenProcess.Call(0x1000 /* PROCESS_QUERY_LIMITED_INFORMATION */, 0, uintptr(pid)); ph != 0 {
		buf := make([]uint16, 260)
		size := uint32(len(buf))
		if r, _, _ := pQueryFullProcessImageName.Call(ph, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size))); r != 0 {
			name = strings.ToLower(filepath.Base(windows.UTF16ToString(buf[:size])))
		}
		_, _, _ = pCloseHandle.Call(ph)
	}
	switch {
	case class == "" && name == "":
		return ""
	case class == "":
		return name
	case name == "":
		return class
	}
	return class + " / " + name
}
