package main

import (
	"bufio"
	"crypto/tls"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"sync"
	"time"
)

// certReloadInterval 是检查证书文件是否变化的最小间隔（测试里会调小）。
var certReloadInterval = 30 * time.Second

// certReloader 提供 TLS 证书，并在证书文件更新后自动重新加载（续期后不用重启服务）。
// 新证书加载失败（比如私钥和证书暂时不匹配）时继续使用旧证书。
type certReloader struct {
	certPath, keyPath string

	mu        sync.Mutex
	cert      *tls.Certificate
	certMod   time.Time
	keyMod    time.Time
	lastCheck time.Time
}

func newCertReloader(certPath, keyPath string) (*certReloader, error) {
	r := &certReloader{certPath: certPath, keyPath: keyPath}
	if err := r.load(); err != nil {
		return nil, err
	}
	return r, nil
}

func (r *certReloader) load() error {
	cs, err1 := os.Stat(r.certPath)
	ks, err2 := os.Stat(r.keyPath)
	if err := errors.Join(err1, err2); err != nil {
		return err
	}
	cert, err := tls.LoadX509KeyPair(r.certPath, r.keyPath)
	if err != nil {
		return err
	}
	r.cert, r.certMod, r.keyMod = &cert, cs.ModTime(), ks.ModTime()
	return nil
}

func (r *certReloader) GetCertificate(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if time.Since(r.lastCheck) >= certReloadInterval {
		r.lastCheck = time.Now()
		cs, err1 := os.Stat(r.certPath)
		ks, err2 := os.Stat(r.keyPath)
		if err1 == nil && err2 == nil && (!cs.ModTime().Equal(r.certMod) || !ks.ModTime().Equal(r.keyMod)) {
			old := r.cert
			if err := r.load(); err != nil {
				log.Printf("重新加载证书失败，继续使用旧证书: %v", err)
				r.cert = old
			} else {
				log.Printf("已加载新证书，到期时间 %s", r.cert.Leaf.NotAfter.Format("2006-01-02"))
			}
		}
	}
	return r.cert, nil
}

// host 返回证书里的第一个域名，用于把 http 和 IP 访问跳转到正式地址。
func (r *certReloader) host() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cert != nil && r.cert.Leaf != nil && len(r.cert.Leaf.DNSNames) > 0 {
		return r.cert.Leaf.DNSNames[0]
	}
	return ""
}

// ---------- 同一端口同时接受 HTTPS 和 HTTP ----------

// chanListener 把分发过来的连接交给 http.Server。
type chanListener struct {
	addr   net.Addr
	ch     chan net.Conn
	closed chan struct{}
	once   sync.Once
}

func newChanListener(addr net.Addr) *chanListener {
	return &chanListener{addr: addr, ch: make(chan net.Conn), closed: make(chan struct{})}
}

func (l *chanListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.ch:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *chanListener) Close() error   { l.once.Do(func() { close(l.closed) }); return nil }
func (l *chanListener) Addr() net.Addr { return l.addr }

func (l *chanListener) push(c net.Conn) {
	select {
	case l.ch <- c:
	case <-l.closed:
		c.Close()
	}
}

// peekedConn 把已经预读的第一个字节还给后续读取者。
type peekedConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *peekedConn) Read(p []byte) (int, error) { return c.r.Read(p) }

// serveDual 在一个端口上同时提供 HTTPS（主服务）和 HTTP（只负责跳转到 HTTPS）。
// 根据连接的第一个字节区分：0x16 是 TLS 握手记录。
func serveDual(ln net.Listener, app http.Handler, certs *certReloader, newSrv func(http.Handler) *http.Server) error {
	tlsL := newChanListener(ln.Addr())
	plainL := newChanListener(ln.Addr())
	defer tlsL.Close()
	defer plainL.Close()

	port := ""
	if _, p, err := net.SplitHostPort(ln.Addr().String()); err == nil && p != "443" {
		port = ":" + p
	}

	tlsSrv := newSrv(app)
	tlsSrv.TLSConfig = &tls.Config{GetCertificate: certs.GetCertificate, MinVersion: tls.VersionTLS12}
	plainSrv := newSrv(httpsRedirect(certs, port))

	errc := make(chan error, 2)
	go func() { errc <- tlsSrv.ServeTLS(tlsL, "", "") }()
	go func() { errc <- plainSrv.Serve(plainL) }()

	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				errc <- err
				return
			}
			go func(c net.Conn) {
				c.SetReadDeadline(time.Now().Add(15 * time.Second))
				br := bufio.NewReader(c)
				b, err := br.Peek(1)
				c.SetReadDeadline(time.Time{})
				if err != nil {
					c.Close()
					return
				}
				pc := &peekedConn{Conn: c, r: br}
				if b[0] == 0x16 {
					tlsL.push(pc)
				} else {
					plainL.push(pc)
				}
			}(c)
		}
	}()
	return <-errc
}

// httpsRedirect 把明文 HTTP 请求跳转到 https://<证书域名>:<端口>，保留路径和参数。
func httpsRedirect(certs *certReloader, port string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := certs.host()
		if host == "" {
			host = r.Host
			if h, _, err := net.SplitHostPort(r.Host); err == nil {
				host = h
			}
		}
		code := http.StatusMovedPermanently
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			code = http.StatusPermanentRedirect
		}
		http.Redirect(w, r, "https://"+host+port+r.URL.RequestURI(), code)
	})
}
