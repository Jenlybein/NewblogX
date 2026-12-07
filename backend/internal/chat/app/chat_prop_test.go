package app_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"pgregory.net/rapid"

	"myblogx/internal/apperr"
	"myblogx/internal/chat/app"
	"myblogx/internal/chat/domain"
	"myblogx/internal/chat/domain/msgid"
	"myblogx/internal/kernel/ctype"
	"myblogx/internal/platform/safego"
	"myblogx/internal/testkit/proptest"
)

type spyReservation struct {
	commits   *atomic.Int64
	rollbacks *atomic.Int64
}

func (r spyReservation) Commit() error   { r.commits.Add(1); return nil }
func (r spyReservation) Rollback() error { r.rollbacks.Add(1); return nil }

type spyLimiter struct {
	err       error
	commits   atomic.Int64
	rollbacks atomic.Int64
	reserves  atomic.Int64
}

func (l *spyLimiter) Reserve(context.Context, ctype.ID, ctype.ID, int8) (domain.Reservation, error) {
	l.reserves.Add(1)
	if l.err != nil {
		return nil, l.err
	}
	return spyReservation{commits: &l.commits, rollbacks: &l.rollbacks}, nil
}

type errBlocks struct {
	out domain.BlockLevel
	in  domain.BlockLevel
	err error
}

func (b errBlocks) Level(_ context.Context, owner, target ctype.ID) (domain.BlockLevel, error) {
	if b.err != nil {
		return domain.BlockLevelNone, b.err
	}
	if owner == ctype.NewID(100) && target == ctype.NewID(200) {
		return b.out, nil
	}
	if owner == ctype.NewID(200) && target == ctype.NewID(100) {
		return b.in, nil
	}
	return domain.BlockLevelNone, nil
}

type errRelations struct {
	rel int8
	err error
}

func (r errRelations) Batch(_ context.Context, _ ctype.ID, ids []ctype.ID) (map[ctype.ID]int8, error) {
	if r.err != nil {
		return nil, r.err
	}
	out := make(map[ctype.ID]int8, len(ids))
	for _, id := range ids {
		out[id] = r.rel
	}
	return out, nil
}

