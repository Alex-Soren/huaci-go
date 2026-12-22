package sysproxy

import (
	"net/url"
	"testing"
	"time"

	"golang.org/x/sys/windows/registry"
)

func TestPick(t *testing.T) {
	cases := []struct{ server, scheme, want string }{
		{"127.0.0.1:7897", "https", "http://127.0.0.1:7897"},
		{" 127.0.0.1:7897 ", "http", "http://127.0.0.1:7897"},
		{"http=1.1.1.1:3128;https=2.2.2.2:3128;socks=3.3.3.3:1080", "https", "http://2.2.2.2:3128"},
		{"http=1.1.1.1:3128;socks=3.3.3.3:1080", "https", "http://1.1.1.1:3128"}, // https 没单独配，退回 http
		{"socks=3.3.3.3:1080", "https", "socks5://3.3.3.3:1080"},
		{"socks5://127.0.0.1:1080", "https", "socks5://127.0.0.1:1080"},
		{"ftp=1.1.1.1:21", "https", ""},
		{"", "https", ""},
	}
	for _, c := range cases {
		if got := pick(c.server, c.scheme); got != c.want {
			t.Errorf("pick(%q, %q) = %q，应为 %q", c.server, c.scheme, got, c.want)
		}
	}
}

func TestBypassed(t *testing.T) {
	list := []string{"localhost", "127.*", "192.168.*", "10.*", "*.local", "<local>", ".example.com"}
	yes := []string{"localhost", "127.0.0.1", "192.168.1.20", "10.0.0.5", "a.local", "LOCALHOST", "intranet", "example.com", "www.example.com"}
	no := []string{"1.2.3.4", "translate.googleapis.com", "my.localhost", "example.org", "notexample.com", "192.169.1.1"}
	for _, h := range yes {
		if !bypassed(list, h) {
			t.Errorf("%q 应命中例外列表", h)
		}
	}
	for _, h := range no {
		if bypassed(list, h) {
			t.Errorf("%q 不应命中例外列表", h)
		}
	}
}

// ForURL：读注册表里的真实设置（测试里指到一个临时键）。
func TestForURL(t *testing.T) {
	oldPath := keyPath
	keyPath = `Software\huaci-sysproxy-test`
	defer func() {
		keyPath = oldPath
		reset()
		registry.DeleteKey(registry.CURRENT_USER, keyPath)
	}()

	mustURL := func(s string) *url.URL {
		u, err := url.Parse(s)
		if err != nil {
			t.Fatal(err)
		}
		return u
	}

	// 没开系统代理：不用代理
	reset()
	if ForURL(mustURL("https://translate.googleapis.com/x")) != nil {
		t.Error("没开系统代理时不应返回代理")
	}

	k, _, err := registry.CreateKey(registry.CURRENT_USER, keyPath, registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	k.SetDWordValue("ProxyEnable", 1)
	k.SetStringValue("ProxyServer", "127.0.0.1:7897")
	k.SetStringValue("ProxyOverride", "localhost;127.*;<local>")
	reset()

	p := ForURL(mustURL("https://translate.googleapis.com/translate_a/single"))
	if p == nil || p.Scheme != "http" || p.Host != "127.0.0.1:7897" {
		t.Errorf("外网地址应走系统代理，得到 %v", p)
	}
	if ForURL(mustURL("http://127.0.0.1:8080/api")) != nil || ForURL(mustURL("http://localhost/x")) != nil || ForURL(mustURL("http://intranet/")) != nil {
		t.Error("例外列表里的地址不应走代理")
	}

	// 改了设置之后，缓存过期要能读到新值
	k.SetDWordValue("ProxyEnable", 0)
	cachedAt = cachedAt.Add(-ttl - time.Second)
	if ForURL(mustURL("https://translate.googleapis.com/x")) != nil {
		t.Error("关掉系统代理后不应再返回代理")
	}
}
