package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

const heicConvertTimeout = 30 * time.Second

// HEICConverter converts HEIC/HEIF image bytes into browser-compatible JPEG bytes.
type HEICConverter interface {
	ConvertToJPEG(ctx context.Context, heicBytes []byte) ([]byte, error)
}

// CLIHEICConverter converts HEIC/HEIF images using local OS/CLI tools without CGO.
type CLIHEICConverter struct {
	BinPath string
	Kind    string
}

// NewCLIHEICConverter constructs a CLIHEICConverter that auto-resolves the host converter tool.
func NewCLIHEICConverter() *CLIHEICConverter {
	kind, binPath := ResolveHEICConverter()
	return &CLIHEICConverter{
		BinPath: binPath,
		Kind:    kind,
	}
}

// DefaultHEICConverter returns the default CLI-backed HEICConverter.
func DefaultHEICConverter() HEICConverter {
	return NewCLIHEICConverter()
}

// ResolveHEICConverter locates an available HEIC-to-JPEG converter binary and its kind.
func ResolveHEICConverter() (kind, binPath string) {
	if override := strings.TrimSpace(os.Getenv("BIGBOI_HEIC_CONVERTER")); override != "" {
		if resolved, k := resolveOverrideConverter(override); resolved != "" {
			return k, resolved
		}
	}

	candidates := []string{"heif-convert", "magick", "ffmpeg"}
	if runtime.GOOS == "darwin" {
		candidates = []string{"sips", "heif-convert", "magick", "ffmpeg"}
	}
	for _, c := range candidates {
		if p := findConverterBinary(c); p != "" {
			return c, p
		}
	}
	return "", ""
}

func resolveOverrideConverter(override string) (binPath, kind string) {
	base := strings.ToLower(filepath.Base(override))
	k := inferConverterKind(base)
	if strings.ContainsRune(override, filepath.Separator) {
		if info, err := os.Stat(override); err == nil && !info.IsDir() {
			return override, k
		}
		return "", ""
	}
	if p := findConverterBinary(override); p != "" {
		return p, k
	}
	return "", ""
}

func inferConverterKind(name string) string {
	lower := strings.ToLower(strings.TrimSpace(name))
	switch {
	case strings.Contains(lower, "sips"):
		return "sips"
	case strings.Contains(lower, "heif-convert"):
		return "heif-convert"
	case strings.Contains(lower, "magick"):
		return "magick"
	case strings.Contains(lower, "ffmpeg"):
		return "ffmpeg"
	default:
		return lower
	}
}

func findConverterBinary(name string) string {
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	extraPaths := []string{
		"/opt/homebrew/bin/" + name,
		"/usr/local/bin/" + name,
	}
	if name == "sips" {
		extraPaths = append([]string{"/usr/bin/sips"}, extraPaths...)
	}
	for _, p := range extraPaths {
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p
		}
	}
	return ""
}

