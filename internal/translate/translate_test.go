package translate

import (
	"encoding/base64"
	"encoding/json"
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

// recorded 假服务器收到的一次请求。
type recorded struct {
	method, path, query, body, ua, auth, contentType string
}

func record(r *http.Request) recorded {
	b, _ := io.ReadAll(r.Body)
	return recorded{method: r.Method, path: r.URL.Path, query: r.URL.RawQuery, body: string(b),
		ua: r.Header.Get("User-Agent"), auth: r.Header.Get("Authorization"), contentType: r.Header.Get("Content-Type")}
}

// newServer 起假服务器，并把引擎指过去、换成不走代理的客户端。
func newServer(t *testing.T, h http.HandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	oldClient, oldGoogle, oldMy, oldAli := Client, googleURL, mymemoryURL, aliyunEndpoint
	Client = &http.Client{Transport: &http.Transport{}}
	googleURL = srv.URL + "/translate_a/single"
	mymemoryURL = srv.URL + "/get"
	aliyunEndpoint = srv.URL
	t.Cleanup(func() {
		Client, googleURL, mymemoryURL, aliyunEndpoint = oldClient, oldGoogle, oldMy, oldAli
	})
	return srv
}

func jsonResp(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

// ---------------------------------------------------------------- 语言判断

func TestScriptOf(t *testing.T) {
	cases := map[string]string{
		"":                         "auto",
		"hello world":              "auto",
		"你好，世界":                    "zh",
		"こんにちは世界":                  "ja",
		"안녕하세요 세계":                 "ko",
		"カタカナ":                     "ja",
		"mixed 中文 and english":     "auto",
		"这是中文 this is a long text": "auto",
	}
	for in, want := range cases {
		if got := ScriptOf(in); got != want {
			t.Errorf("ScriptOf(%q) = %q，应为 %q", in, got, want)
		}
	}
}

func TestPickTargets(t *testing.T) {
	cfg := config.Config{Target: "zh-CN", AutoSwap: true}
	if src, target := PickTargets("你好世界", cfg); src != "zh" || target != "en" {
		t.Errorf("中文原文 + auto_swap 应翻成英文，得到 %q→%q", src, target)
	}
	if src, target := PickTargets("こんにちは", cfg); src != "ja" || target != "zh-CN" {
		t.Errorf("日文不应互换，得到 %q→%q", src, target)
	}
	if src, target := PickTargets("hello", cfg); src != "auto" || target != "zh-CN" {
		t.Errorf("英文应保持目标语言，得到 %q→%q", src, target)
	}
	cfg.AutoSwap = false
	if _, target := PickTargets("你好世界", cfg); target != "zh-CN" {
		t.Error("关掉 auto_swap 后中文不应互换")
	}
	cfg.AutoSwap, cfg.Target = true, "ja"
	if src, target := PickTargets("你好世界", cfg); src != "zh" || target != "ja" {
		t.Error("目标语言不是中文时不应互换")
	}
}

func TestIsWordLike(t *testing.T) {
	yes := []string{"hello", "photosynthesis", "你好世界", "web服务器"}
	no := []string{"", "   ", "Hello, world", "这是一个句子。", strings.Repeat("字", 25), "a\nb", "x\ty"}
	for _, s := range yes {
		if !IsWordLike(s) {
			t.Errorf("%q 应该算单词/短语", s)
		}
	}
	for _, s := range no {
		if IsWordLike(s) {
			t.Errorf("%q 不应算单词/短语", s)
		}
	}
}

func TestLooksUntranslated(t *testing.T) {
	if !LooksUntranslated("あいうえおかきくけこ", "あいうえおかきくけこ") {
		t.Error("完全相同的长文本应判为未翻译")
	}
	if LooksUntranslated("hello", "hello") {
		t.Error("太短的文本不判断")
	}
	if LooksUntranslated("abcdefgh", "ijklmnop") {
		t.Error("完全不同的文本不算未翻译")
	}
	if LooksUntranslated(strings.Repeat("a", 30), strings.Repeat("b", 10)) {
		t.Error("长度相差一倍以上不算未翻译")
	}
}

// ---------------------------------------------------------------- 分块

func TestChunks(t *testing.T) {
	if got := Chunks("  短文本  ", 10); len(got) != 1 || got[0] != "短文本" {
		t.Errorf("短文本应原样一块，得到 %q", got)
	}
	if got := Chunks("", 10); got != nil {
		t.Errorf("空文本不应切块，得到 %q", got)
	}

	// 句号在后半段：在句号后断开
	text := strings.Repeat("字", 60) + "。" + strings.Repeat("文", 60)
	got := Chunks(text, 100)
	if len(got) != 2 || got[0] != strings.Repeat("字", 60)+"。" {
		t.Errorf("应在句号后断开，得到 %d 块，第 1 块长 %d", len(got), len([]rune(got[0])))
	}

	// 句号在前半段：不到一半，硬切
	text = strings.Repeat("字", 30) + "。" + strings.Repeat("文", 90)
	got = Chunks(text, 100)
	if len(got) != 2 || len([]rune(got[0])) != 100 {
		t.Errorf("断点在前半段应硬切，得到 %d 块，第 1 块长 %d", len(got), len([]rune(got[0])))
	}

	// 没有任何分隔：按字符数硬切（不是字节数）
	text = strings.Repeat("中", 250)
	got = Chunks(text, 100)
	if len(got) != 3 || len([]rune(got[2])) != 50 {
		t.Errorf("中文应按字符数切，得到 %d 块", len(got))
	}
	for _, c := range got {
		if len([]rune(c)) > 100 {
			t.Errorf("块 %q 超过 100 字符", c)
		}
	}
}

// ---------------------------------------------------------------- Google

func TestParseGoogle(t *testing.T) {
	body := `[[["你好世界","hello world",null,null,10]],null,"en",null,null,null,0.76,[],[["en"],null,[0.76],["en"]]]`
	out, det, err := parseGoogle([]byte(body))
	if err != nil || out != "你好世界" || det != "en" {
		t.Fatalf("解析结果 %q %q %v", out, det, err)
	}
	// 多段拼接，null 段跳过
	body = `[[["第一段","a",null,null,3],null,["第二段","b",null,null,3]],null,"zh-CN"]`
	if out, det, _ = parseGoogle([]byte(body)); out != "第一段第二段" || det != "zh-CN" {
		t.Fatalf("多段解析 %q %q", out, det)
	}
	// 什么都没识别出来
	if out, det, err = parseGoogle([]byte(`[null,null,"en"]`)); err != nil || out != "" || det != "en" {
		t.Fatalf("空结果 %q %q %v", out, det, err)
	}
	for _, bad := range []string{`<html>blocked</html>`, `{}`, `[]`, `not json`} {
		if _, _, err := parseGoogle([]byte(bad)); err == nil {
			t.Errorf("%q 应报格式异常", bad)
		}
	}
}

func TestGoogleShortGetLongPost(t *testing.T) {
	var reqs []recorded
	newServer(t, func(w http.ResponseWriter, r *http.Request) {
		reqs = append(reqs, record(r))
		jsonResp(w, json.RawMessage(`[[["你好世界","hello world",null,null,10]],null,"en"]`))
	})
	out, det, err := google("hello world", "zh-CN")
	if err != nil || out != "你好世界" || det != "en" {
		t.Fatalf("google: %q %q %v", out, det, err)
	}
	q, _ := url.ParseQuery(reqs[0].query)
	if reqs[0].method != "GET" || q.Get("client") != "gtx" || q.Get("sl") != "auto" || q.Get("tl") != "zh-CN" || q.Get("dt") != "t" || q.Get("q") != "hello world" {
		t.Errorf("短文本应 GET 且参数齐全，得到 %+v", reqs[0])
	}
	if !strings.Contains(reqs[0].ua, "Chrome/") {
		t.Error("应带浏览器 UA")
	}

	// 1500 字符以上的块改成 POST 表单
	reqs = nil
	long := strings.Repeat("word ", 320) // 1600 字符
	if _, _, err := google(long, "zh-CN"); err != nil {
		t.Fatal(err)
	}
	q, _ = url.ParseQuery(reqs[0].query)
	form, _ := url.ParseQuery(reqs[0].body)
	if reqs[0].method != "POST" || q.Get("q") != "" || strings.TrimSpace(form.Get("q")) != strings.TrimSpace(long) {
		t.Errorf("长文本应 POST，正文放在表单里，得到 method=%s query=%q body=%q", reqs[0].method, reqs[0].query, firstChars(reqs[0].body, 40))
	}
	if !strings.HasPrefix(reqs[0].contentType, "application/x-www-form-urlencoded") {
		t.Errorf("POST 的 Content-Type %q", reqs[0].contentType)
	}
}

func TestGoogleErrors(t *testing.T) {
	newServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(429)
		w.Write([]byte("<html>Sorry...</html>"))
	})
	_, _, err := google("hello", "zh-CN")
	if err == nil || err.Error() != "Google 接口失败：HTTPError" {
		t.Errorf("429 应报 HTTPError，得到 %v", err)
	}

	// 200 但不是预期的 JSON
	newServer(t, func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"error":1}`)) })
	_, _, err = google("hello", "zh-CN")
	if err == nil || err.Error() != "Google 返回格式异常" {
		t.Errorf("格式不对应报「Google 返回格式异常」，得到 %v", err)
	}
}

// ---------------------------------------------------------------- MyMemory

func TestMyMemory(t *testing.T) {
	var reqs []recorded
	newServer(t, func(w http.ResponseWriter, r *http.Request) {
		reqs = append(reqs, record(r))
		jsonResp(w, map[string]any{"responseData": map[string]any{"translatedText": "hello world " + string([]rune(r.URL.Query().Get("q"))[0])}})
	})
	out, src, err := mymemory("你好世界", "en")
	if err != nil || src != "zh-CN" || out != "hello world 你" {
		t.Fatalf("mymemory: %q %q %v", out, src, err)
	}
	q, _ := url.ParseQuery(reqs[0].query)
	if q.Get("langpair") != "zh-CN|en" {
		t.Errorf("中文原文应按 zh-CN 发，得到 %q", q.Get("langpair"))
	}
	// 法语被当成英文发（Python 版的已知局限，保持一致）
	reqs = nil
	mymemory("bonjour le monde", "zh-CN")
	q, _ = url.ParseQuery(reqs[0].query)
	if q.Get("langpair") != "en|zh-CN" {
		t.Errorf("其它语言按 en 发，得到 %q", q.Get("langpair"))
	}
}

// ---------------------------------------------------------------- LLM / 视觉

func TestLLMPromptChoice(t *testing.T) {
	cases := []struct {
		name         string
		text         string
		autoDir, ocr bool
		wantContains string
		notContains  string
	}{
		{"普通句子", "This is a long sentence about things.", false, false, "你是专业翻译。把用户给的原文翻译成简体中文。", "词典式"},
		{"单词", "photosynthesis", false, false, "词典式解释", "只输出译文本身"},
		{"自动方向", "This is a long sentence.", true, false, "先判断原文的主要语言", "把用户给的原文翻译成"},
		{"OCR 长句", "This is a long sentence from a screenshot.", false, true, "由 OCR 从截图中识别", "词典式"},
		{"OCR 短句也走纠错", "这是截图里的短中文", false, true, "由 OCR 从截图中识别", "词典式"},
		{"关掉自动方向时的单词", "hello", false, false, "词典式解释", ""},
	}
	for _, c := range cases {
		got := llmPrompt(c.text, "zh-CN", c.autoDir, c.ocr)
		if !strings.Contains(got, c.wantContains) || (c.notContains != "" && strings.Contains(got, c.notContains)) {
			t.Errorf("%s：提示词选择不对\n got: %s", c.name, got)
		}
	}
	if got := llmPrompt("x", "en", false, false); !strings.Contains(got, "用English输出") {
		t.Errorf("{target} 应替换成语言显示名，得到 %s", got)
	}
}

func TestLLMRequestAndUsage(t *testing.T) {
	var req recorded
	var body chatRequest
	srv := newServer(t, func(w http.ResponseWriter, r *http.Request) {
		req = record(r)
		json.Unmarshal([]byte(req.body), &body)
		jsonResp(w, map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"content": " 你好世界\n"}}},
			"usage":   map[string]any{"prompt_tokens": 12, "completion_tokens": 5, "total_tokens": 17},
		})
	})
	// 末尾的斜杠会被去掉
	cfg := config.Config{LLM: config.Creds{APIKey: "sk-test", BaseURL: srv.URL + "/", Model: "deepseek-chat"}}
	out, det, usage, err := llm("hello world", "zh-CN", cfg, false, false)
	if err != nil || out != "你好世界" || det != "auto" {
		t.Fatalf("llm: %q %q %v", out, det, err)
	}
	if usage == nil || usage.Prompt != 12 || usage.Completion != 5 || usage.Total != 17 {
		t.Errorf("用量解析不对：%+v", usage)
	}
	if req.path != "/chat/completions" || req.auth != "Bearer sk-test" {
		t.Errorf("请求地址或鉴权头不对：%+v", req)
	}
	if body.Model != "deepseek-chat" || body.Temperature != 0.2 || len(body.Messages) != 2 {
		t.Errorf("请求体不对：%+v", body)
	}
	if body.Messages[0].Role != "system" || body.Messages[1].Role != "user" || body.Messages[1].Content != "hello world" {
		t.Errorf("消息不对：%+v", body.Messages)
	}
}

func TestLLMErrors(t *testing.T) {
	// 没配 Key
	cfg := config.Config{}
	if _, _, _, err := llm("hi", "zh-CN", cfg, false, false); err == nil || err.Error() != "未配置 API Key" {
		t.Errorf("没配 Key 应报错，得到 %v", err)
	}
	// 非 200
	srv := newServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(401)
		w.Write([]byte(`{"error":{"message":"invalid key"}}`))
	})
	cfg.LLM = config.Creds{APIKey: "k", BaseURL: srv.URL}
	_, _, _, err := llm("hi", "zh-CN", cfg, false, false)
	if err == nil || !strings.HasPrefix(err.Error(), "LLM 返回 401：") {
		t.Errorf("401 应带上正文开头，得到 %v", err)
	}
	// 200 但结构不对
	srv2 := newServer(t, func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"choices":[]}`)) })
	cfg.LLM.BaseURL = srv2.URL
	if _, _, _, err := llm("hi", "zh-CN", cfg, false, false); err == nil || err.Error() != "LLM 返回格式异常" {
		t.Errorf("结构不对应报格式异常，得到 %v", err)
	}
}

