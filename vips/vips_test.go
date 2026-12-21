package vips

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestMain(m *testing.M) {
	if err := Init(&Config{ConcurrencyLevel: 1}); err != nil {
		fmt.Fprintf(os.Stderr, "failed to init libvips: %v\n", err)
		os.Exit(1)
	}
	code := m.Run()
	Shutdown()
	os.Exit(code)
}

func TestLoadFromBufferRejectsEmptyWithoutPanic(t *testing.T) {
	var img Image
	defer img.Close()

	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("LoadFromBuffer panicked on empty buffer: %v", r)
		}
	}()

	if err := img.LoadFromBuffer(nil); err == nil {
		t.Fatal("expected an error for an empty buffer")
	}
}

func TestThumbnailFromBufferRejectsEmptyWithoutPanic(t *testing.T) {
	var img Image
	defer img.Close()

	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("ThumbnailFromBuffer panicked on empty buffer: %v", r)
		}
	}()

	if err := img.ThumbnailFromBuffer(nil, 10, 10, InterestingCentre, SizeDown); err == nil {
		t.Fatal("expected an error for an empty buffer")
	}
}

func TestAutoRotateBeforeStripPreservesUprightDimensions(t *testing.T) {
	tests := []struct {
		name        string
		orientation uint16
		wantWidth   int
		wantHeight  int
	}{
		{name: "normal", orientation: 1, wantWidth: 3, wantHeight: 2},
		{name: "rotate_180", orientation: 3, wantWidth: 3, wantHeight: 2},
		{name: "rotate_90_cw", orientation: 6, wantWidth: 2, wantHeight: 3},
		{name: "rotate_90_ccw", orientation: 8, wantWidth: 2, wantHeight: 3},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data := jpegWithOrientation(t, tt.orientation)

			var img Image
			defer img.Close()

			if err := img.LoadFromBuffer(data); err != nil {
				t.Fatalf("LoadFromBuffer failed: %v", err)
			}
			if err := img.AutoRotate(); err != nil {
				t.Fatalf("AutoRotate failed: %v", err)
			}
			if err := img.Strip(); err != nil {
				t.Fatalf("Strip failed: %v", err)
			}

			out, err := img.ExportJpeg(90)
			if err != nil {
				t.Fatalf("ExportJpeg failed: %v", err)
			}

			gotWidth, gotHeight := jpegDimensions(t, out)
			if gotWidth != tt.wantWidth || gotHeight != tt.wantHeight {
				t.Fatalf("got %dx%d, want %dx%d", gotWidth, gotHeight, tt.wantWidth, tt.wantHeight)
			}
		})
	}
}

func TestStripWithoutAutoRotateDoesNotBakeOrientation(t *testing.T) {
	data := jpegWithOrientation(t, 6)

	var img Image
	defer img.Close()

	if err := img.LoadFromBuffer(data); err != nil {
		t.Fatalf("LoadFromBuffer failed: %v", err)
	}
	if err := img.Strip(); err != nil {
		t.Fatalf("Strip failed: %v", err)
	}

	out, err := img.ExportJpeg(90)
	if err != nil {
		t.Fatalf("ExportJpeg failed: %v", err)
	}

	gotWidth, gotHeight := jpegDimensions(t, out)
	if gotWidth != 3 || gotHeight != 2 {
		t.Fatalf("strip/export without autorotate produced %dx%d, want original pixel dimensions 3x2", gotWidth, gotHeight)
	}
}

