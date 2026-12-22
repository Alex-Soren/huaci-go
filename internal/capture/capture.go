// Package capture 屏幕截图：直接从屏幕抓进位图（物理像素）。
package capture

import (
	"errors"
	"image"
	"image/png"
	"os"

	"huaci/internal/win32"
)

var errCapture = errors.New("截图失败")

// VirtualScreen 抓取整个桌面（含多显示器），物理像素。
func VirtualScreen() (*image.RGBA, error) {
	x, y, w, h := win32.VirtualScreen()
	return Region(x, y, w, h)
}

// Region 抓取屏幕上一块区域（物理像素）。
func Region(x, y, w, h int) (*image.RGBA, error) {
	if w <= 0 || h <= 0 {
		return nil, errors.New("要截的区域是空的")
	}
	d := win32.CaptureScreen(x, y, w, h)
	if d == nil {
		return nil, errCapture
	}
	defer d.Free()
	return d.ToRGBA(), nil
}

// SavePNG 把截图存成 PNG。
func SavePNG(path string, img image.Image) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, img)
}
