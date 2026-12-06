package main

import (
	"embed"
	"encoding/json"
	"log"
	"mime"
	"net"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"time"
)

//go:embed web
var webFS embed.FS

const cookieName = "share_session"

type Server struct {
	root      *os.Root
	rootDir   string
	auth      *Auth
	ttl       time.Duration
	maxUpload int64
	limiter   *limiter
	thumbDir  string
	thumbSem  chan struct{}
	shares    *shareStore
}

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /login", s.handleLoginPage)

	// PWA 资源：浏览器获取清单和 Service Worker 时不带登录状态，所以必须公开（内容就是仓库里的静态文件）
	mux.HandleFunc("GET /manifest.webmanifest", staticFile("web/manifest.webmanifest", "application/manifest+json", "no-cache"))
	mux.HandleFunc("GET /sw.js", staticFile("web/sw.js", "text/javascript; charset=utf-8", "no-cache"))
	mux.HandleFunc("GET /offline.html", staticFile("web/offline.html", "text/html; charset=utf-8", "no-cache"))
	mux.HandleFunc("GET /icons/{name}", staticDir("web/icons", "public, max-age=604800"))
	mux.HandleFunc("GET /static/{name}", staticDir("web/static", "public, max-age=86400"))

	// 临时下载链接：免登录访问
	mux.HandleFunc("GET /s/{id}", s.handleSharePage)
	mux.HandleFunc("GET /s/{id}/dl", s.handleShareDownload)
	mux.HandleFunc("GET /s/{id}/raw", s.handleShareRaw)
	mux.Handle("GET /api/shares", s.requireAuth(http.HandlerFunc(s.handleShareList)))
	mux.Handle("POST /api/shares", s.requireAuth(s.csrf(s.handleShareCreate)))
	mux.Handle("POST /api/shares/revoke", s.requireAuth(s.csrf(s.handleShareRevoke)))
	mux.HandleFunc("POST /api/login", s.csrf(s.handleLogin))
	mux.HandleFunc("POST /api/logout", s.csrf(s.handleLogout))

	mux.Handle("GET /{$}", s.requireAuth(http.HandlerFunc(s.handleIndex)))
	mux.Handle("GET /api/list", s.requireAuth(http.HandlerFunc(s.handleList)))
	mux.Handle("POST /api/upload", s.requireAuth(s.csrf(s.handleUpload)))
	mux.Handle("POST /api/mkdir", s.requireAuth(s.csrf(s.handleMkdir)))
	mux.Handle("POST /api/rename", s.requireAuth(s.csrf(s.handleRename)))
	mux.Handle("POST /api/delete", s.requireAuth(s.csrf(s.handleDelete)))
	mux.Handle("GET /dl/{path...}", s.requireAuth(http.HandlerFunc(s.handleDownload)))
	mux.Handle("GET /view/{path...}", s.requireAuth(http.HandlerFunc(s.handleView)))
	mux.Handle("GET /thumb/{path...}", s.requireAuth(http.HandlerFunc(s.handleThumb)))
	mux.Handle("GET /zip", s.requireAuth(http.HandlerFunc(s.handleZipMulti)))

	return logRequests(securityHeaders(mux))
}

func (s *Server) authed(r *http.Request) bool {
	c, err := r.Cookie(cookieName)
	return err == nil && s.auth.verifyToken(c.Value)
}

func (s *Server) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.authed(r) {
			next.ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			jsonError(w, http.StatusUnauthorized, "未登录或登录已过期")
			return
		}
		http.Redirect(w, r, "/login", http.StatusSeeOther)
	})
}

// csrf 要求修改类请求带自定义头。跨站页面无法在不经过 CORS 预检的情况下设置该头，
// 本服务不响应预检，所以跨站伪造请求会被浏览器拦下。
func (s *Server) csrf(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Share") != "1" {
			jsonError(w, http.StatusForbidden, "缺少 X-Share 请求头")
			return
		}
		next(w, r)
	}
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	servePage(w, "web/index.html")
}

