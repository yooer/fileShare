package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newShareTestServer(t *testing.T) (*Server, *http.ServeMux, string) {
	t.Helper()
	s, _, dataDir := newTestServer(t)
	st, err := loadShares(filepath.Join(filepath.Dir(dataDir), "shares.json"))
	if err != nil {
		t.Fatal(err)
	}
	s.shares = st
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/shares", s.handleShareCreate)
	mux.HandleFunc("GET /api/shares", s.handleShareList)
	mux.HandleFunc("POST /api/shares/revoke", s.handleShareRevoke)
	mux.HandleFunc("GET /s/{id}", s.handleSharePage)
	mux.HandleFunc("GET /s/{id}/dl", s.handleShareDownload)
	mux.HandleFunc("GET /s/{id}/raw", s.handleShareRaw)
	return s, mux, dataDir
}

func createShare(t *testing.T, mux *http.ServeMux, body string) shareInfo {
	t.Helper()
	rec := do(mux, "POST", "/api/shares", body)
	if rec.Code != 200 {
		t.Fatalf("创建链接失败: %d %s", rec.Code, rec.Body.String())
	}
	var info shareInfo
	json.Unmarshal(rec.Body.Bytes(), &info)
	if !validShareID(info.ID) {
		t.Fatalf("链接 ID 无效: %q", info.ID)
	}
	return info
}

func TestShareFile(t *testing.T) {
	s, mux, _ := newShareTestServer(t)
	info := createShare(t, mux, `{"dir":"/文档","names":["a.txt"],"ttl":3600,"maxDownloads":2}`)
	if info.IsDir || info.Missing || info.Expires == 0 {
		t.Errorf("链接信息不对: %+v", info)
	}

	// 下载页：不计次数，显示文件名、有效期和剩余次数
	rec := do(mux, "GET", "/s/"+info.ID, "")
	page := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(page, "a.txt") || !strings.Contains(page, "还可以下载 2 次") || !strings.Contains(page, "/s/"+info.ID+"/dl") {
		t.Fatalf("下载页不对: %d", rec.Code)
	}
	if rec.Header().Get("X-Robots-Tag") == "" {
		t.Error("下载页应禁止搜索引擎收录")
	}

	// 第一次完整下载
	rec = do(mux, "GET", "/s/"+info.ID+"/dl", "")
	if rec.Code != 200 || rec.Body.String() != "A" {
		t.Fatalf("下载失败: %d %q", rec.Code, rec.Body.String())
	}
	// 断点续传不重复计数
	req := httptest.NewRequest("GET", "/s/"+info.ID+"/dl", nil)
	req.Header.Set("Range", "bytes=0-0")
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, req)
	if rr.Code != http.StatusPartialContent {
		t.Errorf("应支持 Range: %d", rr.Code)
	}
	// （bytes=0- 开头算新的下载，所以这里已经是第 2 次）
	sh, _ := s.shares.get(info.ID)
	if sh.Downloads != 2 {
		t.Errorf("下载次数 %d，期望 2", sh.Downloads)
	}
	req = httptest.NewRequest("GET", "/s/"+info.ID+"/dl", nil)
	req.Header.Set("Range", "bytes=1-")
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, req)
	if rr.Code != http.StatusPartialContent && rr.Code != http.StatusRequestedRangeNotSatisfiable {
		t.Errorf("次数用完后，计数窗口内的续传应允许: %d", rr.Code)
	}
	if sh, _ := s.shares.get(info.ID); sh.Downloads != 2 {
		t.Errorf("续传不应计数，得到 %d", sh.Downloads)
	}
	// HEAD 不计数
	do(mux, "HEAD", "/s/"+info.ID+"/dl", "")
	// 次数用完后新的完整下载被拒绝
	if rec := do(mux, "GET", "/s/"+info.ID+"/dl", ""); rec.Code != http.StatusGone || !strings.Contains(rec.Body.String(), "下载次数已用完") {
		t.Errorf("次数用完应返回 410: %d", rec.Code)
	}
	// 数据已持久化
	b, _ := os.ReadFile(s.shares.path)
	if !strings.Contains(string(b), info.ID) || !strings.Contains(string(b), `"downloads": 2`) {
		t.Errorf("shares.json 内容不对: %s", b)
	}
	st2, _ := loadShares(s.shares.path)
	if sh, ok := st2.get(info.ID); !ok || sh.Downloads != 2 {
		t.Error("重新加载后链接丢失")
	}
}