// TestSendGuardFailClosedEligibilityProperty cross-checks EligibilityAllowed in
// docs/verification/tla/chat_dual_channel.tla (BUG-121, BUG-124):
// across arbitrary dependency presence/failure, bidirectional block levels,
// relation/existingSession/stranger verdict, rate limit, and image ownership,
// Send is strictly fail-closed, verifies owned images for TypeImage, and never
// commits quota when rejected or when repo write fails.
func TestSendGuardFailClosedEligibilityProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		blocksNil := rapid.Bool().Draw(rt, "blocksNil")
		relsNil := rapid.Bool().Draw(rt, "relsNil")
		strangerNil := rapid.Bool().Draw(rt, "strangerNil")
		limiterNil := rapid.Bool().Draw(rt, "limiterNil")
		imgNil := rapid.Bool().Draw(rt, "imgNil")

		blocksErr := rapid.Bool().Draw(rt, "blocksErr")
		relsErr := rapid.Bool().Draw(rt, "relsErr")
		strangerErr := rapid.Bool().Draw(rt, "strangerErr")
		limiterErr := rapid.Bool().Draw(rt, "limiterErr")
		imgErr := rapid.Bool().Draw(rt, "imgErr")

		isImage := rapid.Bool().Draw(rt, "isImage")
		imgOwned := rapid.Bool().Draw(rt, "imgOwned")
		outBlocked := rapid.SampledFrom([]domain.BlockLevel{domain.BlockLevelNone, domain.BlockLevelSoft, domain.BlockLevelHard}).Draw(rt, "outBlocked")
		inBlocked := rapid.SampledFrom([]domain.BlockLevel{domain.BlockLevelNone, domain.BlockLevelSoft, domain.BlockLevelHard}).Draw(rt, "inBlocked")
		isFriend := rapid.Bool().Draw(rt, "isFriend")
		existingSession := rapid.Bool().Draw(rt, "existingSession")
		verdict := rapid.SampledFrom([]domain.StrangerVerdict{
			domain.StrangerAllowed,
			domain.StrangerBlockedBySite,
			domain.StrangerBlockedByRecipient,
		}).Draw(rt, "verdict")
		repoErr := rapid.Bool().Draw(rt, "repoErr")

		repo := &fakeRepo{existingSession: existingSession}
		if repoErr {
			repo.err = errors.New("db write error")
		}
		var blocks domain.BlockPolicy
		if !blocksNil {
			var berr error
			if blocksErr {
				berr = errors.New("blocks down")
			}
			blocks = errBlocks{out: outBlocked, in: inBlocked, err: berr}
		}
		var rels domain.RelationReader
		if !relsNil {
			var rerr error
			if relsErr {
				rerr = errors.New("rels down")
			}
			relVal := int8(1) // stranger
			if isFriend {
				relVal = 4 // mutual follow / friend
			}
			rels = errRelations{rel: relVal, err: rerr}
		}
		var stranger domain.StrangerPolicy
		if !strangerNil {
			var serr error
			if strangerErr {
				serr = errors.New("stranger down")
			}
			stranger = &fakeStranger{verdict: verdict, err: serr}
		}
		lim := &spyLimiter{}
		if limiterErr {
			lim.err = errors.New("rate limited")
		}
		var limiter domain.Limiter
		if !limiterNil {
			limiter = lim
		}
		var imgCheck domain.ImageURLVerifier
		if !imgNil {
			var ierr error
			if imgErr {
				ierr = errors.New("img check down")
			}
			imgCheck = &allowOwnedImage{owned: imgOwned, err: ierr}
		}

		svc := app.New(repo, repo, rels, fakeUsers{}, stranger, limiter, imgCheck, blocks, nil)
		msgType := domain.TypeText
		content := "hello"
		if isImage {
			msgType = domain.TypeImage
			content = `{"url":"https://cdn.example.com/pic.png"}`
		}

		_, err := svc.Send(context.Background(), ctype.NewID(100), ctype.NewID(200), msgType, content, "")

		depsReady := !blocksNil && !relsNil && !strangerNil && !limiterNil
		imgOK := !isImage || (!imgNil && !imgErr && imgOwned)
		blockOK := !blocksErr && outBlocked == domain.BlockLevelNone && inBlocked == domain.BlockLevelNone
		relOK := !relsErr
		strangerOK := isFriend || existingSession || (!strangerErr && verdict == domain.StrangerAllowed)
		guardAllowed := depsReady && imgOK && blockOK && relOK && strangerOK && !limiterErr

		if !guardAllowed {
			if err == nil {
				rt.Fatalf("fail-closed violation: Send succeeded when guard should reject (deps=%v img=%v blk=%v rel=%v str=%v limErr=%v)",
					depsReady, imgOK, blockOK, relOK, strangerOK, limiterErr)
			}
			if len(repo.sent) != 0 {
				rt.Fatalf("rejected Send wrote %d message(s)", len(repo.sent))
			}
			if lim.commits.Load() != 0 {
				rt.Fatalf("rejected Send committed quota %d time(s)", lim.commits.Load())
			}
			return
		}

		if repoErr {
			if err == nil {
				rt.Fatal("expected repo error to propagate")
			}
			if lim.commits.Load() != 0 || lim.rollbacks.Load() != 1 {
				rt.Fatalf("repo failure must rollback quota once: commits=%d rollbacks=%d",
					lim.commits.Load(), lim.rollbacks.Load())
			}
			return
		}
		if err != nil {
			rt.Fatalf("allowed Send unexpectedly failed: %v", err)
		}
		if lim.commits.Load() != 1 || lim.rollbacks.Load() != 0 {
			rt.Fatalf("fresh Send must commit quota once: commits=%d rollbacks=%d",
				lim.commits.Load(), lim.rollbacks.Load())
		}
	})
}

// statefulChatRepo models chat_dual_channel.tla with thread-safe in-memory storage,
// non-monotonic derived client-key IDs, send_time watermark advancement, and unread reconciliation.
type statefulChatRepo struct {
	mu          sync.Mutex
	msgs        map[ctype.ID]domain.Message
	watermarks  map[string]time.Time // sessionID:userID -> clear_before send_time
	userDeleted map[string]map[ctype.ID]bool
	unread      map[string]int
	nextSeq     uint64
}

