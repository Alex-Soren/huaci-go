package ui

import (
	"os"
	"testing"
)

// 界面层依赖 GDI+，测试进程里也要先初始化。
func TestMain(m *testing.M) {
	if err := Init(); err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}
