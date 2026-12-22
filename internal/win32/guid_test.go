package win32

import (
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestParseGUID(t *testing.T) {
	want := GUID{Data1: 0x7c5a40ef, Data2: 0xa0fb, Data3: 0x4bfc, Data4: [8]byte{0x87, 0x4a, 0xc0, 0xf2, 0xe0, 0xb9, 0xfa, 0x8e}}
	for _, s := range []string{
		"7C5A40EF-A0FB-4BFC-874A-C0F2E0B9FA8E",
		"7c5a40ef-a0fb-4bfc-874a-c0f2e0b9fa8e",
		"{7c5a40ef-a0fb-4bfc-874a-c0f2e0b9fa8e}",
	} {
		if got := ParseGUID(s); got != want {
			t.Errorf("ParseGUID(%q) = %+v，应为 %+v", s, got, want)
		}
	}
	for _, bad := range []string{"", "7C5A40EF-A0FB", "not-a-guid"} {
		if got := ParseGUID(bad); got != (GUID{}) {
			t.Errorf("ParseGUID(%q) 应为全 0，实际 %+v", bad, got)
		}
	}
}

// TestSpecialFolderLive 真的去问系统「启动」「程序」两个文件夹在哪儿。ID 抄错一个字母就会指到别的地方去。
func TestSpecialFolderLive(t *testing.T) {
	if testing.Short() {
		t.Skip("跳过需要桌面的测试")
	}
	profile, _ := windows.Getenv("USERPROFILE")
	if profile == "" {
		t.Skip("没有 USERPROFILE")
	}
	for _, c := range []struct {
		id   GUID
		tail string
	}{
		{FolderStartup, `Start Menu\Programs\Startup`},
		{FolderPrograms, `Start Menu\Programs`},
	} {
		p, err := SpecialFolder(c.id)
		if err != nil {
			t.Fatalf("SpecialFolder：%v", err)
		}
		if !strings.HasSuffix(p, c.tail) || !strings.HasPrefix(strings.ToLower(p), strings.ToLower(profile)+`\`) {
			t.Errorf("文件夹应在本用户的 %q 下、以 %q 结尾，实际 %q", profile, c.tail, p)
		}
	}
	if p, err := SpecialFolder(ParseGUID("not-a-guid")); err == nil {
		t.Errorf("全 0 的 ID 不该解析出文件夹，实际 %q", p)
	}
}
