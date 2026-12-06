package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// 构造一个带 EXIF Orientation 的 JPEG：在 SOI 之后插入 APP1 段。
func jpegWithOrientation(t *testing.T, img image.Image, o uint16, bo binary.ByteOrder) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, nil); err != nil {
		t.Fatal(err)
	}
	tiff := make([]byte, 8+2+12+4)
	if bo == binary.LittleEndian {
		copy(tiff, "II")
	} else {
		copy(tiff, "MM")
	}
	bo.PutUint16(tiff[2:], 42)
	bo.PutUint32(tiff[4:], 8)
	bo.PutUint16(tiff[8:], 1)       // 1 个条目
	bo.PutUint16(tiff[10:], 0x0112) // Orientation
	bo.PutUint16(tiff[12:], 3)      // SHORT
	bo.PutUint32(tiff[14:], 1)      // count
	bo.PutUint16(tiff[18:], o)      // value
	app1 := append([]byte("Exif\x00\x00"), tiff...)
	seg := []byte{0xFF, 0xE1, 0, 0}
	binary.BigEndian.PutUint16(seg[2:], uint16(len(app1)+2))
	seg = append(seg, app1...)
	b := buf.Bytes()
	return append(append(append([]byte{}, b[:2]...), seg...), b[2:]...)
}

func TestExifOrientation(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 8, 4))
	for _, bo := range []binary.ByteOrder{binary.LittleEndian, binary.BigEndian} {
		for o := uint16(1); o <= 8; o++ {
			b := jpegWithOrientation(t, img, o, bo)
			if got := jpegOrientation(bytes.NewReader(b)); got != int(o) {
				t.Errorf("%v orientation %d: got %d", bo, o, got)
			}
		}
	}
	var plain bytes.Buffer
	jpeg.Encode(&plain, img, nil)
	if got := jpegOrientation(&plain); got != 1 {
		t.Errorf("无 EXIF 应返回 1，得到 %d", got)
	}
	if got := jpegOrientation(bytes.NewReader([]byte("not a jpeg"))); got != 1 {
		t.Errorf("非 JPEG 应返回 1，得到 %d", got)
	}
}

func TestOrient(t *testing.T) {
	// 3x2 图，左上角红色。旋转后检查红点位置和尺寸。
	src := image.NewRGBA(image.Rect(0, 0, 3, 2))
	src.Set(0, 0, color.RGBA{255, 0, 0, 255})
	cases := []struct {
		o          int
		w, h, x, y int
	}{
		{1, 3, 2, 0, 0}, {2, 3, 2, 2, 0}, {3, 3, 2, 2, 1}, {4, 3, 2, 0, 1},
		{5, 2, 3, 0, 0}, {6, 2, 3, 1, 0}, {7, 2, 3, 1, 2}, {8, 2, 3, 0, 2},
	}
	for _, c := range cases {
		d := orient(src, c.o)
		if d.Rect.Dx() != c.w || d.Rect.Dy() != c.h {
			t.Errorf("o=%d 尺寸 %dx%d，期望 %dx%d", c.o, d.Rect.Dx(), d.Rect.Dy(), c.w, c.h)
			continue
		}
		if r, _, _, _ := d.At(c.x, c.y).RGBA(); r>>8 != 255 {
			t.Errorf("o=%d 红点不在 (%d,%d)", c.o, c.x, c.y)
		}
	}
}

func TestBoxResize(t *testing.T) {
	// 黑白相间的竖条纹，缩小后应接近均匀灰色
	src := image.NewRGBA(image.Rect(0, 0, 1000, 500))
	for y := 0; y < 500; y++ {
		for x := 0; x < 1000; x++ {
			v := uint8(0)
			if x%2 == 0 {
				v = 255
			}
			src.Set(x, y, color.RGBA{v, v, v, 255})
		}
	}
	d := boxResize(src, 320)
	if d.Rect.Dx() != 320 || d.Rect.Dy() != 160 {
		t.Fatalf("尺寸 %v", d.Rect)
	}
	var sum uint32
	for x := 0; x < 320; x++ {
		r, _, _, _ := d.At(x, 80).RGBA()
		sum += r >> 8
	}
	if avg := sum / 320; avg < 120 || avg > 135 {
		t.Errorf("条纹缩小后整行平均应接近灰色 127，得到 %d", avg)
	}
	small := image.NewRGBA(image.Rect(0, 0, 50, 30))
	if boxResize(small, 320) != small {
		t.Error("小图不应缩放")
	}
	tall := boxResize(image.NewRGBA(image.Rect(0, 0, 10, 4000)), 320)
	if tall.Rect.Dx() != 1 || tall.Rect.Dy() != 320 {
		t.Errorf("细长图尺寸 %v", tall.Rect)
	}
}

