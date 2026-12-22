package win32

import "unsafe"

// BLENDFUNCTION UpdateLayeredWindow 的混合参数。
type BLENDFUNCTION struct {
	BlendOp, BlendFlags, SourceConstantAlpha, AlphaFormat byte
}

// SIZE / POINT for UpdateLayeredWindow
type SIZE struct{ CX, CY int32 }

// UpdateLayered 用预乘像素更新分层窗口的内容，并把它放到屏幕 (x, y)。
// 像素布局：自上而下，每像素 4 字节，内存顺序 B、G、R、A。窗口需要 WS_EX_LAYERED。
func (w *Window) UpdateLayered(pixels []uint32, width, height, x, y int) error {
	return w.UpdateLayeredAlpha(pixels, width, height, x, y, 255)
}

// UpdateLayeredAlpha 同 UpdateLayered，再给整个窗口乘一个整体透明度 alpha（0-255）。
// 用 UpdateLayeredWindow 的窗口不能用 SetLayeredWindowAttributes 调透明度，淡入淡出只能走这里。
func (w *Window) UpdateLayeredAlpha(pixels []uint32, width, height, x, y int, alpha int) error {
	if w.hwnd == 0 {
		return errNoWindow
	}
	if len(pixels) != width*height {
		return errNoWindow
	}
	r, _, _ := pGetDC.Call(0)
	screen := HDC(r)
	if screen == 0 {
		return errNoWindow
	}
	defer pReleaseDC.Call(0, uintptr(screen))
	r, _, _ = pCreateCompatibleDC.Call(uintptr(screen))
	memDC := HDC(r)
	if memDC == 0 {
		return errNoWindow
	}
	defer pDeleteDC.Call(uintptr(memDC))
	bi := BITMAPINFOHEADER{Size: uint32(unsafe.Sizeof(BITMAPINFOHEADER{})), Width: int32(width), Height: int32(-height),
		Planes: 1, BitCount: 32}
	var bits uintptr
	r, _, _ = pCreateDIBSection.Call(uintptr(memDC), uintptr(unsafe.Pointer(&bi)), 0,
		uintptr(unsafe.Pointer(&bits)), 0, 0)
	bmp := HBITMAP(r)
	if bmp == 0 || bits == 0 {
		return errNoWindow
	}
	defer pDeleteObject.Call(uintptr(bmp))
	copy(unsafe.Slice((*uint32)(toPointer(bits)), len(pixels)), pixels)
	old, _, _ := pSelectObject.Call(uintptr(memDC), uintptr(bmp))
	defer pSelectObject.Call(uintptr(memDC), old)

	size := SIZE{int32(width), int32(height)}
	dst := POINT{int32(x), int32(y)}
	src := POINT{0, 0}
	blend := BLENDFUNCTION{BlendOp: AC_SRC_OVER, SourceConstantAlpha: byte(clampByte(alpha)), AlphaFormat: AC_SRC_ALPHA}
	ret, _, _ := pUpdateLayeredWindow.Call(uintptr(w.hwnd), uintptr(screen), uintptr(unsafe.Pointer(&dst)),
		uintptr(unsafe.Pointer(&size)), uintptr(memDC), uintptr(unsafe.Pointer(&src)),
		0, uintptr(unsafe.Pointer(&blend)), ULW_ALPHA)
	if ret == 0 {
		return errNoWindow
	}
	return nil
}

func clampByte(v int) int {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return v
}