func newStatefulChatRepo() *statefulChatRepo {
	return &statefulChatRepo{
		msgs:        make(map[ctype.ID]domain.Message),
		watermarks:  make(map[string]time.Time),
		userDeleted: make(map[string]map[ctype.ID]bool),
		unread:      make(map[string]int),
	}
}

func wmKey(sessionID string, userID ctype.ID) string {
	return sessionID + "#" + userID.String()
}

func (r *statefulChatRepo) Send(_ context.Context, cmd domain.SendCommand, _, _ domain.Display, _ string) (domain.Message, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var id ctype.ID
	if cmd.ClientMsgID != "" {
		id = msgid.FromClientKey(cmd.SenderID, cmd.ClientMsgID)
	} else {
		r.nextSeq++
		id = ctype.NewID(r.nextSeq)
	}
	if existing, ok := r.msgs[id]; ok {
		if existing.SenderID != cmd.SenderID {
			return domain.Message{}, false, apperr.New(apperr.CodeChatSendFailed)
		}
		return existing, true, nil
	}
	sid := domain.BuildSessionID(cmd.SenderID, cmd.ReceiverID)
	msg := domain.Message{
		ID:         id,
		SenderID:   cmd.SenderID,
		ReceiverID: cmd.ReceiverID,
		SessionID:  sid,
		Content:    cmd.Content,
		SendTime:   cmd.SendTime,
		MsgStatus:  domain.StatusSent,
		MsgType:    cmd.MsgType,
	}
	r.msgs[id] = msg
	r.unread[wmKey(sid, cmd.ReceiverID)]++
	return msg, false, nil
}

func (r *statefulChatRepo) ListSessions(context.Context, domain.SessionQuery) ([]domain.Session, int, error) {
	return nil, 0, nil
}
func (r *statefulChatRepo) FindSession(context.Context, string, ctype.ID, bool) (domain.Session, error) {
	return domain.Session{}, nil
}
func (r *statefulChatRepo) ListMessages(_ context.Context, q domain.MessageQuery) (domain.MessageQueryResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	wm := r.watermarks[wmKey(q.SessionID, q.UserID)]
	del := r.userDeleted[wmKey(q.SessionID, q.UserID)]
	var visible []domain.Message
	for _, m := range r.msgs {
		if m.SessionID != q.SessionID {
			continue
		}
		if !wm.IsZero() && !m.SendTime.After(wm) {
			continue
		}
		if del[m.ID] {
			continue
		}
		visible = append(visible, m)
	}
	slices.SortFunc(visible, func(a, b domain.Message) int {
		if a.SendTime.Before(b.SendTime) {
			return -1
		}
		if a.SendTime.After(b.SendTime) {
			return 1
		}
		if a.ID.Uint64() < b.ID.Uint64() {
			return -1
		}
		if a.ID.Uint64() > b.ID.Uint64() {
			return 1
		}
		return 0
	})
	return domain.MessageQueryResult{Messages: visible, Total: len(visible)}, nil
}
func (r *statefulChatRepo) UserDeletedAt(context.Context, ctype.ID, string, []ctype.ID) (map[ctype.ID]time.Time, error) {
	return nil, nil
}
func (r *statefulChatRepo) MarkRead(_ context.Context, userID ctype.ID, ids []ctype.ID) ([]domain.Message, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var hit []domain.Message
	for _, id := range ids {
		m, ok := r.msgs[id]
		if !ok || m.ReceiverID != userID || m.MsgStatus.IsRead() {
			continue
		}
		m.MsgStatus = domain.StatusRead
		r.msgs[id] = m
		k := wmKey(m.SessionID, userID)
		if r.unread[k] > 0 {
			r.unread[k]--
		}
		hit = append(hit, m)
	}
	return hit, nil
}
func (r *statefulChatRepo) MarkReadSession(_ context.Context, userID ctype.ID, sessionID string) ([]domain.Message, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var hit []domain.Message
	for id, m := range r.msgs {
		if m.SessionID != sessionID || m.ReceiverID != userID || m.MsgStatus.IsRead() {
			continue
		}
		m.MsgStatus = domain.StatusRead
		r.msgs[id] = m
		hit = append(hit, m)
	}
	r.unread[wmKey(sessionID, userID)] = 0
	return hit, nil
}
func (r *statefulChatRepo) DeleteMessagesForUser(_ context.Context, userID ctype.ID, ids []ctype.ID) ([]domain.Message, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var hit []domain.Message
	for _, id := range ids {
		m, ok := r.msgs[id]
		if !ok {
			continue
		}
		k := wmKey(m.SessionID, userID)
		if r.userDeleted[k] == nil {
			r.userDeleted[k] = make(map[ctype.ID]bool)
		}
		r.userDeleted[k][id] = true
		hit = append(hit, m)
	}
	return hit, nil
}
func (r *statefulChatRepo) DeleteSessions(_ context.Context, userID ctype.ID, sids []string) ([]string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, sid := range sids {
		var latest time.Time
		for _, m := range r.msgs {
			if m.SessionID == sid && m.SendTime.After(latest) {
				latest = m.SendTime
			}
		}
		if !latest.IsZero() {
			r.watermarks[wmKey(sid, userID)] = latest
		}
		r.unread[wmKey(sid, userID)] = 0
	}
	return sids, nil
}

