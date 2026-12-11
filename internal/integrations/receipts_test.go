package integrations

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestPreviewOf(t *testing.T) {
	p, cut := previewOf([]byte(`{"v":1}`))
	if p != `{"v":1}` || cut {
		t.Fatalf("%q %v", p, cut)
	}
	long := []byte(strings.Repeat("x", ReceiptPreview+500))
	p, cut = previewOf(long)
	if len(p) != ReceiptPreview || !cut {
		t.Fatalf("%d %v", len(p), cut)
	}
	// A cut inside a multi-byte character drops the character.
	mb := []byte(strings.Repeat("a", ReceiptPreview-1) + "é" + "tail")
	p, cut = previewOf(mb)
	if !cut || !utf8.ValidString(p) || len(p) != ReceiptPreview-1 {
		t.Fatalf("%d %v valid=%v", len(p), cut, utf8.ValidString(p))
	}
	// Bytes that are not text are replaced, not stored raw.
	p, _ = previewOf([]byte{'a', 0xff, 'b'})
	if !utf8.ValidString(p) {
		t.Fatal("invalid text kept")
	}
}