func TestVision(t *testing.T) {
	if VisionReady(config.Config{}) {
		t.Error("没配 Key 不应算就绪")
	}
	img := filepath.Join(t.TempDir(), "shot.png")
	png := []byte{0x89, 'P', 'N', 'G', 1, 2, 3}
	os.WriteFile(img, png, 0o644)

	var req recorded
	srv := newServer(t, func(w http.ResponseWriter, r *http.Request) {
		req = record(r)
		jsonResp(w, map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": "你好世界"}}},
			"usage": map[string]any{"total_tokens": 99}})
	})
	cfg := config.Config{Vision: config.Creds{APIKey: "vk", BaseURL: srv.URL + "/v1", Model: "gpt-4o-mini"}}
	out, usage, err := VisionTranslate(img, cfg, "zh-CN")
	if err != nil || out != "你好世界" || usage == nil || usage.Total != 99 {
		t.Fatalf("vision: %q %+v %v", out, usage, err)
	}
	if req.auth != "Bearer vk" || req.path != "/v1/chat/completions" {
		t.Errorf("请求不对：%+v", req)
	}
	want := "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)
	if !strings.Contains(req.body, want) || !strings.Contains(req.body, "翻译成简体中文") || !strings.Contains(req.body, `"model":"gpt-4o-mini"`) {
		t.Errorf("请求体应含图片 data URL、目标语言和模型名：%s", firstChars(req.body, 200))
	}
}

