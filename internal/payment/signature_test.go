package payment

import (
	"strings"
	"testing"
)

func TestPallySignature(t *testing.T) {
	got := pallySignature("12345", "123", "72|token")
	if len(got) != 32 {
		t.Fatalf("unexpected signature length: %s", got)
	}
	if got != strings.ToUpper(got) {
		t.Fatalf("signature must be upper-case: %s", got)
	}
	if got != pallySignature("12345", "123", "72|token") {
		t.Fatal("signature must be deterministic")
	}
}

func TestRemoveTopLevelSign(t *testing.T) {
	raw := []byte(`{"type":"payment","order_id":"order_1","nested":{"url":"https:\/\/example.com\/x"},"sign":"abc"}`)
	body, sign, err := removeTopLevelSign(raw)
	if err != nil {
		t.Fatal(err)
	}
	if sign != "abc" {
		t.Fatalf("sign mismatch: %s", sign)
	}
	want := `{"type":"payment","order_id":"order_1","nested":{"url":"https:\/\/example.com\/x"}}`
	if string(body) != want {
		t.Fatalf("body mismatch: got %s want %s", body, want)
	}
}

func TestCryptoBotSignature(t *testing.T) {
	raw := []byte(`{"ok":true}`)
	got := cryptoBotSignature(raw, "token")
	if got == "" {
		t.Fatal("empty signature")
	}
	if !constantTimeEqual(got, got) {
		t.Fatal("constantTimeEqual rejected identical signatures")
	}
}
