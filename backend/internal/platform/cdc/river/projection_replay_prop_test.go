package river

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"myblogx/internal/kernel/ctype"
	"myblogx/internal/platform/cdc/deadletter"
	"myblogx/internal/platform/es/articlesync"
	"myblogx/internal/testkit/proptest"
)

// TestProjectionReplayMappingAndPayloadProperty verifies BUG-079 (non-fatal
// single-article projection errors routed to replayable es_projection DLQ):
//   - Known tables with arbitrary whitespace/casing map deterministically to
//     their exact ArticleSearchProjectionEventType (and article_models delete
//     always maps to ArticleDelete, never ArticleUpsert).
//   - Unknown tables return a real error (never ErrUnsupported) so table drift
//     is surfaced loudly instead of silently ignored.
//   - Payloads without any non-zero IDs return ErrUnsupported without invoking DB/ES.
//   - Serialized projectionReplayPayload encodes all ctype.IDs as JSON strings
//     (preserving >2^53 snowflake precision across DLQ round-trips).
func TestProjectionReplayMappingAndPayloadProperty(t *testing.T) {
	knownTables := []string{
		"article_models",
		"user_models",
		"category_models",
		"tag_models",
		"article_tag_models",
		"user_top_article_models",
	}
	actions := []string{"insert", "update", "delete"}

	proptest.Check(t, func(rt *rapid.T) {
		tbl := rapid.SampledFrom(knownTables).Draw(rt, "tbl")
		act := rapid.SampledFrom(actions).Draw(rt, "act")
		pad := rapid.SampledFrom([]string{"", " ", "  "}).Draw(rt, "pad")
		upper := rapid.Bool().Draw(rt, "upper")

		inTbl, inAct := tbl, act
		if upper {
			inTbl = strings.ToUpper(inTbl)
			inAct = strings.ToUpper(inAct)
		}
		events, err := projectionReplayEvents(pad+inTbl+pad, pad+inAct+pad)
		if err != nil || len(events) == 0 {
			rt.Fatalf("known (%s, %s) failed: events=%v err=%v", tbl, act, events, err)
		}
		if tbl == "article_models" {
			want := articlesync.ArticleSearchProjectionArticleUpsert
			if act == "delete" {
				want = articlesync.ArticleSearchProjectionArticleDelete
			}
			if events[0] != want {
				rt.Fatalf("article_models/%s got %s want %s", act, events[0], want)
			}
		}

		// Unknown table must return a real error, not ErrUnsupported.
		unknownTbl := "unknown_" + rapid.StringMatching(`[a-z]{3,10}`).Draw(rt, "unknownTbl")
		if _, uerr := projectionReplayEvents(unknownTbl, act); uerr == nil || errors.Is(uerr, deadletter.ErrUnsupported) {
			rt.Fatalf("unknown table %q expected real error (not ErrUnsupported), got %v", unknownTbl, uerr)
		}

		// Empty-ID payload fails with ErrUnsupported without panicking or cancelling river.
		emptyPayload, _ := json.Marshal(projectionReplayPayload{
			Schema: "blogx", Table: tbl, Action: act, RowCount: 0,
		})
		replayer := NewProjectionReplayer(nil, nil)
		rerr := replayer.Replay(context.Background(), deadletter.Record{
			Stream:      ProjectionStream,
			SourceTable: tbl,
			Action:      act,
			PayloadJSON: string(emptyPayload),
		})
		if !errors.Is(rerr, deadletter.ErrUnsupported) {
			rt.Fatalf("empty-ID payload expected ErrUnsupported, got %v", rerr)
		}

		// Stringified >2^53 IDs round-trip cleanly in projectionReplayPayload.
		id := ctype.NewID(rapid.Uint64Range((1<<53)+1, (1<<62)-1).Draw(rt, "id"))
		raw, err := json.Marshal(projectionReplayPayload{
			Schema: "blogx", Table: tbl, Action: act, RowCount: 1, IDs: []ctype.ID{id},
		})
		if err != nil {
			rt.Fatalf("marshal payload: %v", err)
		}
		if !strings.Contains(string(raw), `"`+id.String()+`"`) {
			rt.Fatalf("payload did not encode ID as JSON string: %s", raw)
		}
		var decoded projectionReplayPayload
		if err := json.Unmarshal(raw, &decoded); err != nil || len(decoded.IDs) != 1 || decoded.IDs[0] != id {
			rt.Fatalf("payload ID round-trip mismatch: got=%+v err=%v want=%s", decoded.IDs, err, id)
		}
	})
}
