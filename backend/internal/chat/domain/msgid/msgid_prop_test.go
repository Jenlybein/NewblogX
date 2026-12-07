package msgid_test

import (
	"testing"

	"pgregory.net/rapid"

	"myblogx/internal/chat/domain/msgid"
	"myblogx/internal/kernel/ctype"
	"myblogx/internal/testkit/proptest"
)

const (
	reservedRangeStart uint64 = 1 << 62
	reservedRangeEnd   uint64 = 1 << 63
)

// TestFromClientKeyProtocolCrossCheckProperty cross-checks chat_dual_channel.tla
// (BUG-122 / BUG-123): FromClientKey is deterministic, non-zero, always lands in
// the reserved range [2^62, 2^63) disjoint from snowflake IDs (< 2^62), isolates
// distinct senders sharing the same client key, and isolates distinct keys for
// the same sender.
func TestFromClientKeyProtocolCrossCheckProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		s1 := ctype.NewID(rapid.Uint64Range(1, (1<<54)+1000).Draw(rt, "s1"))
		s2 := ctype.NewID(rapid.Uint64Range(1, (1<<54)+1000).Draw(rt, "s2"))
		k1 := rapid.StringMatching(`[a-zA-Z0-9_-]{1,48}`).Draw(rt, "k1")
		k2 := rapid.StringMatching(`[a-zA-Z0-9_-]{1,48}`).Draw(rt, "k2")

		id1 := msgid.FromClientKey(s1, k1)
		id1Again := msgid.FromClientKey(s1, k1)

		if id1.IsZero() {
			rt.Fatalf("FromClientKey(%s, %q) returned zero ID", s1, k1)
		}
		if id1 != id1Again {
			rt.Fatalf("FromClientKey not deterministic: %s vs %s", id1, id1Again)
		}
		v1 := id1.Uint64()
		if v1 < reservedRangeStart || v1 >= reservedRangeEnd {
			rt.Fatalf("derived ID %d outside reserved [2^62, 2^63) range (risks colliding with snowflake IDs)", v1)
		}

		if s1 != s2 {
			otherSender := msgid.FromClientKey(s2, k1)
			if otherSender == id1 {
				rt.Fatalf("cross-sender collision for key %q: s1=%s s2=%s id=%s", k1, s1, s2, id1)
			}
		}
		if k1 != k2 {
			otherKey := msgid.FromClientKey(s1, k2)
			if otherKey == id1 {
				rt.Fatalf("same-sender collision for keys %q and %q: id=%s", k1, k2, id1)
			}
		}
	})
}
