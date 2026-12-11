package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

func makeFtypBox(major string, compatible ...string) []byte {
	size := uint32(16 + 4*len(compatible))
	buf := make([]byte, size)
	binary.BigEndian.PutUint32(buf[0:4], size)
	copy(buf[4:8], "ftyp")
	copy(buf[8:12], major)
	binary.BigEndian.PutUint32(buf[12:16], 0)
	for i, c := range compatible {
		copy(buf[16+4*i:20+4*i], c)
	}
	return buf
}

type fakeHEICConverter struct {
	out []byte
	err error
}

func (f *fakeHEICConverter) ConvertToJPEG(_ context.Context, _ []byte) ([]byte, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.out, nil
}

func TestIsHEICAndDetectContentType(t *testing.T) {
	heicBox := makeFtypBox("heic", "mif1", "heic")
	if !IsHEIC(heicBox, "upload.bin", "application/octet-stream") {
		t.Fatalf("expected ftypheic bytes to be detected as HEIC")
	}

	heixBox := makeFtypBox("heix", "heic")
	if !IsHEIC(heixBox, "", "") {
		t.Fatalf("expected ftypheix bytes to be detected as HEIC")
	}

	mif1Box := makeFtypBox("mif1", "heic")
	if !IsHEIC(mif1Box, "", "") {
		t.Fatalf("expected ftypmif1+heic bytes to be detected as HEIC")
	}

	mifOnly := makeFtypBox("mif1", "iso8")
	if !IsHEIC(mifOnly, "", "") {
		t.Fatalf("expected ftypmif1 bytes to be detected as HEIC")
	}

	avifBox := makeFtypBox("avif", "mif1", "miaf")
	if IsHEIC(avifBox, "photo.avif", "image/avif") {
		t.Fatalf("AVIF must not be misclassified as HEIC")
	}

	if !IsHEIC(nil, "IMG_001.HEIC", "") {
		t.Fatalf("expected .HEIC extension to be detected as HEIC")
	}
	if !IsHEIC(nil, "photo.heif", "") {
		t.Fatalf("expected .heif extension to be detected as HEIC")
	}
	if !IsHEIC(nil, "upload.bin", "image/heic; charset=binary") {
		t.Fatalf("expected image/heic MIME to be detected as HEIC")
	}

	var pngBuf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	_ = png.Encode(&pngBuf, img)
	if IsHEIC(pngBuf.Bytes(), "test.png", "image/png") {
		t.Fatalf("PNG must not be detected as HEIC")
	}

	var jpgBuf bytes.Buffer
	_ = jpeg.Encode(&jpgBuf, img, nil)
	if IsHEIC(jpgBuf.Bytes(), "test.jpg", "image/jpeg") {
		t.Fatalf("JPEG must not be detected as HEIC")
	}

	if got := DetectContentType(heicBox, "IMG_123.HEIC", "application/octet-stream"); got != "image/heic" {
		t.Fatalf("expected image/heic, got %q", got)
	}
	if got := DetectContentType(mifOnly, "IMG_123.heif", ""); got != "image/heif" {
		t.Fatalf("expected image/heif, got %q", got)
	}
}

func TestNormalizeImageForWeb(t *testing.T) {
	ctx := context.Background()

	var jpgBuf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 4, 3))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	if err := jpeg.Encode(&jpgBuf, img, nil); err != nil {
		t.Fatal(err)
	}

	// Non-HEIC passes through without calling converter.
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	pass, err := NormalizeImageForWeb(ctx, &fakeHEICConverter{err: errors.New("should not run")}, pngBuf.Bytes(), "pic.png", "image/png")
	if err != nil {
		t.Fatalf("NormalizeImageForWeb PNG failed: %v", err)
	}
	if pass.Converted || pass.MimeType != "image/png" || pass.Ext != ".png" || !bytes.Equal(pass.Data, pngBuf.Bytes()) {
		t.Fatalf("unexpected non-HEIC normalization result: %+v", pass)
	}

	// HEIC converts via converter.
	heicBytes := makeFtypBox("heic", "mif1")
	convOut, err := NormalizeImageForWeb(ctx, &fakeHEICConverter{out: jpgBuf.Bytes()}, heicBytes, "IMG_1001.HEIC", "application/octet-stream")
	if err != nil {
		t.Fatalf("NormalizeImageForWeb HEIC failed: %v", err)
	}
	if !convOut.Converted || convOut.MimeType != "image/jpeg" || convOut.Ext != ".jpg" || !bytes.Equal(convOut.Data, jpgBuf.Bytes()) {
		t.Fatalf("unexpected HEIC normalization result: %+v", convOut)
	}

	// Converter errors propagate.
	if _, err := NormalizeImageForWeb(ctx, &fakeHEICConverter{err: errors.New("boom")}, heicBytes, "IMG_1001.HEIC", "image/heic"); err == nil {
		t.Fatalf("expected error from failing HEICConverter")
	}
}

func TestCLIHEICConverterRoundTripDarwin(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("darwin sips round-trip test only runs on macOS")
	}
	sipsPath, err := exec.LookPath("sips")
	if err != nil {
		t.Skip("sips not available")
	}

	tmpDir := t.TempDir()
	pngPath := filepath.Join(tmpDir, "src.png")
	heicPath := filepath.Join(tmpDir, "src.heic")

	var pngBuf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 16, 12))
	for y := range 12 {
		for x := range 16 {
			img.Set(x, y, color.RGBA{R: 20, G: 140, B: 220, A: 255})
		}
	}
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pngPath, pngBuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	if out, encErr := exec.Command(sipsPath, "-s", "format", "heic", pngPath, "--out", heicPath).CombinedOutput(); encErr != nil {
		t.Skipf("sips cannot encode HEIC in this environment: %v (%s)", encErr, string(out))
	}
	heicBytes, err := os.ReadFile(heicPath)
	if err != nil {
		t.Fatal(err)
	}
	if !IsHEIC(heicBytes, heicPath, "") {
		t.Fatalf("expected sips-encoded HEIC to pass IsHEIC")
	}

	conv := NewCLIHEICConverter()
	jpegBytes, err := conv.ConvertToJPEG(context.Background(), heicBytes)
	if err != nil {
		t.Fatalf("ConvertToJPEG failed: %v", err)
	}
	cfg, fmtName, err := image.DecodeConfig(bytes.NewReader(jpegBytes))
	if err != nil {
		t.Fatalf("DecodeConfig on converted JPEG failed: %v", err)
	}
	if fmtName != "jpeg" || cfg.Width != 16 || cfg.Height != 12 {
		t.Fatalf("unexpected decoded JPEG: format=%s width=%d height=%d", fmtName, cfg.Width, cfg.Height)
	}
}
