package integrations

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	maxIncomingAttachmentBytes     = 25 << 20 // 25 MiB decoded limit
	maxAttachmentHTTPResponseBytes = 36 << 20 // 36 MiB HTTP JSON envelope limit (~25 MiB base64url + metadata)
	defaultAttachmentMaxChars      = 100_000
	defaultAttachmentSandboxDir    = "/work/in"
	maxInlineMCPResourceBytes      = 2 << 20 // keep MCP resource blob safely below Fleet's 4 MiB HTTP cap
	pdfExtractTimeout              = 30 * time.Second
	maxPDFExtractStdoutBytes       = 4 << 20
)

// GetAttachmentOptions controls optional output and truncation settings for GetAttachment.
type GetAttachmentOptions struct {
	SavePath string
	MaxChars int
}

// GSuiteAttachmentResult represents a decoded Gmail attachment and any extracted text or saved path.
type GSuiteAttachmentResult struct {
	MessageID       string `json:"messageId"`
	AttachmentID    string `json:"attachmentId"`
	Filename        string `json:"filename"`
	MimeType        string `json:"mimeType"`
	Size            int    `json:"size"`
	Path            string `json:"path,omitempty"`
	Text            string `json:"text,omitempty"`
	Truncated       bool   `json:"truncated,omitempty"`
	TotalChars      int    `json:"totalChars,omitempty"`
	ExtractionNote  string `json:"extractionNote,omitempty"`
	Data            []byte `json:"-"`
	IncludeResource bool   `json:"-"`
}

type gmailAttachmentAPIResponse struct {
	AttachmentID string `json:"attachmentId"`
	Size         int    `json:"size"`
	Data         string `json:"data"`
}

type gmailMessagePart struct {
	PartID   string             `json:"partId"`
	MimeType string             `json:"mimeType"`
	Filename string             `json:"filename"`
	Headers  []gmailHeader      `json:"headers"`
	Body     gmailPartBody      `json:"body"`
	Parts    []gmailMessagePart `json:"parts"`
}

type gmailHeader struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type gmailPartBody struct {
	AttachmentID string `json:"attachmentId"`
	Size         int    `json:"size"`
	Data         string `json:"data"`
}

type gmailAttachmentMeta struct {
	filename string
	mimeType string
	size     int
	found    bool
}

