package ai

import (
	"encoding/json"
	"testing"
)

func TestChatCompletionContentString(t *testing.T) {
	var content chatCompletionContent
	if err := json.Unmarshal([]byte(`"hello"`), &content); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if content.String() != "hello" {
		t.Fatalf("unexpected content %q", content.String())
	}
}

func TestChatCompletionContentParts(t *testing.T) {
	var content chatCompletionContent
	if err := json.Unmarshal([]byte(`[{"type":"text","text":"hello"},{"type":"text","text":" world"}]`), &content); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if content.String() != "hello world" {
		t.Fatalf("unexpected content %q", content.String())
	}
}
