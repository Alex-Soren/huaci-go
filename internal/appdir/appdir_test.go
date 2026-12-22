package appdir

import (
	"os"
	"path/filepath"
	"testing"
)

// exe 旁边有 config.json 就是便携模式（数据放在 exe 旁边）；没有就放到 %LOCALAPPDATA%，exe 旁边不长文件。
func TestDirDecision(t *testing.T) {
	exeDir, local := t.TempDir(), t.TempDir()
	t.Setenv("LOCALAPPDATA", local)
	exePath = filepath.Join(exeDir, "huaci.exe")

	resetForTest()
	if Portable() || Dir() != filepath.Join(local, "huaci") {
		t.Errorf("没有 config.json 时应放到 LOCALAPPDATA 下的 huaci：portable=%v dir=%s", Portable(), Dir())
	}
	if _, err := os.Stat(filepath.Join(exeDir, "config.json")); !os.IsNotExist(err) {
		t.Error("不该在 exe 旁边生成 config.json")
	}
	if _, err := os.Stat(Dir()); err != nil {
		t.Errorf("数据目录应该已经建好：%v", err)
	}

	if err := os.WriteFile(filepath.Join(exeDir, "config.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	resetForTest()
	if !Portable() || Dir() != exeDir {
		t.Errorf("exe 旁边有 config.json 时应使用它：portable=%v dir=%s", Portable(), Dir())
	}
	if Join("usage.json") != filepath.Join(exeDir, "usage.json") {
		t.Errorf("Join 不对：%s", Join("usage.json"))
	}
}