// ConvertToJPEG transcodes HEIC/HEIF bytes into JPEG bytes via the resolved CLI converter.
func (c *CLIHEICConverter) ConvertToJPEG(ctx context.Context, heicBytes []byte) ([]byte, error) {
	if len(heicBytes) == 0 {
		return nil, errors.New("heic input is empty")
	}

	kind := strings.TrimSpace(c.Kind)
	binPath := strings.TrimSpace(c.BinPath)
	if binPath == "" {
		resolvedKind, resolvedPath := ResolveHEICConverter()
		if kind == "" {
			kind = resolvedKind
		}
		binPath = resolvedPath
	}
	if kind == "" && binPath != "" {
		kind = inferConverterKind(filepath.Base(binPath))
	}
	if binPath == "" || kind == "" {
		return nil, errors.New("no HEIC converter available (install sips, heif-convert, magick, or ffmpeg)")
	}

	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, heicConvertTimeout)
		defer cancel()
	}

	tmpDir, err := os.MkdirTemp("", "bigboi-heic-*")
	if err != nil {
		return nil, fmt.Errorf("create temp dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	inPath := filepath.Join(tmpDir, "input.heic")
	outPath := filepath.Join(tmpDir, "output.jpg")
	if err := os.WriteFile(inPath, heicBytes, 0o600); err != nil {
		return nil, fmt.Errorf("write temp heic: %w", err)
	}

	var args []string
	switch kind {
	case "sips":
		args = []string{"-s", "format", "jpeg", "-s", "formatOptions", "90", inPath, "--out", outPath}
	case "heif-convert":
		args = []string{"--quiet", "-q", "90", inPath, outPath}
	case "magick":
		args = []string{inPath + "[0]", "-auto-orient", "-quality", "90", outPath}
	case "ffmpeg":
		args = []string{"-y", "-v", "error", "-i", inPath, "-frames:v", "1", "-q:v", "2", outPath}
	default:
		return nil, fmt.Errorf("unsupported HEIC converter kind %q", kind)
	}

	cmd := exec.CommandContext(ctx, binPath, args...)
	var outBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &outBuf
	if runErr := cmd.Run(); runErr != nil {
		detail := strings.TrimSpace(outBuf.String())
		if detail != "" {
			return nil, fmt.Errorf("%s failed: %w: %s", kind, runErr, detail)
		}
		return nil, fmt.Errorf("%s failed: %w", kind, runErr)
	}

	resolvedOut := outPath
	if _, statErr := os.Stat(resolvedOut); errors.Is(statErr, os.ErrNotExist) && kind == "heif-convert" {
		resolvedOut = findHeifConvertOutput(tmpDir)
	}

	jpegBytes, readErr := os.ReadFile(resolvedOut)
	if readErr != nil {
		return nil, fmt.Errorf("read converted jpeg: %w", readErr)
	}
	if !isJPEGBytes(jpegBytes) {
		return nil, fmt.Errorf("%s produced invalid JPEG output (%d bytes)", kind, len(jpegBytes))
	}
	return jpegBytes, nil
}

func findHeifConvertOutput(tmpDir string) string {
	first := filepath.Join(tmpDir, "output-1.jpg")
	if info, err := os.Stat(first); err == nil && !info.IsDir() {
		return first
	}
	matches, err := filepath.Glob(filepath.Join(tmpDir, "output*.jpg"))
	if err != nil || len(matches) == 0 {
		return filepath.Join(tmpDir, "output.jpg")
	}
	sort.Strings(matches)
	return matches[0]
}

func isJPEGBytes(data []byte) bool {
	return len(data) >= 3 && data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF
}

// IsHEIC detects HEIC/HEIF images from ISOBMFF ftyp brands, MIME type, or file extension.
func IsHEIC(data []byte, filename, contentType string) bool {
	if len(data) >= 12 && string(data[4:8]) == "ftyp" {
		boxSize := int(binary.BigEndian.Uint32(data[0:4]))
		limit := min(len(data), 128)
		if boxSize < 12 || boxSize > limit {
			boxSize = limit
		}

		hasMIF := false
		hasAVIF := false
		checkBrand := func(brand string) (explicitHEIC bool) {
			switch brand {
			case "heic", "heix", "hevc", "hevx", "heim", "heis", "hevm", "hevs":
				return true
			case "avif", "avis":
				hasAVIF = true
			case "mif1", "msf1":
				hasMIF = true
			}
			return false
		}

		if checkBrand(string(data[8:12])) {
			return true
		}
		for off := 16; off+4 <= boxSize; off += 4 {
			if checkBrand(string(data[off : off+4])) {
				return true
			}
		}
		if hasAVIF {
			return false
		}
		if hasMIF {
			return true
		}
	}

	baseMIME := strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0]))
	switch baseMIME {
	case "image/heic", "image/heif", "image/heic-sequence", "image/heif-sequence":
		return true
	}

	switch strings.ToLower(strings.TrimSpace(filepath.Ext(filename))) {
	case ".heic", ".heif", ".hif":
		return true
	}
	return false
}

// DetectContentType resolves MIME types with HEIC/HEIF and SVG awareness.
func DetectContentType(data []byte, filename, fallback string) string {
	if IsHEIC(data, filename, fallback) {
		ext := strings.ToLower(strings.TrimSpace(filepath.Ext(filename)))
		baseFallback := strings.ToLower(strings.TrimSpace(strings.Split(fallback, ";")[0]))
		if ext == ".heif" || baseFallback == "image/heif" || baseFallback == "image/heif-sequence" {
			return "image/heif"
		}
		return "image/heic"
	}
	if strings.TrimSpace(fallback) != "" && fallback != "application/octet-stream" {
		return fallback
	}
	if strings.EqualFold(filepath.Ext(filename), ".svg") {
		return "image/svg+xml"
	}
	return http.DetectContentType(data)
}

// NormalizedImage represents an image normalized for cross-browser web delivery.
type NormalizedImage struct {
	Data      []byte
	MimeType  string
	Ext       string
	Converted bool
}

// NormalizeImageForWeb converts HEIC/HEIF images to JPEG while passing other formats through unchanged.
func NormalizeImageForWeb(
	ctx context.Context,
	conv HEICConverter,
	data []byte,
	filename, contentType string,
) (NormalizedImage, error) {
	if !IsHEIC(data, filename, contentType) {
		ext := strings.ToLower(strings.TrimSpace(filepath.Ext(filename)))
		ct := DetectContentType(data, filename, contentType)
		return NormalizedImage{
			Data:      data,
			MimeType:  ct,
			Ext:       ext,
			Converted: false,
		}, nil
	}
	if conv == nil {
		conv = DefaultHEICConverter()
	}
	jpegBytes, err := conv.ConvertToJPEG(ctx, data)
	if err != nil {
		return NormalizedImage{}, err
	}
	return NormalizedImage{
		Data:      jpegBytes,
		MimeType:  "image/jpeg",
		Ext:       ".jpg",
		Converted: true,
	}, nil
}