func TestFlattenTransparentPNGThenExport(t *testing.T) {
	tests := []struct {
		name      string
		data      []byte
		wantWidth int
		wantH     int
		check     func(t *testing.T, decoded image.Image)
	}{
		{
			name:      "rgba_png",
			data:      transparentBlocksPNG(t),
			wantWidth: 48,
			wantH:     16,
			check: func(t *testing.T, decoded image.Image) {
				assertPixelNear(t, decoded, 8, 8, color.RGBA{R: 255, G: 255, B: 255, A: 255}, 3)
				assertPixelNear(t, decoded, 24, 8, color.RGBA{R: 255, G: 127, B: 127, A: 255}, 8)
				assertPixelNear(t, decoded, 40, 8, color.RGBA{R: 30, G: 60, B: 90, A: 255}, 6)
			},
		},
		{
			name:      "paletted_png",
			data:      transparentPalettedPNG(t),
			wantWidth: 32,
			wantH:     16,
			check: func(t *testing.T, decoded image.Image) {
				assertPixelNear(t, decoded, 8, 8, color.RGBA{R: 255, G: 255, B: 255, A: 255}, 3)
				assertPixelNear(t, decoded, 24, 8, color.RGBA{R: 10, G: 120, B: 200, A: 255}, 6)
			},
		},
		{
			name:      "rgba16_png",
			data:      transparentNRGBA64PNG(t),
			wantWidth: 48,
			wantH:     16,
			check: func(t *testing.T, decoded image.Image) {
				assertPixelNear(t, decoded, 8, 8, color.RGBA{R: 255, G: 255, B: 255, A: 255}, 3)
				assertPixelNear(t, decoded, 24, 8, color.RGBA{R: 255, G: 127, B: 127, A: 255}, 8)
				assertPixelNear(t, decoded, 40, 8, color.RGBA{R: 30, G: 60, B: 90, A: 255}, 6)
			},
		},
		{
			name:      "grayscale_alpha_png",
			data:      transparentGrayAlphaPNG(t),
			wantWidth: 32,
			wantH:     16,
			check: func(t *testing.T, decoded image.Image) {
				assertPixelNear(t, decoded, 8, 8, color.RGBA{R: 255, G: 255, B: 255, A: 255}, 3)
				assertPixelNear(t, decoded, 24, 8, color.RGBA{R: 40, G: 40, B: 40, A: 255}, 6)
			},
		},
		{
			name:      "grayscale16_alpha_png",
			data:      transparentGray16AlphaPNG(t),
			wantWidth: 32,
			wantH:     16,
			check: func(t *testing.T, decoded image.Image) {
				assertPixelNear(t, decoded, 8, 8, color.RGBA{R: 255, G: 255, B: 255, A: 255}, 3)
				assertPixelNear(t, decoded, 24, 8, color.RGBA{R: 40, G: 40, B: 40, A: 255}, 6)
			},
		},
		{
			name:      "transparent_gif",
			data:      transparentGIF(t),
			wantWidth: 32,
			wantH:     16,
			check: func(t *testing.T, decoded image.Image) {
				assertPixelNear(t, decoded, 8, 8, color.RGBA{R: 255, G: 255, B: 255, A: 255}, 3)
				assertPixelNear(t, decoded, 24, 8, color.RGBA{R: 10, G: 120, B: 200, A: 255}, 6)
			},
		},
		{
			name:      "transparent_webp",
			data:      transparentWebP(t),
			wantWidth: 1,
			wantH:     1,
			check: func(t *testing.T, decoded image.Image) {
				assertPixelNear(t, decoded, 0, 0, color.RGBA{R: 255, G: 255, B: 255, A: 255}, 3)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var img Image
			defer img.Close()

			if err := img.LoadFromBuffer(tt.data); err != nil {
				t.Fatalf("LoadFromBuffer failed: %v", err)
			}
			if err := img.Flatten(Color{R: 255, G: 255, B: 255}); err != nil {
				t.Fatalf("Flatten failed: %v", err)
			}

			out, err := img.ExportJpeg(95)
			if err != nil {
				t.Fatalf("ExportJpeg failed: %v", err)
			}

			decoded, format, err := image.Decode(bytes.NewReader(out))
			if err != nil {
				t.Fatalf("decode exported jpeg: %v", err)
			}
			if format != "jpeg" {
				t.Fatalf("got exported format %q, want jpeg", format)
			}
			if bounds := decoded.Bounds(); bounds.Dx() != tt.wantWidth || bounds.Dy() != tt.wantH {
				t.Fatalf("got %dx%d, want %dx%d", bounds.Dx(), bounds.Dy(), tt.wantWidth, tt.wantH)
			}
			tt.check(t, decoded)
		})
	}
}

