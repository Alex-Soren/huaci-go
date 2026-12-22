// Package selectx 读取"当前焦点窗口里被选中的文字"（对应 sys_win.copy_selection）。
//
// 做法：等修饰键松开 → 记录剪贴板序号 → 备份剪贴板 → 模拟 Ctrl+C → 等序号变化
// → 读文本 → 还原备份。
package selectx

import (
	"errors"
	"runtime"
	"strings"
	"time"
	"unsafe"

	"huaci/internal/logging"
	"huaci/internal/win32"
)

// 取词的几种结果。都是"值"：调用方和测试拿 errors.Is 比。
var (
	// ErrBusy 剪贴板被别的程序占着（或整个系统的剪贴板卡住了），拿不到选区。
	ErrBusy = errors.New("剪贴板被其它程序占用，稍后再试")
	// ErrNoCopy 发了 Ctrl+C，剪贴板却一直没变：程序没理这一下（不允许复制，或者根本没有选区）。
	ErrNoCopy = errors.New("程序没有响应复制")
	// ErrNotText 剪贴板变了，但里面没有文字：选中的是图片、文件之类的东西。
	ErrNotText = errors.New("选中的不是文字")
	// ErrBlank 复制到的只有空白。
	ErrBlank = errors.New("选中的只有空白")
)

// 等剪贴板变化的时长。第一下 Ctrl+C 等 firstWait，没等到再发、再等；三下都等不到才算失败。
//
// 只发一次、等得又短的话，快速划选之后最容易落空：这时程序往往正忙着处理刚划出来的选区
// （拼写检查、页面自己的划词脚本……），Ctrl+C 排在那堆活儿后面，等它处理完再发一下就赶上了。
// 日志里见过"第一下落空"的情况，第三下是多给的一次机会。
const (
	firstWait  = 450 * time.Millisecond
	secondWait = 700 * time.Millisecond
	thirdWait  = 600 * time.Millisecond
)

// 备份哪些格式：只备份这些常见的、内容已经就绪的格式。
//
// Python 版只备份文本，图片/文件会被 Ctrl+C 冲掉；这里把它们也记下来。但不去碰
// 私有格式（微信截图之类的自定义格式）：读取一个还没生成的格式会让系统去找它的
// 所有者现场生成，所有者没响应的话整个剪贴板都会被卡住。
var keepFormats = []uint32{
	win32.CF_UNICODETEXT, win32.CF_DIB, win32.CF_DIBV5, win32.CF_HDROP,
	16, // CF_LOCALE：和文字一起还原，粘贴时格式才对
}

var keepNames = []string{"PNG", "image/png", "HTML Format", "Rich Text Format"}

// snapshotBudget 备份剪贴板最多花这么久。剪贴板里的东西太大（复制了几百 MB 的文件之类）时，
// 备份会拖过整个取词的超时；备份不完就干脆不还原了（和没开"还原剪贴板"一样），免得还原一半把人家的内容弄丢。
const snapshotBudget = 1200 * time.Millisecond

type snapFormat struct {
	format uint32
	data   []byte
}

// Snapshot 剪贴板的一个快照。
type Snapshot struct {
	empty   bool
	text    string
	hasText bool
	formats []snapFormat
}

// Restorable 有东西可以还原（原来的内容至少成功记下了一部分）。
func (s *Snapshot) Restorable() bool { return s.hasText || len(s.formats) > 0 }

// TakeSnapshot 备份当前剪贴板。打不开剪贴板时返回不可还原的空快照。
func TakeSnapshot() Snapshot {
	var s Snapshot
	if !win32.OpenClipboard(10) {
		return s
	}
	defer win32.CloseClipboard()
	all := win32.ClipboardFormats()
	s.empty = len(all) == 0
	s.text, s.hasText = win32.ClipboardTextLocked()
	keep := map[uint32]bool{}
	for _, f := range keepFormats {
		keep[f] = true
	}
	for _, name := range keepNames {
		if id := win32.ClipboardFormatID(name); id != 0 {
			keep[id] = true
		}
	}
	deadline := time.Now().Add(snapshotBudget)
	for _, f := range all {
		if f == win32.CF_UNICODETEXT || !keep[f] {
			continue
		}
		data, ok := win32.ClipboardDataBytes(f)
		if ok && time.Now().After(deadline) {
			s.formats, s.text, s.hasText = nil, "", false
			break
		}
		if ok {
			s.formats = append(s.formats, snapFormat{format: f, data: data})
		}
	}
	return s
}

