package writer

import (
	"encoding/json"
	"testing"
)

func TestAICallEventMarshalJSONOmitsIP(t *testing.T) {
	ev := AICallEvent{
		baseEvent: baseEvent{
			EventID: 1,
			LogKind: "ai_call",
			UserID:  42,
			IP:      "1.1.1.1",
		},
		Scene:  "scoring",
		Vendor: "openai",
		Model:  "gpt-4o-mini",
	}
	raw, err := json.Marshal(ev)
	if err != nil {
		t.Fatalf("marshal AICallEvent: %v", err)
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatalf("unmarshal AICallEvent: %v", err)
	}
	if _, exists := obj["ip"]; exists {
		t.Fatalf("AICallEvent JSON must omit ip (ai_call_logs has no ip column), got: %s", string(raw))
	}
	if obj["scene"] != "scoring" {
		t.Fatalf("expected scene=scoring, got %v", obj["scene"])
	}
}
