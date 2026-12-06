package main

import (
	"archive/zip"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// 上传过程中的临时文件前缀，列表和打包时会隐藏。
const tempPrefix = ".~upload-"

var errBadPath = errors.New("路径无效")

// toRel 把用户传入的 "/a/b" 规范化为 os.Root 使用的相对路径 "a/b"，根目录为 "."。
// 真正的越界防护由 os.Root 保证（包括 .. 和符号链接逃逸）。
func toRel(p string) (string, error) {
	if strings.ContainsRune(p, 0) {
		return "", errBadPath
	}
	p = strings.ReplaceAll(p, "\\", "/")
	rel := strings.TrimPrefix(path.Clean("/"+p), "/")
	if rel == "" {
		return ".", nil
	}
	return rel, nil
}

func joinRel(dir, name string) string {
	if dir == "." {
		return name
	}
	return dir + "/" + name
}

func isTemp(name string) bool { return strings.HasPrefix(name, tempPrefix) }

func randHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// fsError 把文件系统错误转成合适的 HTTP 响应。
func fsError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		jsonError(w, http.StatusNotFound, "文件或目录不存在")
	case errors.Is(err, fs.ErrExist):
		jsonError(w, http.StatusConflict, "目标已存在")
	case errors.Is(err, fs.ErrPermission):
		jsonError(w, http.StatusForbidden, "没有权限")
	case errors.Is(err, errBadPath):
		jsonError(w, http.StatusBadRequest, "路径无效")
	default:
		log.Printf("文件操作错误: %v", err)
		jsonError(w, http.StatusBadRequest, "操作失败: "+cleanErr(err))
	}
}

// cleanErr 去掉错误里的绝对路径前缀，避免泄露服务器目录结构以外的信息。
func cleanErr(err error) string {
	var pe *os.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	var le *os.LinkError
	if errors.As(err, &le) {
		return le.Err.Error()
	}
	return err.Error()
}

func decodeJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(v); err != nil {
		jsonError(w, http.StatusBadRequest, "请求格式错误")
		return false
	}
	return true
}

// ---------- 列目录 ----------

type entry struct {
	Name  string `json:"name"`
	IsDir bool   `json:"isDir"`
	Size  int64  `json:"size"`
	MTime int64  `json:"mtime"`
}

func (s *Server) handleList(w http.ResponseWriter, r *http.Request) {
	rel, err := toRel(r.URL.Query().Get("path"))
	if err != nil {
		fsError(w, err)
		return
	}
	f, err := s.root.Open(rel)
	if err != nil {
		fsError(w, err)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		fsError(w, err)
		return
	}
	if !st.IsDir() {
		jsonError(w, http.StatusBadRequest, "不是目录")
		return
	}
	des, err := f.ReadDir(-1)
	if err != nil {
		fsError(w, err)
		return
	}
	list := make([]entry, 0, len(des))
	for _, d := range des {
		if isTemp(d.Name()) {
			continue
		}
		e := entry{Name: d.Name(), IsDir: d.IsDir()}
		if info, err := d.Info(); err == nil {
			e.MTime = info.ModTime().Unix()
			if !d.IsDir() {
				e.Size = info.Size()
			}
		}
		list = append(list, e)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].IsDir != list[j].IsDir {
			return list[i].IsDir
		}
		return strings.ToLower(list[i].Name) < strings.ToLower(list[j].Name)
	})
	display := "/"
	if rel != "." {
		display = "/" + rel
	}
	writeJSON(w, map[string]any{
		"path":      display,
		"absPath":   filepath.Join(s.rootDir, filepath.FromSlash(rel)),
		"maxUpload": s.maxUpload,
		"entries":   list,
	})
}

// ---------- 上传 ----------
// multipart 表单：每个文件前可以带一个 "path" 字段，内容是相对当前目录的路径（用于还原文件夹结构），
// 紧接着是 "file" 字段。没有 "path" 时使用文件名。整个请求流式写入磁盘，不占用内存。

