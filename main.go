package main

import (
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// version 在发布时由 -ldflags "-X main.version=v1.2.3" 写入；自己编译的默认是 dev。
var version = "dev"

func main() {
	if len(os.Args) > 1 && (os.Args[1] == "version" || os.Args[1] == "-version" || os.Args[1] == "--version") {
		fmt.Printf("fileShare %s (%s/%s)\n", version, runtime.GOOS, runtime.GOARCH)
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "passwd" {
		fs := flag.NewFlagSet("passwd", flag.ExitOnError)
		authPath := fs.String("auth", "auth.json", "账号配置文件路径")
		fs.Parse(os.Args[2:])
		if err := runPasswd(*authPath); err != nil {
			fmt.Fprintln(os.Stderr, "错误:", err)
			os.Exit(1)
		}
		return
	}

	addr := flag.String("addr", ":8090", "监听地址")
	rootDir := flag.String("root", "data", "文件存储目录")
	authPath := flag.String("auth", "auth.json", "账号配置文件路径")
	cacheDir := flag.String("cache", "cache", "缩略图缓存目录（不要放在存储目录里）")
	sharesPath := flag.String("shares", "shares.json", "临时下载链接的保存文件（不要放在存储目录里）")
	tlsCert := flag.String("tls-cert", "", "TLS 证书文件（PEM）。和 -tls-key 一起设置后启用 HTTPS，同一端口的 HTTP 请求会自动跳转到 HTTPS")
	tlsKey := flag.String("tls-key", "", "TLS 私钥文件（PEM）")
	ttl := flag.Duration("session-ttl", 7*24*time.Hour, "登录有效期")
	flag.BoolVar(&trustProxy, "trust-proxy", false, "部署在反向代理（Caddy/Nginx）后面时开启：从 X-Forwarded-For 取客户端 IP。必须同时让服务只监听 127.0.0.1")
	maxUpload := sizeFlag(2 << 30)
	flag.Var(&maxUpload, "max-upload", "单次上传请求大小上限，如 2GB、500MB")
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "用法:\n  %s [参数]        启动服务\n  %s passwd [-auth 文件]  设置账号密码\n  %s -version       显示版本号\n\n参数:\n", os.Args[0], os.Args[0], os.Args[0])
		flag.PrintDefaults()
	}
	flag.Parse()

	if trustProxy {
		if host, _, err := net.SplitHostPort(*addr); err != nil || !isLoopback(host) {
			log.Printf("警告: 开启了 -trust-proxy，但监听地址 %s 不只是本机。外部请求可以伪造 X-Forwarded-For 绕过登录失败限制，建议改为 -addr 127.0.0.1:端口", *addr)
		}
	}

	auth, err := loadAuth(*authPath)
	if err != nil {
		log.Fatalf("读取账号配置失败: %v\n请先运行: %s passwd -auth %s", err, os.Args[0], *authPath)
	}

	absRoot, err := filepath.Abs(*rootDir)
	if err != nil {
		log.Fatal(err)
	}
	if err := os.MkdirAll(absRoot, 0o755); err != nil {
		log.Fatalf("创建存储目录失败: %v", err)
	}
	root, err := os.OpenRoot(absRoot)
	if err != nil {
		log.Fatalf("打开存储目录失败: %v", err)
	}

	absCache, err := filepath.Abs(*cacheDir)
	if err != nil {
		log.Fatal(err)
	}
	if absCache == absRoot || strings.HasPrefix(absCache, absRoot+string(filepath.Separator)) {
		log.Fatal("缓存目录不能放在存储目录里")
	}
	thumbDir := filepath.Join(absCache, "thumbs")
	if err := os.MkdirAll(thumbDir, 0o755); err != nil {
		log.Fatalf("创建缓存目录失败: %v", err)
	}

	s := &Server{
		root:      root,
		rootDir:   absRoot,
		auth:      auth,
		ttl:       *ttl,
		maxUpload: int64(maxUpload),
		limiter:   newLimiter(),
		thumbDir:  thumbDir,
		thumbSem:  make(chan struct{}, thumbWorkers),
	}
	if s.shares, err = loadShares(*sharesPath); err != nil {
		log.Fatalf("读取临时链接失败: %v", err)
	}
	go s.shares.cleanupLoop()

	newSrv := func(h http.Handler) *http.Server {
		return &http.Server{Handler: h, ReadHeaderTimeout: 15 * time.Second, IdleTimeout: 2 * time.Minute}
	}
	if (*tlsCert == "") != (*tlsKey == "") {
		log.Fatal("-tls-cert 和 -tls-key 必须同时设置")
	}
	if *tlsCert == "" {
		srv := newSrv(s.routes())
		srv.Addr = *addr
		log.Printf("share %s 已启动（HTTP）: 监听 %s, 存储目录 %s, 上传上限 %s", version, *addr, absRoot, maxUpload.String())
		log.Fatal(srv.ListenAndServe())
	}
	certs, err := newCertReloader(*tlsCert, *tlsKey)
	if err != nil {
		log.Fatalf("加载 TLS 证书失败: %v", err)
	}
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("share %s 已启动（HTTPS，%s 上的 HTTP 请求会跳转到 https://%s）: 存储目录 %s, 上传上限 %s, 证书到期 %s",
		version, *addr, certs.host(), absRoot, maxUpload.String(), certs.cert.Leaf.NotAfter.Format("2006-01-02"))
	log.Fatal(serveDual(ln, s.routes(), certs, newSrv))
}

func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// sizeFlag 解析 2GB / 500MB / 1024 这样的大小参数（按 1024 进制）。
type sizeFlag int64

func (s *sizeFlag) String() string { return formatSize(int64(*s)) }

func (s *sizeFlag) Set(v string) error {
	v = strings.ToUpper(strings.TrimSpace(v))
	mult := int64(1)
	for _, u := range []struct {
		suffix string
		mult   int64
	}{{"TB", 1 << 40}, {"GB", 1 << 30}, {"MB", 1 << 20}, {"KB", 1 << 10}, {"T", 1 << 40}, {"G", 1 << 30}, {"M", 1 << 20}, {"K", 1 << 10}, {"B", 1}} {
		if strings.HasSuffix(v, u.suffix) {
			mult = u.mult
			v = strings.TrimSpace(strings.TrimSuffix(v, u.suffix))
			break
		}
	}
	n, err := strconv.ParseFloat(v, 64)
	if err != nil || n <= 0 {
		return fmt.Errorf("无效的大小: %q", v)
	}
	*s = sizeFlag(n * float64(mult))
	return nil
}

func formatSize(n int64) string {
	units := []string{"B", "KB", "MB", "GB", "TB"}
	f := float64(n)
	i := 0
	for f >= 1024 && i < len(units)-1 {
		f /= 1024
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%d B", n)
	}
	return fmt.Sprintf("%.1f %s", f, units[i])
}
