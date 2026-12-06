package main

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestClientIP(t *testing.T) {
	defer func() { trustProxy = false }()
	req := func(h map[string]string) *reqWrap {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = "127.0.0.1:5555"
		for k, v := range h {
			r.Header.Add(k, v)
		}
		return &reqWrap{r}
	}

	trustProxy = false
	if ip := clientIP(req(map[string]string{"X-Forwarded-For": "1.2.3.4"}).r); ip != "127.0.0.1" {
		t.Errorf("未开启 trust-proxy 时不应信任请求头，得到 %s", ip)
	}

	trustProxy = true
	cases := []struct {
		h    map[string]string
		want string
	}{
		{map[string]string{"X-Forwarded-For": "9.9.9.9"}, "9.9.9.9"},
		// 客户端伪造的值在前面，代理追加的真实 IP 在最后
		{map[string]string{"X-Forwarded-For": "6.6.6.6, 9.9.9.9"}, "9.9.9.9"},
		{map[string]string{"X-Real-IP": "8.8.8.8"}, "8.8.8.8"},
		{map[string]string{}, "127.0.0.1"},
	}
	for _, c := range cases {
		if ip := clientIP(req(c.h).r); ip != c.want {
			t.Errorf("%v: 得到 %s，期望 %s", c.h, ip, c.want)
		}
	}
}

func TestIsHTTPS(t *testing.T) {
	defer func() { trustProxy = false }()
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("X-Forwarded-Proto", "https")
	trustProxy = false
	if isHTTPS(r) {
		t.Error("未开启 trust-proxy 时不应信任 X-Forwarded-Proto")
	}
	trustProxy = true
	if !isHTTPS(r) {
		t.Error("开启 trust-proxy 后应识别 HTTPS")
	}
	r2 := httptest.NewRequest("GET", "/", nil)
	r2.TLS = &tls.ConnectionState{}
	trustProxy = false
	if !isHTTPS(r2) {
		t.Error("直连 TLS 应识别为 HTTPS")
	}
}

type reqWrap struct{ r *http.Request }