// ---------------------------------------------------------------- 阿里云

func TestAliyunSignature(t *testing.T) {
	// 向量由独立的 Python 实现按官方 SDK 的算法算出
	cases := []struct {
		name   string
		params map[string]string
		secret string
		want   string
	}{
		{"官方文档算例的参数", map[string]string{
			"AccessKeyId": "testid", "Action": "DescribeImage", "Format": "XML", "SignatureMethod": "HMAC-SHA1",
			"SignatureNonce": "3e8c7d1b-923b-4e33-a1bb-5658e5372156", "SignatureVersion": "1.0",
			"Timestamp": "2016-03-28T14:26:26Z", "Version": "2014-05-26",
		}, "testsecret", "TTKLLQ9plLMv5xForwGU2jMRG+4="},
		{"含中文和特殊字符", map[string]string{
			"AccessKeyId": "LTAI5tExample", "Action": "Translate", "Format": "JSON", "Version": "2018-10-12",
			"FormatType": "text", "SourceLanguage": "auto", "TargetLanguage": "zh",
			"SourceText": "Hello, world! *~+/&= 你好，世界。", "Scene": "general",
			"SignatureMethod": "HMAC-SHA1", "SignatureNonce": "3e8c7d1b-923b-4e33-a1bb-5658e5372156",
			"SignatureVersion": "1.0", "Timestamp": "2026-12-21T08:00:00Z",
		}, "Secret~_-*+/&", "seieIbJ4iEpuuxFDjCwedT+oTao="},
		{"空密钥", map[string]string{
			"AccessKeyId": "testid", "Action": "Translate", "Format": "JSON", "Version": "2018-10-12",
			"FormatType": "text", "SourceLanguage": "auto", "TargetLanguage": "en",
			"SourceText": "日本語のテキスト 100%", "Scene": "general",
			"SignatureMethod": "HMAC-SHA1", "SignatureNonce": "3e8c7d1b-923b-4e33-a1bb-5658e5372156",
			"SignatureVersion": "1.0", "Timestamp": "2016-03-28T14:26:26Z",
		}, "", "mr6Am4SFxuP3zBHn15eZr/qZ9b0="},
	}
	for _, c := range cases {
		params := map[string]string{}
		for k, v := range c.params {
			params[k] = v
		}
		aliSign(params, c.secret, http.MethodGet)
		if params["Signature"] != c.want {
			t.Errorf("%s：签名 %q，应为 %q", c.name, params["Signature"], c.want)
		}
	}
}

