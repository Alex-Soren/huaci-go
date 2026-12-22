package usage

import (
	"encoding/json"
	"os"
	"testing"
	"time"
)

func TestAddAndTrim(t *testing.T) {
	SetDir(t.TempDir())
	if today := Add(0); today != 0 {
		t.Errorf("不加 token 时应保持 0，实际 %d", today)
	}
	if today := Add(12); today != 12 {
		t.Errorf("Add(12) 应返回 12，实际 %d", today)
	}
	if today := Add(8); today != 20 {
		t.Errorf("当天累计应为 20，实际 %d", today)
	}
	if Today() != 20 || Total() != 20 {
		t.Errorf("Today/Total 应为 20，实际 %d/%d", Today(), Total())
	}

	// 预置 100 天的历史，下一次 Add 之后只剩最近 90 天
	data := map[string]int{}
	today := time.Now().Format("2006-01-02")
	for i := 1; i <= 100; i++ {
		data[time.Now().AddDate(0, 0, -i).Format("2006-01-02")] = 1
	}
	data[today] = 20
	raw, _ := json.Marshal(data)
	os.WriteFile(path(), raw, 0o644)
	Add(1)
	kept := map[string]int{}
	raw, _ = os.ReadFile(path())
	json.Unmarshal(raw, &kept)
	if len(kept) != 90 {
		t.Errorf("超过 90 天后应裁到 90 条，实际 %d", len(kept))
	}
	if _, ok := kept[time.Now().AddDate(0, 0, -100).Format("2006-01-02")]; ok {
		t.Error("100 天前的记录应被裁掉")
	}
	if kept[today] != 21 {
		t.Errorf("当天累计应为 21，实际 %d", kept[today])
	}
}

func TestBrokenFile(t *testing.T) {
	SetDir(t.TempDir())
	os.WriteFile(path(), []byte(`[1,2,3]`), 0o644)
	if Today() != 0 {
		t.Error("文件内容格式不对时应按 0 处理")
	}
	if got := Add(5); got != 5 {
		t.Errorf("格式不对的文件应被覆盖重写，Add(5) 返回 %d", got)
	}
}