func TestFlattenAndEmbedAfterCompositeOnGrayscaleAndCMYK(t *testing.T) {
	t.Run("grayscale_with_watermark", func(t *testing.T) {
		var base, wm Image
		defer base.Close()
		defer wm.Close()

		if err := base.LoadFromBuffer(grayscaleJPEG(t, 32, 16)); err != nil {
			t.Fatalf("LoadFromBuffer base failed: %v", err)
		}
		if err := wm.LoadFromBuffer(transparentPalettedPNG(t)); err != nil {
			t.Fatalf("LoadFromBuffer watermark failed: %v", err)
		}
		if err := base.Composite(&wm); err != nil {
			t.Fatalf("Composite failed: %v", err)
		}
		if err := base.Flatten(Color{R: 255, G: 255, B: 255}); err != nil {
			t.Fatalf("Flatten failed: %v", err)
		}
		out, err := base.ExportJpeg(95)
		if err != nil {
			t.Fatalf("ExportJpeg failed: %v", err)
		}
		if w, h := jpegDimensions(t, out); w != 32 || h != 16 {
			t.Fatalf("got %dx%d, want 32x16", w, h)
		}
	})

	t.Run("cmyk_with_watermark_and_embed", func(t *testing.T) {
		var base, wm Image
		defer base.Close()
		defer wm.Close()

		if err := base.LoadFromBuffer(cmykJPEG(t)); err != nil {
			t.Fatalf("LoadFromBuffer cmyk failed: %v", err)
		}
		if err := wm.LoadFromBuffer(transparentPalettedPNG(t)); err != nil {
			t.Fatalf("LoadFromBuffer watermark failed: %v", err)
		}
		if err := base.Composite(&wm); err != nil {
			t.Fatalf("Composite on CMYK failed: %v", err)
		}
		if err := base.Flatten(Color{R: 255, G: 255, B: 255}); err != nil {
			t.Fatalf("Flatten on CMYK+A failed: %v", err)
		}
		if err := base.EmbedBackground(8, 8, 48, 32, Color{R: 255, G: 255, B: 255}); err != nil {
			t.Fatalf("EmbedBackground on CMYK failed: %v", err)
		}
		out, err := base.ExportJpeg(95)
		if err != nil {
			t.Fatalf("ExportJpeg on CMYK failed: %v", err)
		}
		decoded, _, err := image.Decode(bytes.NewReader(out))
		if err != nil {
			t.Fatalf("decode CMYK jpeg: %v", err)
		}
		if bounds := decoded.Bounds(); bounds.Dx() != 48 || bounds.Dy() != 32 {
			t.Fatalf("got %dx%d, want 48x32", bounds.Dx(), bounds.Dy())
		}
		// Embedded padding on CMYK must be white, not dark ink.
		assertPixelNear(t, decoded, 2, 2, color.RGBA{R: 255, G: 255, B: 255, A: 255}, 5)
	})

	t.Run("rgba16_embed_background_is_white", func(t *testing.T) {
		var img Image
		defer img.Close()

		if err := img.LoadFromBuffer(transparentNRGBA64PNG(t)); err != nil {
			t.Fatalf("LoadFromBuffer failed: %v", err)
		}
		if err := img.Flatten(Color{R: 255, G: 255, B: 255}); err != nil {
			t.Fatalf("Flatten failed: %v", err)
		}
		if err := img.EmbedBackground(8, 8, 64, 32, Color{R: 255, G: 255, B: 255}); err != nil {
			t.Fatalf("EmbedBackground failed: %v", err)
		}
		out, err := img.ExportJpeg(95)
		if err != nil {
			t.Fatalf("ExportJpeg failed: %v", err)
		}
		decoded, _, err := image.Decode(bytes.NewReader(out))
		if err != nil {
			t.Fatalf("decode jpeg: %v", err)
		}
		assertPixelNear(t, decoded, 2, 2, color.RGBA{R: 255, G: 255, B: 255, A: 255}, 3)
	})
}

func TestLoadFromBufferRejectsInvalidImage(t *testing.T) {
	var img Image
	defer img.Close()

	if err := img.LoadFromBuffer([]byte("not an image")); err == nil {
		t.Fatal("expected invalid image data to return an error")
	}
}

