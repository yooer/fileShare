package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const (
	thumbMax       = 320        // 缩略图最长边
	thumbMaxPixels = 40_000_000 // 超过这个像素数的图片不生成缩略图（防止解压炸弹占满内存）
	thumbWorkers   = 4          // 同时生成缩略图的数量上限
)

// 标准库能解码的格式生成缩略图；其他图片格式直接返回原图。
var thumbDecodable = map[string]bool{".jpg": true, ".jpeg": true, ".png": true, ".gif": true}
var thumbPassthrough = map[string]bool{".webp": true, ".bmp": true, ".avif": true, ".svg": true}

func (s *Server) handleThumb(w http.ResponseWriter, r *http.Request) {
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
	ext := strings.ToLower(path.Ext(rel))
	if st.IsDir() || (!thumbDecodable[ext] && !thumbPassthrough[ext]) {
		http.Error(w, "不是图片", http.StatusUnsupportedMediaType)
		return
	}
	if !thumbDecodable[ext] {
		s.redirectOriginal(w, r, rel)
		return
	}

	sum := sha256.Sum256(fmt.Appendf(nil, "%s|%d|%d|%d", rel, st.ModTime().UnixNano(), st.Size(), thumbMax))
	key := hex.EncodeToString(sum[:16])
	cachePath := filepath.Join(s.thumbDir, key[:2], key+".jpg")

	if b, err := os.ReadFile(cachePath); err == nil {
		serveThumb(w, b)
		return
	}

	// 限制并发生成数量；排队时客户端断开就直接放弃
	select {
	case s.thumbSem <- struct{}{}:
		defer func() { <-s.thumbSem }()
	case <-r.Context().Done():
		return
	}
	if b, err := os.ReadFile(cachePath); err == nil { // 排队期间可能已被其他请求生成
		serveThumb(w, b)
		return
	}

	b, err := s.makeThumb(rel, ext)
	if err == errTooLarge {
		s.redirectOriginal(w, r, rel)
		return
	}
	if err != nil {
		log.Printf("生成缩略图失败 %s: %v", rel, err)
		http.Error(w, "无法生成缩略图", http.StatusUnsupportedMediaType)
		return
	}
	if err := writeCache(cachePath, b); err != nil {
		log.Printf("写入缩略图缓存失败: %v", err)
	}
	serveThumb(w, b)
}

func (s *Server) redirectOriginal(w http.ResponseWriter, r *http.Request, rel string) {
	parts := strings.Split(rel, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	http.Redirect(w, r, "/view/"+strings.Join(parts, "/"), http.StatusFound)
}

func serveThumb(w http.ResponseWriter, b []byte) {
	h := w.Header()
	h.Set("Content-Type", "image/jpeg")
	h.Set("Cache-Control", "private, max-age=604800") // 前端在 URL 上带了修改时间，原图变了 URL 就会变
	w.Write(b)
}

func writeCache(p string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".tmp-*")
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
	return os.Rename(tmp.Name(), p)
}

var errTooLarge = fmt.Errorf("图片太大")

