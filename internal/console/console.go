// Package console 给 -H windowsgui 编出来的程序临时接上一个控制台。
//
// 这种程序没有自己的控制台。从 cmd / PowerShell 里启动时，它继承了父进程的控制台句柄，
// 句柄看着是有效的，但进程并没有附在那个控制台上，写进去的东西一个字也不会出来；
// 从资源管理器双击时则连句柄都没有。Attach 把这两种情况都接上，输出重定向到文件或管道的保持原样。
package console

import (
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

var (
	kernel32            = windows.NewLazySystemDLL("kernel32.dll")
	pAttachConsole      = kernel32.NewProc("AttachConsole")
	pAllocConsole       = kernel32.NewProc("AllocConsole")
	pGetConsoleWindow   = kernel32.NewProc("GetConsoleWindow")
	pGetFileType        = kernel32.NewProc("GetFileType")
	pSetConsoleOutputCP = kernel32.NewProc("SetConsoleOutputCP")
	pSetConsoleCP       = kernel32.NewProc("SetConsoleCP")
)

const (
	fileTypeDisk = 0x0001
	fileTypeChar = 0x0002
	fileTypePipe = 0x0003
)

// owned 控制台是不是自己新开的（父进程没有控制台）。这种窗口在程序退出时会立刻消失。
var owned bool

// Owned 控制台是不是自己新开的。
func Owned() bool { return owned }

// Attach 在标准输出不是文件/管道时，接上父进程的控制台（没有就新建一个），并切到 UTF-8 代码页。
func Attach() {
	if t, _, _ := pGetFileType.Call(os.Stdout.Fd()); t == fileTypeDisk || t == fileTypePipe {
		pSetConsoleOutputCP.Call(65001) // 有控制台的话顺便切成 UTF-8，免得中文变乱码；没有就是空操作
		return
	}
	// 走到这儿：标准输出要么无效，要么是从父进程继承来的控制台句柄（FILE_TYPE_CHAR）。
	// 继承来的那种最容易被骗：句柄有效，程序却没附在控制台上。
	if hw, _, _ := pGetConsoleWindow.Call(); hw == 0 {
		if r, _, _ := pAttachConsole.Call(^uintptr(0)); r == 0 { // ATTACH_PARENT_PROCESS
			pAllocConsole.Call()
			owned = true
		}
	}
	if out, err := os.OpenFile("CONOUT$", os.O_WRONLY, 0); err == nil {
		os.Stdout = out
		os.Stderr = out
	}
	if in, err := os.OpenFile("CONIN$", os.O_RDONLY, 0); err == nil {
		os.Stdin = in
	}
	pSetConsoleOutputCP.Call(65001)
	pSetConsoleCP.Call(65001)
}

// HoldIfOwn 控制台是自己新开的时候，退出前等一下回车，让用户来得及看输出。
func HoldIfOwn() {
	if !owned || os.Stdin == nil {
		return
	}
	fmt.Fprintln(os.Stderr, "\n按回车关闭…")
	buf := make([]byte, 1)
	_, _ = os.Stdin.Read(buf) // 控制台是行输入模式：读到回车才返回
}
