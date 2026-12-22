// Package logging 运行日志（对应 app.py 的 log）。写到程序目录下的 huaci.log，
// HUACI_DEBUG=1 时 Debug() 也写。
package logging

import (
	"fmt"
	"os"
	"sync"
	"time"
)

var (
	mu    sync.Mutex
	path  string
	debug bool
)

// Init 打开日志文件。文件超过 maxBytes 就先转存成 .1 再新开一个（Python 版不轮转，这里顺手加个上限）。
func Init(p string) {
	mu.Lock()
	defer mu.Unlock()
	path = p
	debug = os.Getenv("HUACI_DEBUG") != ""
	if st, err := os.Stat(p); err == nil && st.Size() > 5<<20 {
		_ = os.Rename(p, p+".1")
	}
}

func write(format string, a ...any) {
	mu.Lock()
	defer mu.Unlock()
	if path == "" {
		return
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s %s\n", time.Now().Format("2006-01-02 15:04:05"), fmt.Sprintf(format, a...))
}

// Log 追加一行日志。
func Log(format string, a ...any) { write(format, a...) }

// Debug 仅在 HUACI_DEBUG 下写日志。
func Debug(format string, a ...any) {
	if debug {
		write(format, a...)
	}
}

// DebugEnabled 是否开了调试日志。
func DebugEnabled() bool { return debug }