func (s *Server) makeThumb(rel, ext string) ([]byte, error) {
	f, err := s.root.Open(rel)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	cfg, _, err := image.DecodeConfig(f)
	if err != nil {
		return nil, err
	}
	if int64(cfg.Width)*int64(cfg.Height) > thumbMaxPixels {
		return nil, errTooLarge
	}
	orientation := 1
	if ext == ".jpg" || ext == ".jpeg" {
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return nil, err
		}
		orientation = jpegOrientation(f)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	img, _, err := image.Decode(bufio.NewReader(f))
	if err != nil {
		return nil, err
	}

	// 铺白底再画上原图：统一颜色模型，同时把透明区域变成白色（JPEG 不支持透明）
	b := img.Bounds()
	src := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(src, src.Bounds(), &image.Uniform{color.White}, image.Point{}, draw.Src)
	draw.Draw(src, src.Bounds(), img, b.Min, draw.Over)
	img = nil

	out := orient(boxResize(src, thumbMax), orientation)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, out, &jpeg.Options{Quality: 82}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// boxResize 按面积平均缩小图片（最长边不超过 max），缩小倍数大时也不会出现锯齿和摩尔纹。
func boxResize(src *image.RGBA, max int) *image.RGBA {
	sw, sh := src.Rect.Dx(), src.Rect.Dy()
	dw, dh := sw, sh
	if sw > max || sh > max {
		if sw >= sh {
			dw, dh = max, sh*max/sw
		} else {
			dw, dh = sw*max/sh, max
		}
	}
	if dw < 1 {
		dw = 1
	}
	if dh < 1 {
		dh = 1
	}
	if dw == sw && dh == sh {
		return src
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for dy := 0; dy < dh; dy++ {
		y0, y1 := dy*sh/dh, (dy+1)*sh/dh
		if y1 <= y0 {
			y1 = y0 + 1
		}
		for dx := 0; dx < dw; dx++ {
			x0, x1 := dx*sw/dw, (dx+1)*sw/dw
			if x1 <= x0 {
				x1 = x0 + 1
			}
			var r, g, b, n uint64
			for y := y0; y < y1; y++ {
				row := src.Pix[y*src.Stride+x0*4 : y*src.Stride+x1*4]
				for i := 0; i < len(row); i += 4 {
					r += uint64(row[i])
					g += uint64(row[i+1])
					b += uint64(row[i+2])
				}
				n += uint64(x1 - x0)
			}
			o := dy*dst.Stride + dx*4
			dst.Pix[o] = uint8((r + n/2) / n)
			dst.Pix[o+1] = uint8((g + n/2) / n)
			dst.Pix[o+2] = uint8((b + n/2) / n)
			dst.Pix[o+3] = 255
		}
	}
	return dst
}

// orient 按 EXIF Orientation（1–8）旋转/翻转图片，让手机拍的照片缩略图方向正确。
func orient(src *image.RGBA, o int) *image.RGBA {
	if o < 2 || o > 8 {
		return src
	}
	w, h := src.Rect.Dx(), src.Rect.Dy()
	dw, dh := w, h
	if o >= 5 {
		dw, dh = h, w
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var nx, ny int
			switch o {
			case 2:
				nx, ny = w-1-x, y
			case 3:
				nx, ny = w-1-x, h-1-y
			case 4:
				nx, ny = x, h-1-y
			case 5:
				nx, ny = y, x
			case 6:
				nx, ny = h-1-y, x
			case 7:
				nx, ny = h-1-y, w-1-x
			case 8:
				nx, ny = y, w-1-x
			}
			copy(dst.Pix[ny*dst.Stride+nx*4:ny*dst.Stride+nx*4+4], src.Pix[y*src.Stride+x*4:y*src.Stride+x*4+4])
		}
	}
	return dst
}

// jpegOrientation 从 JPEG 的 APP1(Exif) 段读取 Orientation，读不到时返回 1。
func jpegOrientation(r io.Reader) int {
	br := bufio.NewReader(r)
	var soi [2]byte
	if _, err := io.ReadFull(br, soi[:]); err != nil || soi[0] != 0xFF || soi[1] != 0xD8 {
		return 1
	}
	for i := 0; i < 64; i++ {
		b, err := br.ReadByte()
		if err != nil || b != 0xFF {
			return 1
		}
		marker, err := br.ReadByte()
		for err == nil && marker == 0xFF {
			marker, err = br.ReadByte()
		}
		if err != nil || marker == 0xDA || marker == 0xD9 { // 到图像数据了，后面不会再有 EXIF
			return 1
		}
		var lb [2]byte
		if _, err := io.ReadFull(br, lb[:]); err != nil {
			return 1
		}
		n := int(binary.BigEndian.Uint16(lb[:])) - 2
		if n < 0 {
			return 1
		}
		if marker != 0xE1 {
			if _, err := br.Discard(n); err != nil {
				return 1
			}
			continue
		}
		data := make([]byte, n)
		if _, err := io.ReadFull(br, data); err != nil {
			return 1
		}
		if len(data) > 6 && string(data[:6]) == "Exif\x00\x00" {
			return exifOrientation(data[6:])
		}
	}
	return 1
}

func exifOrientation(t []byte) int {
	if len(t) < 8 {
		return 1
	}
	var bo binary.ByteOrder
	switch string(t[:2]) {
	case "II":
		bo = binary.LittleEndian
	case "MM":
		bo = binary.BigEndian
	default:
		return 1
	}
	ifd := int(bo.Uint32(t[4:8]))
	if ifd < 8 || ifd+2 > len(t) {
		return 1
	}
	count := int(bo.Uint16(t[ifd:]))
	for i := 0; i < count; i++ {
		e := ifd + 2 + i*12
		if e+12 > len(t) {
			break
		}
		if bo.Uint16(t[e:]) == 0x0112 {
			if v := int(bo.Uint16(t[e+8:])); v >= 1 && v <= 8 {
				return v
			}
			return 1
		}
	}
	return 1
}