// GetAttachment fetches, validates, and base64url-decodes a Gmail message attachment.
func (c *GSuiteClient) GetAttachment(
	ctx context.Context,
	accountID, messageID, attachmentID string,
	opts GetAttachmentOptions,
) (GSuiteAttachmentResult, error) {
	if c == nil || c.Store == nil {
		return GSuiteAttachmentResult{}, errors.New("gsuite client is not initialized")
	}
	msgID := strings.TrimSpace(messageID)
	attID := strings.TrimSpace(attachmentID)
	if msgID == "" {
		return GSuiteAttachmentResult{}, errors.New("message_id is required")
	}
	if attID == "" {
		return GSuiteAttachmentResult{}, errors.New("attachment_id is required")
	}

	acct, err := c.Store.Resolve(ProviderGSuite, accountID)
	if err != nil {
		return GSuiteAttachmentResult{}, err
	}
	defs := c.Store.Defaults()
	scrubErr := func(e error) error {
		if e == nil {
			return nil
		}
		s := e.Error()
		s = scrubSecret(s, acct.AccessToken)
		s = scrubSecret(s, acct.RefreshToken)
		s = scrubSecret(s, defs.GoogleClientSecret)
		return errors.New(s)
	}

	gmailBase := strings.TrimRight(cmp.Or(strings.TrimSpace(c.GmailBaseURL), defaultGmailBaseURL), "/")

	meta, err := c.fetchGmailAttachmentMeta(ctx, acct, gmailBase, msgID, attID)
	if err != nil {
		return GSuiteAttachmentResult{}, scrubErr(err)
	}
	if meta.found && meta.size > maxIncomingAttachmentBytes {
		return GSuiteAttachmentResult{}, fmt.Errorf("attachment %q exceeds 25 MB limit (%d bytes)", attID, meta.size)
	}

	attURL := fmt.Sprintf("%s/users/me/messages/%s/attachments/%s", gmailBase, url.PathEscape(msgID), url.PathEscape(attID))
	raw, err := c.doGoogleJSONWithLimit(ctx, acct, http.MethodGet, attURL, nil, 60*time.Second, maxAttachmentHTTPResponseBytes)
	if err != nil {
		if apiErr, ok := errors.AsType[*googleAPIError](err); ok && apiErr.StatusCode == http.StatusNotFound {
			return GSuiteAttachmentResult{}, fmt.Errorf("attachment %q not found on message %q", attID, msgID)
		}
		return GSuiteAttachmentResult{}, scrubErr(err)
	}

	var attResp gmailAttachmentAPIResponse
	if err := json.Unmarshal(raw, &attResp); err != nil {
		return GSuiteAttachmentResult{}, fmt.Errorf("decode gmail attachment response: %w", err)
	}
	if attResp.Size > maxIncomingAttachmentBytes {
		return GSuiteAttachmentResult{}, fmt.Errorf("attachment %q exceeds 25 MB limit (%d bytes)", attID, attResp.Size)
	}
	data, err := decodeGmailAttachmentBase64URL(attResp.Data, maxIncomingAttachmentBytes)
	if err != nil {
		return GSuiteAttachmentResult{}, err
	}

	mimeType := resolveIncomingAttachmentMIMEType(meta.mimeType, meta.filename, data)
	filename := resolveIncomingAttachmentFilename(meta.filename, attID, mimeType)

	maxChars := opts.MaxChars
	if maxChars <= 0 {
		maxChars = defaultAttachmentMaxChars
	}

	res := GSuiteAttachmentResult{
		MessageID:    msgID,
		AttachmentID: attID,
		Filename:     filename,
		MimeType:     mimeType,
		Size:         len(data),
		Data:         data,
	}

	savePath := strings.TrimSpace(opts.SavePath)
	if savePath != "" {
		written, err := writeAttachmentToPath(savePath, filename, data)
		if err != nil {
			return GSuiteAttachmentResult{}, err
		}
		res.Path = written
	}

	switch {
	case isTextLikeAttachmentMIME(mimeType):
		text, truncated, totalChars := decodeAndTruncateAttachmentText(data, maxChars)
		res.Text = text
		res.Truncated = truncated
		res.TotalChars = totalChars
		return res, nil

	case mimeType == "application/pdf":
		return c.populatePDFAttachmentResult(ctx, res, savePath, maxChars)

	default:
		if savePath == "" && len(data) <= maxInlineMCPResourceBytes {
			sandboxDir := cmp.Or(strings.TrimSpace(c.AttachmentSandboxDir), defaultAttachmentSandboxDir)
			if written, err := writeAttachmentToDir(sandboxDir, filename, data); err == nil {
				res.Path = filepath.ToSlash(written)
			} else {
				res.Path = filepath.ToSlash(filepath.Join(defaultAttachmentSandboxDir, filename))
			}
			res.IncludeResource = true
		}
		res.ExtractionNote = fmt.Sprintf("Binary attachment (%s, %d bytes); inline text decoding is only supported for text-like files and PDFs.", mimeType, len(data))
		return res, nil
	}
}

func (c *GSuiteClient) fetchGmailAttachmentMeta(ctx context.Context, acct Account, gmailBase, msgID, attID string) (gmailAttachmentMeta, error) {
	msgURL := fmt.Sprintf("%s/users/me/messages/%s?format=full", gmailBase, url.PathEscape(msgID))
	raw, err := c.doGoogleJSONWithLimit(ctx, acct, http.MethodGet, msgURL, nil, 15*time.Second, 16<<20)
	if err != nil {
		if apiErr, ok := errors.AsType[*googleAPIError](err); ok && apiErr.StatusCode == http.StatusNotFound {
			return gmailAttachmentMeta{}, fmt.Errorf("gmail message %q not found", msgID)
		}
		return gmailAttachmentMeta{}, err
	}
	var msg struct {
		Payload gmailMessagePart `json:"payload"`
	}
	if err := json.Unmarshal(raw, &msg); err != nil {
		return gmailAttachmentMeta{}, fmt.Errorf("decode gmail message %q: %w", msgID, err)
	}
	if meta, ok := findAttachmentPartMeta(msg.Payload, attID); ok {
		return meta, nil
	}
	return gmailAttachmentMeta{}, nil
}

