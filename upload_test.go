package main

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/levmv/imgserv/config"
	"github.com/levmv/imgserv/storage"
	"github.com/levmv/imgserv/vips"
	"golang.org/x/sync/semaphore"
)

var (
	uploadTestVipsOnce sync.Once
	uploadTestVipsErr  error
)

func TestUploadPhotoStoresGeneratedJPEGInLocalStorage(t *testing.T) {
	withLocalUploadStorage(t)

	info, err := uploadPhoto("generated/photo.jpg", bytes.NewReader(testJPEG(t, 4, 3)))
	if err != nil {
		t.Fatalf("uploadPhoto returned an error: %v", err)
	}
	if info.Name != "generated/photo.jpg" || info.Width != 4 || info.Height != 3 {
		t.Fatalf("got info %+v, want name generated/photo.jpg and size 4x3", info)
	}

	stored := loadStoredImage(t, "generated/photo.jpg")
	width, height := jpegDimensions(t, stored.Data)
	if width != 4 || height != 3 {
		t.Fatalf("stored image is %dx%d, want 4x3", width, height)
	}
}

func TestUploadPhotoAppliesOrientationBeforeStripping(t *testing.T) {
	withLocalUploadStorage(t)

	info, err := uploadPhoto("generated/oriented.jpg", bytes.NewReader(jpegWithOrientation(t, 6)))
	if err != nil {
		t.Fatalf("uploadPhoto returned an error: %v", err)
	}
	if info.Width != 2 || info.Height != 3 {
		t.Fatalf("got upload info size %dx%d, want upright size 2x3", info.Width, info.Height)
	}

	stored := loadStoredImage(t, "generated/oriented.jpg")
	width, height := jpegDimensions(t, stored.Data)
	if width != 2 || height != 3 {
		t.Fatalf("stored image is %dx%d, want upright size 2x3", width, height)
	}
}

