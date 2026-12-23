package integrations

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestGSuiteGetAttachmentTextPDFAndErrors(t *testing.T) {
	dir := t.TempDir()
	sandboxDir := filepath.Join(dir, "work", "in")

	st := NewStore(dir, "test-secret", EnvDefaults{
		GoogleClientID:      "cid",
		GoogleClientSecret:  "super-secret-client-val",
		GoogleFlightsMCPBin: "none",
	})
	if _, err := st.Upsert(Account{
		ID:           "user-example",
		Provider:     ProviderGSuite,
		Label:        "Sample User",
		Email:        "user@example.com",
		Enabled:      true,
		Default:      true,
		AccessToken:  "expired-access-token",
		RefreshToken: "refresh-secret-token",
		TokenExpiry:  time.Now().Add(-5 * time.Minute).Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("upsert gsuite: %v", err)
	}

	pdfBytes := buildMinimalTestPDF("Sample Resume Text Line")
	longText := strings.Repeat("a", defaultAttachmentMaxChars+42) + "END"
	csvBytes := []byte("name,role\nSample User,Engineer\n")
	jsonBytes := []byte(`{"status":"ok","count":2}`)
	htmlBytes := []byte("<html><body><p>Hello</p></body></html>")
	utf8Text := []byte("\xef\xbb\xbfHello café — world!")

	type attFixture struct {
		filename string
		mimeType string
		size     int
		dataB64  string
	}
	fixtures := map[string]attFixture{
		"att-txt": {
			filename: "notes.txt",
			mimeType: "text/plain; charset=utf-8",
			size:     len(utf8Text),
			dataB64:  base64.RawURLEncoding.EncodeToString(utf8Text),
		},
		"att-long": {
			filename: "huge.txt",
			mimeType: "text/plain",
			size:     len(longText),
			dataB64:  base64.RawURLEncoding.EncodeToString([]byte(longText)),
		},
		"att-csv": {
			filename: "roster.csv",
			mimeType: "application/octet-stream", // inferred as text/csv from .csv filename
			size:     len(csvBytes),
			dataB64:  base64.URLEncoding.EncodeToString(csvBytes), // padded base64url
		},
		"att-json": {
			filename: "data.json",
			mimeType: "application/json",
			size:     len(jsonBytes),
			dataB64:  base64.RawURLEncoding.EncodeToString(jsonBytes),
		},
		"att-html": {
			filename: "page.html",
			mimeType: "text/html",
			size:     len(htmlBytes),
			dataB64:  base64.RawURLEncoding.EncodeToString(htmlBytes),
		},
		"att-pdf": {
			filename: "Candidate-Resume.pdf",
			mimeType: "application/pdf",
			size:     len(pdfBytes),
			dataB64:  base64.RawURLEncoding.EncodeToString(pdfBytes),
		},
		"att-pdf-noname": {
			filename: "",
			mimeType: "", // sniffed as application/pdf from %PDF- header
			size:     len(pdfBytes),
			dataB64:  base64.RawURLEncoding.EncodeToString(pdfBytes),
		},
		"att-too-big-meta": {
			filename: "huge.bin",
			mimeType: "application/octet-stream",
			size:     maxIncomingAttachmentBytes + 1,
		},
		"att-bad-b64": {
			filename: "corrupt.txt",
			mimeType: "text/plain",
			size:     12,
			dataB64:  "!!!not_valid_base64url!!!",
		},
		"att-empty-b64": {
			filename: "empty.txt",
			mimeType: "text/plain",
			size:     0,
			dataB64:  "",
		},
	}

	var refreshed bool
	mockSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/token" {
			refreshed = true
			writeMCPJSON(w, http.StatusOK, map[string]any{
				"access_token": "fresh-oauth-token",
				"expires_in":   3600,
			})
			return
		}
		if r.Header.Get("Authorization") != "Bearer fresh-oauth-token" {
			http.Error(w, "unauthorized token fresh-oauth-token", http.StatusUnauthorized)
			return
		}

		switch r.URL.Path {
		case "/gmail/v1/users/me/messages/msg-1":
			var parts []map[string]any
			for id, fx := range fixtures {
				parts = append(parts, map[string]any{
					"partId":   "p-" + id,
					"mimeType": fx.mimeType,
					"filename": fx.filename,
					"body": map[string]any{
						"attachmentId": id,
						"size":         fx.size,
					},
				})
			}
			writeMCPJSON(w, http.StatusOK, map[string]any{
				"id":      "msg-1",
				"payload": map[string]any{"parts": parts},
			})
		case "/gmail/v1/users/me/messages/msg-missing":
			writeMCPJSON(w, http.StatusNotFound, map[string]any{"error": map[string]any{"code": 404, "message": "Requested entity was not found."}})
		default:
			const attPrefix = "/gmail/v1/users/me/messages/msg-1/attachments/"
			if strings.HasPrefix(r.URL.Path, attPrefix) {
				attID := strings.TrimPrefix(r.URL.Path, attPrefix)
				if attID == "att-too-big-payload" {
					writeMCPJSON(w, http.StatusOK, map[string]any{
						"attachmentId": attID,
						"size":         maxIncomingAttachmentBytes + 10,
						"data":         "AAAA",
					})
					return
				}
				if attID == "att-leak-secret" {
					http.Error(w, "upstream failure fresh-oauth-token refresh-secret-token super-secret-client-val", http.StatusBadGateway)
					return
				}
				fx, ok := fixtures[attID]
				if !ok {
					writeMCPJSON(w, http.StatusNotFound, map[string]any{"error": map[string]any{"code": 404, "message": "Attachment not found."}})
					return
				}
				writeMCPJSON(w, http.StatusOK, map[string]any{
					"attachmentId": attID,
					"size":         fx.size,
					"data":         fx.dataB64,
				})
				return
			}
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockSrv.Close()

	gs := NewGSuiteClient(st, "test-secret", mockSrv.Client())
	gs.TokenURL = mockSrv.URL + "/token"
	gs.GmailBaseURL = mockSrv.URL + "/gmail/v1"
	gs.DisableDefaultFlightsLookup = true
	gs.AttachmentSandboxDir = sandboxDir
	gs.PDFExtractFn = func(_ context.Context, pdfPath string) (string, error) {
		raw, err := os.ReadFile(pdfPath)
		if err != nil {
			return "", err
		}
		if !bytes.HasPrefix(raw, []byte("%PDF-")) {
			return "", errors.New("not a pdf")
		}
		return "Extracted PDF content from " + filepath.Base(pdfPath), nil
	}
	h := gs.MCPHandler()

	// 1. tools/list includes gsuite_get_attachment with ReadOnlyHint=true and expected schema.
	listReq := httptest.NewRequest(http.MethodPost, "/mcp/gsuite", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	listReq.Header.Set("Content-Type", "application/json")
	listRec := httptest.NewRecorder()
	h.ServeHTTP(listRec, listReq)
	if listRec.Code != http.StatusOK {
		t.Fatalf("tools/list failed: %d %s", listRec.Code, listRec.Body.String())
	}
	var listParsed struct {
		Result struct {
			Tools []mcpToolDefinition `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(listRec.Body.Bytes(), &listParsed); err != nil {
		t.Fatalf("decode tools/list: %v", err)
	}
	var attTool *mcpToolDefinition
	for i := range listParsed.Result.Tools {
		if listParsed.Result.Tools[i].Name == "gsuite_get_attachment" {
			attTool = &listParsed.Result.Tools[i]
			break
		}
	}
	if attTool == nil || attTool.Annotations == nil || !attTool.Annotations.ReadOnlyHint {
		t.Fatalf("expected gsuite_get_attachment with ReadOnlyHint=true, got %+v", attTool)
	}

	callAttachment := func(args map[string]any) (map[string]any, string) {
		t.Helper()
		payload, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0",
			"id":      99,
			"method":  "tools/call",
			"params": map[string]any{
				"name":      "gsuite_get_attachment",
				"arguments": args,
			},
		})
		req := httptest.NewRequest(http.MethodPost, "/mcp/gsuite", bytes.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("MCP HTTP error: %d %s", rec.Code, rec.Body.String())
		}
		var rpcResp struct {
			Result map[string]any `json:"result"`
			Error  any            `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &rpcResp); err != nil || rpcResp.Error != nil {
			t.Fatalf("RPC error: err=%v rpc=%v body=%s", err, rpcResp.Error, rec.Body.String())
		}
		content, _ := rpcResp.Result["content"].([]any)
		if len(content) == 0 {
			t.Fatalf("empty MCP content: %v", rpcResp.Result)
		}
		first, _ := content[0].(map[string]any)
		txt, _ := first["text"].(string)
		return rpcResp.Result, txt
	}

	// 2. Decode UTF-8 text attachment (with BOM stripped and OAuth refresh triggered).
	resMap, txt := callAttachment(map[string]any{
		"message_id":    "msg-1",
		"attachment_id": "att-txt",
	})
	if resMap["isError"] != false {
		t.Fatalf("expected isError=false, got %v text=%s", resMap["isError"], txt)
	}
	if !refreshed {
		t.Fatalf("expected expired OAuth token to refresh")
	}
	var parsed GSuiteAttachmentResult
	if err := json.Unmarshal([]byte(txt), &parsed); err != nil {
		t.Fatalf("unmarshal text result: %v (%s)", err, txt)
	}
	if parsed.Text != "Hello café — world!" || parsed.MimeType != "text/plain" || parsed.Truncated {
		t.Fatalf("unexpected text result: %+v", parsed)
	}

	// 3. Text-like MIME types (csv inferred from extension, json, html) and max_chars truncation.
	for _, tc := range []struct {
		attID    string
		wantMIME string
		wantSub  string
		maxChars int
		wantTr   bool
	}{
		{"att-csv", "text/csv", "Sample User,Engineer", 0, false},
		{"att-json", "application/json", `"status":"ok"`, 0, false},
		{"att-html", "text/html", "<p>Hello</p>", 0, false},
		{"att-txt", "text/plain", "Hello", 5, true},
		{"att-long", "text/plain", strings.Repeat("a", 50), 0, true},
	} {
		args := map[string]any{"message_id": "msg-1", "attachment_id": tc.attID}
		if tc.maxChars > 0 {
			args["max_chars"] = tc.maxChars
		}
		_, outTxt := callAttachment(args)
		var r GSuiteAttachmentResult
		if err := json.Unmarshal([]byte(outTxt), &r); err != nil {
			t.Fatalf("unmarshal %s: %v", tc.attID, err)
		}
		if r.MimeType != tc.wantMIME || !strings.Contains(r.Text, tc.wantSub) || r.Truncated != tc.wantTr {
			t.Fatalf("case %s mismatch: %+v", tc.attID, r)
		}
		if tc.attID == "att-long" && len([]rune(r.Text)) != defaultAttachmentMaxChars {
			t.Fatalf("expected default truncation to %d runes, got %d", defaultAttachmentMaxChars, len([]rune(r.Text)))
		}
	}

	// 4. PDF handling: writes to sandbox dir, extracts text, includes MCP resource item.
	pdfResMap, pdfTxt := callAttachment(map[string]any{
		"message_id":    "msg-1",
		"attachment_id": "att-pdf",
	})
	var pdfRes GSuiteAttachmentResult
	if err := json.Unmarshal([]byte(pdfTxt), &pdfRes); err != nil {
		t.Fatalf("unmarshal pdf result: %v", err)
	}
	wantPDFPath := filepath.ToSlash(filepath.Join(sandboxDir, "Candidate-Resume.pdf"))
	if pdfRes.Path != wantPDFPath || !strings.Contains(pdfRes.Text, "Extracted PDF content from Candidate-Resume.pdf") {
		t.Fatalf("unexpected pdf result: %+v", pdfRes)
	}
	diskPDF, err := os.ReadFile(wantPDFPath)
	if err != nil || !bytes.Equal(diskPDF, pdfBytes) {
		t.Fatalf("expected PDF written to %s, err=%v", wantPDFPath, err)
	}
	contentItems, _ := pdfResMap["content"].([]any)
	if len(contentItems) != 2 {
		t.Fatalf("expected 2 MCP content items (text + resource) for PDF, got %d", len(contentItems))
	}
	resItem, _ := contentItems[1].(map[string]any)
	resourceObj, _ := resItem["resource"].(map[string]any)
	if resItem["type"] != "resource" || resourceObj["uri"] != "gmail-attachment://msg-1/Candidate-Resume.pdf" {
		t.Fatalf("unexpected MCP resource item: %+v", resItem)
	}

	// 5. PDF fallback filename gmail-attachment-<attachment_id>.pdf and custom save_path.
	customSave := filepath.Join(dir, "custom", "saved.pdf")
	_, noNameTxt := callAttachment(map[string]any{
		"message_id":    "msg-1",
		"attachment_id": "att-pdf-noname",
	})
	var noNameRes GSuiteAttachmentResult
	_ = json.Unmarshal([]byte(noNameTxt), &noNameRes)
	if noNameRes.Filename != "gmail-attachment-att-pdf-noname.pdf" || !strings.HasSuffix(noNameRes.Path, "/gmail-attachment-att-pdf-noname.pdf") {
		t.Fatalf("unexpected fallback filename result: %+v", noNameRes)
	}

	_, customTxt := callAttachment(map[string]any{
		"message_id":    "msg-1",
		"attachment_id": "att-pdf",
		"save_path":     customSave,
	})
	var customRes GSuiteAttachmentResult
	_ = json.Unmarshal([]byte(customTxt), &customRes)
	if customRes.Path != customSave {
		t.Fatalf("expected custom save_path %q, got %q", customSave, customRes.Path)
	}
	if got, err := os.ReadFile(customSave); err != nil || !bytes.Equal(got, pdfBytes) {
		t.Fatalf("expected PDF saved to %s, err=%v", customSave, err)
	}

	// 6. PDF extraction failure still returns path + extractionNote without failing tool call.
	gs.PDFExtractFn = func(_ context.Context, _ string) (string, error) {
		return "", errors.New("corrupt xref table")
	}
	failResMap, failTxt := callAttachment(map[string]any{
		"message_id":    "msg-1",
		"attachment_id": "att-pdf",
	})
	if failResMap["isError"] != false {
		t.Fatalf("expected isError=false when PDF extraction fails, got %v (%s)", failResMap["isError"], failTxt)
	}
	var failRes GSuiteAttachmentResult
	_ = json.Unmarshal([]byte(failTxt), &failRes)
	if failRes.Path != wantPDFPath || !strings.Contains(failRes.ExtractionNote, "corrupt xref table") {
		t.Fatalf("expected path + note on PDF extraction failure, got %+v", failRes)
	}

	// 7. Unwritable host sandbox falls back to temp extraction + /work/in/<filename> path + MCP resource.
	regularFile := filepath.Join(dir, "not-a-dir")
	if err := os.WriteFile(regularFile, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	gs.AttachmentSandboxDir = filepath.Join(regularFile, "work", "in")
	gs.PDFExtractFn = func(_ context.Context, pdfPath string) (string, error) {
		return "Extracted from temp " + filepath.Base(pdfPath), nil
	}
	unwMap, unwTxt := callAttachment(map[string]any{
		"message_id":    "msg-1",
		"attachment_id": "att-pdf",
	})
	var unwRes GSuiteAttachmentResult
	_ = json.Unmarshal([]byte(unwTxt), &unwRes)
	if unwRes.Path != "/work/in/Candidate-Resume.pdf" || !strings.Contains(unwRes.Text, "Extracted from temp") {
		t.Fatalf("unexpected unwritable-sandbox fallback result: %+v", unwRes)
	}
	if unwItems, _ := unwMap["content"].([]any); len(unwItems) != 2 {
		t.Fatalf("expected MCP resource item for unwritable sandbox fallback, got %+v", unwMap)
	}

	// 8. Error paths and secret redaction.
	errCases := []struct {
		name    string
		args    map[string]any
		wantSub string
	}{
		{"missing message_id", map[string]any{"attachment_id": "att-txt"}, "message_id is required"},
		{"missing attachment_id", map[string]any{"message_id": "msg-1"}, "attachment_id is required"},
		{"missing message 404", map[string]any{"message_id": "msg-missing", "attachment_id": "att-txt"}, "not found"},
		{"missing attachment 404", map[string]any{"message_id": "msg-1", "attachment_id": "att-missing"}, "not found"},
		{"oversized metadata >25MB", map[string]any{"message_id": "msg-1", "attachment_id": "att-too-big-meta"}, "25 MB"},
		{"oversized payload >25MB", map[string]any{"message_id": "msg-1", "attachment_id": "att-too-big-payload"}, "25 MB"},
		{"invalid base64url", map[string]any{"message_id": "msg-1", "attachment_id": "att-bad-b64"}, "invalid base64url"},
		{"empty payload", map[string]any{"message_id": "msg-1", "attachment_id": "att-empty-b64"}, "empty"},
		{"secret redacted", map[string]any{"message_id": "msg-1", "attachment_id": "att-leak-secret"}, "[REDACTED]"},
	}
	for _, tc := range errCases {
		errResMap, errTxt := callAttachment(tc.args)
		if errResMap["isError"] != true {
			t.Fatalf("%s: expected isError=true, got %v (%s)", tc.name, errResMap["isError"], errTxt)
		}
		if !strings.Contains(errTxt, tc.wantSub) {
			t.Fatalf("%s: expected error containing %q, got %q", tc.name, tc.wantSub, errTxt)
		}
		for _, secret := range []string{"fresh-oauth-token", "refresh-secret-token", "super-secret-client-val"} {
			if strings.Contains(errTxt, secret) {
				t.Fatalf("%s: leaked secret %q in error %q", tc.name, secret, errTxt)
			}
		}
	}
}

func TestGSuiteExtractPDFTextRealToolIfAvailable(t *testing.T) {
	if _, err := exec.LookPath("pdftotext"); err != nil {
		t.Skip("pdftotext not installed; skipping real PDF extraction test")
	}
	tmp := t.TempDir()
	pdfPath := filepath.Join(tmp, "sample.pdf")
	if err := os.WriteFile(pdfPath, buildMinimalTestPDF("Hello Real PDF Extraction"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := extractPDFTextDefault(context.Background(), pdfPath)
	if err != nil {
		t.Fatalf("extractPDFTextDefault failed: %v", err)
	}
	if !strings.Contains(got, "Hello Real PDF Extraction") {
		t.Fatalf("expected extracted text to contain sample phrase, got %q", got)
	}
}

func buildMinimalTestPDF(text string) []byte {
	stream := fmt.Sprintf("BT\n/F1 12 Tf\n72 720 Td\n(%s) Tj\nET\n", text)
	objs := []string{
		"1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n",
		"2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n",
		"3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>\nendobj\n",
		fmt.Sprintf("4 0 obj\n<< /Length %d >>\nstream\n%sendstream\nendobj\n", len(stream), stream),
		"5 0 obj\n<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>\nendobj\n",
	}

	var buf bytes.Buffer
	buf.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objs)+1)
	for i, obj := range objs {
		offsets[i+1] = buf.Len()
		buf.WriteString(obj)
	}
	xrefOffset := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n", len(objs)+1)
	buf.WriteString("0000000000 65535 f \n")
	for i := 1; i <= len(objs); i++ {
		fmt.Fprintf(&buf, "%010d 00000 n \n", offsets[i])
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xrefOffset)
	return buf.Bytes()
}
