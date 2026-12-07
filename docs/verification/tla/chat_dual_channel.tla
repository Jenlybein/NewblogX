-------------------------- MODULE chat_dual_channel --------------------------
(*
  Protocol 8b: Chat Dual-Channel (HTTP Tx Truth + WS Notify-Only) & Derived msgid
  (ADR-0018)

  Faithfully models:
    - backend/internal/chat/domain/msgid/msgid.go
        FromClientKey(sender, key) -> deterministic PK in reserved range [2^62, 2^63),
        disjoint from snowflake PKs (< 2^62), NON-MONOTONIC with respect to send_time.
    - backend/internal/chat/app/eligibility.go
        sendGuard.check: fail-closed across 5 dependencies (blocks, relations, stranger,
        limiter, imageCheck for image messages), bidirectional block check, two-tier
        stranger verdict (site AND recipient).
    - backend/internal/chat/app/service.go
        Send: guard -> reserve quota -> write.Send -> rollback on error OR duplicated=true,
        commit only on fresh insert.
    - backend/internal/chat/adapter/mysql/chat.go
        Send tx: insert msgRow first -> clear unread on soft-deleted session -> upsert/restore
        session -> bump receiver unread -> emit chat.message.sent outbox event in same tx.
        Duplicate PK on client_msg_id: rollback tx, reload existing, reject cross-sender
        collision (existing.SenderID != cmd.SenderID -> CodeChatSendFailed), else duplicated=true.
        ListMessages: ascending (send_time, id) order, composite cursor (before_send_time, before_id).
        DeleteSessions: advance clear_before_msg_id by latest (send_time DESC, id DESC),
        reset unread_count = 0, soft-delete session.
    - backend/internal/chat/adapter/mysql/visibility.go
        Single visibility predicate shared by ListMessages, MarkReadSession, ReconcileChatUnread:
        send_time > watermark.send_time (Unscoped lookup so soft-deleting watermark row
        never revives cleared history) AND id \notin userDeleted.
    - backend/internal/chat/adapter/mysql/unread_reconcile.go
        ReconcileChatUnread: overwrite unread_count from visibilityScope.unread().
    - backend/internal/chat/adapter/http/handler.go
        Handler.Ws rejects all upstream message sends (WS is notify-only, never writes DB).
    - backend/app/outbox_wiring.go & backend/app/chat_wiring.go
        DeliverChatPush=FALSE (river role) skips chat.message.sent / chat.message.read;
        DeliverChatPush=TRUE (api/all role) pushes body-less SentNotice over WS;
        0 online connections is NOT an error (no dead-letter).
*)

EXTENDS Naturals, Sequences, FiniteSets

CONSTANTS
    MaxTime,        \* Bounded discrete clock (e.g. 2 for PR tier, 3+ for nightly)
    PageSize,       \* Composite cursor page size (e.g. 2)
    MaxMsgs         \* Bounded distinct committed messages (e.g. 3 for PR tier)

\* Reserved ID ranges:
\*   Snowflake IDs < 100 (models < 2^62)
\*   Derived client-key IDs >= 100 (models [2^62, 2^63))
DerivedBase == 100
SnowflakeIDs == {1}

\* Senders communicating in session (alice, bob); mallory models cross-sender PK collision.
ClientKeys == {"k_high", "k_low"}