func TestShareDirAndMulti(t *testing.T) {
	_, mux, _ := newShareTestServer(t)
	dir := createShare(t, mux, `{"dir":"/","names":["文档"],"ttl":0,"maxDownloads":0}`)
	if !dir.IsDir || dir.Expires != 0 {
		t.Errorf("文件夹链接信息不对: %+v", dir)
	}
	page := do(mux, "GET", "/s/"+dir.ID, "").Body.String()
	if !strings.Contains(page, "永久有效") || !strings.Contains(page, "sub") || !strings.Contains(page, "下载 zip") {
		t.Error("文件夹下载页应列出内容、显示永久有效和 zip 下载")
	}
	rec := do(mux, "GET", "/s/"+dir.ID+"/dl", "")
	got := strings.Join(zipNames(t, rec.Body.Bytes()), ",")
	if want := "文档/,文档/a.txt,文档/b.txt,文档/sub/,文档/sub/c.txt,文档/空/"; got != want {
		t.Errorf("文件夹 zip 内容 %s，期望 %s", got, want)
	}

	multi := createShare(t, mux, `{"dir":"/文档","names":["a.txt","sub"],"ttl":60,"maxDownloads":0}`)
	rec = do(mux, "GET", "/s/"+multi.ID+"/dl", "")
	if got := strings.Join(zipNames(t, rec.Body.Bytes()), ","); got != "a.txt,sub/,sub/c.txt" {
		t.Errorf("多项 zip 内容 %s", got)
	}
	if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(cd, "2%E9%A1%B9.zip") {
		t.Errorf("多项 zip 文件名: %s", cd)
	}
}

func TestShareRejectAndRevoke(t *testing.T) {
	s, mux, dataDir := newShareTestServer(t)
	for _, body := range []string{
		`{"dir":"/文档","names":[]}`,
		`{"dir":"/文档","names":["../其他"]}`,
		`{"dir":"/文档","names":[".."]}`,
		`{"dir":"/文档","names":["a.txt","a.txt"]}`,
		`{"dir":"/文档","names":["a.txt"],"ttl":-1}`,
		`{"dir":"/文档","names":["a.txt"],"maxDownloads":-1}`,
	} {
		if rec := do(mux, "POST", "/api/shares", body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s 应返回 400，得到 %d", body, rec.Code)
		}
	}
	if rec := do(mux, "POST", "/api/shares", `{"dir":"/文档","names":["nope"]}`); rec.Code != http.StatusNotFound {
		t.Errorf("不存在的文件应返回 404，得到 %d", rec.Code)
	}

	// 无效、不存在的链接
	for _, p := range []string{"/s/abc", "/s/" + strings.Repeat("0", 32), "/s/" + strings.Repeat("z", 32) + "/dl"} {
		if rec := do(mux, "GET", p, ""); rec.Code != http.StatusNotFound {
			t.Errorf("%s 应返回 404，得到 %d", p, rec.Code)
		}
	}

	// 撤销
	info := createShare(t, mux, `{"dir":"/文档","names":["b.txt"]}`)
	var list struct{ Shares []shareInfo }
	json.Unmarshal(do(mux, "GET", "/api/shares", "").Body.Bytes(), &list)
	if len(list.Shares) != 1 || list.Shares[0].ID != info.ID {
		t.Errorf("链接列表不对: %+v", list)
	}
	if rec := do(mux, "POST", "/api/shares/revoke", `{"id":"`+info.ID+`"}`); rec.Code != 200 {
		t.Errorf("撤销失败: %d", rec.Code)
	}
	if rec := do(mux, "GET", "/s/"+info.ID+"/dl", ""); rec.Code != http.StatusNotFound {
		t.Errorf("撤销后应返回 404，得到 %d", rec.Code)
	}

	// 过期
	exp := createShare(t, mux, `{"dir":"/文档","names":["a.txt"],"ttl":60}`)
	s.shares.mu.Lock()
	s.shares.m[exp.ID].Expires = time.Now().Add(-time.Second).Unix()
	s.shares.mu.Unlock()
	if rec := do(mux, "GET", "/s/"+exp.ID, ""); rec.Code != http.StatusGone || !strings.Contains(rec.Body.String(), "已过期") {
		t.Errorf("过期链接应返回 410: %d", rec.Code)
	}
	if rec := do(mux, "GET", "/s/"+exp.ID+"/dl", ""); rec.Code != http.StatusGone {
		t.Errorf("过期链接下载应返回 410: %d", rec.Code)
	}
	json.Unmarshal(do(mux, "GET", "/api/shares", "").Body.Bytes(), &list)
	if len(list.Shares) != 0 {
		t.Errorf("过期链接应被清理: %+v", list.Shares)
	}

	// 文件被删除后
	gone := createShare(t, mux, `{"dir":"/","names":["root.txt"]}`)
	os.Remove(filepath.Join(dataDir, "root.txt"))
	if rec := do(mux, "GET", "/s/"+gone.ID+"/dl", ""); rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "已被删除或改名") {
		t.Errorf("文件删除后应提示: %d", rec.Code)
	}
	json.Unmarshal(do(mux, "GET", "/api/shares", "").Body.Bytes(), &list)
	if len(list.Shares) != 1 || !list.Shares[0].Missing {
		t.Errorf("列表应标记文件缺失: %+v", list.Shares)
	}

	// raw 只给单个图片
	if rec := do(mux, "GET", "/s/"+gone.ID+"/raw", ""); rec.Code != http.StatusNotFound {
		t.Errorf("非图片 raw 应返回 404: %d", rec.Code)
	}
}