func findAttachmentPartMeta(part gmailMessagePart, attID string) (gmailAttachmentMeta, bool) {
	if strings.TrimSpace(part.Body.AttachmentID) == attID {
		filename := strings.TrimSpace(part.Filename)
		if filename == "" {
			filename = headerDispositionFilename(part.Headers)
		}
		mimeType := strings.TrimSpace(part.MimeType)
		if mimeType == "" {
			mimeType = headerValue(part.Headers, "content-type")
		}
		return gmailAttachmentMeta{
			filename: filename,
			mimeType: mimeType,
			size:     part.Body.Size,
			found:    true,
		}, true
	}
	for _, child := range part.Parts {
		if meta, ok := findAttachmentPartMeta(child, attID); ok {
			return meta, true
		}
	}
	return gmailAttachmentMeta{}, false
}

func headerValue(headers []gmailHeader, target string) string {
	for _, h := range headers {
		if strings.EqualFold(strings.TrimSpace(h.Name), target) {
			return strings.TrimSpace(h.Value)
		}
	}
	return ""
}

func headerDispositionFilename(headers []gmailHeader) string {
	disp := headerValue(headers, "content-disposition")
	if disp == "" {
		return ""
	}
	_, params, err := mime.ParseMediaType(disp)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(params["filename"])
}

func decodeGmailAttachmentBase64URL(raw string, maxBytes int64) ([]byte, error) {
	s := strings.Map(func(r rune) rune {
		switch r {
		case ' ', '\t', '\r', '\n':
			return -1
		default:
			return r
		}
	}, raw)
	if s == "" {
		return nil, errors.New("attachment payload is empty")
	}

	unpadded := strings.TrimRight(s, "=")
	if int64(base64.RawURLEncoding.DecodedLen(len(unpadded))) > maxBytes+2 {
		return nil, fmt.Errorf("attachment exceeds %d MB limit", maxBytes>>20)
	}

	var (
		data []byte
		err  error
	)
	if strings.Contains(s, "=") {
		data, err = base64.URLEncoding.DecodeString(s)
	} else {
		data, err = base64.RawURLEncoding.DecodeString(s)
	}
	if err != nil {
		return nil, fmt.Errorf("invalid base64url attachment payload: %w", err)
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("attachment exceeds %d MB limit", maxBytes>>20)
	}
	return data, nil
}

func resolveIncomingAttachmentMIMEType(partMIME, filename string, data []byte) string {
	if trimmed := strings.TrimSpace(partMIME); trimmed != "" {
		if mt, _, err := mime.ParseMediaType(trimmed); err == nil && mt != "" {
			mt = strings.ToLower(mt)
			if mt != "application/octet-stream" {
				return mt
			}
		}
	}
	if cleanName := strings.TrimSpace(filename); cleanName != "" {
		ext := strings.ToLower(filepath.Ext(cleanName))
		switch ext {
		case ".log":
			return "text/plain"
		case ".tsv":
			return "text/tab-separated-values"
		case ".xml":
			return "application/xml"
		case ".yaml", ".yml":
			return "text/yaml"
		}
		if mt, err := resolveAttachmentMimeType("", cleanName, nil); err == nil && mt != "" && mt != "application/octet-stream" {
			return strings.ToLower(mt)
		}
	}
	if len(data) > 0 {
		if detected := http.DetectContentType(data); detected != "" {
			if mt, _, err := mime.ParseMediaType(detected); err == nil && mt != "" {
				return strings.ToLower(mt)
			}
		}
	}
	return "application/octet-stream"
}

