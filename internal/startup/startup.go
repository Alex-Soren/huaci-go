// Package startup 开机自启和"快捷键启动"：往「启动」文件夹和开始菜单里放 .lnk。
//
// 对应 Python 版的 autostart_on.vbs / autostart_off.vbs / tools/install_hotkey.ps1，这里并进 exe：
//
//	huaci.exe --autostart on|off
//	huaci.exe --install-hotkey [CTRL+ALT+H]
package startup

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"huaci/internal/appdir"
	"huaci/internal/win32"
)

const (
	// LinkName 「启动」文件夹里的文件名。和 Python 版同名：换成 Go 版之后重装一次就覆盖掉旧的。
	LinkName = "Huaci.lnk"
	// MenuLinkName 开始菜单里的文件名（带全局热键的那个快捷方式）。
	MenuLinkName = "划词译.lnk"
	// DefaultHotkey 默认的启动热键。Windows 的快捷方式热键必须带 Ctrl+Alt / Ctrl+Shift 之类的前缀。
	DefaultHotkey = "CTRL+ALT+H"
)

// 「启动」和「程序」两个文件夹。测试会换成临时目录，免得动到真的开机自启。
var (
	startupDir  = func() (string, error) { return win32.SpecialFolder(win32.FolderStartup) }
	programsDir = func() (string, error) { return win32.SpecialFolder(win32.FolderPrograms) }
)

// AutostartLink 「启动」文件夹里那个快捷方式的路径。
func AutostartLink() (string, error) {
	dir, err := startupDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, LinkName), nil
}

// Enabled 是否给本程序装了开机自启。
//
// 只看文件在不在不够：Python 版的自启快捷方式也叫 Huaci.lnk，指向的是 pythonw。
// 所以还要看它指向的是不是本程序；读不出来（比如 COM 抽风）才退回只看文件。
func Enabled() bool {
	p, err := AutostartLink()
	if err != nil || !fileExists(p) {
		return false
	}
	sc, err := win32.LoadShortcut(p)
	if err != nil || sc.Target == "" {
		return true
	}
	return strings.EqualFold(filepath.Clean(sc.Target), filepath.Clean(win32.ExePathOr(appdir.ExePath())))
}

// Set 装上或卸掉开机自启。
func Set(on bool) error {
	p, err := AutostartLink()
	if err != nil {
		return err
	}
	if !on {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	exe := win32.ExePathOr(appdir.ExePath())
	return win32.SaveShortcut(p, win32.Shortcut{
		Target:  exe,
		WorkDir: filepath.Dir(exe),
		Desc:    "划词译 · 选中文字翻译",
		Icon:    exe + ",0",
	})
}

// InstallHotkey 在开始菜单里建一个带全局热键的快捷方式（没在运行时按一下热键就能启动）。返回快捷方式的路径。
func InstallHotkey(key string) (string, error) {
	if key == "" {
		key = DefaultHotkey
	}
	dir, err := programsDir()
	if err != nil {
		return "", err
	}
	exe := win32.ExePathOr(appdir.ExePath())
	p := filepath.Join(dir, MenuLinkName)
	err = win32.SaveShortcut(p, win32.Shortcut{
		Target:  exe,
		WorkDir: filepath.Dir(exe),
		Desc:    "划词译 · Windows 全局划词翻译",
		Icon:    exe + ",0",
		Hotkey:  key,
	})
	return p, err
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}
