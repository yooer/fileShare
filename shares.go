package main

import (
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// ---------- 临时下载链接 ----------
// 登录用户为某个目录下的一个或多个文件/文件夹生成链接 /s/<id>，任何人凭链接免登录下载。
// 链接可以设置有效期和下载次数上限，可以随时撤销；记录保存在 shares.json（不在存储目录里）。

const (
	maxShareTTL  = 10 * 365 * 24 * time.Hour
	resumeWindow = 6 * time.Hour // 计数后这段时间内的断点续传请求不重复计数；用完次数的链接也保留这么久，方便续传
)

type Share struct {
	ID           string   `json:"id"`
	Dir          string   `json:"dir"`   // os.Root 相对目录，根目录为 "."
	Names        []string `json:"names"` // 目录下分享的条目
	Created      int64    `json:"created"`
	Expires      int64    `json:"expires"`      // Unix 秒，0 表示永久
	MaxDownloads int      `json:"maxDownloads"` // 0 表示不限
	Downloads    int      `json:"downloads"`
	LastCounted  int64    `json:"lastCounted,omitempty"`
}

func (s *Share) expired(now time.Time) bool { return s.Expires != 0 && now.Unix() >= s.Expires }
func (s *Share) exhausted() bool            { return s.MaxDownloads > 0 && s.Downloads >= s.MaxDownloads }

func (s *Share) rels() []string {
	out := make([]string, len(s.Names))
	for i, n := range s.Names {
		out[i] = joinRel(s.Dir, n)
	}
	return out
}

type shareStore struct {
	mu   sync.Mutex
	path string
	m    map[string]*Share
}

func loadShares(p string) (*shareStore, error) {
	st := &shareStore{path: p, m: map[string]*Share{}}
	b, err := os.ReadFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return nil, err
	}
	var list []*Share
	if err := json.Unmarshal(b, &list); err != nil {
		return nil, fmt.Errorf("%s 格式错误: %w", p, err)
	}
	for _, s := range list {
		st.m[s.ID] = s
	}
	return st, nil
}

// saveLocked 原子写入；调用方必须持有锁。
func (st *shareStore) saveLocked() error {
	list := make([]*Share, 0, len(st.m))
	for _, s := range st.m {
		list = append(list, s)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Created > list[j].Created })
	b, _ := json.MarshalIndent(list, "", "  ")
	dir := filepath.Dir(st.path)
	tmp, err := os.CreateTemp(dir, ".shares-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), st.path)
}

func (st *shareStore) add(s *Share) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.cleanupLocked(time.Now())
	st.m[s.ID] = s
	return st.saveLocked()
}

func (st *shareStore) get(id string) (Share, bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	s, ok := st.m[id]
	if !ok {
		return Share{}, false
	}
	c := *s
	c.Names = append([]string(nil), s.Names...)
	return c, true
}

func (st *shareStore) list() []Share {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.cleanupLocked(time.Now()) {
		st.saveLocked()
	}
	out := make([]Share, 0, len(st.m))
	for _, s := range st.m {
		out = append(out, *s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created > out[j].Created })
	return out
}

func (st *shareStore) revoke(id string) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	if _, ok := st.m[id]; !ok {
		return false
	}
	delete(st.m, id)
	if err := st.saveLocked(); err != nil {
		log.Printf("保存临时链接失败: %v", err)
	}
	return true
}

var (
	errShareGone      = errors.New("链接不存在或已被撤销")
	errShareExpired   = errors.New("链接已过期")
	errShareExhausted = errors.New("链接的下载次数已用完")
)

// begin 在开始下载前调用：检查链接状态并按需计数。
// resume 为 true（断点续传）且距上次计数不到 resumeWindow 时不重复计数，次数用完也允许续传。
func (st *shareStore) begin(id string, count, resume bool) (Share, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	s, ok := st.m[id]
	now := time.Now()
	if !ok {
		return Share{}, errShareGone
	}
	if s.expired(now) {
		return *s, errShareExpired
	}
	inWindow := s.LastCounted != 0 && now.Unix()-s.LastCounted < int64(resumeWindow.Seconds())
	if resume && inWindow {
		return *s, nil
	}
	if s.exhausted() {
		return *s, errShareExhausted
	}
	if count {
		s.Downloads++
		s.LastCounted = now.Unix()
		if err := st.saveLocked(); err != nil {
			log.Printf("保存临时链接失败: %v", err)
		}
	}
	return *s, nil
}

// cleanupLocked 删除已过期、或次数用完超过 resumeWindow 的链接，返回是否有删除。
func (st *shareStore) cleanupLocked(now time.Time) bool {
	changed := false
	for id, s := range st.m {
		if s.expired(now) || (s.exhausted() && now.Unix()-s.LastCounted > int64(resumeWindow.Seconds())) {
			delete(st.m, id)
			changed = true
		}
	}
	return changed
}