func (s *Server) handleLoginPage(w http.ResponseWriter, r *http.Request) {
	if s.authed(r) {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	servePage(w, "web/login.html")
}

func servePage(w http.ResponseWriter, name string) {
	b, err := webFS.ReadFile(name)
	if err != nil {
		http.Error(w, "页面缺失", http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'unsafe-inline'; img-src 'self' data: blob:; worker-src 'self'; manifest-src 'self'; frame-ancestors 'none'")
	w.Write(b)
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	if wait, blocked := s.limiter.blocked(ip); blocked {
		mins := int(wait.Minutes()) + 1
		jsonError(w, http.StatusTooManyRequests, "失败次数过多，请 "+strconv.Itoa(mins)+" 分钟后再试")
		return
	}
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		jsonError(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	if !s.auth.check(req.Username, req.Password) {
		s.limiter.failure(ip)
		log.Printf("登录失败: ip=%s user=%q", ip, req.Username)
		jsonError(w, http.StatusUnauthorized, "用户名或密码错误")
		return
	}
	s.limiter.success(ip)
	http.SetCookie(w, &http.Cookie{
		Name:     cookieName,
		Value:    s.auth.makeToken(s.ttl),
		Path:     "/",
		MaxAge:   int(s.ttl.Seconds()),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   isHTTPS(r),
	})
	log.Printf("登录成功: ip=%s", ip)
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	writeJSON(w, map[string]any{"ok": true})
}

// staticFile 提供 web/ 下的一个固定文件。
func staticFile(name, contentType, cache string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		b, err := webFS.ReadFile(name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Cache-Control", cache)
		w.Write(b)
	}
}

// staticDir 提供 web/<dir>/ 下的文件（只允许一层文件名，不能带路径）。
func staticDir(dir, cache string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		if name == "" || strings.ContainsAny(name, "/\\") || strings.HasPrefix(name, ".") {
			http.NotFound(w, r)
			return
		}
		b, err := webFS.ReadFile(dir + "/" + name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		ct := mime.TypeByExtension(path.Ext(name))
		if ct == "" {
			ct = "application/octet-stream"
		}
		w.Header().Set("Content-Type", ct)
		w.Header().Set("Cache-Control", cache)
		w.Write(b)
	}
}

// ---------- 通用工具 ----------

// trustProxy 为 true 时，认为请求来自可信的反向代理（Caddy / Nginx），从代理附加的请求头里取客户端信息。
// 只应在服务只监听 127.0.0.1、外部只能经过代理访问时开启，否则客户端可以伪造请求头。
var trustProxy bool

// clientIP 返回客户端 IP，用于登录失败限制和日志。
// 开启 trustProxy 时取 X-Forwarded-For 的最后一项（由最近一层代理追加，不能被客户端伪造），其次是 X-Real-IP。
func clientIP(r *http.Request) string {
	if trustProxy {
		if xff := strings.Join(r.Header.Values("X-Forwarded-For"), ","); xff != "" {
			parts := strings.Split(xff, ",")
			if ip := strings.TrimSpace(parts[len(parts)-1]); ip != "" {
				return ip
			}
		}
		if ip := strings.TrimSpace(r.Header.Get("X-Real-IP")); ip != "" {
			return ip
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// isHTTPS 判断客户端是否通过 HTTPS 访问（直连 TLS，或可信代理转发的 HTTPS 请求）。
func isHTTPS(r *http.Request) bool {
	return r.TLS != nil || (trustProxy && strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https"))
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(v)
}

func jsonError(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "SAMEORIGIN")
		h.Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
	n      int64
}

func (s *statusWriter) WriteHeader(c int) {
	if s.status == 0 {
		s.status = c
	}
	s.ResponseWriter.WriteHeader(c)
}

func (s *statusWriter) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = 200
	}
	n, err := s.ResponseWriter.Write(b)
	s.n += int64(n)
	return n, err
}

func (s *statusWriter) Unwrap() http.ResponseWriter { return s.ResponseWriter }

func logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w}
		next.ServeHTTP(sw, r)
		if sw.status == 0 {
			sw.status = 200
		}
		log.Printf("%s %s %s %d %s %s", clientIP(r), r.Method, r.URL.Path, sw.status, formatSize(sw.n), time.Since(start).Round(time.Millisecond))
	})
}