// Restore 把快照写回剪贴板（会清掉现有内容）。
func (s *Snapshot) Restore() bool {
	if !s.Restorable() {
		return false
	}
	if !win32.OpenClipboard(20) {
		return false
	}
	defer win32.CloseClipboard()
	win32.EmptyClipboard()
	ok := true
	if s.hasText {
		ok = win32.PutClipboardData(win32.CF_UNICODETEXT, utf16Bytes(win32.UTF16FromString2(s.text))) && ok
	}
	for _, f := range s.formats {
		win32.PutClipboardData(f.format, f.data)
	}
	return ok
}

func utf16Bytes(u []uint16) []byte {
	return unsafe.Slice((*byte)(unsafe.Pointer(&u[0])), len(u)*2)
}

// CopySelection 取当前焦点窗口里选中的文字。
//
// restore 为 true 时把剪贴板还原成复制之前的样子（原来的剪贴板是空的就保留复制到的文字）。
// 整个过程限时：读剪贴板偶尔会被卡住，不能让界面一直等着。
// 读不到时返回 ErrNoCopy / ErrNotText / ErrBlank 之一，调用方据此说清楚是哪种情况。
func CopySelection(restore bool) (string, error) {
	done := make(chan result, 1)
	go func() {
		// 剪贴板是"谁打开谁关"：OpenClipboard 和 CloseClipboard 得在同一个线程上。
		// 不钉住的话，协程半路被调度到别的线程上，关的时候就会失败（ERROR_CLIPBOARD_NOT_OPEN），
		// 原来那个线程一直开着剪贴板。
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer func() {
			if r := recover(); r != nil {
				done <- result{err: ErrBusy}
			}
		}()
		done <- copySelection(restore)
	}()
	select {
	case r := <-done:
		return r.text, r.err
	case <-time.After(3 * time.Second):
		return "", ErrBusy
	}
}

type result struct {
	text string
	err  error
}

func copySelection(restore bool) result {
	win32.WaitModifiersFree(600 * time.Millisecond)
	win32.WaitMouseButtonFree(400 * time.Millisecond)
	seqBefore := win32.ClipboardSeq()
	var snap Snapshot
	if restore {
		snap = TakeSnapshot()
	}

	t0 := time.Now()
	var text string
	seq := seqBefore
	err := ErrNoCopy
	for i, wait := range []time.Duration{firstWait, secondWait, thirdWait} {
		if i > 0 { // 没等到：再发一下
			logging.Log("取词：第 %d 下 Ctrl+C 等了 %d 毫秒剪贴板没变，再发一下", i, time.Since(t0).Milliseconds())
			time.Sleep(60 * time.Millisecond)
		}
		text, seq, err = tryCopy(seqBefore, wait)
		if err != ErrNoCopy {
			if i > 0 && err == nil {
				logging.Log("取词：第 %d 下 Ctrl+C 才等到，离第一下 %d 毫秒", i+1, time.Since(t0).Milliseconds())
			}
			break
		}
	}
	if err == ErrNoCopy {
		// 区分两种原因：剪贴板被别的程序占着（能打开就说明不是），还是前台程序真的没响应
		if !win32.OpenClipboard(1) {
			logging.Log("取词：三下 Ctrl+C 都没等到，剪贴板此刻被别的程序占着")
			err = ErrBusy
		} else {
			win32.CloseClipboard()
			logging.Log("取词：三下 Ctrl+C 都没等到，剪贴板能打开，是前台程序没有响应")
		}
	}

	// 还原：等一小会儿，确认期间没有别的程序再改写剪贴板
	if restore && !snap.empty && snap.Restorable() {
		time.Sleep(30 * time.Millisecond)
		if win32.ClipboardSeq() == seq {
			snap.Restore()
		}
	}
	text = strings.TrimSpace(text)
	if err == nil && text == "" {
		err = ErrBlank
	}
	return result{text: text, err: err}
}

// tryCopy 发一下 Ctrl+C，等剪贴板变，再把文字读出来。seq 是读到时的剪贴板序号。
func tryCopy(seqBefore uint32, wait time.Duration) (text string, seq uint32, err error) {
	if n := win32.SendCtrlKey('C'); n != 4 {
		logging.Log("取词：模拟的 Ctrl+C 系统没收下（SendInput 返回 %d/4），可能前台程序权限更高", n)
	}
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		if win32.ClipboardSeq() != seqBefore {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if win32.ClipboardSeq() == seqBefore {
		return "", seqBefore, ErrNoCopy
	}
	got, ok, formats := win32.ClipboardTextAndFormats()
	if !ok {
		logging.Log("取词：剪贴板变了，但里面没有文字。格式：%v", formats)
		return "", win32.ClipboardSeq(), ErrNotText
	}
	return got, win32.ClipboardSeq(), nil
}
