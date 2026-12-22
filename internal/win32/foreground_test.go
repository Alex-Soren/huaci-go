package win32

import (
	"strings"
	"testing"
)

// 记得下前台窗口是哪个程序：类名和文件名都要有（屏幕锁着、没有前台窗口时允许是空的）。
func TestForegroundProgram(t *testing.T) {
	got := ForegroundProgram()
	t.Logf("前台程序：%q", got)
	if got == "" {
		t.Skip("此刻没有前台窗口")
	}
	if !strings.Contains(got, " / ") || !strings.Contains(got, ".exe") {
		t.Errorf("应当是「窗口类名 / 程序.exe」，实际 %q", got)
	}
}