func (s *Server) handleUpload(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, s.maxUpload)
	dir, err := toRel(r.URL.Query().Get("path"))
	if err != nil {
		fsError(w, err)
		return
	}
	if st, err := s.root.Stat(dir); err != nil {
		fsError(w, err)
		return
	} else if !st.IsDir() {
		jsonError(w, http.StatusBadRequest, "上传目标不是目录")
		return
	}
	mr, err := r.MultipartReader()
	if err != nil {
		jsonError(w, http.StatusBadRequest, "需要 multipart/form-data 请求")
		return
	}
	saved := 0
	pending := ""
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			uploadError(w, err, saved)
			return
		}
		switch part.FormName() {
		case "path":
			b, _ := io.ReadAll(io.LimitReader(part, 4096))
			pending = string(b)
		case "file":
			name := pending
			pending = ""
			if name == "" {
				name = part.FileName()
			}
			relName, err := toRel(name)
			if err != nil || relName == "." {
				part.Close()
				jsonError(w, http.StatusBadRequest, "文件名无效: "+name)
				return
			}
			if err := s.saveFile(joinRel(dir, relName), part); err != nil {
				part.Close()
				uploadError(w, err, saved)
				return
			}
			saved++
		}
		part.Close()
	}
	writeJSON(w, map[string]any{"ok": true, "saved": saved})
}

func uploadError(w http.ResponseWriter, err error, saved int) {
	var mbe *http.MaxBytesError
	if errors.As(err, &mbe) {
		jsonError(w, http.StatusRequestEntityTooLarge, "超过单次上传上限 "+formatSize(mbe.Limit)+"（已保存 "+strconv.Itoa(saved)+" 个文件）")
		return
	}
	log.Printf("上传失败: %v", err)
	jsonError(w, http.StatusBadRequest, "上传失败: "+cleanErr(err)+"（已保存 "+strconv.Itoa(saved)+" 个文件）")
}

// saveFile 先写入同目录下的临时文件，写完再改名，避免留下写了一半的文件。同名文件会被覆盖。
func (s *Server) saveFile(target string, src io.Reader) error {
	dir := path.Dir(target)
	if err := s.root.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if st, err := s.root.Stat(target); err == nil && st.IsDir() {
		return errors.New("已存在同名文件夹: " + target)
	}
	tmp := path.Join(dir, tempPrefix+randHex(8))
	f, err := s.root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, src)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = s.root.Rename(tmp, target)
	}
	if err != nil {
		s.root.Remove(tmp)
	}
	return err
}

// ---------- 新建、重命名、删除 ----------