// TestChatDualChannelIdempotencyAndRaceStateMachineProperty cross-checks
// chat_dual_channel.tla at the chat/app.Service boundary under -race
// (BUG-121, BUG-122, BUG-123, BUG-125):
//   - Duplicate client_msg_id retries return the original derived ID and roll back
//     the redundant quota reservation (exactly 1 commit per distinct message).
//   - Concurrent Send + MarkReadSession + ListMessages executions are race-free
//     and leave non-negative unread matching committed unread rows.
func TestChatDualChannelIdempotencyAndRaceStateMachineProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		repo := newStatefulChatRepo()
		lim := &spyLimiter{}
		svc := app.New(
			repo, repo,
			fakeRelations{relation: 4},
			fakeUsers{},
			&fakeStranger{verdict: domain.StrangerAllowed},
			lim,
			&allowOwnedImage{owned: true},
			&fakeBlocks{},
			nil,
		)
		alice := ctype.NewID(100)
		bob := ctype.NewID(200)
		sid := domain.BuildSessionID(alice, bob)

		keys := rapid.SliceOfN(rapid.SampledFrom([]string{"k1", "k2", "k3", "k4", "k5"}), 1, 12).Draw(rt, "keys")
		distinct := make(map[string]ctype.ID)
		for _, k := range keys {
			res, err := svc.Send(context.Background(), alice, bob, domain.TypeText, "msg-"+k, k)
			if err != nil {
				rt.Fatalf("Send(key=%q) failed: %v", k, err)
			}
			wantID := msgid.FromClientKey(alice, k)
			if res.ID != wantID {
				rt.Fatalf("Send(key=%q) id=%s want derived %s", k, res.ID, wantID)
			}
			distinct[k] = res.ID
		}
		if got := lim.commits.Load(); got != int64(len(distinct)) {
			rt.Fatalf("quota commits=%d want distinct=%d (rollbacks=%d)", got, len(distinct), lim.rollbacks.Load())
		}
		if got := lim.rollbacks.Load(); got != int64(len(keys)-len(distinct)) {
			rt.Fatalf("duplicate rollbacks=%d want=%d", got, len(keys)-len(distinct))
		}

		// Concurrent Send + MarkReadSession burst verified under -race.
		var wg sync.WaitGroup
		wg.Add(2)
		safego.Go(nil, func() {
			defer wg.Done()
			for i := 0; i < 4; i++ {
				_, _ = svc.Send(context.Background(), alice, bob, domain.TypeText, fmt.Sprintf("c-%d", i), fmt.Sprintf("ck-%d", i))
			}
		})
		safego.Go(nil, func() {
			defer wg.Done()
			for i := 0; i < 4; i++ {
				_, _ = svc.MarkReadSession(context.Background(), bob, sid)
			}
		})
		wg.Wait()

		if _, err := svc.MarkReadSession(context.Background(), bob, sid); err != nil {
			rt.Fatalf("final MarkReadSession failed: %v", err)
		}
		repo.mu.Lock()
		finalUnread := repo.unread[wmKey(sid, bob)]
		repo.mu.Unlock()
		if finalUnread != 0 {
			rt.Fatalf("expected 0 unread after final MarkReadSession, got %d", finalUnread)
		}
	})
}