func TestAliPercentEncode(t *testing.T) {
	in := "aA0-_.~ *+/:,&=?你好"
	want := "aA0-_.~%20%2A%2B%2F%3A%2C%26%3D%3F%E4%BD%A0%E5%A5%BD"
	if got := aliPercentEncode(in); got != want {
		t.Errorf("percentEncode = %q，应为 %q", got, want)
	}
}

func TestAliLang(t *testing.T) {
	for in, want := range map[string]string{"zh-CN": "zh", "zh": "zh", "zh-TW": "zh-tw", "en": "en", "ja": "ja", "EN": "en", "fr": "fr"} {
		if got := aliLang(in); got != want {
			t.Errorf("aliLang(%q) = %q，应为 %q", in, got, want)
		}
	}
}

func TestAliyunRequestAndParse(t *testing.T) {
	cfg := config.Config{Aliyun: config.Aliyun{AccessKeyID: "ak", AccessKeySecret: "sk", Endpoint: ""}}
	var last recorded
	newServer(t, func(w http.ResponseWriter, r *http.Request) {
		last = record(r)
		q := r.URL.Query()
		// 通用翻译走 TranslateGeneral：Translate 是电商领域的接口，Scene 只收 title / communication 那些
		if q.Get("Signature") == "" || q.Get("AccessKeyId") != "ak" || q.Get("Action") != "TranslateGeneral" ||
			q.Get("Version") != "2018-10-12" || q.Get("SourceText") != "hello" || q.Get("TargetLanguage") != "zh" ||
			q.Get("SignatureMethod") != "HMAC-SHA1" || q.Get("Timestamp") == "" || q.Get("SignatureNonce") == "" ||
			q.Get("Scene") != "" || q.Get("FormatType") != "text" {
			w.WriteHeader(400)
			w.Write([]byte(`{"Code":"10010","Message":"missing params","RequestId":"r1"}`))
			return
		}
		jsonResp(w, map[string]any{"Code": 200, "Message": "success", "RequestId": "r1",
			"Data": map[string]any{"Translated": "你好", "WordCount": "5", "DetectedLanguage": "en"}})
	})
	out, det, err := aliyun("hello", "zh-CN", cfg)
	if err != nil || out != "你好" || det != "en" {
		t.Fatalf("aliyun: %q %q %v", out, det, err)
	}
	if last.method != "GET" || last.path != "/" || last.query == "" {
		t.Errorf("请求应为 GET /?...，得到 %+v", last)
	}
	// 默认端点
	if DefaultAliyunEndpoint != "https://mt.aliyuncs.com" {
		t.Errorf("默认端点不对：%q", DefaultAliyunEndpoint)
	}
}

