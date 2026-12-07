package http_test

import (
	"encoding/json"
	"fmt"
	"testing"

	"pgregory.net/rapid"

	"myblogx/internal/chat/domain"
	"myblogx/internal/chat/domain/msgid"
	"myblogx/internal/kernel/ctype"
	"myblogx/internal/platform/http/res"
	"myblogx/internal/testkit/proptest"
)

// TestChatReadMsgIDListPrecisionProperty verifies BUG-122 (HTTP POST /chat/read):
// msg_id_list binds arbitrary stringified snowflake (>2^53) and derived FNV
// ([2^62, 2^63)) ctype.IDs without precision loss, session_id mode takes priority
// over msg_id_list, and 0 affected rows remains idempotent success.
func TestChatReadMsgIDListPrecisionProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		n := rapid.IntRange(1, 8).Draw(rt, "n")
		ids := make([]ctype.ID, n)
		rawIDs := make([]string, n)
		for i := 0; i < n; i++ {
			if rapid.Bool().Draw(rt, fmt.Sprintf("derived_%d", i)) {
				key := rapid.StringMatching(`k-[a-z0-9]{4,16}`).Draw(rt, fmt.Sprintf("key_%d", i))
				ids[i] = msgid.FromClientKey(ctype.NewID(100), key)
			} else {
				num := rapid.Uint64Range((1<<53)+1, (1<<62)-1).Draw(rt, fmt.Sprintf("snow_%d", i))
				ids[i] = ctype.NewID(num)
			}
			rawIDs[i] = ids[i].String()
		}

		useSession := rapid.Bool().Draw(rt, "useSession")
		payload := map[string]any{"msg_id_list": rawIDs}
		if useSession {
			payload["session_id"] = "chat:1:200"
		}
		body, err := json.Marshal(payload)
		if err != nil {
			rt.Fatalf("marshal payload: %v", err)
		}

		hitCount := rapid.IntRange(0, n).Draw(rt, "hitCount")
		affected := make([]domain.Message, hitCount)
		for i := 0; i < hitCount; i++ {
			affected[i] = domain.Message{ID: ids[i]}
		}

		repo := &readFakeRepo{
			affectedByList:    affected,
			affectedBySession: affected,
		}
		engine := newReadEngine(repo)
		resp := postRead(t, engine, string(body))
		if resp.Code != res.SuccessCode {
			rt.Fatalf("POST /chat/read failed: code=%d msg=%q body=%s", resp.Code, resp.Msg, body)
		}

		if useSession {
			if len(repo.readSessions) != 1 || repo.readSessions[0] != "chat:1:200" || len(repo.readIDs) != 0 {
				rt.Fatalf("session_id must take priority over msg_id_list: sessions=%v ids=%v", repo.readSessions, repo.readIDs)
			}
			return
		}
		if len(repo.readIDs) != len(ids) {
			rt.Fatalf("readIDs len=%d want=%d", len(repo.readIDs), len(ids))
		}
		for i := range ids {
			if repo.readIDs[i] != ids[i] || repo.readIDs[i].Uint64() != ids[i].Uint64() {
				rt.Fatalf("precision lost at [%d]: got=%q want=%q", i, repo.readIDs[i], ids[i])
			}
		}
	})
}
