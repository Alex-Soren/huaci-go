package main

import (
	"fmt"
	"os"
	"strings"

	"huaci/internal/selftest"
	"huaci/internal/startup"
	"huaci/internal/win32"
)

// 系统集成相关的命令：--autostart、--install-hotkey、--quit、--settings。
// 它们都不需要程序在运行，也不占单实例。

// autostartCmd huaci.exe --autostart on|off
func autostartCmd(args []string) int {
	switch strings.ToLower(flagValue(args, "--autostart")) {
	case "on", "1", "true":
		if err := startup.Set(true); err != nil {
			fmt.Println("设置开机自启失败：", err)
			return 1
		}
		p, _ := startup.AutostartLink()
		fmt.Println("开机自启已开启：", p)
	case "off", "0", "false":
		if err := startup.Set(false); err != nil {
			fmt.Println("取消开机自启失败：", err)
			return 1
		}
		fmt.Println("开机自启已关闭")
	default:
		fmt.Println(`用法：huaci.exe --autostart on|off`)
		return 2
	}
	return 0
}

// hotkeyCmd huaci.exe --install-hotkey [CTRL+ALT+H]
func hotkeyCmd(args []string) int {
	key := flagValue(args, "--install-hotkey")
	if key == "" {
		key = flagValue(args, "--hotkey")
	}
	if key == "" {
		key = startup.DefaultHotkey
	}
	key = strings.ToUpper(key)
	if !strings.Contains(key, "CTRL") { // Windows 只认带 Ctrl 的组合
		fmt.Println("快捷方式的热键要带 Ctrl，比如 CTRL+ALT+H：", key)
		return 2
	}
	p, err := startup.InstallHotkey(key)
	if err != nil {
		fmt.Println("建快捷方式失败：", err)
		return 1
	}
	fmt.Println("快捷方式：", p)
	fmt.Println("热键：", key, "（划词译没在运行时按它启动）")
	return 0
}

// remoteCmd 让正在运行的实例做一件事（--quit / --settings）。
func remoteCmd(cmd uintptr, what string) int {
	if win32.SendRemote(cmd) {
		fmt.Printf("已通知划词译%s\n", what)
		return 0
	}
	fmt.Println("划词译没在运行")
	return 1
}

// checkSystem 自检里加两项：系统文件夹能不能找到、.lnk 能不能写。
func checkSystem() (string, bool) {
	startupDir, err := startup.AutostartLink()
	if err != nil {
		return "找不到「启动」文件夹：" + err.Error(), false
	}
	tmp := os.TempDir()
	if err := win32.SaveShortcut(tmp+`\huaci_selftest.lnk`, win32.Shortcut{Target: os.Args[0]}); err != nil {
		return "写快捷方式失败：" + err.Error(), false
	}
	os.Remove(tmp + `\huaci_selftest.lnk`)
	return fmt.Sprintf("启动文件夹 %s；开机自启：%s；快捷方式可写", startupDir, onOff(startup.Enabled())), true
}

func onOff(b bool) string {
	if b {
		return "已开启"
	}
	return "未开启"
}

func init() { selftest.Register("系统集成", checkSystem) }
