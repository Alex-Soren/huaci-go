package httpx

import (
	"crypto/tls"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// newTLSServer 起一个同时支持 HTTP/1.1 和 HTTP/2 的测试服务器。
func newTLSServer(t *testing.T, h http.HandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewUnstartedServer(h)
	srv.EnableHTTP2 = true
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv
}

// testTransport 不走代理、信任测试服务器证书的传输层。
func testTransport(srv *httptest.Server, h2 bool) *http.Transport {
	tr := &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, ForceAttemptHTTP2: h2}
	if !h2 {
		tr.TLSNextProto = map[string]func(string, *tls.Conn) http.RoundTripper{}
	}
	return tr
}

func newTestAdaptive(srv *httptest.Server) *Adaptive {
	return &Adaptive{h1: testTransport(srv, false), h2: testTransport(srv, true),
		match: func(string) bool { return true }, lastOK: true, blocked: map[bool]time.Time{}}
}

func isH2(r *http.Request) bool { return r.ProtoMajor == 2 }

func TestAdaptiveH2Works(t *testing.T) {
	var protos []string
	srv := newTLSServer(t, func(w http.ResponseWriter, r *http.Request) {
		protos = append(protos, r.Proto)
		fmt.Fprint(w, "ok")
	})
	a := newTestAdaptive(srv)
	c := &http.Client{Transport: a}
	for i := 0; i < 3; i++ {
		if body := get(t, c, srv.URL)(); body != "ok" {
			t.Fatalf("body = %q", body)
		}
	}
	if len(protos) != 3 || protos[0] != "HTTP/2.0" {
		t.Errorf("默认应直接走 HTTP/2：%v", protos)
	}
}

func TestAdaptiveSwitchesAndRemembers(t *testing.T) {
	var mu sync.Mutex
	var protos []string
	// 服务器拒绝 HTTP/2
	srv := newTLSServer(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		protos = append(protos, r.Proto)
		mu.Unlock()
		if isH2(r) {
			w.WriteHeader(http.StatusTooManyRequests)
			io.WriteString(w, "blocked")
			return
		}
		fmt.Fprint(w, "ok")
	})
	a := newTestAdaptive(srv)
	c := &http.Client{Transport: a}
	if body := get(t, c, srv.URL)(); body != "ok" {
		t.Fatalf("换版本重试后应成功，body = %q", body)
	}
	mu.Lock()
	firstExchange := append([]string{}, protos...)
	protos = nil
	mu.Unlock()
	if strings.Join(firstExchange, ",") != "HTTP/2.0,HTTP/1.1" {
		t.Fatalf("第一次应是 h2 被拒后换 h1.1，实际 %v", firstExchange)
	}
	// 之后应记住 h1.1 能通，不再先试 h2
	for i := 0; i < 2; i++ {
		get(t, c, srv.URL)()
	}
	mu.Lock()
	defer mu.Unlock()
	if strings.Join(protos, ",") != "HTTP/1.1,HTTP/1.1" {
		t.Fatalf("应记住 h1.1 直接走它，实际 %v", protos)
	}
}

func TestAdaptiveReplaysPostBody(t *testing.T) {
	var bodies []string
	srv := newTLSServer(t, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if isH2(r) {
			bodies = append(bodies, "h2:"+string(b))
			w.WriteHeader(http.StatusForbidden)
			return
		}
		bodies = append(bodies, "h1:"+string(b))
		fmt.Fprint(w, "done")
	})
	a := newTestAdaptive(srv)
	c := &http.Client{Transport: a}
	req, _ := http.NewRequest(http.MethodPost, srv.URL, strings.NewReader("q=hello+world"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || string(body) != "done" {
		t.Fatalf("重试应成功：%d %q", resp.StatusCode, body)
	}
	if len(bodies) != 2 || bodies[0] != "h2:q=hello+world" || bodies[1] != "h1:q=hello+world" {
		t.Fatalf("重试时请求体应完整重发，实际 %v", bodies)
	}
}

func TestAdaptiveBothRejected(t *testing.T) {
	calls := 0
	srv := newTLSServer(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusTooManyRequests)
		io.WriteString(w, "no")
	})
	a := newTestAdaptive(srv)
	c := &http.Client{Transport: a}
	resp, err := c.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("两个版本都被拒时应原样返回 429，实际 %d", resp.StatusCode)
	}
	if calls != 2 {
		t.Fatalf("应各试一次，实际请求 %d 次", calls)
	}
	// 再次请求：谷歌还在冷却期内，直接按被拒处理，不白跑一趟
	calls = 0
	resp, err = c.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusTooManyRequests || calls != 0 {
		t.Fatalf("冷却期内应直接返回 429 且不发请求，实际 %d、请求 %d 次", resp.StatusCode, calls)
	}
	// 冷却期过了：首选版本还在冷静，先试另一个；它要是通了，谷歌就算恢复
	a.downUntil = time.Time{}
	calls = 0
	resp, err = c.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if calls != 1 {
		t.Fatalf("冷却期过后应先试另一个版本，实际请求 %d 次", calls)
	}
}

