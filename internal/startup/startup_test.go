package startup

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"huaci/internal/win32"
)

// normalizeHotkey 把 "Alt+Ctrl+H" 和 "CTRL+ALT+H" 看成同一个组合（WScript.Shell 存的时候会规范成自己的写法）。
func normalizeHotkey(s string) string {
	parts := strings.Split(strings.ToUpper(s), "+")
	sort.Strings(parts)
	return strings.Join(parts, "+")
}

// useTempFolders 把「启动」和「程序」两个文件夹指到临时目录，免得动到真的开机自启。
func useTempFolders(t *testing.T) {
	t.Helper()
	start, programs := t.TempDir(), t.TempDir()
	oldStart, oldPrograms := startupDir, programsDir
	startupDir = func() (string, error) { return start, nil }
	programsDir = func() (string, error) { return programs, nil }
	t.Cleanup(func() { startupDir, programsDir = oldStart, oldPrograms })
}

func exe(t *testing.T) string {
	t.Helper()
	p, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func read(t *testing.T, path string) win32.Shortcut {
	t.Helper()
	sc, err := win32.LoadShortcut(path)
	if err != nil {
		t.Fatal(err)
	}
	return sc
}

// 装上、查到、覆盖、卸掉，再建带热键的那个；都写进临时目录后读回来核对。
func TestAutostartAndHotkey(t *testing.T) {
	if testing.Short() {
		t.Skip("跳过需要 WScript.Shell 的测试")
	}
	useTempFolders(t)

	if Enabled() {
		t.Error("临时目录里不该已经有开机自启")
	}
	if err := Set(false); err != nil {
		t.Errorf("没装过也应能「取消」：%v", err)
	}
	if err := Set(true); err != nil {
		t.Fatalf("装开机自启：%v", err)
	}
	if !Enabled() {
		t.Fatal("装完之后应能查到")
	}
	link := filepath.Join(mustDir(t, startupDir), LinkName)
	sc := read(t, link)
	if !samePath(sc.Target, exe(t)) {
		t.Errorf("开机自启的快捷方式指向 %q，应为 %q", sc.Target, exe(t))
	}
	if sc.Hotkey != "" {
		t.Errorf("开机自启的快捷方式不该带热键，实际 %q", sc.Hotkey)
	}
	if err := Set(true); err != nil {
		t.Errorf("重复装应覆盖而不是报错：%v", err)
	}
	if err := Set(false); err != nil {
		t.Errorf("卸掉开机自启：%v", err)
	}
	if Enabled() {
		t.Error("卸掉之后不该再查到")
	}

	p, err := InstallHotkey("")
	if err != nil {
		t.Fatalf("建带热键的快捷方式：%v", err)
	}
	if filepath.Dir(p) != mustDir(t, programsDir) || filepath.Base(p) != MenuLinkName {
		t.Errorf("快捷方式的路径不对：%s", p)
	}
	sc = read(t, p)
	if !samePath(sc.Target, exe(t)) {
		t.Errorf("快捷方式指向 %q，应为 %q", sc.Target, exe(t))
	}
	if sc.Hotkey != DefaultHotkey && normalizeHotkey(sc.Hotkey) != normalizeHotkey(DefaultHotkey) {
		t.Errorf("热键应为 %q，实际 %q", DefaultHotkey, sc.Hotkey)
	}
	if sc.Icon == "" {
		t.Error("快捷方式应带图标位置")
	}
}

func mustDir(t *testing.T, f func() (string, error)) string {
	t.Helper()
	d, err := f()
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func samePath(a, b string) bool {
	return filepath.Clean(a) == filepath.Clean(b)
}