func (st *shareStore) cleanupLoop() {
	for range time.Tick(10 * time.Minute) {
		st.mu.Lock()
		if st.cleanupLocked(time.Now()) {
			if err := st.saveLocked(); err != nil {
				log.Printf("保存临时链接失败: %v", err)
			}
		}
		st.mu.Unlock()
	}
}

func validShareID(id string) bool {
	if len(id) != 32 {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil
}

func newShareID() string {
	b := make([]byte, 16) // 128 位随机数，无法猜测
	rand.Read(b)
	return hex.EncodeToString(b)
}

// ---------- 管理接口（需要登录） ----------

type shareInfo struct {
	ID           string   `json:"id"`
	Dir          string   `json:"dir"`
	Names        []string `json:"names"`
	IsDir        bool     `json:"isDir"` // 只分享了一个条目时，它是不是文件夹
	Created      int64    `json:"created"`
	Expires      int64    `json:"expires"`
	MaxDownloads int      `json:"maxDownloads"`
	Downloads    int      `json:"downloads"`
	Missing      bool     `json:"missing"` // 分享的文件已被删除或改名
}

func (s *Server) shareInfo(sh Share) shareInfo {
	info := shareInfo{ID: sh.ID, Dir: displayPath(sh.Dir), Names: sh.Names, Created: sh.Created,
		Expires: sh.Expires, MaxDownloads: sh.MaxDownloads, Downloads: sh.Downloads}
	for i, rel := range sh.rels() {
		st, err := s.root.Stat(rel)
		if err != nil {
			info.Missing = true
			continue
		}
		if i == 0 && len(sh.Names) == 1 {
			info.IsDir = st.IsDir()
		}
	}
	return info
}

func displayPath(rel string) string {
	if rel == "." {
		return "/"
	}
	return "/" + rel
}

func (s *Server) handleShareCreate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Dir          string   `json:"dir"`
		Names        []string `json:"names"`
		TTL          int64    `json:"ttl"` // 秒，0 表示永久
		MaxDownloads int      `json:"maxDownloads"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	dir, err := toRel(req.Dir)
	if err != nil {
		fsError(w, err)
		return
	}
	if len(req.Names) == 0 || len(req.Names) > 1000 {
		jsonError(w, http.StatusBadRequest, "请选择要分享的文件")
		return
	}
	if req.TTL < 0 || time.Duration(req.TTL)*time.Second > maxShareTTL || req.MaxDownloads < 0 || req.MaxDownloads > 1_000_000 {
		jsonError(w, http.StatusBadRequest, "有效期或下载次数无效")
		return
	}
	seen := map[string]bool{}
	for _, n := range req.Names {
		if n == "" || n == "." || n == ".." || strings.ContainsAny(n, "/\\\x00") || seen[n] || isTemp(n) {
			jsonError(w, http.StatusBadRequest, "文件名无效: "+n)
			return
		}
		seen[n] = true
		if _, err := s.root.Stat(joinRel(dir, n)); err != nil {
			fsError(w, err)
			return
		}
	}
	now := time.Now()
	sh := &Share{ID: newShareID(), Dir: dir, Names: req.Names, Created: now.Unix(), MaxDownloads: req.MaxDownloads}
	if req.TTL > 0 {
		sh.Expires = now.Add(time.Duration(req.TTL) * time.Second).Unix()
	}
	if err := s.shares.add(sh); err != nil {
		log.Printf("保存临时链接失败: %v", err)
		jsonError(w, http.StatusInternalServerError, "保存失败")
		return
	}
	log.Printf("生成临时链接 %s…: %s %v", sh.ID[:6], displayPath(dir), sh.Names)
	writeJSON(w, s.shareInfo(*sh))
}

func (s *Server) handleShareList(w http.ResponseWriter, r *http.Request) {
	list := s.shares.list()
	out := make([]shareInfo, 0, len(list))
	for _, sh := range list {
		out = append(out, s.shareInfo(sh))
	}
	writeJSON(w, map[string]any{"shares": out})
}

func (s *Server) handleShareRevoke(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if !s.shares.revoke(req.ID) {
		jsonError(w, http.StatusNotFound, "链接不存在或已失效")
		return
	}
	log.Printf("撤销临时链接 %s…", req.ID[:min(6, len(req.ID))])
	writeJSON(w, map[string]any{"ok": true})
}

// ---------- 免登录访问 ----------

//go:embed web/share.html
var sharePageSrc string

var sharePage = template.Must(template.New("share").Funcs(template.FuncMap{
	"size": formatSize,
}).Parse(sharePageSrc))

type sharePageItem struct {
	Name  string
	IsDir bool
	Size  int64
	Kind  string // 图标类型
}

type sharePageData struct {
	Error      string
	ErrorTitle string
	Title      string
	HeadKind   string // 顶部大图标：单个文件按类型，单个文件夹为 dir，多个条目为 multi
	Items      []sharePageItem
	More       int
	TotalSize  int64
	HasDir     bool
	IsZip      bool
	Image      bool
	ID         string
	DirectURL  string
	Expires    string
	Remaining  string
}

func shareKind(name string, isDir bool) string {
	if isDir {
		return "dir"
	}
	ext := strings.ToLower(path.Ext(name))
	switch {
	case inlineTypes[ext] != "" && strings.HasPrefix(inlineTypes[ext], "image/"), ext == ".svg":
		return "img"
	case ext == ".pdf":
		return "pdf"
	case ext == ".zip" || ext == ".rar" || ext == ".7z" || ext == ".gz" || ext == ".tar" || ext == ".tgz" || ext == ".xz":
		return "zip"
	case strings.HasPrefix(inlineTypes[ext], "video/"):
		return "video"
	case strings.HasPrefix(inlineTypes[ext], "audio/"):
		return "audio"
	}
	return "file"
}

func renderSharePage(w http.ResponseWriter, code int, d sharePageData) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Robots-Tag", "noindex, nofollow")
	h.Set("Content-Security-Policy", "default-src 'self'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src 'self' data:; frame-ancestors 'none'")
	w.WriteHeader(code)
	if err := sharePage.Execute(w, d); err != nil {
		log.Printf("渲染分享页失败: %v", err)
	}
}

func shareErrorPage(w http.ResponseWriter, err error) {
	code, title := http.StatusNotFound, "链接无效"
	switch err {
	case errShareExpired:
		code, title = http.StatusGone, "链接已过期"
	case errShareExhausted:
		code, title = http.StatusGone, "下载次数已用完"
	}
	msg := err.Error()
	if err == errShareGone {
		msg = "这个链接不存在，或者已经被分享者撤销。"
	} else if err == errShareExpired {
		msg = "这个链接已经超过有效期，请联系分享者重新生成。"
	} else if err == errShareExhausted {
		msg = "这个链接的下载次数已经用完，请联系分享者重新生成。"
	}
	renderSharePage(w, code, sharePageData{Error: msg, ErrorTitle: title})
}

var errShareMissing = errors.New("分享的文件已被删除或改名，请联系分享者重新生成链接。")

func requestOrigin(r *http.Request) string {
	scheme := "http"
	if isHTTPS(r) {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

// handleSharePage 显示下载页：文件信息、图片预览、下载按钮和直链。查看页面不计下载次数。
func (s *Server) handleSharePage(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validShareID(id) {
		shareErrorPage(w, errShareGone)
		return
	}
	sh, ok := s.shares.get(id)
	switch {
	case !ok:
		shareErrorPage(w, errShareGone)
		return
	case sh.expired(time.Now()):
		shareErrorPage(w, errShareExpired)
		return
	case sh.exhausted() && time.Now().Unix()-sh.LastCounted >= int64(resumeWindow.Seconds()):
		shareErrorPage(w, errShareExhausted)
		return
	}
	d := sharePageData{ID: id, DirectURL: requestOrigin(r) + "/s/" + id + "/dl"}
	var items []sharePageItem
	for _, rel := range sh.rels() {
		st, err := s.root.Stat(rel)
		if err != nil {
			renderSharePage(w, http.StatusNotFound, sharePageData{ErrorTitle: "文件不存在", Error: errShareMissing.Error()})
			return
		}
		it := sharePageItem{Name: path.Base(rel), IsDir: st.IsDir(), Kind: shareKind(rel, st.IsDir())}
		if st.IsDir() {
			d.HasDir = true
			it.Size = dirSize(s.root.FS(), rel)
		} else {
			it.Size = st.Size()
		}
		d.TotalSize += it.Size
		items = append(items, it)
	}
	d.IsZip = len(items) > 1 || items[0].IsDir
	if len(items) == 1 {
		d.Title = items[0].Name
		d.HeadKind = items[0].Kind
		d.Image = items[0].Kind == "img"
		if items[0].IsDir {
			// 单个文件夹：列出里面的第一层内容
			d.Items, d.More = listDirItems(s.root, sh.rels()[0], 200)
		}
	} else {
		d.Title = fmt.Sprintf("%s 等 %d 项", items[0].Name, len(items))
		d.HeadKind = "multi"
		d.Items = items
	}
	if sh.Expires == 0 {
		d.Expires = "永久有效"
	} else {
		d.Expires = time.Unix(sh.Expires, 0).Format("2006-01-02 15:04") + " 前有效"
	}
	if sh.MaxDownloads > 0 {
		left := sh.MaxDownloads - sh.Downloads
		if left < 0 {
			left = 0
		}
		d.Remaining = fmt.Sprintf("还可以下载 %d 次", left)
	}
	renderSharePage(w, http.StatusOK, d)
}

func dirSize(fsys fs.FS, rel string) int64 {
	var total int64
	n := 0
	fs.WalkDir(fsys, rel, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if n++; n > 20000 { // 文件太多时不再继续统计，避免下载页打开太慢
			return fs.SkipAll
		}
		if d.Type().IsRegular() && !isTemp(d.Name()) {
			if info, err := d.Info(); err == nil {
				total += info.Size()
			}
		}
		return nil
	})
	return total
}

func listDirItems(root *os.Root, rel string, max int) ([]sharePageItem, int) {
	f, err := root.Open(rel)
	if err != nil {
		return nil, 0
	}
	defer f.Close()
	des, err := f.ReadDir(-1)
	if err != nil {
		return nil, 0
	}
	sort.Slice(des, func(i, j int) bool {
		if des[i].IsDir() != des[j].IsDir() {
			return des[i].IsDir()
		}
		return strings.ToLower(des[i].Name()) < strings.ToLower(des[j].Name())
	})
	var out []sharePageItem
	for _, d := range des {
		if isTemp(d.Name()) {
			continue
		}
		if len(out) >= max {
			return out, len(des) - max
		}
		it := sharePageItem{Name: d.Name(), IsDir: d.IsDir(), Kind: shareKind(d.Name(), d.IsDir())}
		if info, err := d.Info(); err == nil && !d.IsDir() {
			it.Size = info.Size()
		}
		out = append(out, it)
	}
	return out, 0
}

// handleShareDownload 下载：单个文件直接下载（支持断点续传），文件夹或多个条目打包成 zip。
func (s *Server) handleShareDownload(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validShareID(id) {
		shareErrorPage(w, errShareGone)
		return
	}
	sh, ok := s.shares.get(id)
	if !ok {
		shareErrorPage(w, errShareGone)
		return
	}
	rels := sh.rels()
	for _, rel := range rels {
		if _, err := s.root.Stat(rel); err != nil {
			renderSharePage(w, http.StatusNotFound, sharePageData{ErrorTitle: "文件不存在", Error: errShareMissing.Error()})
			return
		}
	}
	// 从文件开头的完整下载才计数；HEAD 请求不计数；中途续传在计数后的一段时间内不重复计数
	rng := r.Header.Get("Range")
	resume := rng != "" && !strings.HasPrefix(rng, "bytes=0-")
	count := r.Method == http.MethodGet && !resume
	if sh, err := s.shares.begin(id, count, resume); err != nil {
		shareErrorPage(w, err)
		return
	} else if count {
		log.Printf("临时链接 %s… 第 %d 次下载: %s %v", id[:6], sh.Downloads, displayPath(sh.Dir), sh.Names)
	}

	if len(rels) == 1 {
		st, err := s.root.Stat(rels[0])
		if err != nil {
			httpFSError(w, err)
			return
		}
		if !st.IsDir() {
			f, err := s.root.Open(rels[0])
			if err != nil {
				httpFSError(w, err)
				return
			}
			defer f.Close()
			name := path.Base(rels[0])
			w.Header().Set("Content-Disposition", contentDisposition("attachment", name))
			w.Header().Set("X-Robots-Tag", "noindex")
			http.ServeContent(w, r, name, st.ModTime(), f)
			return
		}
		s.writeZip(w, path.Base(rels[0])+".zip", rels, sh.Dir, "")
		return
	}
	base := "share"
	if sh.Dir != "." {
		base = path.Base(sh.Dir)
	}
	s.writeZip(w, fmt.Sprintf("%s-%d项.zip", base, len(rels)), rels, sh.Dir, "")
}

// handleShareRaw 给下载页显示图片预览（只限单个图片文件，不计下载次数）。
func (s *Server) handleShareRaw(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	sh, ok := s.shares.get(id)
	if !validShareID(id) || !ok || sh.expired(time.Now()) || len(sh.Names) != 1 {
		http.NotFound(w, r)
		return
	}
	rel := sh.rels()[0]
	ext := strings.ToLower(path.Ext(rel))
	ct := inlineTypes[ext]
	if ext == ".svg" {
		ct = "image/svg+xml"
	}
	if !strings.HasPrefix(ct, "image/") {
		http.NotFound(w, r)
		return
	}
	st, err := s.root.Stat(rel)
	if err != nil || st.IsDir() {
		http.NotFound(w, r)
		return
	}
	f, err := s.root.Open(rel)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Content-Security-Policy", sandboxCSP)
	w.Header().Set("Cache-Control", "private, max-age=300")
	http.ServeContent(w, r, path.Base(rel), st.ModTime(), f)
}
