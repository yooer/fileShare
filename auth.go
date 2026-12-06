package main

import (
	"bufio"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const pbkdf2Iter = 600_000

// Auth 是 auth.json 的内容：单个账号，密码以 PBKDF2-SHA256 哈希保存。
type Auth struct {
	Username string `json:"username"`
	Salt     string `json:"salt"`
	Hash     string `json:"hash"`
	Iter     int    `json:"iter"`
	Secret   string `json:"secret"` // 用于签名登录 Cookie，重设密码时会重新生成，旧登录随之失效

	salt, hash, secret []byte
}

func hashPassword(pw string, salt []byte, iter int) ([]byte, error) {
	return pbkdf2.Key(sha256.New, pw, salt, iter, 32)
}

func loadAuth(p string) (*Auth, error) {
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	var a Auth
	if err := json.Unmarshal(b, &a); err != nil {
		return nil, fmt.Errorf("格式错误: %w", err)
	}
	if a.salt, err = base64.StdEncoding.DecodeString(a.Salt); err != nil {
		return nil, errors.New("salt 无效")
	}
	if a.hash, err = base64.StdEncoding.DecodeString(a.Hash); err != nil {
		return nil, errors.New("hash 无效")
	}
	if a.secret, err = base64.StdEncoding.DecodeString(a.Secret); err != nil {
		return nil, errors.New("secret 无效")
	}
	if a.Username == "" || len(a.salt) < 8 || len(a.hash) == 0 || len(a.secret) < 16 || a.Iter < 1 {
		return nil, errors.New("配置不完整")
	}
	return &a, nil
}

func (a *Auth) check(user, pw string) bool {
	h, err := hashPassword(pw, a.salt, a.Iter)
	if err != nil {
		return false
	}
	okUser := subtle.ConstantTimeCompare([]byte(user), []byte(a.Username)) == 1
	okPw := subtle.ConstantTimeCompare(h, a.hash) == 1
	return okUser && okPw
}

func (a *Auth) sign(user string, exp int64) []byte {
	m := hmac.New(sha256.New, a.secret)
	fmt.Fprintf(m, "%s|%d|%s", user, exp, a.Hash)
	return m.Sum(nil)
}

// makeToken 生成 Cookie 值：base64(用户名).过期时间.HMAC
func (a *Auth) makeToken(ttl time.Duration) string {
	exp := time.Now().Add(ttl).Unix()
	return base64.RawURLEncoding.EncodeToString([]byte(a.Username)) + "." +
		strconv.FormatInt(exp, 10) + "." + hex.EncodeToString(a.sign(a.Username, exp))
}

func (a *Auth) verifyToken(tok string) bool {
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		return false
	}
	u, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil || string(u) != a.Username {
		return false
	}
	exp, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || time.Now().Unix() >= exp {
		return false
	}
	sig, err := hex.DecodeString(parts[2])
	if err != nil {
		return false
	}
	return hmac.Equal(sig, a.sign(a.Username, exp))
}

// ---------- 登录失败限制：同一 IP 连续失败 5 次锁定 15 分钟 ----------

const (
	maxFails    = 5
	lockoutTime = 15 * time.Minute
)

type failRecord struct {
	n     int
	until time.Time
	last  time.Time
}

type limiter struct {
	mu sync.Mutex
	m  map[string]*failRecord
}

func newLimiter() *limiter { return &limiter{m: map[string]*failRecord{}} }

func (l *limiter) blocked(ip string) (time.Duration, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if r, ok := l.m[ip]; ok && time.Now().Before(r.until) {
		return time.Until(r.until), true
	}
	return 0, false
}

func (l *limiter) failure(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if len(l.m) > 10000 { // 清理过期记录，防止内存增长
		for k, r := range l.m {
			if now.Sub(r.last) > lockoutTime && now.After(r.until) {
				delete(l.m, k)
			}
		}
	}
	r, ok := l.m[ip]
	if !ok || now.Sub(r.last) > lockoutTime {
		r = &failRecord{}
		l.m[ip] = r
	}
	r.n++
	r.last = now
	if r.n >= maxFails {
		r.until = now.Add(lockoutTime)
		r.n = 0
	}
}

func (l *limiter) success(ip string) {
	l.mu.Lock()
	delete(l.m, ip)
	l.mu.Unlock()
}

// ---------- passwd 子命令 ----------

func runPasswd(authPath string) error {
	in := bufio.NewReader(os.Stdin)
	def := ""
	if a, err := loadAuth(authPath); err == nil {
		def = a.Username
	}
	if def != "" {
		fmt.Printf("用户名 [%s]: ", def)
	} else {
		fmt.Print("用户名: ")
	}
	user, err := readLine(in)
	if err != nil {
		return err
	}
	user = strings.TrimSpace(user)
	if user == "" {
		user = def
	}
	if user == "" {
		return errors.New("用户名不能为空")
	}
	pw, err := readPassword("密码（至少 8 位）: ", in)
	if err != nil {
		return err
	}
	if len([]rune(pw)) < 8 {
		return errors.New("密码至少 8 位")
	}
	pw2, err := readPassword("再输入一次: ", in)
	if err != nil {
		return err
	}
	if pw != pw2 {
		return errors.New("两次输入的密码不一致")
	}

	salt := make([]byte, 16)
	secret := make([]byte, 32)
	rand.Read(salt)
	rand.Read(secret)
	h, err := hashPassword(pw, salt, pbkdf2Iter)
	if err != nil {
		return err
	}
	b, _ := json.MarshalIndent(Auth{
		Username: user,
		Salt:     base64.StdEncoding.EncodeToString(salt),
		Hash:     base64.StdEncoding.EncodeToString(h),
		Iter:     pbkdf2Iter,
		Secret:   base64.StdEncoding.EncodeToString(secret),
	}, "", "  ")

	tmp, err := os.CreateTemp(filepath.Dir(authPath), ".auth-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), authPath); err != nil {
		return err
	}
	fmt.Printf("已保存到 %s。如果服务正在运行，请重启生效: systemctl --user restart share\n", authPath)
	return nil
}

func readLine(in *bufio.Reader) (string, error) {
	line, err := in.ReadString('\n')
	if err != nil && !(errors.Is(err, io.EOF) && line != "") {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}

// readPassword 在终端上关闭回显读取密码；非终端（管道）输入时直接读取。
func readPassword(prompt string, in *bufio.Reader) (string, error) {
	fmt.Print(prompt)
	stty := func(arg string) error {
		c := exec.Command("stty", arg)
		c.Stdin = os.Stdin
		return c.Run()
	}
	if stty("-echo") == nil {
		sig := make(chan os.Signal, 1)
		signal.Notify(sig, os.Interrupt)
		done := make(chan struct{})
		go func() {
			select {
			case <-sig:
				stty("echo")
				fmt.Println()
				os.Exit(130)
			case <-done:
			}
		}()
		defer func() {
			close(done)
			signal.Stop(sig)
			stty("echo")
			fmt.Println()
		}()
	}
	return readLine(in)
}