func resolveIncomingAttachmentFilename(rawFilename, attID, mimeType string) string {
	if strings.TrimSpace(rawFilename) != "" {
		return sanitizeAttachmentFilename(rawFilename)
	}
	safeID := sanitizeAttachmentIDForFilename(attID)
	ext := attachmentExtForMIME(mimeType)
	return "gmail-attachment-" + safeID + ext
}

func sanitizeAttachmentIDForFilename(attID string) string {
	clean := strings.Map(func(r rune) rune {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_':
			return r
		default:
			return '_'
		}
	}, strings.TrimSpace(attID))
	clean = strings.Trim(clean, "_")
	if len(clean) > 96 {
		clean = clean[:96]
	}
	if clean == "" {
		return "unknown"
	}
	return clean
}

func attachmentExtForMIME(mimeType string) string {
	switch strings.ToLower(strings.TrimSpace(mimeType)) {
	case "application/pdf":
		return ".pdf"
	case "text/plain":
		return ".txt"
	case "text/html":
		return ".html"
	case "text/csv":
		return ".csv"
	case "application/json":
		return ".json"
	case "image/png":
		return ".png"
	case "image/jpeg":
		return ".jpg"
	}
	if exts, err := mime.ExtensionsByType(mimeType); err == nil && len(exts) > 0 {
		return exts[0]
	}
	return ".bin"
}

func isTextLikeAttachmentMIME(mimeType string) bool {
	mt := strings.ToLower(strings.TrimSpace(mimeType))
	if strings.HasPrefix(mt, "text/") {
		return true
	}
	switch mt {
	case "application/json",
		"application/ld+json",
		"application/xml",
		"application/csv",
		"application/x-ndjson",
		"application/javascript",
		"application/ecmascript":
		return true
	}
	return strings.HasSuffix(mt, "+json") || strings.HasSuffix(mt, "+xml")
}

func decodeAndTruncateAttachmentText(data []byte, maxChars int) (text string, truncated bool, totalChars int) {
	s := strings.TrimPrefix(string(data), "\xef\xbb\xbf")
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "\uFFFD")
	}
	totalChars = utf8.RuneCountInString(s)
	if maxChars <= 0 || totalChars <= maxChars {
		return s, false, totalChars
	}
	var b strings.Builder
	b.Grow(min(len(s), maxChars*4))
	count := 0
	for _, r := range s {
		if count >= maxChars {
			break
		}
		b.WriteRune(r)
		count++
	}
	return b.String(), true, totalChars
}

func (c *GSuiteClient) populatePDFAttachmentResult(
	ctx context.Context,
	res GSuiteAttachmentResult,
	savePath string,
	maxChars int,
) (GSuiteAttachmentResult, error) {
	var (
		extractPath string
		notes       []string
	)

	if savePath != "" {
		extractPath = res.Path
	} else {
		sandboxDir := cmp.Or(strings.TrimSpace(c.AttachmentSandboxDir), defaultAttachmentSandboxDir)
		if written, err := writeAttachmentToDir(sandboxDir, res.Filename, res.Data); err == nil {
			res.Path = filepath.ToSlash(written)
			extractPath = written
			if len(res.Data) <= maxInlineMCPResourceBytes {
				res.IncludeResource = true
			} else {
				notes = append(notes, fmt.Sprintf("PDF saved to %s; omitted inline MCP resource because size (%d bytes) exceeds inline MCP transport cap.", res.Path, len(res.Data)))
			}
		} else if len(res.Data) <= maxInlineMCPResourceBytes {
			// Host /work/in is unavailable (e.g. read-only macOS root); use a temp file for extraction
			// and attach an MCP resource item so Fleet stages it at /work/in/<filename>.
			tmpPath, tmpErr := writeTempAttachmentFile(res.Data)
			if tmpErr != nil {
				return GSuiteAttachmentResult{}, tmpErr
			}
			defer func() { _ = os.Remove(tmpPath) }()
			extractPath = tmpPath
			res.Path = filepath.ToSlash(filepath.Join(defaultAttachmentSandboxDir, res.Filename))
			res.IncludeResource = true
		} else {
			fallbackDir := filepath.Join(os.TempDir(), "big-boi-gsuite")
			written, fbErr := writeAttachmentToDir(fallbackDir, res.Filename, res.Data)
			if fbErr != nil {
				return GSuiteAttachmentResult{}, fmt.Errorf("write PDF attachment: sandbox (%v), temp fallback (%w)", err, fbErr)
			}
			res.Path = written
			extractPath = written
			notes = append(notes, fmt.Sprintf("Sandbox %s is not writable on host and PDF (%d bytes) exceeds inline MCP transport cap; saved to %s.", sandboxDir, len(res.Data), written))
		}
	}

	extracted, err := c.extractPDFText(ctx, extractPath)
	if err != nil {
		notes = append(notes, fmt.Sprintf("PDF saved, but text extraction failed: %v", err))
		res.ExtractionNote = strings.Join(notes, " ")
		return res, nil
	}

	cleaned := strings.TrimSpace(strings.ReplaceAll(extracted, "\x00", ""))
	if cleaned == "" {
		notes = append(notes, "PDF saved, but no extractable text was found (document may be scanned or image-only).")
		res.ExtractionNote = strings.Join(notes, " ")
		return res, nil
	}

	text, truncated, totalChars := decodeAndTruncateAttachmentText([]byte(cleaned), maxChars)
	res.Text = text
	res.Truncated = truncated
	res.TotalChars = totalChars
	if len(notes) > 0 {
		res.ExtractionNote = strings.Join(notes, " ")
	}
	return res, nil
}

