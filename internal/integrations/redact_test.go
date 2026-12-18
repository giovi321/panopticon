package integrations

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestRedactPreview(t *testing.T) {
	p, cut := RedactPreview([]byte(`{"token":"abc","nested":{"Password":"x"},"detail":"ok","list":[{"api_key":"k"}]}`), ReceiptPreview)
	if cut {
		t.Fatal("cut")
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(p), &got); err != nil {
		t.Fatal(err)
	}
	if got["token"] != "<redacted>" || got["nested"].(map[string]any)["Password"] != "<redacted>" || got["detail"] != "ok" {
		t.Fatalf("%s", p)
	}
	if got["list"].([]any)[0].(map[string]any)["api_key"] != "<redacted>" {
		t.Fatalf("%s", p)
	}
	if strings.Contains(p, "abc") {
		t.Fatalf("value leaked: %s", p)
	}
}

func TestRedactPreviewCutsLongBody(t *testing.T) {
	body, _ := json.Marshal(map[string]string{"detail": strings.Repeat("é", 3000)})
	p, cut := RedactPreview(body, ReceiptPreview)
	if !cut || len(p) > ReceiptPreview || !utf8.ValidString(p) {
		t.Fatalf("cut %v len %d valid %v", cut, len(p), utf8.ValidString(p))
	}
	body, _ = json.Marshal(map[string]string{"detail": strings.Repeat("x", 3000)})
	p, cut = RedactPreview(body, ReceiptPreview)
	if !cut || len(p) != ReceiptPreview {
		t.Fatalf("ascii: cut %v len %d", cut, len(p))
	}
	raw := []byte(strings.Repeat("a", 3000))
	p, cut = RedactPreview(raw, ReceiptPreview)
	if !cut || len(p) != ReceiptPreview {
		t.Fatalf("raw body: cut %v len %d", cut, len(p))
	}
}

func TestRedactPreviewOfNonJSONIsCutRaw(t *testing.T) {
	p, cut := RedactPreview([]byte("not json"), ReceiptPreview)
	if cut || p != "not json" {
		t.Fatalf("%q %v", p, cut)
	}
}