func TestThumbnailFromBufferMaintainsAspectRatio(t *testing.T) {
	var img Image
	defer img.Close()

	if err := img.LoadFromBuffer(rgbJPEG(t, 100, 50)); err != nil {
		t.Fatalf("LoadFromBuffer failed: %v", err)
	}
	if err := img.ThumbnailFromBuffer(rgbJPEG(t, 100, 50), 20, 0, InterestingNone, SizeDown); err != nil {
		t.Fatalf("ThumbnailFromBuffer failed: %v", err)
	}

	out, err := img.ExportJpeg(90)
	if err != nil {
		t.Fatalf("ExportJpeg failed: %v", err)
	}

	gotWidth, gotHeight := jpegDimensions(t, out)
	if gotWidth != 20 || gotHeight != 10 {
		t.Fatalf("got %dx%d, want 20x10", gotWidth, gotHeight)
	}
}

func TestThumbnailCropDimensions(t *testing.T) {
	var img Image
	defer img.Close()

	if err := img.LoadFromBuffer(rgbJPEG(t, 100, 50)); err != nil {
		t.Fatalf("LoadFromBuffer failed: %v", err)
	}
	if err := img.Thumbnail(20, 20, InterestingCentre, SizeDown); err != nil {
		t.Fatalf("Thumbnail failed: %v", err)
	}

	out, err := img.ExportJpeg(90)
	if err != nil {
		t.Fatalf("ExportJpeg failed: %v", err)
	}

	gotWidth, gotHeight := jpegDimensions(t, out)
	if gotWidth != 20 || gotHeight != 20 {
		t.Fatalf("got %dx%d, want 20x20", gotWidth, gotHeight)
	}
}

func TestResizeAlphaImageReportsInvalidRatio(t *testing.T) {
	var img Image
	defer img.Close()

	if err := img.LoadFromBuffer(transparentPNG(t)); err != nil {
		t.Fatalf("LoadFromBuffer failed: %v", err)
	}
	if err := img.Resize(0); err == nil {
		t.Fatal("expected Resize(0) to return an error")
	}
}

func TestExportRejectsInvalidQuality(t *testing.T) {
	tests := []struct {
		name   string
		export func(*Image) ([]byte, error)
	}{
		{
			name: "jpeg",
			export: func(img *Image) ([]byte, error) {
				return img.ExportJpeg(-1)
			},
		},
		{
			name: "webp",
			export: func(img *Image) ([]byte, error) {
				return img.ExportWebp(-1)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var img Image
			defer img.Close()

			if err := img.LoadFromBuffer(rgbJPEG(t, 10, 10)); err != nil {
				t.Fatalf("LoadFromBuffer failed: %v", err)
			}
			if _, err := tt.export(&img); err == nil {
				t.Fatal("expected invalid quality to return an error")
			}
		})
	}
}

func TestHEICOrientationFixtures(t *testing.T) {
	paths, err := filepath.Glob(filepath.Join("testdata", "orientation_*_want_*x*.heic"))
	if err != nil {
		t.Fatalf("failed to scan HEIC fixtures: %v", err)
	}
	if len(paths) == 0 {
		t.Skip("add HEIC fixtures named testdata/orientation_<orientation>_want_<width>x<height>.heic")
	}

	for _, path := range paths {
		t.Run(filepath.Base(path), func(t *testing.T) {
			var orientation, wantWidth, wantHeight int
			if _, err := fmt.Sscanf(filepath.Base(path), "orientation_%d_want_%dx%d.heic", &orientation, &wantWidth, &wantHeight); err != nil {
				t.Fatalf("fixture name must be orientation_<orientation>_want_<width>x<height>.heic: %v", err)
			}

			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("failed to read fixture: %v", err)
			}

			var img Image
			defer img.Close()

			if err := img.LoadFromBuffer(data); err != nil {
				t.Fatalf("LoadFromBuffer failed for orientation %d: %v", orientation, err)
			}
			if err := img.AutoRotate(); err != nil {
				t.Fatalf("AutoRotate failed for orientation %d: %v", orientation, err)
			}
			if err := img.Strip(); err != nil {
				t.Fatalf("Strip failed for orientation %d: %v", orientation, err)
			}

			out, err := img.ExportJpeg(90)
			if err != nil {
				t.Fatalf("ExportJpeg failed for orientation %d: %v", orientation, err)
			}

			gotWidth, gotHeight := jpegDimensions(t, out)
			if gotWidth != wantWidth || gotHeight != wantHeight {
				t.Fatalf("got %dx%d, want %dx%d", gotWidth, gotHeight, wantWidth, wantHeight)
			}
		})
	}
}

