// Package usage 每日 token 用量统计（对应 usage.py）。存 usage.json，按日期累计，只保留最近 90 天。
package usage

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"huaci/internal/appdir"
)

var mu sync.Mutex

// dir 非空时覆盖数据目录（仅测试用）
var dir string

// SetDir 覆盖 usage.json 所在目录；传空串恢复默认。仅供测试。
func SetDir(d string) { dir = d }

func path() string {
	if dir != "" {
		return filepath.Join(dir, "usage.json")
	}
	return appdir.Join("usage.json")
}

func load() map[string]int {
	data := map[string]int{}
	raw, err := os.ReadFile(path())
	if err != nil {
		return data
	}
	_ = json.Unmarshal(raw, &data)
	return data
}

func save(data map[string]int) {
	raw, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(path(), raw, 0o644)
}

func key() string { return time.Now().Format("2006-01-02") }

// Add 记一笔，返回今天累计。
func Add(tokens int) int {
	if tokens <= 0 {
		return Today()
	}
	mu.Lock()
	defer mu.Unlock()
	data := load()
	k := key()
	data[k] += tokens
	if len(data) > 90 {
		days := make([]string, 0, len(data))
		for d := range data {
			days = append(days, d)
		}
		sort.Strings(days)
		for _, old := range days[:len(days)-90] {
			delete(data, old)
		}
	}
	save(data)
	return data[k]
}

// Today 今天累计。
func Today() int {
	mu.Lock()
	defer mu.Unlock()
	return load()[key()]
}

// Total 全部累计。
func Total() int {
	mu.Lock()
	defer mu.Unlock()
	sum := 0
	for _, v := range load() {
		sum += v
	}
	return sum
}