func TestUploadPhotoFlattensTransparentImagesOntoWhite(t *testing.T) {
	tests := []struct {
		name      string
		data      []byte
		maxWidth  int
		maxHeight int
		wantW     int
		wantH     int
		check     func(t *testing.T, img image.Image)
	}{
		{
			name:  "rgba_png",
			data:  testTransparentPNG(t, 48, 16),
			wantW: 48,
			wantH: 16,
			check: func(t *testing.T, img image.Image) {
				assertPixelNear(t, img, 8, 8, color.RGBA{R: 255, G: 255, B: 255, A: 255}, 3)
				assertPixelNear(t, img, 24, 8, color.RGBA{R: 255, G: 127, B: 127, A: 255}, 8)
				assertPixelNear(t, img, 40, 8, color.RGBA{R: 30, G: 60, B: 90, A: 255}, 6)
			},
		},
		{
			name:      "rgba_png_resized_by_preprocess",
			data:      testTransparentPNG(t, 96, 32),
			maxWidth:  48,
			maxHeight: 16,
			wantW:     48,
			wantH:     16,
			check: func(t *testing.T, img image.Image) {
				assertPixelNear(t, img, 8, 8, color.RGBA{R: 255, G: 255, B: 255, A: 255}, 3)
				assertPixelNear(t, img, 24, 8, color.RGBA{R: 255, G: 127, B: 127, A: 255}, 8)
				assertPixelNear(t, img, 40, 8, color.RGBA{R: 30, G: 60, B: 90, A: 255}, 6)
			},
		},
		{
			name:      "large_rgba_png_multistrip_resized_by_preprocess",
			data:      testTransparentPNG(t, 900, 600),
			maxWidth:  300,
			maxHeight: 200,
			wantW:     300,
			wantH:     200,
			check: func(t *testing.T, img image.Image) {
				assertPixelNear(t, img, 50, 100, color.RGBA{R: 255, G: 255, B: 255, A: 255}, 3)
				assertPixelNear(t, img, 150, 100, color.RGBA{R: 255, G: 127, B: 127, A: 255}, 8)
				assertPixelNear(t, img, 250, 100, color.RGBA{R: 30, G: 60, B: 90, A: 255}, 6)
			},
		},
		{
			name:  "rgba16_png",
			data:  testTransparentNRGBA64PNG(t, 48, 16),
			wantW: 48,
			wantH: 16,
			check: func(t *testing.T, img image.Image) {
				assertPixelNear(t, img, 8, 8, color.RGBA{R: 255, G: 255, B: 255, A: 255}, 3)
				assertPixelNear(t, img, 24, 8, color.RGBA{R: 255, G: 127, B: 127, A: 255}, 8)
				assertPixelNear(t, img, 40, 8, color.RGBA{R: 30, G: 60, B: 90, A: 255}, 6)
			},
		},
		{
			name:  "paletted_png",
			data:  testTransparentPalettedPNG(t),
			wantW: 32,
			wantH: 16,
			check: func(t *testing.T, img image.Image) {
				assertPixelNear(t, img, 8, 8, color.RGBA{R: 255, G: 255, B: 255, A: 255}, 3)
				assertPixelNear(t, img, 24, 8, color.RGBA{R: 10, G: 120, B: 200, A: 255}, 6)
			},
		},
		{
			name:  "transparent_gif",
			data:  testTransparentGIF(t),
			wantW: 32,
			wantH: 16,
			check: func(t *testing.T, img image.Image) {
				assertPixelNear(t, img, 8, 8, color.RGBA{R: 255, G: 255, B: 255, A: 255}, 3)
				assertPixelNear(t, img, 24, 8, color.RGBA{R: 10, G: 120, B: 200, A: 255}, 6)
			},
		},
		{
			name:  "transparent_webp",
			data:  testTransparentWebP(t),
			wantW: 1,
			wantH: 1,
			check: func(t *testing.T, img image.Image) {
				assertPixelNear(t, img, 0, 0, color.RGBA{R: 255, G: 255, B: 255, A: 255}, 3)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			withLocalUploadStorage(t)
			initUpload(config.StorageConf{MaxWidth: tt.maxWidth, MaxHeight: tt.maxHeight})

			key := "generated/" + tt.name + ".jpg"
			info, err := uploadPhoto(key, bytes.NewReader(tt.data))
			if err != nil {
				t.Fatalf("uploadPhoto returned an error: %v", err)
			}
			if info.Width != tt.wantW || info.Height != tt.wantH {
				t.Fatalf("got upload info size %dx%d, want %dx%d", info.Width, info.Height, tt.wantW, tt.wantH)
			}

			stored := loadStoredImage(t, key)
			decoded, format, err := image.Decode(bytes.NewReader(stored.Data))
			if err != nil {
				t.Fatalf("failed to decode stored jpeg: %v", err)
			}
			if format != "jpeg" {
				t.Fatalf("got format %q, want jpeg", format)
			}
			tt.check(t, decoded)
		})
	}
}

func TestServeImgFlattensTransparentStoredSourceForJPEG(t *testing.T) {
	withLocalUploadStorage(t)

	oldCfg := cfg
	oldSign := sign
	oldMaxSem := maxSem
	oldQueueSem := queueSem
	t.Cleanup(func() {
		cfg = oldCfg
		sign = oldSign
		maxSem = oldMaxSem
		queueSem = oldQueueSem
	})

	cfg = &config.Config{
		Resizer: config.ResizerConf{
			OutputType: config.OutputTypeJpeg,
		},
	}
	sign = NewUrlSignature("none", "")
	maxSem = semaphore.NewWeighted(4)
	queueSem = semaphore.NewWeighted(4)

	if err := imgStorage.Upload("transparent.png", testTransparentPNG(t, 48, 16)); err != nil {
		t.Fatalf("seed transparent png: %v", err)
	}
	wmImg := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			wmImg.SetNRGBA(x, y, color.NRGBA{R: 10, G: 120, B: 200, A: 255})
		}
	}
	var wmBuf bytes.Buffer
	if err := png.Encode(&wmBuf, wmImg); err != nil {
		t.Fatalf("encode watermark png: %v", err)
	}
	if err := imgStorage.Upload("wm.png", wmBuf.Bytes()); err != nil {
		t.Fatalf("seed watermark png: %v", err)
	}

	for _, urlPath := range []string{
		"/q95/transparent.png",
		"/r48x16,q95/transparent.png",
		"/rc48x16,q95/transparent.png",
		"/rf64x32,q95/transparent.png",
		"/r48x16,q95,wwm.png-se/transparent.png",
	} {
		t.Run(urlPath, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, urlPath, nil)
			status, err := serveImg(rec, req)
			if err != nil || status != http.StatusOK {
				t.Fatalf("serveImg(%s) = %d, %v", urlPath, status, err)
			}

			decoded, format, err := image.Decode(bytes.NewReader(rec.Body.Bytes()))
			if err != nil {
				t.Fatalf("decode response jpeg: %v", err)
			}
			if format != "jpeg" {
				t.Fatalf("got format %q, want jpeg", format)
			}
			offsetX := (decoded.Bounds().Dx() - 48) / 2
			offsetY := (decoded.Bounds().Dy() - 16) / 2
			assertPixelNear(t, decoded, offsetX+8, offsetY+8, color.RGBA{R: 255, G: 255, B: 255, A: 255}, 3)
			assertPixelNear(t, decoded, offsetX+24, offsetY+8, color.RGBA{R: 255, G: 127, B: 127, A: 255}, 8)
			assertPixelNear(t, decoded, offsetX+36, offsetY+4, color.RGBA{R: 30, G: 60, B: 90, A: 255}, 6)
		})
	}
}

