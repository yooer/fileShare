package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// writeSelfSigned 生成自签名证书，返回证书和私钥文件路径。
func writeSelfSigned(t *testing.T, dir, host string) (string, string) {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:      pkix.Name{CommonName: host},
		DNSNames:     []string{host},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	kb, _ := x509.MarshalECPrivateKey(key)
	cp, kp := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	os.WriteFile(cp, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644)
	os.WriteFile(kp, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb}), 0o600)
	return cp, kp
}

func TestServeDual(t *testing.T) {
	old := certReloadInterval
	certReloadInterval = 0
	defer func() { certReloadInterval = old }()

	dir := t.TempDir()
	cp, kp := writeSelfSigned(t, dir, "one.example")
	certs, err := newCertReloader(cp, kp)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	app := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil {
			t.Error("应用收到了非 TLS 请求")
		}
		io.WriteString(w, "hello "+r.URL.Path)
	})
	go serveDual(ln, app, certs, func(h http.Handler) *http.Server { return &http.Server{Handler: h} })
	_, port, _ := net.SplitHostPort(ln.Addr().String())

	// 明文 HTTP：跳转到证书域名的 https 地址，保留路径和参数
	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := noFollow.Get("http://" + ln.Addr().String() + "/a/b?x=1")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if want := "https://one.example:" + port + "/a/b?x=1"; res.StatusCode != 301 || res.Header.Get("Location") != want {
		t.Errorf("跳转不对: %d %s，期望 %s", res.StatusCode, res.Header.Get("Location"), want)
	}
	// POST 用 308，保留请求方法
	res, err = noFollow.Post("http://"+ln.Addr().String()+"/api/x", "text/plain", strings.NewReader("x"))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusPermanentRedirect {
		t.Errorf("POST 应返回 308，得到 %d", res.StatusCode)
	}

	// HTTPS：正常服务，并支持 HTTP/2
	getTLS := func() (string, string, string) {
		tr := &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, ForceAttemptHTTP2: true}
		defer tr.CloseIdleConnections()
		c := &http.Client{Transport: tr}
		res, err := c.Get("https://" + ln.Addr().String() + "/x")
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return string(b), res.TLS.PeerCertificates[0].Subject.CommonName, res.Proto
	}
	body, cn, proto := getTLS()
	if body != "hello /x" || cn != "one.example" {
		t.Errorf("HTTPS 响应不对: %q %s", body, cn)
	}
	if proto != "HTTP/2.0" {
		t.Errorf("应协商 HTTP/2，得到 %s", proto)
	}

	// 证书文件更新后自动换新证书，不用重启
	time.Sleep(10 * time.Millisecond)
	writeSelfSigned(t, dir, "two.example")
	future := time.Now().Add(time.Minute)
	os.Chtimes(cp, future, future)
	os.Chtimes(kp, future, future)
	if _, cn, _ := getTLS(); cn != "two.example" {
		t.Errorf("证书没有自动更新，仍是 %s", cn)
	}
	if certs.host() != "two.example" {
		t.Errorf("跳转域名没有更新: %s", certs.host())
	}

	// 新证书损坏时继续使用旧证书
	os.WriteFile(cp, []byte("broken"), 0o644)
	later := future.Add(time.Minute)
	os.Chtimes(cp, later, later)
	if _, cn, _ := getTLS(); cn != "two.example" {
		t.Errorf("证书损坏时应继续用旧证书，得到 %s", cn)
	}
}
