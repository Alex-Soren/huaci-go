// 划词译 Go 版：屏幕上任意位置选中文字，点小气泡或按 Ctrl+Shift+T 就地翻译。
//
// 热键：
//
//	Ctrl+Shift+T   翻译当前选中的文字（不依赖小气泡）
//	Ctrl+Alt+S     截屏翻译（框一块图，识别后翻译）
//	Ctrl+Shift+O   打开设置
//	Ctrl+Shift+Q   退出
//	Esc            关闭翻译面板 / 取消框选
package main

import (
	"fmt"
	"os"

	"huaci/internal/app"
	"huaci/internal/appdir"
	"huaci/internal/config"
	"huaci/internal/console"
	"huaci/internal/logging"
	"huaci/internal/selftest"
	"huaci/internal/win32"
)

// Version 版本号。发版时改这里；构建脚本（build.ps1）也会用 -ldflags "-X main.Version=…" 盖掉它。
var Version = "1.0.0"

// singleInstanceMutex 单实例互斥量的名字（和 Python 版同名：两个版本不能同时跑）。
const singleInstanceMutex = "HuaciTranslator.SingleInstance"

var usageText = `划词译 ` + Version + `

用法：
  huaci.exe                    启动（常驻，划词后点气泡翻译）
  huaci.exe --selftest         自检：环境、剪贴板、钩子、各引擎
  huaci.exe --translate "文本"  翻译一段文字（--provider 指定引擎，--json 输出 JSON）
  huaci.exe --demo             演示模式：不装钩子，显示一颗气泡和一个翻译结果
  huaci.exe --quit             让正在运行的划词译退出
  huaci.exe --settings         让正在运行的划词译打开设置
  huaci.exe --autostart on|off 开/关开机自启（在「启动」文件夹里放/删快捷方式）
  huaci.exe --install-hotkey [CTRL+ALT+H]
                               在开始菜单建一个带全局热键的快捷方式，没在运行时按热键启动
  huaci.exe --version          显示版本

热键：Ctrl+Shift+T 翻译  Ctrl+Alt+S 截屏翻译  Ctrl+Shift+O 设置  Ctrl+Shift+Q 退出  Esc 关闭面板`

func hasFlag(args []string, name string) bool { return indexOf(args, name) >= 0 }

func main() {
	appdir.Init()
	logging.Init(appdir.Join("huaci.log"))
	win32.SetDPIAware()
	args := os.Args[1:]

	for _, a := range args {
		if a == "--selftest" || a == "--translate" || a == "--version" || a == "--help" || a == "-h" || a == "--shot" ||
			a == "--autostart" || a == "--install-hotkey" || a == "--quit" || a == "--settings" {
			console.Attach()
			break
		}
	}
	os.Exit(run(args))
}

func run(args []string) int {
	defer console.HoldIfOwn() // 从资源管理器双击跑 --selftest 之类：窗口别一闪就没
	switch {
	case hasFlag(args, "--selftest"):
		return selftest.Run()
	case hasFlag(args, "--translate"):
		return translateCmd(args)
	case hasFlag(args, "--version"):
		fmt.Println("划词译", Version)
		return 0
	case hasFlag(args, "--help"), hasFlag(args, "-h"):
		fmt.Println(usageText)
		return 0
	case hasFlag(args, "--autostart"):
		return autostartCmd(args)
	case hasFlag(args, "--install-hotkey"):
		return hotkeyCmd(args)
	case hasFlag(args, "--quit"):
		return remoteCmd(win32.RemoteQuit, "退出")
	case hasFlag(args, "--settings"):
		return remoteCmd(win32.RemoteSettings, "打开设置")
	}

	// 正常启动只认 --demo 和 --shot 路径
	shot := ""
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--demo":
		case "--shot":
			if i+1 >= len(args) {
				fmt.Println("--shot 后面要跟一个文件路径")
				return 2
			}
			i++
			shot = args[i]
		default:
			fmt.Println("未知参数:", args[i])
			fmt.Println(usageText)
			return 2
		}
	}

	cfg, _ := config.Load()
	demo := hasFlag(args, "--demo") || shot != ""
	if !demo && !win32.AcquireSingleInstance(singleInstanceMutex) {
		return app.AlreadyRunning(cfg)
	}
	return app.New(cfg, app.Options{Demo: demo, Shot: shot}).Run()
}
