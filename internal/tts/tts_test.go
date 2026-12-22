package tts

import (
	"bytes"
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"huaci/internal/config"
)

// fakeMP3 一段像 MP3 的字节：以 MPEG 帧头开头。
var fakeMP3 = append([]byte{0xFF, 0xF3, 0x84, 0xC4}, bytes.Repeat([]byte{7}, 300)...)

// newServer 起假服务器，把谷歌朗读的两个接口都指过去。
func newServer(t *testing.T, h http.HandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	oldClient, oldBatch, oldTTS := Client, batchURL, ttsURL
	Client = &http.Client{Transport: &http.Transport{}}
	batchURL = srv.URL + "/_/TranslateWebserverUi/data/batchexecute"
	ttsURL = srv.URL + "/translate_tts"
	t.Cleanup(func() { Client, batchURL, ttsURL = oldClient, oldBatch, oldTTS })
	return srv
}

// useTempCache 缓存指到临时目录。
func useTempCache(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	oldDir, oldOnce := cacheDirPath, cacheDirOnce
	cacheDirPath, cacheDirOnce = dir, true
	t.Cleanup(func() { cacheDirPath, cacheDirOnce = oldDir, oldOnce })
	return dir
}

func TestSplit(t *testing.T) {
	cases := []struct {
		in   string
		max  int
		want []string
	}{
		{"短句", 100, []string{"短句"}},
		{"", 100, nil},
		{"  两边有空白  ", 100, []string{"两边有空白"}},
		// 上限不到 8 的一律按 8 算
		{"第一句。第二句。第三句。", 5, []string{"第一句。第二句。", "第三句。"}},
		// 前 14 个字里没有任何标点，只能硬切
		{"这是一个很长很长很长很长很长的句子，后面还有半句。结尾。", 14,
			[]string{"这是一个很长很长很长很长很长", "的句子，后面还有半句。结尾。"}},
		{"The quick brown fox jumps over the lazy dog and keeps running far away.", 20,
			[]string{"The quick brown fox", "jumps over the lazy", "dog and keeps", "running far away."}},
		{"第一行\n\n第二行", 100, []string{"第一行", "第二行"}},
		{strings.Repeat("字", 25), 10, []string{strings.Repeat("字", 10), strings.Repeat("字", 10), strings.Repeat("字", 5)}},
	}
	for _, c := range cases {
		got := Split(c.in, c.max)
		if strings.Join(got, "\x00") != strings.Join(c.want, "\x00") {
			t.Errorf("Split(%q, %d) = %q，应为 %q", c.in, c.max, got, c.want)
		}
		limit := max(c.max, 8)
		for _, p := range got {
			if n := len([]rune(p)); n > limit {
				t.Errorf("Split(%q, %d) 的分段 %q 有 %d 字，超过上限", c.in, c.max, p, n)
			}
		}
	}
}

func TestPyQuote(t *testing.T) {
	in := `aA0-_.~/ *+:=,"[]{}\u4f60`
	want := "aA0-_.~/%20%2A%2B%3A%3D%2C%22%5B%5D%7B%7D%5Cu4f60"
	if got := pyQuote(in); got != want {
		t.Errorf("pyQuote = %q，应为 %q", got, want)
	}
}

func TestLooksLikeMP3(t *testing.T) {
	if !looksLikeMP3(fakeMP3) || !looksLikeMP3([]byte("ID3\x04\x00\x00\x00\x00")) {
		t.Error("MP3 开头应被认出来")
	}
	for _, bad := range [][]byte{nil, {1, 2}, {'<', 'h', 't', 'm', 'l'}, {0xFF, 0x0F}} {
		if looksLikeMP3(bad) {
			t.Errorf("%v 不该被当成 MP3", bad)
		}
	}
}

// batchBody 造一个 batchexecute 风格的返回。
func batchBody(mp3 []byte) string {
	return ")]}'\n\n[[\"wrb.fr\",\"jQ1olc\",\"[\\\"" + base64.StdEncoding.EncodeToString(mp3) + "\\\"]\",null,null,null,\"generic\"]]\n"
}

func TestGoogleBatchRequestAndParse(t *testing.T) {
	useTempCache(t)
	var method, path, ctype, referer, body string
	newServer(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		method, path, ctype, referer, body = r.Method, r.URL.Path, r.Header.Get("Content-Type"), r.Header.Get("Referer"), string(raw)
		_, _ = w.Write([]byte(batchBody(fakeMP3)))
	})
	mp3, err := googleBatch(context.Background(), "你好，世界", "zh-CN", false)
	if err != nil || !bytes.Equal(mp3, fakeMP3) {
		t.Fatalf("googleBatch: %d 字节 %v", len(mp3), err)
	}
	if method != "POST" || !strings.HasSuffix(path, "/batchexecute") || !strings.HasPrefix(ctype, "application/x-www-form-urlencoded") || referer != "http://translate.google.com/" {
		t.Errorf("请求形态不对：%s %s %s %s", method, path, ctype, referer)
	}
	form, _ := url.ParseQuery(body)
	freq, _ := form["f.req"]
	// ParseQuery 已经把百分号编码解开了：内层参数是被当成字符串再编码一次的，所以引号带反斜杠
	if len(freq) != 1 || freq[0] != `[[["jQ1olc","[\"你好，世界\",\"zh-CN\",null,\"null\"]",null,"generic"]]]` {
		t.Errorf("请求体不对：%q", body)
	}
}