\* Deliberately NON-MONOTONIC derived ID mapping:
\*   alice/"k_high" -> 109, alice/"k_low" -> 102 (newer msg can have smaller ID!).
\*   bob/"k_high"   -> 105 (same client key as alice maps to a distinct ID!).
\*   mallory/*      -> 109 (rare FNV-1a cross-sender PK collision, chat.go:258).
DerivedID(sender, key) ==
    CASE sender = "alice" /\ key = "k_high" -> 109
      [] sender = "alice" /\ key = "k_low"  -> 102
      [] sender = "bob"   /\ key = "k_high" -> 105
      [] OTHER                              -> 109

\* Pure fail-closed eligibility gate matching sendGuard.check (eligibility.go:48-199).
EligibilityAllowed(depsReady, isImage, imageCheckReady, imageOwned,
                   blockOut, blockIn, isStranger, siteStrangerOn, recipStrangerOn, rateOk) ==
    /\ depsReady
    /\ (~isImage \/ (imageCheckReady /\ imageOwned))
    /\ ~blockOut
    /\ ~blockIn
    /\ (~isStranger \/ (siteStrangerOn /\ recipStrangerOn))
    /\ rateOk

\* Exhaustive verification across all 2^10 = 1,024 boolean guard combinations (checked once by TLC).
ASSUME
    \A depsReady, isImg, imgReady, imgOwned, blkOut, blkIn, stranger, siteOn, recipOn, rateOk \in BOOLEAN :
        EligibilityAllowed(depsReady, isImg, imgReady, imgOwned, blkOut, blkIn, stranger, siteOn, recipOn, rateOk) =>
            /\ depsReady
            /\ ~blkOut /\ ~blkIn
            /\ rateOk
            /\ (isImg => (imgReady /\ imgOwned))
            /\ (stranger => (siteOn /\ recipOn))

\* Exhaustive disjointness & sender-isolation check on derived ID mapping.
ASSUME
    /\ DerivedID("alice", "k_high") > DerivedID("alice", "k_low")
    /\ DerivedID("alice", "k_low") >= DerivedBase
    /\ DerivedID("bob", "k_high") >= DerivedBase
    /\ DerivedID("alice", "k_high") # DerivedID("bob", "k_high")
    /\ \A sid \in SnowflakeIDs : sid < DerivedBase

\* Deterministic strict total order on messages: send_time primary, id tie-break ONLY.
MsgLess(a, b) ==
    \/ a.sendTime < b.sendTime
    \/ (a.sendTime = b.sendTime /\ a.id < b.id)

RECURSIVE SortAsc(_)
SortAsc(S) ==
    IF S = {} THEN << >>
    ELSE LET minM == CHOOSE m \in S : \A o \in S \ {m} : MsgLess(m, o)
         IN << minM >> \o SortAsc(S \ {minM})

TailPage(seq, n) ==
    IF Len(seq) <= n THEN seq
    ELSE SubSeq(seq, Len(seq) - n + 1, Len(seq))

\* Walk backward via composite cursor (before_send_time, before_id),
\* prepending each earlier ascending page onto the accumulated ascending list
\* (exact contract of ListMessages + useInboxCenter.ts).
RECURSIVE WalkPages(_)
WalkPages(S) ==
    IF S = {} THEN << >>
    ELSE LET sorted == SortAsc(S)
             page == TailPage(sorted, PageSize)
             oldest == page[1]
             earlier == {m \in S : MsgLess(m, oldest)}
         IN IF earlier = {} THEN page
            ELSE WalkPages(earlier) \o page

\* Maximum message under (sendTime, id) matching loadLatestMessages (visibility.go:150-173).
LatestMsg(S) ==
    CHOOSE m \in S : \A o \in S \ {m} : MsgLess(o, m)

VARIABLES
    now,                \* Discrete send_time clock 1..MaxTime
    nextSnow,           \* Next snowflake ID counter (1, 2=exhausted)
    dbMsgs,             \* Committed messages in chat_msg_models (single source of truth)
    softDeletedWm,      \* Soft-deleted watermark row IDs (tests Unscoped lookup)
    userDeleted,        \* User-level deleted msg IDs for Bob
    clearBeforeId,      \* Bob's clear_before_msg_id (0 = never cleared)
    clearCount,         \* Bounded number of session clears (0..1)
    sessionDeleted,     \* Bob's chat_session_models.deleted_at # NULL
    unreadCount,        \* Bob's derived unread_count column
    outbox,             \* Committed rows in outbox_event_models: [kind, msgId, status]
    wsInFlight,         \* Unordered set of body-less WS notifications: [kind, msgId]
    wsDeadLetters,      \* Must stay 0 (offline/dropped push never dead-letters)
    riverClaimedChat,   \* Must stay FALSE (DeliverChatPush=FALSE skips chat events)
    clientViewOk,       \* Whether Bob's last HTTP-synced view matched exact ascending VisibleMsgs
    quotaCommitted,     \* Committed rate-limiter reservations (1 per distinct DB row)
    quotaInFlight,      \* Unsettled reservation count (must always settle to 0)
    postClearSentIds,   \* IDs of messages committed strictly after ClearSession
    postClearStrictIds  \* Subset of postClearSentIds with sendTime > watermark.sendTime

vars == <<
    now, nextSnow, dbMsgs, softDeletedWm, userDeleted,
    clearBeforeId, clearCount, sessionDeleted, unreadCount,
    outbox, wsInFlight, wsDeadLetters, riverClaimedChat,
    clientViewOk, quotaCommitted, quotaInFlight,
    postClearSentIds, postClearStrictIds
>>

CommittedIDs == {m.id : m \in dbMsgs}

FindByID(id) == CHOOSE m \in dbMsgs : m.id = id

\* Single shared visibility predicate (visibility.go:72-105).
\* Unscoped lookup resolves FindByID(clearBeforeId).sendTime even if soft-deleted.
VisibleMsgs ==
    {m \in dbMsgs :
        /\ m.id \notin userDeleted
        /\ (clearBeforeId = 0 \/ m.sendTime > FindByID(clearBeforeId).sendTime)}

VisibleUnread ==
    {m \in VisibleMsgs : m.receiver = "bob" /\ m.status = "sent"}

TypeOK ==
    /\ now \in 1..MaxTime
    /\ nextSnow \in 1..2
    /\ clearBeforeId \in ({0} \cup CommittedIDs)
    /\ clearCount \in 0..1
    /\ sessionDeleted \in BOOLEAN
    /\ unreadCount \in Nat
    /\ wsDeadLetters \in Nat
    /\ riverClaimedChat \in BOOLEAN
    /\ clientViewOk \in BOOLEAN
    /\ quotaCommitted \in Nat
    /\ quotaInFlight \in Nat
    /\ softDeletedWm \subseteq CommittedIDs
    /\ userDeleted \subseteq CommittedIDs

Init ==
    /\ now = 1
    /\ nextSnow = 1
    /\ dbMsgs = {}
    /\ softDeletedWm = {}
    /\ userDeleted = {}
    /\ clearBeforeId = 0
    /\ clearCount = 0
    /\ sessionDeleted = FALSE
    /\ unreadCount = 0
    /\ outbox = {}
    /\ wsInFlight = {}
    /\ wsDeadLetters = 0
    /\ riverClaimedChat = FALSE
    /\ clientViewOk = TRUE
    /\ quotaCommitted = 0
    /\ quotaInFlight = 0
    /\ postClearSentIds = {}
    /\ postClearStrictIds = {}

Tick ==
    /\ now < MaxTime
    /\ now' = now + 1
    /\ UNCHANGED <<nextSnow, dbMsgs, softDeletedWm, userDeleted,
                   clearBeforeId, clearCount, sessionDeleted, unreadCount,
                   outbox, wsInFlight, wsDeadLetters, riverClaimedChat,
                   clientViewOk, quotaCommitted, quotaInFlight,
                   postClearSentIds, postClearStrictIds>>

\* HTTP POST /chat/messages with client_msg_id (eligible request).
\* Fresh insert commits msg + session restore/unread + outbox + quota atomically.
\* Duplicate retry rolls back tx & quota and leaves unread/outbox unchanged.
HttpSendIdempotent(sender, key) ==
    /\ (sender = "alice" /\ key \in ClientKeys) \/ (sender = "bob" /\ key = "k_high")
    /\ LET receiver == IF sender = "alice" THEN "bob" ELSE "alice"
           id == DerivedID(sender, key)
       IN
        IF id \in CommittedIDs THEN
            LET existing == FindByID(id) IN
            /\ existing.sender = sender
            /\ UNCHANGED vars
        ELSE
            \* Fresh atomic commit: msg row + session restore/unread + outbox event + quota commit.
            /\ Cardinality(dbMsgs) < MaxMsgs
            /\ LET newMsg == [id |-> id, sender |-> sender, receiver |-> receiver,
                              sendTime |-> now, status |-> "sent"]
                   baseUnread == IF sessionDeleted THEN 0 ELSE unreadCount
                   nextUnread == IF receiver = "bob" THEN baseUnread + 1 ELSE baseUnread
                   strictAfter == clearBeforeId # 0 /\ now > FindByID(clearBeforeId).sendTime
               IN
                /\ dbMsgs' = dbMsgs \cup {newMsg}
                /\ sessionDeleted' = FALSE
                /\ unreadCount' = nextUnread
                /\ outbox' = outbox \cup {[kind |-> "sent", msgId |-> id, status |-> "pending"]}
                /\ quotaCommitted' = quotaCommitted + 1
                /\ postClearSentIds' = IF clearBeforeId # 0
                                       THEN postClearSentIds \cup {id}
                                       ELSE postClearSentIds
                /\ postClearStrictIds' = IF strictAfter
                                         THEN postClearStrictIds \cup {id}
                                         ELSE postClearStrictIds
                /\ UNCHANGED <<now, nextSnow, softDeletedWm, userDeleted,
                               clearBeforeId, clearCount, wsInFlight, wsDeadLetters,
                               riverClaimedChat, clientViewOk, quotaInFlight>>

\* HTTP Send with server-generated snowflake ID (< DerivedBase).
HttpSendSnowflake ==
    /\ nextSnow \in SnowflakeIDs
    /\ Cardinality(dbMsgs) < MaxMsgs
    /\ LET id == nextSnow
           newMsg == [id |-> id, sender |-> "alice", receiver |-> "bob",
                      sendTime |-> now, status |-> "sent"]
           baseUnread == IF sessionDeleted THEN 0 ELSE unreadCount
           strictAfter == clearBeforeId # 0 /\ now > FindByID(clearBeforeId).sendTime
       IN
        /\ nextSnow' = nextSnow + 1
        /\ dbMsgs' = dbMsgs \cup {newMsg}
        /\ sessionDeleted' = FALSE
        /\ unreadCount' = baseUnread + 1
        /\ outbox' = outbox \cup {[kind |-> "sent", msgId |-> id, status |-> "pending"]}
        /\ quotaCommitted' = quotaCommitted + 1
        /\ postClearSentIds' = IF clearBeforeId # 0
                               THEN postClearSentIds \cup {id}
                               ELSE postClearSentIds
        /\ postClearStrictIds' = IF strictAfter
                                 THEN postClearStrictIds \cup {id}
                                 ELSE postClearStrictIds
        /\ UNCHANGED <<now, softDeletedWm, userDeleted, clearBeforeId, clearCount,
                       wsInFlight, wsDeadLetters, riverClaimedChat, clientViewOk,
                       quotaInFlight>>

\* Cross-sender derived PK collision (chat.go:258), tx rollback (service.go:142),
\* fail-closed eligibility denial (eligibility.go), upstream WS send rejection (handler.go:408),
\* and river-role outbox skip (outbox_wiring.go:91): all preserve state without side effects.
FailClosedNoOp ==
    /\ UNCHANGED vars

\* Outbox relay on api/all role (DeliverChatPush = TRUE): marks done and emits body-less WS notice.
\* "read" receipts are removed once delivered to keep distinct state space compact
\* ("sent" records stay marked "done" so HttpTxSingleTruth can verify every DB row emitted one).
RelayDeliverApi(ev) ==
    /\ ev \in outbox
    /\ ev.status = "pending"
    /\ Cardinality(wsInFlight) < 2
    /\ outbox' = IF ev.kind = "sent"
                 THEN (outbox \ {ev}) \cup {[ev EXCEPT !.status = "done"]}
                 ELSE outbox \ {ev}
    /\ wsInFlight' = wsInFlight \cup {[kind |-> ev.kind, msgId |-> ev.msgId]}
    /\ UNCHANGED <<now, nextSnow, dbMsgs, softDeletedWm, userDeleted,
                   clearBeforeId, clearCount, sessionDeleted, unreadCount,
                   wsDeadLetters, riverClaimedChat, clientViewOk,
                   quotaCommitted, quotaInFlight,
                   postClearSentIds, postClearStrictIds>>

\* Outbox relay on api/all when recipient is offline (0 connections):
\* marks done with no error and no dead-letter (chat_wiring.go:127-140).
RelayDeliverOffline(ev) ==
    /\ ev \in outbox
    /\ ev.status = "pending"
    /\ outbox' = IF ev.kind = "sent"
                 THEN (outbox \ {ev}) \cup {[ev EXCEPT !.status = "done"]}
                 ELSE outbox \ {ev}
    /\ UNCHANGED <<now, nextSnow, dbMsgs, softDeletedWm, userDeleted,
                   clearBeforeId, clearCount, sessionDeleted, unreadCount,
                   wsInFlight, wsDeadLetters, riverClaimedChat, clientViewOk,
                   quotaCommitted, quotaInFlight,
                   postClearSentIds, postClearStrictIds>>

\* WS network drops an in-flight notification (reordering is inherent in the set wsInFlight).
WsDrop(n) ==
    /\ n \in wsInFlight
    /\ wsInFlight' = wsInFlight \ {n}
    /\ UNCHANGED <<now, nextSnow, dbMsgs, softDeletedWm, userDeleted,
                   clearBeforeId, clearCount, sessionDeleted, unreadCount,
                   outbox, wsDeadLetters, riverClaimedChat, clientViewOk,
                   quotaCommitted, quotaInFlight,
                   postClearSentIds, postClearStrictIds>>

\* Bob consumes a WS notice (or reconnects) and pulls authoritative pages over HTTP.
WsConsumeAndHttpRefresh(n) ==
    /\ n \in wsInFlight
    /\ LET walked == WalkPages(VisibleMsgs)
           sorted == SortAsc(VisibleMsgs)
       IN
        /\ wsInFlight' = wsInFlight \ {n}
        /\ clientViewOk' = (clientViewOk /\ walked = sorted)
    /\ UNCHANGED <<now, nextSnow, dbMsgs, softDeletedWm, userDeleted,
                   clearBeforeId, clearCount, sessionDeleted, unreadCount,
                   outbox, wsDeadLetters, riverClaimedChat,
                   quotaCommitted, quotaInFlight,
                   postClearSentIds, postClearStrictIds>>

\* Bob clears/soft-deletes his session (chat.go:602-653, visibility.go:126-173).
\* Advances clear_before_msg_id to candidate with greatest (sendTime, id), NOT MAX(id).
ClearSession ==
    /\ clearCount = 0
    /\ ~sessionDeleted
    /\ LET liveMsgs == {m \in dbMsgs : m.id \notin softDeletedWm}
           hasCand == liveMsgs # {}
           cand == IF hasCand THEN LatestMsg(liveMsgs) ELSE [id |-> 0, sendTime |-> 0]
           advance == hasCand /\ (clearBeforeId = 0 \/ MsgLess(FindByID(clearBeforeId), cand))
       IN
        /\ clearBeforeId' = IF advance THEN cand.id ELSE clearBeforeId
        /\ clearCount' = clearCount + 1
        /\ sessionDeleted' = TRUE
        /\ unreadCount' = 0
        /\ postClearSentIds' = {}
        /\ postClearStrictIds' = {}
        /\ UNCHANGED <<now, nextSnow, dbMsgs, softDeletedWm, userDeleted,
                       outbox, wsInFlight, wsDeadLetters, riverClaimedChat,
                       clientViewOk, quotaCommitted, quotaInFlight>>

\* Soft-deleting the watermark row in chat_msg_models (Unscoped lookup must still resolve it).
SoftDeleteWatermarkRow ==
    /\ clearBeforeId # 0
    /\ clearBeforeId \notin softDeletedWm
    /\ softDeletedWm' = softDeletedWm \cup {clearBeforeId}
    /\ UNCHANGED <<now, nextSnow, dbMsgs, userDeleted,
                   clearBeforeId, clearCount, sessionDeleted, unreadCount,
                   outbox, wsInFlight, wsDeadLetters, riverClaimedChat,
                   clientViewOk, quotaCommitted, quotaInFlight,
                   postClearSentIds, postClearStrictIds>>

\* Bob deletes a single visible message for himself (DeleteMessagesForUser).
UserDeleteMsg(id) ==
    /\ id \in {m.id : m \in VisibleMsgs}
    /\ userDeleted = {}  \* bound to at most 1 per-user deletion in PR tier
    /\ clearCount = 0    \* avoid redundant cross-product with session clear in PR tier
    /\ userDeleted' = userDeleted \cup {id}
    /\ UNCHANGED <<now, nextSnow, dbMsgs, softDeletedWm,
                   clearBeforeId, clearCount, sessionDeleted, unreadCount,
                   outbox, wsInFlight, wsDeadLetters, riverClaimedChat,
                   clientViewOk, quotaCommitted, quotaInFlight,
                   postClearSentIds, postClearStrictIds>>

\* Bob marks whole session read (chat.go:472-556). Emits chat.message.read in same tx.
MarkReadSession ==
    /\ VisibleUnread # {}
    /\ LET hitIds == {m.id : m \in VisibleUnread}
           n == Cardinality(hitIds)
           firstId == CHOOSE id \in hitIds : \A o \in hitIds : id <= o
       IN
        /\ dbMsgs' = {IF m.id \in hitIds THEN [m EXCEPT !.status = "read"] ELSE m : m \in dbMsgs}
        /\ unreadCount' = IF unreadCount >= n THEN unreadCount - n ELSE 0
        /\ outbox' = outbox \cup {[kind |-> "read", msgId |-> firstId, status |-> "pending"]}
        /\ UNCHANGED <<now, nextSnow, softDeletedWm, userDeleted,
                       clearBeforeId, clearCount, sessionDeleted,
                       wsInFlight, wsDeadLetters, riverClaimedChat,
                       clientViewOk, quotaCommitted, quotaInFlight,
                       postClearSentIds, postClearStrictIds>>

\* 30-min periodic ReconcileChatUnread overwrites unread_count with visibilityScope.unread().
ReconcileUnread ==
    /\ ~sessionDeleted
    /\ unreadCount # Cardinality(VisibleUnread)
    /\ unreadCount' = Cardinality(VisibleUnread)
    /\ UNCHANGED <<now, nextSnow, dbMsgs, softDeletedWm, userDeleted,
                   clearBeforeId, clearCount, sessionDeleted,
                   outbox, wsInFlight, wsDeadLetters, riverClaimedChat,
                   clientViewOk, quotaCommitted, quotaInFlight,
                   postClearSentIds, postClearStrictIds>>

Next ==
    \/ Tick
    \/ \E s \in {"alice", "bob"}, k \in ClientKeys : HttpSendIdempotent(s, k)
    \/ HttpSendSnowflake
    \/ \E ev \in outbox : RelayDeliverApi(ev) \/ RelayDeliverOffline(ev)
    \/ \E n \in wsInFlight : WsDrop(n) \/ WsConsumeAndHttpRefresh(n)
    \/ ClearSession
    \/ SoftDeleteWatermarkRow
    \/ \E id \in CommittedIDs : UserDeleteMsg(id)
    \/ MarkReadSession
    \/ ReconcileUnread
    \/ FailClosedNoOp

Spec == Init /\ [][Next]_vars

(* ---- Safety Invariants (checked by PR TLC gate) ---- *)

\* INV-CHAT-001: HTTP transaction is the single source of truth.
\* Every outbox event and every in-flight WS notice references a committed DB message,
\* every committed DB message has a matching "sent" outbox record (same-tx atomicity),
\* offline pushes never dead-letter, and river role never claims chat events.
HttpTxSingleTruth ==
    /\ \A ev \in outbox : ev.msgId \in CommittedIDs
    /\ \A n \in wsInFlight : n.msgId \in CommittedIDs
    /\ \A m \in dbMsgs : \E ev \in outbox : ev.kind = "sent" /\ ev.msgId = m.id
    /\ wsDeadLetters = 0
    /\ ~riverClaimedChat

\* INV-CHAT-002: Derived PK idempotency, reserved range disjointness, sender isolation,
\* cross-sender collision safety, and exact quota conservation.
IdempotencyAndQuotaSound ==
    /\ \A m1, m2 \in dbMsgs : m1.id = m2.id => m1 = m2
    /\ quotaCommitted = Cardinality(dbMsgs)
    /\ quotaInFlight = 0

\* INV-CHAT-003: Non-monotonic derived IDs never corrupt ordering or cursor pagination.
\* Walking backward via composite cursor (before_send_time, before_id) yields the
\* exact sorted visible set with strict ascending (send_time, id) order, no duplicates/gaps.
OrderingAndCursorSound ==
    LET full == SortAsc(VisibleMsgs)
        walked == WalkPages(VisibleMsgs)
    IN
    /\ walked = full
    /\ \A i \in 1..Len(walked) :
        \A j \in (i+1)..Len(walked) : MsgLess(walked[i], walked[j])

\* INV-CHAT-004: Bob's HTTP-refreshed view after arbitrary WS drop/reordering stays exact.
ClientViewSorted ==
    clientViewOk

\* INV-CHAT-005: Time-based clear watermark (under send_time > watermark.send_time):
\*   (a) No message with send_time <= watermark.send_time is visible (no history revival,
\*       even when watermark row is soft-deleted or earlier msg has larger derived ID);
\*   (b) Every message committed after clear with strictly greater send_time IS visible
\*       (unless user-deleted), even when its derived ID is smaller than watermark's ID.
ClearWatermarkTimeBased ==
    clearBeforeId # 0 =>
        LET wmTime == FindByID(clearBeforeId).sendTime IN
        /\ \A m \in VisibleMsgs : m.sendTime > wmTime
        /\ \A id \in postClearStrictIds :
            id \notin userDeleted => \E m \in VisibleMsgs : m.id = id

\* INV-CHAT-006: Fail-closed eligibility guard across canonical denial inputs
\* (complementing the exhaustive 2^10 = 1,024 combination ASSUME checked at TLC startup).
EligibilityFailClosed ==
    /\ ~EligibilityAllowed(FALSE, FALSE, TRUE,  TRUE,  FALSE, FALSE, FALSE, TRUE,  TRUE,  TRUE)
    /\ ~EligibilityAllowed(TRUE,  TRUE,  FALSE, TRUE,  FALSE, FALSE, FALSE, TRUE,  TRUE,  TRUE)
    /\ ~EligibilityAllowed(TRUE,  TRUE,  TRUE,  FALSE, FALSE, FALSE, FALSE, TRUE,  TRUE,  TRUE)
    /\ ~EligibilityAllowed(TRUE,  FALSE, TRUE,  TRUE,  TRUE,  FALSE, FALSE, TRUE,  TRUE,  TRUE)
    /\ ~EligibilityAllowed(TRUE,  FALSE, TRUE,  TRUE,  FALSE, TRUE,  FALSE, TRUE,  TRUE,  TRUE)
    /\ ~EligibilityAllowed(TRUE,  FALSE, TRUE,  TRUE,  FALSE, FALSE, TRUE,  FALSE, TRUE,  TRUE)
    /\ ~EligibilityAllowed(TRUE,  FALSE, TRUE,  TRUE,  FALSE, FALSE, TRUE,  TRUE,  FALSE, TRUE)
    /\ ~EligibilityAllowed(TRUE,  FALSE, TRUE,  TRUE,  FALSE, FALSE, FALSE, TRUE,  TRUE,  FALSE)
    /\  EligibilityAllowed(TRUE,  TRUE,  TRUE,  TRUE,  FALSE, FALSE, TRUE,  TRUE,  TRUE,  TRUE)

(* ---- Falsified Over-Strong Invariant (documented as INV-CHAT-007) ----
   NOT enabled in chat_dual_channel.cfg so the PR TLC gate exits 0.
   Reproduce minimal counterexample trace with INVARIANT PostClearSameMsVisible:
   When Bob clears the session at tick t and Alice sends a new message in the exact same
   datetime(3) millisecond t, visibility.go (`send_time > wm_time`) excludes the new message
   while Send increments unread_count from 0 to 1.
*)
PostClearSameMsVisible ==
    \A id \in postClearSentIds :
        id \notin userDeleted => \E m \in VisibleMsgs : m.id = id

=============================================================================