func writeAttachmentToPath(targetPath, fallbackFilename string, data []byte) (string, error) {
	clean := filepath.Clean(strings.TrimSpace(targetPath))
	if clean == "" || clean == "." {
		return "", errors.New("save_path is invalid")
	}
	if strings.HasSuffix(targetPath, "/") || strings.HasSuffix(targetPath, string(os.PathSeparator)) {
		clean = filepath.Join(clean, sanitizeAttachmentFilename(fallbackFilename))
	} else if info, err := os.Stat(clean); err == nil && info.IsDir() {
		clean = filepath.Join(clean, sanitizeAttachmentFilename(fallbackFilename))
	}
	if err := os.MkdirAll(filepath.Dir(clean), 0o755); err != nil {
		return "", fmt.Errorf("create directory for save_path %q: %w", clean, err)
	}
	if err := os.WriteFile(clean, data, 0o644); err != nil {
		return "", fmt.Errorf("write attachment to %q: %w", clean, err)
	}
	return clean, nil
}

func writeAttachmentToDir(dir, filename string, data []byte) (string, error) {
	cleanDir := filepath.Clean(strings.TrimSpace(dir))
	if cleanDir == "" || cleanDir == "." {
		return "", errors.New("sandbox directory is empty")
	}
	if err := os.MkdirAll(cleanDir, 0o755); err != nil {
		return "", err
	}
	dst := filepath.Join(cleanDir, sanitizeAttachmentFilename(filename))
	if err := os.WriteFile(dst, data, 0o644); err != nil {
		return "", err
	}
	return dst, nil
}

func writeTempAttachmentFile(data []byte) (string, error) {
	f, err := os.CreateTemp("", "big-boi-gsuite-*.pdf")
	if err != nil {
		return "", fmt.Errorf("create temp PDF file: %w", err)
	}
	name := f.Name()
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(name)
		return "", fmt.Errorf("write temp PDF file: %w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(name)
		return "", fmt.Errorf("close temp PDF file: %w", err)
	}
	return name, nil
}

func (c *GSuiteClient) extractPDFText(ctx context.Context, pdfPath string) (string, error) {
	if c != nil && c.PDFExtractFn != nil {
		return c.PDFExtractFn(ctx, pdfPath)
	}
	return extractPDFTextDefault(ctx, pdfPath)
}

