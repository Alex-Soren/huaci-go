package ui

import (
	"image"
	"image/png"
	"os"
)

// SavePNG 把预乘 BGRA 像素（内存里依次是 B、G、R、A）存成 PNG。调试和导出预览用。
func SavePNG(path string, pixels []uint32, w, h int) error {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i, p := range pixels {
		a := uint8(p >> 24)
		img.Pix[i*4+3] = a
		if a == 0 {
			continue
		}
		un := func(c uint32) uint8 {
			v := c * 255 / uint32(a)
			if v > 255 {
				v = 255
			}
			return uint8(v)
		}
		img.Pix[i*4+0] = un(p >> 16 & 0xFF)
		img.Pix[i*4+1] = un(p >> 8 & 0xFF)
		img.Pix[i*4+2] = un(p & 0xFF)
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, img)
}
