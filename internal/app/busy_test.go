package app

import (
	"testing"

	"huaci/internal/config"
	"huaci/internal/usage"
)

// 忙闲是按请求的代号记的：取消之后马上可以重试，旧请求晚到的"结束"不会把新请求的位子清掉。
func TestBusyByGeneration(t *testing.T) {
	config.SetDir(t.TempDir())
	usage.SetDir(t.TempDir())
	defer config.SetDir("")
	a := New(config.Defaults(), Options{})

	a.bumpGen()
	g1 := a.uiGen
	if !a.busyWith(g1) || a.busyWith(g1+1) {
		t.Fatal("空闲时第一次登记应该成功，第二次应该失败")
	}

	// 取消（Esc、点外面、点关闭都走这里）：位子马上让出来
	a.hidePanel()
	if a.busy.Load() != 0 {
		t.Errorf("取消后应该马上算空闲，实际 busy=%d", a.busy.Load())
	}

	// 新的一次登记上之后，旧的那次这时才结束：不能把新的位子清掉
	a.bumpGen()
	g2 := a.uiGen
	if !a.busyWith(g2) {
		t.Fatal("取消后应该能马上发起新的请求")
	}
	a.unbusy(g1)
	if a.busy.Load() != int32(g2) {
		t.Errorf("旧请求结束不该影响新请求，实际 busy=%d", a.busy.Load())
	}
	a.unbusy(g2)
	if a.busy.Load() != 0 {
		t.Error("新请求结束后应该回到空闲")
	}
}
