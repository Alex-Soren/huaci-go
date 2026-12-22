// Package appdir 程序的数据目录：config.json / usage.json / huaci.log 都放这里。
//
//   - exe 旁边有 config.json：便携模式，数据都放在 exe 旁边（带着走）。
//   - 没有（刚下载下来的单个 exe）：数据放在 %LOCALAPPDATA%\huaci，exe 旁边不长任何文件。
//
// 程序的每一项配置都有内置的默认值，所以下载下来就能直接用；只有用户在设置里改了东西，才会生成配置文件。
package appdir

import (
	"os"
	"path/filepath"
	"sync"
)

var (
	once     sync.Once
	dir      string
	exePath  string
	portable bool
)

// Init 在 main 最开头调用一次，之后 Dir()/ExePath() 才可用。
func Init() {
	once.Do(func() {
		if exePath == "" { // 测试里可以预先指定
			if p, err := os.Executable(); err == nil {
				exePath = p
			}
		}
		if d := filepath.Dir(exePath); d != "." && d != "" && fileExists(filepath.Join(d, "config.json")) {
			dir, portable = d, true
			return
		}
		dir = filepath.Join(localAppData(), "huaci")
		_ = os.MkdirAll(dir, 0o755)
	})
}

func localAppData() string {
	if v := os.Getenv("LOCALAPPDATA"); v != "" {
		return v
	}
	if v, err := os.UserCacheDir(); err == nil {
		return v
	}
	return "."
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

// Dir 数据目录。
func Dir() string { Init(); return dir }

// ExePath 当前 exe 的完整路径。
func ExePath() string { Init(); return exePath }

// Portable 为 true 表示数据放在 exe 旁边（便携模式）；false 表示放在 %LOCALAPPDATA% 下。
func Portable() bool { Init(); return portable }

// Join 数据目录下的文件路径。
func Join(names ...string) string {
	return filepath.Join(append([]string{Dir()}, names...)...)
}

// resetForTest 让下一次调用重新判断数据目录。只给测试用。
func resetForTest() {
	once, dir, portable = sync.Once{}, "", false
}
