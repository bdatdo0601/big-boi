// Package mcpfmt formats compact, token-efficient MCP tool outputs.
package mcpfmt

import (
	"bytes"
	"encoding/json"
	"strings"
	"unicode/utf8"
)

// PruneEmpty recursively omits nil, empty strings, empty maps, and empty slices
// while preserving false, 0, and top-level empty containers.
func PruneEmpty(v any) any {
	if v == nil {
		return nil
	}
	norm, ok := normalizeForPrune(v)
	if !ok {
		return v
	}
	switch x := norm.(type) {
	case map[string]any:
		return pruneMap(x)
	case []any:
		return pruneSlice(x)
	default:
		return x
	}
}

func normalizeForPrune(v any) (any, bool) {
	switch x := v.(type) {
	case map[string]any, []any, string, bool, json.Number,
		int, int8, int16, int32, int64,
		uint, uint8, uint16, uint32, uint64,
		float32, float64:
		return x, true
	case json.RawMessage:
		return decodeRawJSON(x)
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return nil, false
		}
		return decodeRawJSON(b)
	}
}

func decodeRawJSON(b []byte) (any, bool) {
	trimmed := bytes.TrimSpace(b)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, true
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	var out any
	if err := dec.Decode(&out); err != nil {
		return nil, false
	}
	return out, true
}

func pruneValue(v any) (any, bool) {
	if v == nil {
		return nil, false
	}
	switch x := v.(type) {
	case string:
		if x == "" {
			return nil, false
		}
		return x, true
	case map[string]any:
		p := pruneMap(x)
		if len(p) == 0 {
			return nil, false
		}
		return p, true
	case []any:
		p := pruneSlice(x)
		if len(p) == 0 {
			return nil, false
		}
		return p, true
	default:
		return x, true
	}
}

func pruneMap(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		if pv, keep := pruneValue(v); keep {
			out[k] = pv
		}
	}
	return out
}

func pruneSlice(s []any) []any {
	out := make([]any, 0, len(s))
	for _, item := range s {
		if pv, keep := pruneValue(item); keep {
			out = append(out, pv)
		}
	}
	return out
}

// MarshalCompact prunes empty fields and encodes v as minified JSON without HTML escaping.
func MarshalCompact(v any) (string, error) {
	pruned := PruneEmpty(v)
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(pruned); err != nil {
		return "", err
	}
	return strings.TrimSuffix(buf.String(), "\n"), nil
}

// ToolResult constructs a standard MCP tool result with text content, isError, and optional pruned structuredContent.
func ToolResult(text string, structured any, isErr bool) map[string]any {
	out := map[string]any{
		"content": []map[string]any{{"type": "text", "text": text}},
		"isError": isErr,
	}
	if structured != nil {
		out["structuredContent"] = PruneEmpty(structured)
	}
	return out
}

// TruncateUTF8 truncates s to at most maxBytes on a valid UTF-8 boundary, appending "…" if shortened.
func TruncateUTF8(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	const ellipsis = "…"
	if maxBytes <= len(ellipsis) {
		n := maxBytes
		for n > 0 && !utf8.RuneStart(s[n]) {
			n--
		}
		return s[:n]
	}
	cut := maxBytes - len(ellipsis)
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + ellipsis
}