func TestGoogleFallbackToEndpointB(t *testing.T) {
	useTempCache(t)
	var hits []string
	newServer(t, func(w http.ResponseWriter, r *http.Request) {
		hits = append(hits, r.URL.Path)
		if strings.Contains(r.URL.Path, "batchexecute") {
			w.WriteHeader(500)
			return
		}
		if r.URL.Query().Get("client") != "tw-ob" || r.URL.Query().Get("tl") != "en" || r.URL.Query().Get("q") != "hello" {
			w.WriteHeader(400)
			return
		}
		_, _ = w.Write(fakeMP3)
	})
	mp3, err := googleOne(context.Background(), "hello", "en", false)
	if err != nil || !bytes.Equal(mp3, fakeMP3) {
		t.Fatalf("应退到备用接口：%v", err)
	}
	if len(hits) != 2 {
		t.Errorf("应先试主接口再试备用接口，实际 %v", hits)
	}
}

func TestGoogleAllFail(t *testing.T) {
	useTempCache(t)
	newServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(403)
		_, _ = w.Write([]byte("<html>blocked</html>"))
	})
	if _, err := googleOne(context.Background(), "hello", "en", false); err == nil {
		t.Error("两个接口都不通时应报错")
	}
	// 主接口 200 但返回里没有语音：同样要退到备用接口，最终报错
	newServer(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "batchexecute") {
			_, _ = w.Write([]byte(")]}'\n\n[[\"wrb.fr\",\"xxxxx\",\"[]\"]]\n"))
			return
		}
		w.WriteHeader(500)
	})
	if _, err := googleOne(context.Background(), "hello", "en", false); err == nil {
		t.Error("主接口没有语音数据时应报错")
	}
}

func TestGoogleChunksAndCache(t *testing.T) {
	dir := useTempCache(t)
	var hits int
	text := strings.Repeat("这是一个用来测试分段的句子。", 12) // 13 字 × 12 = 156 字，会切成 2 段
	newServer(t, func(w http.ResponseWriter, r *http.Request) {
		hits++
		_, _ = w.Write([]byte(batchBody(fakeMP3)))
	})
	chunks, err := googleChunks(context.Background(), text, "zh-CN", false)
	if err != nil || len(chunks) != 2 {
		t.Fatalf("应分成 2 段：%d 段 %v", len(chunks), err)
	}
	if hits != 2 {
		t.Errorf("应请求 2 次，实际 %d 次", hits)
	}
	// 第二次：命中缓存，不再请求
	if again, _ := googleChunks(context.Background(), text, "zh-CN", false); len(again) != 2 || hits != 2 {
		t.Errorf("第二次应命中缓存：hits=%d", hits)
	}
	// 缓存目录里确实有文件，后缀 .mp3
	entries, _ := os.ReadDir(dir)
	n := 0
	for _, e := range entries {
		if filepath.Ext(e.Name()) == ".mp3" {
			n++
		}
	}
	if n != 2 {
		t.Errorf("缓存目录应有 2 个 mp3，实际 %d", n)
	}
	// 换了语言就不命中缓存
	googleChunks(context.Background(), text, "en", false)
	if hits != 4 {
		t.Errorf("换语言应重新请求：hits=%d", hits)
	}
}

func TestGooglePartialFailureKeepsEarlierChunks(t *testing.T) {
	useTempCache(t)
	var hits int
	newServer(t, func(w http.ResponseWriter, r *http.Request) {
		hits++
		if hits >= 2 {
			w.WriteHeader(500)
			return
		}
		_, _ = w.Write([]byte(batchBody(fakeMP3)))
	})
	chunks, err := googleChunks(context.Background(), strings.Repeat("这是一个用来测试分段的句子。", 12), "zh-CN", false)
	if err != nil || len(chunks) != 1 {
		t.Errorf("后面的段失败时应保留前面的段：%d 段 %v", len(chunks), err)
	}
}

func TestSpeakUsesSAPIWhenConfigured(t *testing.T) {
	// 这个测试真的会驱动本机语音（会出声），所以和其它出声的实测一样要显式打开
	if os.Getenv("HUACI_TTS_PLAY") == "" {
		t.Skip("设置 HUACI_TTS_PLAY=1 才会出声")
	}
	useTempCache(t)
	var hits int
	newServer(t, func(w http.ResponseWriter, r *http.Request) { hits++ })
	_, _ = Speak(context.Background(), "你好", "zh-CN", config.TTS{Provider: "sapi", Volume: 100})
	Stop()
	if hits != 0 {
		t.Errorf("选本地语音时不应请求谷歌，实际请求 %d 次", hits)
	}
}

// TestSAPILive 列出系统里装的语音（不出声）。需要 COM，Windows 上才能跑。
func TestSAPILive(t *testing.T) {
	if os.Getenv("HUACI_TTS_LIVE") == "" {
		t.Skip("设置 HUACI_TTS_LIVE 才列语音")
	}
	voices := NewSAPI().Voices()
	for _, v := range voices {
		t.Logf("语音：%s", v)
	}
}

// TestGoogleLive 真的向谷歌要一段语音（需要能连上谷歌；不出声）。
func TestGoogleLive(t *testing.T) {
	if os.Getenv("HUACI_TTS_LIVE") == "" {
		t.Skip("设置 HUACI_TTS_LIVE 才连谷歌")
	}
	mp3, err := googleOne(context.Background(), "你好，世界", "zh-CN", false)
	if err != nil {
		t.Fatalf("%v", err)
	}
	t.Logf("拿到 %d 字节，开头 % X", len(mp3), mp3[:4])
}