// 长文本的查询串太长，要走 POST：参数在表单体里，签名用的方法名是 POST。
func TestAliyunLongTextUsesPost(t *testing.T) {
	cfg := config.Config{Aliyun: config.Aliyun{AccessKeyID: "ak", AccessKeySecret: "sk", Endpoint: ""}}
	text := strings.Repeat("中", 1500) // 百分号编码后远超 aliMaxURL
	var got url.Values
	var method string
	newServer(t, func(w http.ResponseWriter, r *http.Request) {
		method = r.Method
		if err := r.ParseForm(); err != nil {
			t.Error(err)
		}
		got = r.PostForm
		if len(r.URL.RawQuery) != 0 {
			t.Errorf("POST 时查询串应该是空的，实际 %q", r.URL.RawQuery)
		}
		jsonResp(w, map[string]any{"Code": 200, "Message": "success", "RequestId": "r1",
			"Data": map[string]any{"Translated": "好", "WordCount": "1500", "DetectedLanguage": "zh"}})
	})
	out, _, err := aliyun(text, "en", cfg)
	if err != nil || out != "好" {
		t.Fatalf("aliyun: %q %v", out, err)
	}
	if method != "POST" || got.Get("Action") != "TranslateGeneral" || got.Get("SourceText") != text {
		t.Fatalf("长文本应 POST 表单，实际 method=%s action=%q len=%d", method, got.Get("Action"), len(got.Get("SourceText")))
	}
	// 签名要用 POST 算才对得上：用同样的参数按 POST 重算一遍，结果应该一致
	params := map[string]string{}
	for k := range got {
		params[k] = got.Get(k)
	}
	want := params["Signature"]
	delete(params, "Signature")
	aliSign(params, "sk", http.MethodPost)
	if params["Signature"] != want {
		t.Errorf("POST 的签名不对：服务端按 POST 规则重算是 %q，实际收到 %q", params["Signature"], want)
	}
}

