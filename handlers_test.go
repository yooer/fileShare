package main

import (
	"archive/zip"
	"bytes"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func newTestServer(t *testing.T) (*Server, *http.ServeMux, string) {
	t.Helper()
	dataDir := filepath.Join(t.TempDir(), "data")
	for _, d := range []string{"文档/sub", "文档/空", "其他"} {
		os.MkdirAll(filepath.Join(dataDir, d), 0o755)
	}
	for p, c := range map[string]string{
		"文档/a.txt":               "A",
		"文档/b.txt":               "B",
		"文档/sub/c.txt":           "C",
		"文档/" + tempPrefix + "x": "临时文件",
		"其他/d.txt":               "D",
		"root.txt":               "R",
	} {
		os.WriteFile(filepath.Join(dataDir, p), []byte(c), 0o644)
	}
	root, err := os.OpenRoot(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{root: root, rootDir: dataDir}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /zip", s.handleZipMulti)
	mux.HandleFunc("GET /dl/{path...}", s.handleDownload)
	mux.HandleFunc("GET /pub/{path...}", s.handlePublic)
	mux.HandleFunc("POST /api/delete", s.handleDelete)
	return s, mux, dataDir
}

func do(mux *http.ServeMux, method, target, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	var req *http.Request
	if body != "" {
		req = httptest.NewRequest(method, target, strings.NewReader(body))
	} else {
		req = httptest.NewRequest(method, target, nil)
	}
	mux.ServeHTTP(rec, req)
	return rec
}

func zipNames(t *testing.T, b []byte) []string {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatalf("zip 无法解析: %v", err)
	}
	var names []string
	for _, f := range zr.File {
		names = append(names, f.Name)
	}
	sort.Strings(names)
	return names
}

func TestZipMulti(t *testing.T) {
	_, mux, _ := newTestServer(t)
	q := url.Values{"dir": {"/文档"}, "n": {"a.txt", "sub", "空"}}
	rec := do(mux, "GET", "/zip?"+q.Encode(), "")
	if rec.Code != 200 {
		t.Fatalf("状态码 %d: %s", rec.Code, rec.Body.String())
	}
	if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(cd, url.PathEscape("文档-3项.zip")) {
		t.Errorf("文件名不对: %s", cd)
	}
	got := strings.Join(zipNames(t, rec.Body.Bytes()), ",")
	if want := "a.txt,sub/,sub/c.txt,空/"; got != want {
		t.Errorf("zip 内容 %s，期望 %s", got, want)
	}

	// 根目录下多选
	q = url.Values{"dir": {"/"}, "n": {"root.txt", "其他"}}
	rec = do(mux, "GET", "/zip?"+q.Encode(), "")
	if got := strings.Join(zipNames(t, rec.Body.Bytes()), ","); got != "root.txt,其他/,其他/d.txt" {
		t.Errorf("根目录多选 zip 内容 %s", got)
	}

	for _, bad := range []url.Values{
		{"dir": {"/文档"}},                          // 没选
		{"dir": {"/文档"}, "n": {"../其他"}},          // 含斜杠
		{"dir": {"/文档"}, "n": {".."}},             // 上级目录
		{"dir": {"/文档"}, "n": {"a.txt", "a.txt"}}, // 重复
	} {
		if rec := do(mux, "GET", "/zip?"+bad.Encode(), ""); rec.Code != http.StatusBadRequest {
			t.Errorf("%v 应返回 400，得到 %d", bad, rec.Code)
		}
	}
	if rec := do(mux, "GET", "/zip?"+url.Values{"dir": {"/文档"}, "n": {"nope"}}.Encode(), ""); rec.Code != http.StatusNotFound {
		t.Errorf("不存在的文件应返回 404，得到 %d", rec.Code)
	}
}

func TestZipSingleDir(t *testing.T) {
	_, mux, _ := newTestServer(t)
	rec := do(mux, "GET", "/dl/"+url.PathEscape("文档"), "")
	got := strings.Join(zipNames(t, rec.Body.Bytes()), ",")
	// 顶层是目录本身，临时文件不打包
	if want := "文档/,文档/a.txt,文档/b.txt,文档/sub/,文档/sub/c.txt,文档/空/"; got != want {
		t.Errorf("单目录 zip 内容 %s，期望 %s", got, want)
	}
	rec = do(mux, "GET", "/dl/", "")
	names := zipNames(t, rec.Body.Bytes())
	if names[0] != "share/" || !strings.Contains(strings.Join(names, ","), "share/文档/sub/c.txt") {
		t.Errorf("根目录 zip 内容 %v", names)
	}
}

func TestDeleteBatch(t *testing.T) {
	_, mux, dataDir := newTestServer(t)
	exists := func(p string) bool { _, err := os.Stat(filepath.Join(dataDir, p)); return err == nil }

	// 其中一项不存在时，一项都不删
	rec := do(mux, "POST", "/api/delete", `{"paths":["/文档/a.txt","/文档/nope"]}`)
	if rec.Code != http.StatusNotFound || !exists("文档/a.txt") {
		t.Errorf("部分不存在时应整体拒绝: %d", rec.Code)
	}
	rec = do(mux, "POST", "/api/delete", `{"paths":["/文档/a.txt","/文档/sub"]}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"deleted":2`) {
		t.Fatalf("批量删除失败: %d %s", rec.Code, rec.Body.String())
	}
	if exists("文档/a.txt") || exists("文档/sub") || !exists("文档/b.txt") {
		t.Error("批量删除结果不对")
	}
	// 单个删除（旧接口格式）仍然可用
	if rec := do(mux, "POST", "/api/delete", `{"path":"/文档/b.txt"}`); rec.Code != 200 || exists("文档/b.txt") {
		t.Errorf("单个删除失败: %d", rec.Code)
	}
	for _, body := range []string{`{"paths":["/"]}`, `{"paths":["/其他","/.."]}`, `{}`} {
		if rec := do(mux, "POST", "/api/delete", body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s 应返回 400，得到 %d", body, rec.Code)
		}
	}
	if !exists("其他/d.txt") {
		t.Error("根目录保护失效")
	}
}
