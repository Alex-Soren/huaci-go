package win32

import (
	"encoding/binary"
	"os"
	"testing"
)

var pDrawIconEx = user32.NewProc("DrawIconEx")

// fakeICO 造一个 .ico：每张"图"是 PNG 签名加两个字节（第 8 个字节是它自己的序号），只看目录。
func fakeICO(sizes ...int) []byte {
	const bodySize = 10
	out := make([]byte, 6+16*len(sizes))
	binary.LittleEndian.PutUint16(out[2:], 1)
	binary.LittleEndian.PutUint16(out[4:], uint16(len(sizes)))
	off := len(out)
	for i, s := range sizes {
		d := out[6+16*i:]
		d[0], d[1] = byte(s), byte(s)
		binary.LittleEndian.PutUint32(d[8:], bodySize)
		binary.LittleEndian.PutUint32(d[12:], uint32(off))
		body := make([]byte, bodySize)
		copy(body, "\x89PNG\r\n\x1a\n")
		body[8] = byte(i)
		out = append(out, body...)
		off += bodySize
	}
	return out
}

func TestICOEntries(t *testing.T) {
	ico := fakeICO(16, 32, 48, 256)
	e := icoEntries(ico)
	if len(e) != 4 || e[0].W != 16 || e[3].W != 256 || !e[0].PNG || e[0].size != 10 || e[2].offset != 70+10+10 {
		t.Errorf("目录解析不对：%+v", e)
	}
	for _, bad := range [][]byte{nil, {0, 0, 2, 0, 1, 0}, {0, 0, 1, 0, 9, 0}} {
		if icoEntries(bad) != nil {
			t.Errorf("%v 不该解析出条目", bad)
		}
	}
	// 条目说的长度超出了文件：那一条要跳过
	if e := icoEntries(ico[:len(ico)-3]); len(e) != 3 {
		t.Errorf("越界的条目应跳过，实际解析出 %d 条", len(e))
	}
}

func TestICOBestEntry(t *testing.T) {
	sizes := []int{16, 32, 48, 64, 128, 256} // 和 assets/huaci.ico 一样的几档
	ico := fakeICO(sizes...)
	cases := []struct {
		want, size int
	}{
		{8, 16},  // 要 8：两倍是 16，最小那张就够
		{16, 32}, // 托盘小图标（100% 缩放）
		{24, 48}, // 托盘小图标（150% 缩放）
		{32, 64},
		{40, 128},
		{200, 256}, // 都不够：挑最大的
	}
	for _, c := range cases {
		data, ok := icoBestEntry(ico, c.want)
		if !ok {
			t.Errorf("want %d：没取到", c.want)
			continue
		}
		if got := sizes[data[8]]; got != c.size {
			t.Errorf("want %d：取到 %d 那张，应为 %d", c.want, got, c.size)
		}
	}
	if _, ok := icoBestEntry(nil, 16); ok {
		t.Error("空内容不该取到条目")
	}
}

// TestIconFromICOLive 用仓库里真的 .ico 建图标，再把图标画出来看它不是空的。
func TestIconFromICOLive(t *testing.T) {
	if testing.Short() {
		t.Skip("跳过需要桌面的测试")
	}
	ico, err := os.ReadFile("../../assets/huaci.ico")
	if err != nil {
		t.Skipf("没有图标文件：%v", err)
	}
	h := IconFromICO(ico, 0)
	if h == 0 {
		t.Fatal("建不出图标")
	}
	defer DestroyIcon(h)

	// 画到 32 位的位图上，数一数不透明的像素
	d := NewDIB(64, 64)
	if d == nil {
		t.Fatal("建不了位图")
	}
	defer d.Free()
	bits := d.Bits()
	r, _, _ := pDrawIconEx.Call(uintptr(d.dc), 0, 0, uintptr(h), 64, 64, 0, 0, 0x0003 /*DI_NORMAL*/)
	if r == 0 {
		t.Fatal("DrawIconEx 失败")
	}
	opaque := 0
	for _, v := range bits {
		if v>>24 != 0 {
			opaque++
		}
	}
	t.Logf("64×64 里不透明像素 %d 个", opaque)
	if opaque < 1000 || opaque > 64*64-50 {
		t.Errorf("图标内容不对：不透明像素 %d 个", opaque)
	}
}