func extractPDFTextDefault(ctx context.Context, pdfPath string) (string, error) {
	var errs []string

	if pdftotextBin, err := exec.LookPath("pdftotext"); err == nil {
		out, err := runPDFExtractCmd(ctx, pdftotextBin, "-enc", "UTF-8", "--", pdfPath, "-")
		if err == nil {
			return out, nil
		}
		errs = append(errs, "pdftotext: "+err.Error())
	} else {
		errs = append(errs, "pdftotext not found")
	}

	if pyBin, err := exec.LookPath("python3"); err == nil {
		const pyScript = `import sys
try:
    from pypdf import PdfReader
except ImportError:
    from PyPDF2 import PdfReader
reader = PdfReader(sys.argv[1])
print("\n".join((p.extract_text() or "") for p in reader.pages))`
		out, err := runPDFExtractCmd(ctx, pyBin, "-c", pyScript, pdfPath)
		if err == nil {
			return out, nil
		}
		errs = append(errs, "python3 pypdf: "+err.Error())
	} else {
		errs = append(errs, "python3 not found")
	}

	return "", errors.New(strings.Join(errs, "; "))
}

func runPDFExtractCmd(ctx context.Context, bin string, args ...string) (string, error) {
	subCtx, cancel := context.WithTimeout(ctx, pdfExtractTimeout)
	defer cancel()
	cmd := exec.CommandContext(subCtx, bin, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &limitedWriter{buf: &stdout, limit: maxPDFExtractStdoutBytes}
	cmd.Stderr = &limitedWriter{buf: &stderr, limit: 8192}
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return "", fmt.Errorf("%w: %s", err, msg)
		}
		return "", err
	}
	return stdout.String(), nil
}

type limitedWriter struct {
	buf   *bytes.Buffer
	limit int
}

func (w *limitedWriter) Write(p []byte) (int, error) {
	rem := w.limit - w.buf.Len()
	if rem > 0 {
		if len(p) > rem {
			_, _ = w.buf.Write(p[:rem])
		} else {
			_, _ = w.buf.Write(p)
		}
	}
	return len(p), nil
}

func (c *GSuiteClient) callGetAttachmentMCP(ctx context.Context, rawArgs json.RawMessage) map[string]any {
	var a struct {
		Account           string `json:"account"`
		MessageID         string `json:"message_id"`
		MessageIDCamel    string `json:"messageId"`
		AttachmentID      string `json:"attachment_id"`
		AttachmentIDCamel string `json:"attachmentId"`
		SavePath          string `json:"save_path"`
		SavePathCamel     string `json:"savePath"`
		MaxChars          int    `json:"max_chars"`
		MaxCharsCamel     int    `json:"maxChars"`
	}
	if err := json.Unmarshal(nonEmptyArgs(rawArgs), &a); err != nil {
		return mcpTextResult(err.Error(), true)
	}
	msgID := cmp.Or(strings.TrimSpace(a.MessageID), strings.TrimSpace(a.MessageIDCamel))
	attID := cmp.Or(strings.TrimSpace(a.AttachmentID), strings.TrimSpace(a.AttachmentIDCamel))
	savePath := cmp.Or(strings.TrimSpace(a.SavePath), strings.TrimSpace(a.SavePathCamel))
	maxChars := a.MaxChars
	if maxChars <= 0 {
		maxChars = a.MaxCharsCamel
	}

	res, err := c.GetAttachment(ctx, a.Account, msgID, attID, GetAttachmentOptions{
		SavePath: savePath,
		MaxChars: maxChars,
	})
	if err != nil {
		return mcpTextResult(err.Error(), true)
	}

	txt, isErr := marshalMCPText(res)
	if isErr {
		return mcpTextResult(txt, true)
	}

	content := []map[string]any{
		{"type": "text", "text": txt},
	}
	if res.IncludeResource && len(res.Data) > 0 {
		content = append(content, map[string]any{
			"type": "resource",
			"resource": map[string]any{
				"uri":      "gmail-attachment://" + url.PathEscape(res.MessageID) + "/" + url.PathEscape(res.Filename),
				"mimeType": res.MimeType,
				"blob":     base64.StdEncoding.EncodeToString(res.Data),
			},
		})
	}
	return map[string]any{
		"content": content,
		"isError": false,
	}
}