func (s *Server) handleMkdir(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path    string `json:"path"`
		Parents bool   `json:"parents"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	rel, err := toRel(req.Path)
	if err != nil || rel == "." {
		fsError(w, errBadPath)
		return
	}
	if req.Parents {
		err = s.root.MkdirAll(rel, 0o755)
	} else {
		err = s.root.Mkdir(rel, 0o755)
	}
	if err != nil {
		fsError(w, err)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleRename(w http.ResponseWriter, r *http.Request) {
	var req struct {
		From string `json:"from"`
		To   string `json:"to"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	from, err1 := toRel(req.From)
	to, err2 := toRel(req.To)
	if err1 != nil || err2 != nil || from == "." || to == "." || isTemp(path.Base(to)) {
		fsError(w, errBadPath)
		return
	}
	if from == to {
		writeJSON(w, map[string]any{"ok": true})
		return
	}
	if _, err := s.root.Lstat(from); err != nil {
		fsError(w, err)
		return
	}
	if _, err := s.root.Lstat(to); err == nil {
		fsError(w, fs.ErrExist)
		return
	}
	if strings.HasPrefix(to+"/", from+"/") {
		jsonError(w, http.StatusBadRequest, "不能把文件夹移动到它自己里面")
		return
	}
	if err := s.root.Rename(from, to); err != nil {
		fsError(w, err)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

// handleDelete 删除一个（path）或多个（paths）文件/文件夹。先全部校验，再逐个删除。
func (s *Server) handleDelete(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path  string   `json:"path"`
		Paths []string `json:"paths"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	paths := req.Paths
	if req.Path != "" {
		paths = append(paths, req.Path)
	}
	if len(paths) == 0 {
		jsonError(w, http.StatusBadRequest, "没有指定要删除的项目")
		return
	}
	rels := make([]string, 0, len(paths))
	for _, p := range paths {
		rel, err := toRel(p)
		if err != nil || rel == "." {
			jsonError(w, http.StatusBadRequest, "不能删除根目录")
			return
		}
		if _, err := s.root.Lstat(rel); err != nil {
			fsError(w, err)
			return
		}
		rels = append(rels, rel)
	}
	deleted := 0
	for _, rel := range rels {
		if err := s.root.RemoveAll(rel); err != nil {
			log.Printf("删除 %s 失败: %v", rel, err)
			jsonError(w, http.StatusBadRequest, fmt.Sprintf("删除 %s 失败: %s（已删除 %d 项）", path.Base(rel), cleanErr(err), deleted))
			return
		}
		log.Printf("已删除: %s", rel)
		deleted++
	}
	writeJSON(w, map[string]any{"ok": true, "deleted": deleted})
}

// ---------- 下载 ----------

func contentDisposition(kind, name string) string {
	if v := mime.FormatMediaType(kind, map[string]string{"filename": name}); v != "" {
		return v
	}
	return kind + "; filename*=UTF-8''" + url.PathEscape(name)
}

func (s *Server) handleDownload(w http.ResponseWriter, r *http.Request) {
	rel, err := toRel(r.PathValue("path"))
	if err != nil {
		http.Error(w, "路径无效", http.StatusBadRequest)
		return
	}
	st, err := s.root.Stat(rel)
	if err != nil {
		httpFSError(w, err)
		return
	}
	if st.IsDir() {
		s.serveZip(w, rel)
		return
	}
	f, err := s.root.Open(rel)
	if err != nil {
		httpFSError(w, err)
		return
	}
	defer f.Close()
	name := path.Base(rel)
	w.Header().Set("Content-Disposition", contentDisposition("attachment", name))
	http.ServeContent(w, r, name, st.ModTime(), f)
}

// handlePublic 免登录下载 data/pub/ 下的单个文件，给没有账号的机器（如服务器上 wget）用。
// 不列目录、不打包，找不到和是目录都统一返回 404，不透露 pub 里有什么。
// 文件放在随机名的子目录里（如 pub/<随机串>/文件名），地址不外传就猜不到；用完在网页上删掉即可。
func (s *Server) handlePublic(w http.ResponseWriter, r *http.Request) {
	rel, err := toRel(r.PathValue("path"))
	if err != nil || rel == "." {
		http.NotFound(w, r)
		return
	}
	rel = "pub/" + rel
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
	name := path.Base(rel)
	w.Header().Set("Content-Disposition", contentDisposition("attachment", name))
	http.ServeContent(w, r, name, st.ModTime(), f)
}

func httpFSError(w http.ResponseWriter, err error) {
	if errors.Is(err, fs.ErrNotExist) {
		http.Error(w, "文件不存在", http.StatusNotFound)
		return
	}
	http.Error(w, "无法读取: "+cleanErr(err), http.StatusForbidden)
}

// serveZip 把单个目录打包下载，zip 里的顶层是这个目录本身。
func (s *Server) serveZip(w http.ResponseWriter, rel string) {
	if rel == "." {
		s.writeZip(w, "share.zip", []string{"."}, ".", "share")
		return
	}
	s.writeZip(w, path.Base(rel)+".zip", []string{rel}, path.Dir(rel), "")
}

// handleZipMulti 把同一目录下选中的多个文件/文件夹打包成一个 zip：GET /zip?dir=/a&n=x&n=y
func (s *Server) handleZipMulti(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	dir, err := toRel(q.Get("dir"))
	if err != nil {
		http.Error(w, "路径无效", http.StatusBadRequest)
		return
	}
	names := q["n"]
	if len(names) == 0 {
		http.Error(w, "没有选择文件", http.StatusBadRequest)
		return
	}
	items := make([]string, 0, len(names))
	seen := map[string]bool{}
	for _, n := range names {
		if n == "" || n == "." || n == ".." || strings.ContainsAny(n, "/\\\x00") || seen[n] {
			http.Error(w, "文件名无效: "+n, http.StatusBadRequest)
			return
		}
		seen[n] = true
		rel := joinRel(dir, n)
		if _, err := s.root.Lstat(rel); err != nil {
			httpFSError(w, err)
			return
		}
		items = append(items, rel)
	}
	base := "share"
	if dir != "." {
		base = path.Base(dir)
	}
	s.writeZip(w, fmt.Sprintf("%s-%d项.zip", base, len(items)), items, dir, "")
}

// writeZip 遍历 items，边压缩边输出，不生成临时文件。zip 内路径 = prefix + (路径去掉 strip 前缀)。
// 跳过符号链接、特殊文件和上传临时文件。
func (s *Server) writeZip(w http.ResponseWriter, zipName string, items []string, strip, prefix string) {
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", contentDisposition("attachment", zipName))
	zw := zip.NewWriter(w)
	fsys := s.root.FS()
	for _, item := range items {
		if err := s.zipWalk(zw, fsys, item, strip, prefix); err != nil {
			log.Printf("打包 %s 中断: %v", item, err)
			return // 响应头已发出，只能中断连接，客户端会收到不完整的 zip
		}
	}
	if err := zw.Close(); err != nil {
		log.Printf("打包 %s 结束时出错: %v", zipName, err)
	}
}

func (s *Server) zipWalk(zw *zip.Writer, fsys fs.FS, item, strip, prefix string) error {
	return fs.WalkDir(fsys, item, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			log.Printf("打包时跳过 %s: %v", p, err)
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if isTemp(d.Name()) {
			return nil
		}
		sub := p
		if strip != "." {
			sub = strings.TrimPrefix(strings.TrimPrefix(p, strip), "/")
		}
		zp := path.Join(prefix, sub)
		if zp == "." || zp == "" {
			return nil
		}
		if d.IsDir() {
			_, err := zw.Create(zp + "/")
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		hdr, err := zip.FileInfoHeader(info)
		if err != nil {
			return err
		}
		hdr.Name = zp
		hdr.Method = zip.Deflate
		fw, err := zw.CreateHeader(hdr)
		if err != nil {
			return err
		}
		f, err := fsys.Open(p)
		if err != nil {
			log.Printf("打包时无法打开 %s: %v", p, err)
			return nil
		}
		_, err = io.Copy(fw, f)
		f.Close()
		return err
	})
}

// ---------- 在线预览 ----------
// 图片、PDF、音视频按原类型内联显示；文本类文件一律按 text/plain 显示（HTML 也只显示源码）；
// 其他类型直接下载。可执行脚本的类型（SVG、文本）加 CSP sandbox，防止在本站源下执行脚本。

var inlineTypes = map[string]string{
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif",
	".webp": "image/webp", ".bmp": "image/bmp", ".ico": "image/x-icon", ".avif": "image/avif",
	".pdf": "application/pdf",
	".mp4": "video/mp4", ".webm": "video/webm", ".mov": "video/quicktime",
	".mp3": "audio/mpeg", ".wav": "audio/wav", ".ogg": "audio/ogg", ".m4a": "audio/mp4", ".flac": "audio/flac",
}

const sandboxCSP = "sandbox; default-src 'none'; img-src 'self' data:; style-src 'unsafe-inline'"

func (s *Server) handleView(w http.ResponseWriter, r *http.Request) {
	rel, err := toRel(r.PathValue("path"))
	if err != nil {
		http.Error(w, "路径无效", http.StatusBadRequest)
		return
	}
	st, err := s.root.Stat(rel)
	if err != nil {
		httpFSError(w, err)
		return
	}
	if st.IsDir() {
		http.Redirect(w, r, "/#/"+rel, http.StatusSeeOther)
		return
	}
	f, err := s.root.Open(rel)
	if err != nil {
		httpFSError(w, err)
		return
	}
	defer f.Close()
	name := path.Base(rel)
	ext := strings.ToLower(path.Ext(name))
	h := w.Header()

	switch {
	case ext == ".svg":
		h.Set("Content-Type", "image/svg+xml")
		h.Set("Content-Security-Policy", sandboxCSP)
	case inlineTypes[ext] != "":
		h.Set("Content-Type", inlineTypes[ext])
	default:
		head := make([]byte, 8192)
		n, _ := io.ReadFull(f, head)
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			httpFSError(w, err)
			return
		}
		if looksText(head[:n]) {
			h.Set("Content-Type", "text/plain; charset=utf-8")
			h.Set("Content-Security-Policy", sandboxCSP)
		} else {
			h.Set("Content-Disposition", contentDisposition("attachment", name))
			http.ServeContent(w, r, name, st.ModTime(), f)
			return
		}
	}
	h.Set("Content-Disposition", contentDisposition("inline", name))
	http.ServeContent(w, r, name, st.ModTime(), f)
}

func looksText(b []byte) bool {
	for _, c := range b {
		if c == 0 {
			return false
		}
	}
	// 末尾可能截断了一个多字节字符
	for i := 0; i < 4 && len(b) > 0; i++ {
		if utf8.Valid(b) {
			return true
		}
		b = b[:len(b)-1]
	}
	return utf8.Valid(b)
}
