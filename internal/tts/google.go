package tts

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"huaci/internal/logging"
)

// 谷歌朗读的两个接口，都是网页版自己在用的、没有公开文档的接口。
//
// 主接口 batchexecute：网页版点"朗读"时发的请求（现版 gTTS 也用它），单次约 100 字符。
// 备用接口 translate_tts：老的 GET 接口，单次约 200 字符。
// 照 gTTS 的做法按 100 字符分段。
const (
	googleBatchURL = "https://translate.google.com/_/TranslateWebserverUi/data/batchexecute"
	googleTTSURL   = "https://translate.google.com/translate_tts"
	googleMaxChars = 100
	ua             = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
)

var (
	// 测试里可以替换
	batchURL = googleBatchURL
	ttsURL   = googleTTSURL

	reBatch = regexp.MustCompile(`jQ1olc","\[\\"(.*?)\\"\]`)
)

// googleChunks 把文字合成为若干段 MP3。每段先查磁盘缓存，没有才请求。
func googleChunks(ctx context.Context, text, lang string, slow bool) ([][]byte, error) {
	pieces := Split(text, googleMaxChars)
	out := make([][]byte, 0, len(pieces))
	for _, piece := range pieces {
		if mp3 := cacheGet("google", lang, slow, piece); len(mp3) > 0 {
			out = append(out, mp3)
			continue
		}
		mp3, err := googleOne(ctx, piece, lang, slow)
		if err != nil {
			if len(out) > 0 {
				return out, nil // 前面的段已经能读，后面读不了就先读到这
			}
			return nil, err
		}
		cachePut("google", lang, slow, piece, mp3)
		out = append(out, mp3)
	}
	return out, nil
}

// googleOne 合成一小段：先走主接口，失败再用备用接口。
func googleOne(ctx context.Context, text, lang string, slow bool) ([]byte, error) {
	if mp3, err := googleBatch(ctx, text, lang, slow); err == nil {
		return mp3, nil
	} else {
		logging.Debug("batchexecute 朗读失败：%v", err)
	}
	if mp3, err := googleTTS(ctx, text, lang, slow); err == nil {
		return mp3, nil
	}
	return nil, ErrNoAudio
}

// pyQuote 模拟 Python urllib.parse.quote：除字母数字和 _.-~/ 外全部百分号编码。
func pyQuote(s string) string {
	const hexdigits = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '_', c == '.', c == '-', c == '~', c == '/':
			b.WriteByte(c)
		default:
			b.WriteByte('%')
			b.WriteByte(hexdigits[c>>4])
			b.WriteByte(hexdigits[c&0xF])
		}
	}
	return b.String()
}

// compactJSON 紧凑的 JSON（没有空格）。
func compactJSON(v any) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return strings.TrimRight(buf.String(), "\n")
}

// googleBatch 网页版的 batchexecute 接口。请求体是 f.req=<转义后的 RPC 描述>，
// 返回的文本里有一行是 jQ1olc 后面跟着 base64 的 MP3。
func googleBatch(ctx context.Context, text, lang string, slow bool) ([]byte, error) {
	var speed any // 慢速是 true，正常是 null
	if slow {
		speed = true
	}
	param := compactJSON([]any{text, lang, speed, "null"})
	reqBody := "f.req=" + pyQuote(compactJSON([][][]any{{{"jQ1olc", param, nil, "generic"}}}))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, batchURL, strings.NewReader(reqBody))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded;charset=utf-8")
	req.Header.Set("Referer", "http://translate.google.com/")
	body, err := do(req)
	if err != nil {
		return nil, err
	}
	m := reBatch.FindSubmatch(body)
	if m == nil {
		return nil, errors.New("返回里没有语音数据")
	}
	mp3, err := base64.StdEncoding.DecodeString(string(m[1]))
	if err != nil || !looksLikeMP3(mp3) {
		return nil, errors.New("语音数据不完整")
	}
	return mp3, nil
}