func jpegWithOrientation(t *testing.T, orientation uint16) []byte {
	t.Helper()

	img := image.NewRGBA(image.Rect(0, 0, 3, 2))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	img.Set(1, 0, color.RGBA{G: 255, A: 255})
	img.Set(2, 0, color.RGBA{B: 255, A: 255})
	img.Set(0, 1, color.RGBA{R: 255, G: 255, A: 255})
	img.Set(1, 1, color.RGBA{R: 255, B: 255, A: 255})
	img.Set(2, 1, color.RGBA{G: 255, B: 255, A: 255})

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatalf("failed to encode jpeg fixture: %v", err)
	}

	return addExifOrientation(t, buf.Bytes(), orientation)
}

func rgbJPEG(t *testing.T, width int, height int) []byte {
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
	if segmentLength > 0xffff {
		t.Fatalf("EXIF payload is too large: %d", segmentLength)
	}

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

func transparentPNG(t *testing.T) []byte {
	t.Helper()

	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.NRGBA{R: 255, A: 255})
	img.Set(1, 0, color.NRGBA{G: 255, A: 128})
	img.Set(0, 1, color.NRGBA{B: 255, A: 64})
	img.Set(1, 1, color.NRGBA{R: 255, G: 255, B: 255, A: 0})

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("failed to encode png fixture: %v", err)
	}
	return buf.Bytes()
}

func jpegDimensions(t *testing.T, data []byte) (int, int) {
	t.Helper()

	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("failed to decode exported jpeg: %v", err)
	}
	if format != "jpeg" {
		t.Fatalf("got exported format %q, want jpeg", format)
	}
	return cfg.Width, cfg.Height
}

func transparentBlocksPNG(t *testing.T) []byte {
	t.Helper()

	img := image.NewNRGBA(image.Rect(0, 0, 48, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 0, G: 0, B: 0, A: 0})
		}
		for x := 16; x < 32; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 255, G: 0, B: 0, A: 128})
		}
		for x := 32; x < 48; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 30, G: 60, B: 90, A: 255})
		}
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("failed to encode png fixture: %v", err)
	}
	return buf.Bytes()
}

func transparentPalettedPNG(t *testing.T) []byte {
	t.Helper()

	img := transparentPalettedImage()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("failed to encode paletted png fixture: %v", err)
	}
	return buf.Bytes()
}

func transparentGIF(t *testing.T) []byte {
	t.Helper()

	img := transparentPalettedImage()
	var buf bytes.Buffer
	if err := gif.Encode(&buf, img, nil); err != nil {
		t.Fatalf("failed to encode gif fixture: %v", err)
	}
	return buf.Bytes()
}

