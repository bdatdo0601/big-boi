package mcpfmt

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestPruneEmptyAndMarshalCompact(t *testing.T) {
	t.Parallel()

	type sample struct {
		ID        int64          `json:"id"`
		OK        bool           `json:"ok"`
		Count     int            `json:"count"`
		EmptyStr  string         `json:"empty_str"`
		EmptyList []string       `json:"empty_list"`
		EmptyMap  map[string]any `json:"empty_map"`
		Nested    map[string]any `json:"nested"`
		URL       string         `json:"url"`
	}

	in := sample{
		ID:        9007199254740993,
		OK:        false,
		Count:     0,
		EmptyStr:  "",
		EmptyList: []string{},
		EmptyMap:  map[string]any{},
		Nested: map[string]any{
			"drop": nil,
			"keep": 0,
			"sub":  map[string]any{"blank": ""},
		},
		URL: "https://example.com?a=1&b=<2>",
	}

	out, err := MarshalCompact(in)
	if err != nil {
		t.Fatalf("MarshalCompact failed: %v", err)
	}
	if strings.Contains(out, "\n") || strings.Contains(out, "  ") {
		t.Fatalf("expected minified JSON, got %s", out)
	}
	if !strings.Contains(out, "9007199254740993") {
		t.Fatalf("expected int64 precision preserved, got %s", out)
	}
	if !strings.Contains(out, `"ok":false`) || !strings.Contains(out, `"count":0`) || !strings.Contains(out, `"keep":0`) {
		t.Fatalf("expected false and 0 preserved, got %s", out)
	}
	for _, dropped := range []string{"empty_str", "empty_list", "empty_map", "drop", "sub"} {
		if strings.Contains(out, dropped) {
			t.Fatalf("expected empty field %q omitted, got %s", dropped, out)
		}
	}
	if !strings.Contains(out, "a=1&b=<2>") {
		t.Fatalf("expected HTML characters unescaped, got %s", out)
	}

	emptyObj, err := MarshalCompact(map[string]any{"blank": ""})
	if err != nil || emptyObj != "{}" {
		t.Fatalf("expected top-level empty object {}, got %q err=%v", emptyObj, err)
	}
	emptyArr, err := MarshalCompact([]any{})
	if err != nil || emptyArr != "[]" {
		t.Fatalf("expected top-level empty array [], got %q err=%v", emptyArr, err)
	}
}

func TestToolResultAndTruncateUTF8(t *testing.T) {
	t.Parallel()

	res := ToolResult("ok line", map[string]any{"ok": false, "empty": ""}, false)
	raw, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"text":"ok line"`) || !strings.Contains(string(raw), `"ok":false`) || strings.Contains(string(raw), "empty") {
		t.Fatalf("unexpected ToolResult: %s", string(raw))
	}

	trunc := TruncateUTF8("hello🚀日本語world", 12)
	if !utf8.ValidString(trunc) || !strings.HasSuffix(trunc, "…") || len(trunc) > 12 {
		t.Fatalf("expected UTF-8 safe truncation <=12 bytes, got %q (len=%d)", trunc, len(trunc))
	}
}
