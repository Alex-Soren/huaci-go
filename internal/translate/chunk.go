package translate

import "strings"

// Chunks 把长文本切成不超过 size 个字符的块，优先在句号、换行、空格处断开
// （对应 translate._chunks，按字符数而不是字节数计）。
func Chunks(text string, size int) []string {
	r := []rune(strings.TrimSpace(text))
	if len(r) <= size {
		if len(r) == 0 {
			return nil
		}
		return []string{string(r)}
	}
	var out []string
	for len(r) > size {
		head := r[:size]
		cut := lastIndexWithin(head, "。")
		for _, sep := range []string{". ", "\n", " "} {
			if i := lastIndexWithin(head, sep); i > cut {
				cut = i
			}
		}
		if float64(cut) > float64(size)*0.5 {
			cut++
		} else {
			cut = size
		}
		out = append(out, string(r[:cut]))
		r = r[cut:]
	}
	if len(r) > 0 {
		out = append(out, string(r))
	}
	return out
}

// lastIndexWithin 子串在 head 内最后一次出现的起始下标（要求整个子串落在 head 里），找不到返回 -1。
// 等价于 Python 的 head.rfind(sub, 0, len(head))。
func lastIndexWithin(head []rune, sub string) int {
	s := []rune(sub)
	last := -1
	for i := 0; i+len(s) <= len(head); i++ {
		if runesEqual(head[i:i+len(s)], s) {
			last = i
		}
	}
	return last
}

func runesEqual(a, b []rune) bool {
	for i := range b {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