// 出口被临时限流、两个版本各被拒一次，之后其实都通：下一次请求就该恢复。
// 以前这种情况会把两个都封 10 分钟，期间谷歌一直不可用。
func TestAdaptiveRecoversAfterTransientDoubleReject(t *testing.T) {
	var mu sync.Mutex
	reject, protos := true, []string{}
	srv := newTLSServer(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		protos = append(protos, r.Proto)
		if reject {
			w.WriteHeader(http.StatusTooManyRequests)
			io.WriteString(w, "no")
			return
		}
		fmt.Fprint(w, "ok")
	})
	a := newTestAdaptive(srv)
	c := &http.Client{Transport: a}
	resp, err := c.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	mu.Lock()
	reject, protos = false, nil
	mu.Unlock()
	a.downUntil = time.Time{} // 冷却期过了
	if body := get(t, c, srv.URL)(); body != "ok" {
		t.Fatalf("限流解除后应马上恢复，实际 %q", body)
	}
	mu.Lock()
	defer mu.Unlock()
	// 首选的 HTTP/2 还在冷静期，所以直接用 HTTP/1.1 一次成功
	if strings.Join(protos, ",") != "HTTP/1.1" {
		t.Errorf("应直接用另一个版本一次成功，实际 %v", protos)
	}
}

// HTTP/2 真被封了，HTTP/1.1 能通但偶然也被拒了一次：不能因此把能通的那个封 10 分钟。
func TestAdaptiveNotLockedOutByOneTransientReject(t *testing.T) {
	transient := true
	var protos []string
	srv := newTLSServer(t, func(w http.ResponseWriter, r *http.Request) {
		protos = append(protos, r.Proto)
		if isH2(r) || transient {
			transient = false
			w.WriteHeader(http.StatusTooManyRequests)
			io.WriteString(w, "no")
			return
		}
		fmt.Fprint(w, "ok")
	})
	a := newTestAdaptive(srv)
	c := &http.Client{Transport: a}
	resp, err := c.Get(srv.URL) // 第一轮：两个都被拒
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	a.downUntil = time.Time{} // 冷却期过了
	protos = nil
	if body := get(t, c, srv.URL)(); body != "ok" {
		t.Fatalf("第二轮应该用 HTTP/1.1 成功，实际 %q", body)
	}
	if len(protos) != 1 || protos[0] != "HTTP/1.1" {
		t.Errorf("第二轮应该只用 HTTP/1.1 一次，实际 %v", protos)
	}
}

func TestParseProxy(t *testing.T) {
	for in, want := range map[string]string{
		"http://127.0.0.1:7890":   "127.0.0.1:7890",
		"127.0.0.1:7890":          "127.0.0.1:7890", // 没写协议是最常见的写法
		"localhost:7890":          "localhost:7890",
		"socks5://127.0.0.1:1080": "127.0.0.1:1080",
	} {
		u, err := parseProxy(in)
		if err != nil || u == nil || u.Host != want {
			t.Errorf("parseProxy(%q) = %v, %v，应为 %s", in, u, err, want)
		}
	}
	if _, err := parseProxy("http://"); err == nil {
		t.Error("没有主机名的代理地址应该报错，而不是被静默忽略")
	}
}

func TestLoopbackBypassesProxy(t *testing.T) {
	SetManualProxy("http://127.0.0.1:9")
	defer SetManualProxy("")
	for _, host := range []string{"http://127.0.0.1:11434/v1", "http://localhost:1234/x", "http://[::1]:8080/"} {
		req, _ := http.NewRequest(http.MethodGet, host, nil)
		if u, err := ProxyFunc(req); err != nil || u != nil {
			t.Errorf("本机地址 %s 不该走代理：%v %v", host, u, err)
		}
	}
}

func TestAdaptiveOtherHostsUseH1(t *testing.T) {
	var proto string
	srv := newTLSServer(t, func(w http.ResponseWriter, r *http.Request) {
		proto = r.Proto
	})
	a := newTestAdaptive(srv)
	a.match = func(string) bool { return false }
	get(t, &http.Client{Transport: a}, srv.URL)()
	if proto != "HTTP/1.1" {
		t.Errorf("不匹配的域名应走 HTTP/1.1，实际 %s", proto)
	}
}

func get(t *testing.T, c *http.Client, u string) func() string {
	return func() string {
		resp, err := c.Get(u)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatalf("status %d", resp.StatusCode)
		}
		b, _ := io.ReadAll(resp.Body)
		return string(b)
	}
}

func TestManualProxy(t *testing.T) {
	SetManualProxy("http://127.0.0.1:9")
	req, _ := http.NewRequest(http.MethodGet, "https://example.com/", nil)
	u, err := ProxyFunc(req)
	SetManualProxy("")
	if err != nil || u == nil || u.Host != "127.0.0.1:9" {
		t.Fatalf("手动代理应优先：%v %v", u, err)
	}
}
