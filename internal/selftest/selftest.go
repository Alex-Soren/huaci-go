// Package selftest 自检（对应 app.py 的 --selftest）：环境、剪贴板往返、全局钩子，
// 再加上后续阶段接入的翻译 / 朗读 / OCR。输出里出现「通过」才算成功。
package selftest

import (
	"fmt"
	"runtime"
	"time"

	"huaci/internal/selectx"
	"huaci/internal/usage"
	"huaci/internal/win32"
)

// Extra 各功能模块向自检登记的检查项（避免 selftest 反向依赖它们）。
type Extra struct {
	Name string
	Run  func() (string, bool)
}

var extras []Extra

// Register 登记一项附加检查。
func Register(name string, run func() (string, bool)) {
	extras = append(extras, Extra{name, run})
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// Run 跑自检，返回进程退出码（0 = 通过）。
func Run() int {
	ok := true
	fmt.Println("== 环境 ==")
	fmt.Printf("Go %s %s/%s | DPI scale %.2f\n", runtime.Version(), runtime.GOOS, runtime.GOARCH, win32.DPIScale())
	x, y, w, h := win32.VirtualScreen()
	fmt.Printf("虚拟桌面: (%d, %d) %d×%d\n", x, y, w, h)
	l, t, r, b := win32.WorkAreaCursor()
	fmt.Printf("鼠标所在工作区: (%d, %d)-(%d, %d)\n", l, t, r, b)
	// 自检会动剪贴板，结束后还原，不留痕迹
	snap := selectx.TakeSnapshot()
	defer func() {
		if snap.Restorable() {
			snap.Restore()
		}
	}()
	txt, _ := win32.ClipboardText()
	fmt.Printf("剪贴板文本: %q\n", clip(txt, 40))

	fmt.Println("\n== 剪贴板往返 ==")
	wrote := win32.SetClipboardText("huaci一测")
	back, _ := win32.ClipboardText()
	fmt.Printf("写入 -> %v 读回 -> %q\n", wrote, back)
	if !wrote && win32.SessionLocked() {
		// 屏幕锁着的时候系统不让后台程序碰剪贴板，这一项没法测，不算失败
		fmt.Println("   （屏幕正锁着，系统这时候不让程序访问剪贴板，解锁后再跑一次才能测这一项）")
	} else {
		ok = wrote && back == "huaci一测" && ok
		if !wrote {
			fmt.Println("   剪贴板被别的程序占着打不开。刚复制过大文件的话等它一下；一直不行就是有程序占着不放手。")
		}
	}

	fmt.Println("\n== 全局钩子 ==")
	hooks := win32.NewGlobalHooks(func(win32.HookEvent) bool { return false })
	startErr := hooks.Start()
	time.Sleep(400 * time.Millisecond)
	mouseOK, kbOK := startErr == nil && hooks.MouseOK(), startErr == nil && hooks.KeyboardOK()
	fmt.Printf("鼠标钩子: %s | 键盘钩子: %s\n", yn(mouseOK), yn(kbOK))
	if startErr != nil {
		fmt.Println("  ", startErr)
	}
	ok = mouseOK && kbOK && ok
	hooks.Stop()

	for _, ex := range extras {
		fmt.Printf("\n== %s ==\n", ex.Name)
		line, pass := ex.Run()
		fmt.Println(line)
		ok = pass && ok
	}

	fmt.Printf("\n== 用量 ==\n今日 %d tokens（累计 %d）\n", usage.Today(), usage.Total())
	if ok {
		fmt.Println("\n自检结果: 通过")
		return 0
	}
	fmt.Println("\n自检结果: 有问题")
	return 1
}

func yn(ok bool) string {
	if ok {
		return "OK"
	}
	return "失败"
}