func TestHandleThumb(t *testing.T) {
	dir := t.TempDir()
	dataDir := filepath.Join(dir, "data")
	os.MkdirAll(filepath.Join(dataDir, "图片"), 0o755)

	// 透明 PNG 600x300，左半边红色不透明，右半边全透明
	pimg := image.NewNRGBA(image.Rect(0, 0, 600, 300))
	for y := 0; y < 300; y++ {
		for x := 0; x < 300; x++ {
			pimg.Set(x, y, color.NRGBA{255, 0, 0, 255})
		}
	}
	var pb bytes.Buffer
	png.Encode(&pb, pimg)
	os.WriteFile(filepath.Join(dataDir, "图片", "a.png"), pb.Bytes(), 0o644)
	// 竖拍照片：存储为 400x200，EXIF 方向 6（需顺时针转 90°）
	os.WriteFile(filepath.Join(dataDir, "图片", "p.jpg"), jpegWithOrientation(t, image.NewRGBA(image.Rect(0, 0, 400, 200)), 6, binary.LittleEndian), 0o644)
	os.WriteFile(filepath.Join(dataDir, "x.svg"), []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`), 0o644)
	os.WriteFile(filepath.Join(dataDir, "bad.png"), []byte("not png"), 0o644)
	os.WriteFile(filepath.Join(dataDir, "a.txt"), []byte("hi"), 0o644)

	root, err := os.OpenRoot(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{root: root, rootDir: dataDir, thumbDir: filepath.Join(dir, "cache", "thumbs"), thumbSem: make(chan struct{}, 2)}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /thumb/{path...}", s.handleThumb)

	get := func(p string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("GET", p, nil))
		return rec
	}

	rec := get("/thumb/%E5%9B%BE%E7%89%87/a.png")
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("png 缩略图: %d %s", rec.Code, rec.Body.String())
	}
	img, err := jpeg.Decode(rec.Body)
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != 320 || b.Dy() != 160 {
		t.Errorf("png 缩略图尺寸 %v", b)
	}
	if r, g, b, _ := img.At(300, 80).RGBA(); r>>8 < 240 || g>>8 < 240 || b>>8 < 240 {
		t.Errorf("透明区域应为白色，得到 %d,%d,%d", r>>8, g>>8, b>>8)
	}
	if r, g, _, _ := img.At(20, 80).RGBA(); r>>8 < 200 || g>>8 > 60 {
		t.Errorf("左侧应为红色")
	}

	rec = get("/thumb/%E5%9B%BE%E7%89%87/p.jpg")
	img, err = jpeg.Decode(rec.Body)
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != 160 || b.Dy() != 320 {
		t.Errorf("EXIF 方向 6 应旋转成竖图，得到 %v", b)
	}

	// 缓存命中：修改时间不变时直接读取缓存
	matches, _ := filepath.Glob(filepath.Join(s.thumbDir, "*", "*.jpg"))
	if len(matches) != 2 {
		t.Errorf("应缓存 2 个缩略图，得到 %d", len(matches))
	}
	get("/thumb/%E5%9B%BE%E7%89%87/a.png")
	matches, _ = filepath.Glob(filepath.Join(s.thumbDir, "*", "*.jpg"))
	if len(matches) != 2 {
		t.Errorf("重复请求不应产生新缓存，得到 %d", len(matches))
	}
	// 修改原图后应生成新的缩略图
	os.Chtimes(filepath.Join(dataDir, "图片", "a.png"), time.Now(), time.Now().Add(time.Hour))
	get("/thumb/%E5%9B%BE%E7%89%87/a.png")
	matches, _ = filepath.Glob(filepath.Join(s.thumbDir, "*", "*.jpg"))
	if len(matches) != 3 {
		t.Errorf("原图修改后应重新生成，缓存数 %d", len(matches))
	}

	if rec := get("/thumb/x.svg"); rec.Code != http.StatusFound || rec.Header().Get("Location") != "/view/x.svg" {
		t.Errorf("svg 应重定向到原图: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	if rec := get("/thumb/bad.png"); rec.Code != http.StatusUnsupportedMediaType {
		t.Errorf("损坏的图片应返回 415，得到 %d", rec.Code)
	}
	if rec := get("/thumb/a.txt"); rec.Code != http.StatusUnsupportedMediaType {
		t.Errorf("非图片应返回 415，得到 %d", rec.Code)
	}
	if rec := get("/thumb/nope.png"); rec.Code != http.StatusNotFound {
		t.Errorf("不存在应返回 404，得到 %d", rec.Code)
	}
}