// googleTTS 老的 GET 接口。
func googleTTS(ctx context.Context, text, lang string, slow bool) ([]byte, error) {
	speed := "1"
	if slow {
		speed = "0.5"
	}
	q := url.Values{"ie": {"UTF-8"}, "client": {"tw-ob"}, "q": {text}, "tl": {lang}, "ttsspeed": {speed}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ttsURL+"?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Referer", "https://translate.google.com/")
	body, err := do(req)
	if err != nil {
		return nil, err
	}
	if !looksLikeMP3(body) {
		return nil, errors.New("返回的不是音频")
	}
	return body, nil
}

func do(req *http.Request) ([]byte, error) {
	req.Header.Set("User-Agent", ua)
	ctx, cancel := context.WithTimeout(req.Context(), requestTimeout)
	defer cancel()
	resp, err := Client.Do(req.WithContext(ctx))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	// 读到一半出错就是失败：半截 MP3 要是当成功收下，还会被写进缓存，以后每次都只读半截
	buf, err := io.ReadAll(io.LimitReader(resp.Body, (32<<20)+1))
	if err != nil {
		return nil, err
	}
	if len(buf) > 32<<20 {
		return nil, errors.New("音频太大")
	}
	return buf, nil
}

// looksLikeMP3 开头是不是 MPEG 音频帧（FF Ex）或 ID3 标签。
func looksLikeMP3(b []byte) bool {
	if len(b) < 4 {
		return false
	}
	if bytes.HasPrefix(b, []byte("ID3")) {
		return true
	}
	return b[0] == 0xFF && b[1]&0xE0 == 0xE0
}

// ---------------------------------------------------------------- 缓存
// 每段语音按内容散列存在 %LOCALAPPDATA%\huaci\tts，同一句话第二次读不用再请求。
const cacheLimit = 400

var (
	cacheDirOnce bool
	cacheDirPath string
)

func cacheDir() string {
	if !cacheDirOnce {
		cacheDirOnce = true
		base := os.Getenv("LOCALAPPDATA")
		if base == "" {
			base = os.TempDir()
		}
		cacheDirPath = filepath.Join(base, "huaci", "tts")
	}
	return cacheDirPath
}

func cacheKey(provider, lang string, slow bool, text string) string {
	h := sha1.New()
	fmt.Fprintf(h, "%s|%s|%v|%s", provider, lang, slow, text)
	return hex.EncodeToString(h.Sum(nil)) + ".mp3"
}

func cacheGet(provider, lang string, slow bool, text string) []byte {
	b, err := os.ReadFile(filepath.Join(cacheDir(), cacheKey(provider, lang, slow, text)))
	if err != nil || !looksLikeMP3(b) {
		return nil
	}
	now := time.Now()
	_ = os.Chtimes(filepath.Join(cacheDir(), cacheKey(provider, lang, slow, text)), now, now)
	return b
}

func cachePut(provider, lang string, slow bool, text string, mp3 []byte) {
	dir := cacheDir()
	if os.MkdirAll(dir, 0o755) != nil {
		return
	}
	tmp := filepath.Join(dir, cacheKey(provider, lang, slow, text)+".tmp")
	if os.WriteFile(tmp, mp3, 0o644) != nil {
		return
	}
	_ = os.Rename(tmp, filepath.Join(dir, cacheKey(provider, lang, slow, text)))
	pruneCache(dir)
}

// pruneCache 文件太多时删掉最久没用的。
func pruneCache(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) <= cacheLimit {
		return
	}
	type item struct {
		name string
		mod  time.Time
	}
	var items []item
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".mp3") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		items = append(items, item{e.Name(), info.ModTime()})
	}
	if len(items) <= cacheLimit {
		return
	}
	sort.Slice(items, func(i, j int) bool { return items[i].mod.Before(items[j].mod) })
	for _, it := range items[:len(items)-cacheLimit] {
		_ = os.Remove(filepath.Join(dir, it.name))
	}
}