func TestAliyunErrors(t *testing.T) {
	cfg := config.Config{Aliyun: config.Aliyun{AccessKeyID: "ak", AccessKeySecret: "sk"}}
	newServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(403)
		w.Write([]byte(`{"Code":"InvalidAccessKeyId.NotFound","Message":"Specified access key is not found.","RequestId":"r2"}`))
	})
	_, _, err := aliyun("hello", "zh-CN", cfg)
	if err == nil || err.Error() != "阿里云返回 InvalidAccessKeyId.NotFound：Specified access key is not found." {
		t.Errorf("应带出错误码和说明，得到 %v", err)
	}
	newServer(t, func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{}`)) })
	if _, _, err := aliyun("hello", "zh-CN", cfg); err == nil || err.Error() != "阿里云返回格式异常" {
		t.Errorf("空对象应报格式异常，得到 %v", err)
	}
}

// ---------------------------------------------------------------- 兜底链

func TestChain(t *testing.T) {
	hasKey := config.Config{Aliyun: config.Aliyun{AccessKeyID: "a", AccessKeySecret: "b"}}
	cases := []struct {
		provider string
		cfg      config.Config
		want     string
	}{
		{"google", config.Config{}, "google,mymemory"},
		{"google", hasKey, "google,aliyun,mymemory"},
		{"llm", config.Config{}, "llm,google,mymemory"},
		{"llm", hasKey, "llm,google,aliyun,mymemory"},
		{"mymemory", config.Config{}, "mymemory,google"},
		{"mymemory", hasKey, "mymemory,google,aliyun"},
		{"aliyun", hasKey, "aliyun,google,mymemory"},
		{"ALIYUN", hasKey, "aliyun,google,mymemory"},
		{"aliyun", config.Config{}, "google,mymemory"},
		{"whatever", config.Config{}, "google,mymemory"},
	}
	for _, c := range cases {
		c.cfg.Provider = c.provider
		if got := strings.Join(Chain(c.cfg), ","); got != c.want {
			t.Errorf("provider=%s：%s，应为 %s", c.provider, got, c.want)
		}
	}
}

func TestTranslateFallsThroughEngines(t *testing.T) {
	// 谷歌 429 → 阿里云 200；验证兜底顺序和最终结果
	cfg := config.Config{Provider: "google", Target: "zh-CN", Aliyun: config.Aliyun{AccessKeyID: "a", AccessKeySecret: "b"}}
	var order []string
	newServer(t, func(w http.ResponseWriter, r *http.Request) {
		order = append(order, r.URL.Path)
		switch r.URL.Path {
		case "/translate_a/single":
			w.WriteHeader(429)
		case "/":
			jsonResp(w, map[string]any{"Code": 200, "Data": map[string]any{"Translated": "来自阿里云", "DetectedLanguage": "en"}})
		default:
			jsonResp(w, map[string]any{"responseData": map[string]any{"translatedText": "来自 mymemory"}})
		}
	})
	res := Translate("hello world", cfg, false)
	if !res.OK || res.Text != "来自阿里云" || res.Provider != "aliyun" || res.Src != "en" || res.Target != "zh-CN" {
		t.Fatalf("结果不对：%+v", res)
	}
	if strings.Join(order, ",") != "/translate_a/single,/" {
		t.Errorf("应只试到阿里云为止，实际顺序 %v", order)
	}
}

func TestTranslateAllFailAndEmpty(t *testing.T) {
	cfg := config.Config{Target: "zh-CN"}
	newServer(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) })
	res := Translate("hello", cfg, false)
	if res.OK || !(res.Error == "MyMemory 失败：HTTPError" || res.Error == "mymemory 返回空结果") {
		t.Fatalf("全部失败应返回最后一个引擎的错误：%+v", res)
	}
	if res.Target != "zh-CN" {
		t.Errorf("失败时也应带回目标语言：%+v", res)
	}
	if res := Translate("   ", cfg, false); res.OK || res.Error != "没有文字可翻译" {
		t.Errorf("空文本：%+v", res)
	}

	// 引擎返回空串也算失败，继续往下
	newServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/translate_a/single" {
			jsonResp(w, json.RawMessage(`[null,null,"en"]`))
			return
		}
		jsonResp(w, map[string]any{"responseData": map[string]any{"translatedText": "ok"}})
	})
	if res := Translate("hello", cfg, false); !res.OK || res.Provider != "mymemory" {
		t.Errorf("谷歌空结果应落到 mymemory：%+v", res)
	}
}

func TestTranslateAutoDirection(t *testing.T) {
	cfg := config.Config{Target: "zh-CN", AutoSwap: true}
	var targets []string
	newServer(t, func(w http.ResponseWriter, r *http.Request) {
		tl := r.URL.Query().Get("tl")
		if tl == "" {
			tl = "(post)"
		}
		targets = append(targets, tl)
		if tl == "en" {
			jsonResp(w, json.RawMessage(`[[["hello world","原文",null,null,4]],null,"zh-CN"]`))
		} else {
			jsonResp(w, json.RawMessage(`[[["你好世界","hello world",null,null,10]],null,"en"]`))
		}
	})
	// 英文原文：一次调用，目标 zh-CN
	if res := Translate("hello world", cfg, false); !res.OK || res.Target != "zh-CN" || res.Src != "en" || len(targets) != 1 {
		t.Fatalf("英文：%+v targets=%v", res, targets)
	}
	// 中文原文：本地判断后直接翻成英文
	targets = nil
	if res := Translate("你好世界", cfg, false); !res.OK || res.Target != "en" || len(targets) != 1 || targets[0] != "en" {
		t.Fatalf("中文：%+v targets=%v", res, targets)
	}
}

func TestTranslateDetectsChineseDespiteLocalGuess(t *testing.T) {
	// 本地粗判成日文（带两个假名）、目标保持中文，但谷歌识别出原文是中文：补翻一次成英文。
	// 只有 auto_swap 开着才会补翻（与 Python 版一致）。
	cfg := config.Config{Target: "zh-CN", AutoSwap: true}
	var targets []string
	newServer(t, func(w http.ResponseWriter, r *http.Request) {
		targets = append(targets, r.URL.Query().Get("tl"))
		if r.URL.Query().Get("tl") == "en" {
			jsonResp(w, json.RawMessage(`[[["hello","原文",null,null,4]],null,"zh-CN"]`))
		} else {
			jsonResp(w, json.RawMessage(`[[["你好世界です","原文",null,null,6]],null,"zh-CN"]`))
		}
	})
	res := Translate("你好世界です", cfg, false)
	if !res.OK || res.Target != "en" || res.Text != "hello" || strings.Join(targets, ",") != "zh-CN,en" {
		t.Fatalf("应补翻成英文：%+v targets=%v", res, targets)
	}

	// auto_swap 关着：谷歌识别出中文也不补翻
	targets = nil
	cfg.AutoSwap = false
	res = Translate("你好世界です", cfg, false)
	if !res.OK || res.Target != "zh-CN" || strings.Join(targets, ",") != "zh-CN" {
		t.Fatalf("关掉 auto_swap 不应补翻：%+v targets=%v", res, targets)
	}
}

func TestTruncate(t *testing.T) {
	cfg := config.Config{Target: "zh-CN"}
	long := strings.Repeat("a", maxInput+50)
	var lens []int
	newServer(t, func(w http.ResponseWriter, r *http.Request) {
		lens = append(lens, len([]rune(r.FormValue("q"))))
		jsonResp(w, json.RawMessage(`[[["ok","x",null,null,1]],null,"en"]`))
	})
	res := Translate(long, cfg, false)
	if !res.OK || !res.Truncated {
		t.Errorf("超长文本应截断并标记：%+v", res)
	}
	total := 0
	for _, n := range lens {
		total += n
	}
	if total != maxInput || len(lens) != 2 {
		t.Errorf("应只发送前 %d 个字符（分 2 块），实际各块长度 %v", maxInput, lens)
	}
}

func TestProviderLabel(t *testing.T) {
	if ProviderLabel("llm", "deepseek-chat") != "DeepSeek" || ProviderLabel("llm", "GPT-4o") != "gpt-4o" ||
		ProviderLabel("llm", "") != "AI" || ProviderLabel("aliyun", "") != "阿里云" || ProviderLabel("vision", "") != "视觉模型" {
		t.Error("引擎显示名不对")
	}
}