func withLocalUploadStorage(t *testing.T) {
	t.Helper()

	uploadTestVipsOnce.Do(func() {
		uploadTestVipsErr = vips.Init(&vips.Config{ConcurrencyLevel: 1})
	})
	if uploadTestVipsErr != nil {
		t.Fatalf("failed to init vips: %v", uploadTestVipsErr)
	}

	oldStorage := imgStorage
	oldPreprocess := preprocess
	oldMaxWidth := maxWidth
	oldMaxHeight := maxHeight
	t.Cleanup(func() {
		imgStorage = oldStorage
		preprocess = oldPreprocess
		maxWidth = oldMaxWidth
		maxHeight = oldMaxHeight
	})

	localStorage, err := storage.New(config.StorageConf{
		Type:      "local",
		LocalPath: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("failed to create local storage: %v", err)
	}
	imgStorage = localStorage
	initUpload(config.StorageConf{})
}

func loadStoredImage(t *testing.T, key string) storage.SourceImage {
	t.Helper()

	img, err := imgStorage.LoadImage(t.Context(), key)
	if err != nil {
		t.Fatalf("failed to load stored image %q: %v", key, err)
	}
	t.Cleanup(img.Close)
	return img
}

func testJPEG(t *testing.T, width int, height int) []byte {
	t.Helper()

	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			img.Set(x, y, color.RGBA{
				R: uint8((x * 255) / max(1, width-1)),
				G: uint8((y * 255) / max(1, height-1)),
				B: uint8(((x + y) * 255) / max(1, width+height-2)),
				A: 255,
			})
		}
	}

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatalf("failed to encode jpeg fixture: %v", err)
	}
	return buf.Bytes()
}

func jpegWithOrientation(t *testing.T, orientation uint16) []byte {
	t.Helper()

	return addExifOrientation(t, testJPEG(t, 3, 2), orientation)
}

func addExifOrientation(t *testing.T, jpegData []byte, orientation uint16) []byte {
	t.Helper()

	if len(jpegData) < 2 || jpegData[0] != 0xff || jpegData[1] != 0xd8 {
		t.Fatal("jpeg fixture is missing SOI marker")
	}

	var tiff bytes.Buffer
	tiff.Write([]byte{'M', 'M'})
	writeBE(t, &tiff, uint16(42))
	writeBE(t, &tiff, uint32(8))
	writeBE(t, &tiff, uint16(1))
	writeBE(t, &tiff, uint16(0x0112))
	writeBE(t, &tiff, uint16(3))
	writeBE(t, &tiff, uint32(1))
	writeBE(t, &tiff, orientation)
	writeBE(t, &tiff, uint16(0))
	writeBE(t, &tiff, uint32(0))

	payload := append([]byte("Exif\x00\x00"), tiff.Bytes()...)
	segmentLength := len(payload) + 2

	app1 := []byte{
		0xff,
		0xe1,
		byte(segmentLength >> 8),
		byte(segmentLength),
	}
	app1 = append(app1, payload...)

	out := make([]byte, 0, len(jpegData)+len(app1))
	out = append(out, jpegData[:2]...)
	out = append(out, app1...)
	out = append(out, jpegData[2:]...)
	return out
}