func transparentPalettedImage() *image.Paletted {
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

func transparentNRGBA64PNG(t *testing.T) []byte {
	t.Helper()

	img := image.NewNRGBA64(image.Rect(0, 0, 48, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			img.SetNRGBA64(x, y, color.NRGBA64{R: 0, G: 0, B: 0, A: 0})
		}
		for x := 16; x < 32; x++ {
			img.SetNRGBA64(x, y, color.NRGBA64{R: 0xffff, G: 0, B: 0, A: 0x8000})
		}
		for x := 32; x < 48; x++ {
			img.SetNRGBA64(x, y, color.NRGBA64{R: 30 * 257, G: 60 * 257, B: 90 * 257, A: 0xffff})
		}
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("failed to encode 16-bit png fixture: %v", err)
	}
	return buf.Bytes()
}

func transparentGrayAlphaPNG(t *testing.T) []byte {
	t.Helper()

	const width, height = 32, 16
	var raw bytes.Buffer
	for y := 0; y < height; y++ {
		raw.WriteByte(0) // filter type None
		for x := 0; x < width; x++ {
			if x < 16 {
				raw.Write([]byte{0, 0})
			} else {
				raw.Write([]byte{40, 255})
			}
		}
	}

	var compressed bytes.Buffer
	zw := zlib.NewWriter(&compressed)
	if _, err := zw.Write(raw.Bytes()); err != nil {
		t.Fatalf("compress gray+alpha scanlines: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zlib writer: %v", err)
	}

	var out bytes.Buffer
	out.Write([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})

	var ihdr [13]byte
	binary.BigEndian.PutUint32(ihdr[0:4], width)
	binary.BigEndian.PutUint32(ihdr[4:8], height)
	ihdr[8] = 8 // bit depth
	ihdr[9] = 4 // color type: grayscale + alpha
	writePNGChunk(t, &out, "IHDR", ihdr[:])
	writePNGChunk(t, &out, "IDAT", compressed.Bytes())
	writePNGChunk(t, &out, "IEND", nil)
	return out.Bytes()
}

func transparentGray16AlphaPNG(t *testing.T) []byte {
	t.Helper()

	const width, height = 32, 16
	var raw bytes.Buffer
	for y := 0; y < height; y++ {
		raw.WriteByte(0) // filter type None
		for x := 0; x < width; x++ {
			if x < 16 {
				raw.Write([]byte{0, 0, 0, 0})
			} else {
				v := uint16(40 * 257)
				raw.Write([]byte{byte(v >> 8), byte(v), 0xff, 0xff})
			}
		}
	}

	var compressed bytes.Buffer
	zw := zlib.NewWriter(&compressed)
	if _, err := zw.Write(raw.Bytes()); err != nil {
		t.Fatalf("compress gray16+alpha scanlines: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zlib writer: %v", err)
	}

	var out bytes.Buffer
	out.Write([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})

	var ihdr [13]byte
	binary.BigEndian.PutUint32(ihdr[0:4], width)
	binary.BigEndian.PutUint32(ihdr[4:8], height)
	ihdr[8] = 16 // bit depth
	ihdr[9] = 4  // color type: grayscale + alpha
	writePNGChunk(t, &out, "IHDR", ihdr[:])
	writePNGChunk(t, &out, "IDAT", compressed.Bytes())
	writePNGChunk(t, &out, "IEND", nil)
	return out.Bytes()
}

func grayscaleJPEG(t *testing.T, width int, height int) []byte {
	t.Helper()

	img := image.NewGray(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			img.SetGray(x, y, color.Gray{Y: 120})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatalf("encode grayscale jpeg: %v", err)
	}
	return buf.Bytes()
}

func cmykJPEG(t *testing.T) []byte {
	t.Helper()

	// 32x16 4-band CMYK JPEG (C=200, M=100, Y=50, K=0).
	raw, err := base64.StdEncoding.DecodeString("/9j/7gAOQWRvYmUAZAAAAAAA/9sAQwACAQEBAQECAQEBAgICAgIEAwICAgIFBAQDBAYFBgYGBQYGBgcJCAYHCQcGBggLCAkKCgoKCgYICwwLCgwJCgoK/8AAFAgAEAAgBEMRAE0RAFkRAEsRAP/EAB8AAAEFAQEBAQEBAAAAAAAAAAABAgMEBQYHCAkKC//EALUQAAIBAwMCBAMFBQQEAAABfQECAwAEEQUSITFBBhNRYQcicRQygZGhCCNCscEVUtHwJDNicoIJChYXGBkaJSYnKCkqNDU2Nzg5OkNERUZHSElKU1RVVldYWVpjZGVmZ2hpanN0dXZ3eHl6g4SFhoeIiYqSk5SVlpeYmZqio6Slpqeoqaqys7S1tre4ubrCw8TFxsfIycrS09TV1tfY2drh4uPk5ebn6Onq8fLz9PX29/j5+v/aAA4EQwBNAFkASwAAPwD8269sr9NK/fyiiiiiiiiiiiiiiiiiiiiiiiiiiiiv/9k=")
	if err != nil {
		t.Fatalf("decode cmyk jpeg fixture: %v", err)
	}
	return raw
}

func writePNGChunk(t *testing.T, buf *bytes.Buffer, chunkType string, data []byte) {
	t.Helper()

	writeBE(t, buf, uint32(len(data)))
	buf.WriteString(chunkType)
	buf.Write(data)
	crc := crc32.NewIEEE()
	crc.Write([]byte(chunkType))
	crc.Write(data)
	writeBE(t, buf, crc.Sum32())
}

func transparentWebP(t *testing.T) []byte {
	t.Helper()

	// 1x1 VP8X+ALPH WebP with a single fully transparent pixel.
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
