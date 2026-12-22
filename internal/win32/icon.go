package win32

import (
	"bytes"
	"encoding/binary"
	"unsafe"
)

var (
	pCreateIconFromResourceEx = user32.NewProc("CreateIconFromResourceEx")
	pDestroyIcon              = user32.NewProc("DestroyIcon")
)

// icoEntry .ico 里的一张图。
type icoEntry struct {
	W, H   int
	PNG    bool
	offset int
	size   int
}

// icoEntries 解析 .ico 的目录。越界的条目跳过。
func icoEntries(ico []byte) []icoEntry {
	if len(ico) < 6 || binary.LittleEndian.Uint16(ico[2:]) != 1 { // type 必须是 1（图标）
		return nil
	}
	n := int(binary.LittleEndian.Uint16(ico[4:]))
	var out []icoEntry
	for i := 0; i < n; i++ {
		d := ico[6+16*i:]
		if len(d) < 16 {
			break
		}
		w, h := int(d[0]), int(d[1])
		if w == 0 {
			w = 256
		}
		if h == 0 {
			h = 256
		}
		size, off := int(binary.LittleEndian.Uint32(d[8:])), int(binary.LittleEndian.Uint32(d[12:]))
		if off < 0 || size < 0 || off+size > len(ico) {
			continue
		}
		out = append(out, icoEntry{W: w, H: h, PNG: bytes.HasPrefix(ico[off:], []byte("\x89PNG\r\n\x1a\n")), offset: off, size: size})
	}
	return out
}

// icoBestEntry 挑最合适的一张：不小于 want*2 的里最小的那张（系统再缩一点，边缘更干净）；都不够就用最大的。
func icoBestEntry(ico []byte, want int) ([]byte, bool) {
	entries := icoEntries(ico)
	if len(entries) == 0 {
		return nil, false
	}
	target := want * 2
	best := 0
	for i := 1; i < len(entries); i++ {
		e, b := entries[i], entries[best]
		switch {
		case e.W >= target && b.W < target: // 够用的优先
			best = i
		case e.W < target && b.W >= target:
		case e.W >= target: // 都够用：小的优先
			if e.W < b.W {
				best = i
			}
		default: // 都不够：大的优先
			if e.W > b.W {
				best = i
			}
		}
	}
	e := entries[best]
	return ico[e.offset : e.offset+e.size], true
}

// IconFromICO 从 .ico 文件内容里取一张 size×size 的图标（size 为 0 用系统小图标的尺寸）。用完 DestroyIcon。
//
// .ico 里每个条目的内容就是资源里那一段，直接交给 CreateIconFromResourceEx；
// PNG 压缩的条目它也认（Win10/11 实测 16/32/256 都没问题）。
func IconFromICO(ico []byte, size int) HICON {
	if size <= 0 {
		v, _, _ := pGetSystemMetrics.Call(49) // SM_CXSMICON
		size = int(int32(uint32(v)))
	}
	data, ok := icoBestEntry(ico, size)
	if !ok || len(data) == 0 {
		return 0
	}
	h, _, _ := pCreateIconFromResourceEx.Call(
		uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)), 1, 0x00030000, 0, 0, 0)
	return HICON(h)
}

// DestroyIcon 销毁图标。
func DestroyIcon(h HICON) {
	if h != 0 {
		pDestroyIcon.Call(uintptr(h))
	}
}

// WindowIcons 一个窗口用的大、小两个图标。挂到窗口上之后，窗口销毁时记得 Free。
type WindowIcons struct{ Big, Small HICON }

// LoadWindowIcons 按系统的大图标、小图标尺寸从 .ico 里各取一张。
func LoadWindowIcons(ico []byte) WindowIcons {
	big, _, _ := pGetSystemMetrics.Call(11) // SM_CXICON
	return WindowIcons{Big: IconFromICO(ico, int(int32(uint32(big)))), Small: IconFromICO(ico, 0)}
}

// Apply 挂到窗口上：标题栏左上角用小的那个，任务栏和 Alt+Tab 用大的那个。
func (i WindowIcons) Apply(hwnd HWND) {
	if i.Big != 0 {
		pSendMessageW.Call(uintptr(hwnd), wmSetIcon, 1 /* ICON_BIG */, uintptr(i.Big))
	}
	if i.Small != 0 {
		pSendMessageW.Call(uintptr(hwnd), wmSetIcon, 0 /* ICON_SMALL */, uintptr(i.Small))
	}
}

// Free 窗口销毁之后调用。
func (i WindowIcons) Free() {
	DestroyIcon(i.Big)
	DestroyIcon(i.Small)
}

const wmSetIcon = 0x0080