func jpegDimensions(t *testing.T, data []byte) (int, int) {
	t.Helper()

	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("failed to decode jpeg: %v", err)
	}
	if format != "jpeg" {
		t.Fatalf("got format %q, want jpeg", format)
	}
	return cfg.Width, cfg.Height
}

func testTransparentPNG(t *testing.T, width int, height int) []byte {
	t.Helper()

	third := width / 3
	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < third; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 0, G: 0, B: 0, A: 0})
		}
		for x := third; x < 2*third; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 255, G: 0, B: 0, A: 128})
		}
		for x := 2 * third; x < width; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 30, G: 60, B: 90, A: 255})
		}
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("failed to encode transparent png fixture: %v", err)
	}
	return buf.Bytes()
}

func testTransparentNRGBA64PNG(t *testing.T, width int, height int) []byte {
	t.Helper()

	third := width / 3
	img := image.NewNRGBA64(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < third; x++ {
			img.SetNRGBA64(x, y, color.NRGBA64{R: 0, G: 0, B: 0, A: 0})
		}
		for x := third; x < 2*third; x++ {
			img.SetNRGBA64(x, y, color.NRGBA64{R: 0xffff, G: 0, B: 0, A: 0x8000})
		}
		for x := 2 * third; x < width; x++ {
			img.SetNRGBA64(x, y, color.NRGBA64{R: 30 * 257, G: 60 * 257, B: 90 * 257, A: 0xffff})
		}
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("failed to encode 16-bit png fixture: %v", err)
	}
	return buf.Bytes()
}

func testTransparentPalettedImage() *image.Paletted {
	palette := color.Palette{
		color.NRGBA{R: 0, G: 0, B: 0, A: 0},
		color.NRGBA{R: 10, G: 120, B: 200, A: 255},
	}
	img := image.NewPaletted(image.Rect(0, 0, 32, 16), palette)
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			img.SetColorIndex(x, y, 0)
		}
		for x := 16; x < 32; x++ {
			img.SetColorIndex(x, y, 1)
		}
	}
	return img
}

func testTransparentPalettedPNG(t *testing.T) []byte {
	t.Helper()

	var buf bytes.Buffer
	if err := png.Encode(&buf, testTransparentPalettedImage()); err != nil {
		t.Fatalf("failed to encode paletted png fixture: %v", err)
	}
	return buf.Bytes()
}

func testTransparentGIF(t *testing.T) []byte {
	t.Helper()

	var buf bytes.Buffer
	if err := gif.Encode(&buf, testTransparentPalettedImage(), nil); err != nil {
		t.Fatalf("failed to encode gif fixture: %v", err)
	}
	return buf.Bytes()
}

func testTransparentWebP(t *testing.T) []byte {
	t.Helper()

	raw, err := base64.StdEncoding.DecodeString("UklGRkoAAABXRUJQVlA4WAoAAAAQAAAAAAAAAAAAQUxQSAwAAAARBxAR/Q9ERP8DAABWUDggGAAAABQBAJ0BKgEAAQAAAP4AAA3AAP7mtQAAAA==")
	if err != nil {
		t.Fatalf("decode webp fixture: %v", err)
	}
	return raw
}

func assertPixelNear(t *testing.T, img image.Image, x, y int, want color.RGBA, tolerance uint8) {
	t.Helper()

	r, g, b, a := img.At(x, y).RGBA()
	got := color.RGBA{R: uint8(r >> 8), G: uint8(g >> 8), B: uint8(b >> 8), A: uint8(a >> 8)}
	diff := func(u, v uint8) uint8 {
		if u > v {
			return u - v
		}
		return v - u
	}
	if diff(got.R, want.R) > tolerance || diff(got.G, want.G) > tolerance ||
		diff(got.B, want.B) > tolerance || diff(got.A, want.A) > tolerance {
		t.Fatalf("pixel(%d,%d) = %+v, want %+v (±%d)", x, y, got, want, tolerance)
	}
}

func writeBE(t *testing.T, buf *bytes.Buffer, value interface{}) {
	t.Helper()

	if err := binary.Write(buf, binary.BigEndian, value); err != nil {
		t.Fatalf("failed to write EXIF fixture: %v", err)
	}
}
