--------------------------- MODULE agent_runhub ---------------------------
(*
  Protocol 4: Agent RunManager, RunHub In-Memory Fanout, Non-Blocking Redis
              Stream XRANGE Catch-Up, Single-User Lock Compare-and-Delete,
              Client Actions Tier 3 Guard & DOM Snapshot Verification (ADR-0038)

  Faithfully models:
    - backend/internal/ai/agent/manager.go
        CreateRun (slot reserve -> user lock -> quota -> CreateRun meta -> wire cancel
        under m.mu -> OpenRun -> safego.Go executeRun);
        Subscribe (subscribe to RunHub FIRST -> non-blocking XRANGE replayMissed ->
        terminal double-check -> select loop with overflow re-subscribe + XRANGE);
        CancelRun (VerifyAccess -> m.mu lookup active/finishing -> cancel under m.mu ->
        orphan-cancel serialization + fresh GetRunMeta re-read);
        batchingEmitter (micro-batched delta buffer, immediate first flush, EmitEvent
        flushes pending delta before structured event, final Flush before terminal);
        deliverToolResult (expectedSnapshotID verification unless Aborted).
    - backend/internal/ai/agent/hub.go
        Bounded non-blocking fanout channel (BufCap = 1 models subscriberBufferSize = 128);
        overflow marks overflowed + closes channel without blocking background runner.
    - backend/internal/platform/redis/redis_ai_run/store.go
        Single-user lock SET NX EX 130s + Lua compare-and-delete (GET == runID => DEL);
        atomic XADD + EXPIRE via TxPipeline (FixStreamTTL); non-blocking XRANGE (> cursor).
    - backend/internal/ai/agent/client_actions.go & frontend/app/composables/useJellyActions.ts
        Tier 2 auto actions vs Tier 3 write actions (dual-end mandatory confirm = TRUE);
        action_id deduplication.
    - backend/internal/ai/agent/dom_policy.go & dom_tools.go
        resolveLatestSnapshot stale rejection; PR #557 EvaluateDOMClickPolicyWithActions
        matrix (like_favorite -> DOMDecisionAuto, readonly shares dom_allowed_actions).
*)

EXTENDS Naturals, Sequences, FiniteSets, TLC

CONSTANTS
    BufCap,             \* Subscriber channel buffer capacity (1 triggers overflow at 2nd event)
    MaxDeltas,          \* Max delta chunks emitted by runner (e.g. 2)
    FixDualTerminal,    \* TRUE = post-fix finishingRuns + fresh GetRunMeta re-read
    FixCancelRace,      \* TRUE = post-fix active.cancel under m.mu + early-cancel check
    FixOverflow,        \* TRUE = post-fix re-subscribe + XRANGE catch-up on overflow
    FixStreamTTL,       \* TRUE = post-fix TxPipeline atomic XAdd + Expire
    FixConfirmDedup     \* TRUE = executeConfirmationCard checks isAlreadyExecuted(actionId)

\* ---- Pure Decision Tables (Exhaustively Checked via ASSUME) ----

Tier2Actions == {"navigate_page", "scroll_to_heading", "set_theme", "open_modal"}
Tier3Actions == {"like_article", "bookmark_article", "follow_author", "create_draft_with_outline"}
AllClientActions == Tier2Actions \cup Tier3Actions

\* Backend client_actions.go: Confirm strictly determined by server tier.
BackendActionConfirm(act) == act \in Tier3Actions

\* Frontend useJellyActions.ts:224 parseJellyUiActionEvent: Tier 3 ALWAYS forced TRUE.
FrontendActionConfirm(act, wireConfirm) ==
    IF act \in Tier3Actions THEN TRUE ELSE wireConfirm

\* Frontend useJellyActions.ts:355 handleUiAction: auto-executes ONLY when confirm=FALSE & not Tier 3.
FrontendAutoExecutes(act, wireConfirm) ==
    ~FrontendActionConfirm(act, wireConfirm) /\ (act \notin Tier3Actions)

\* Exhaustive verification of all 8 whitelisted Client Actions x forged wireConfirm.
ASSUME
    \A act \in AllClientActions, forged \in BOOLEAN :
        /\ (act \in Tier3Actions) =>
            /\ BackendActionConfirm(act)
            /\ FrontendActionConfirm(act, forged)
            /\ ~FrontendAutoExecutes(act, forged)
        /\ (act \in Tier2Actions) => ~BackendActionConfirm(act)

\* Lua compare-and-delete releaseUserLockScript (redis_ai_run/store.go:26-31).
LuaReleaseLock(currentOwner, callerRun) ==
    IF currentOwner = callerRun THEN "none" ELSE currentOwner

ASSUME
    \A owner \in {"none", "r1", "r2"}, caller \in {"r1", "r2"} :
        /\ (owner # caller) => LuaReleaseLock(owner, caller) = owner
        /\ (owner = caller) => LuaReleaseLock(owner, caller) = "none"

\* DOM snapshot validation (dom_tools.go:187-200 & manager.go:102-104).
SnapIDs == {"", "s1", "s2"}

ResolveLatestSnapOk(latest, requested) ==
    (latest # "") /\ (requested # "") /\ (requested = latest)

DeliverToolResultOk(expected, got, aborted) ==
    aborted \/ (expected = "") \/ (got = expected)

ASSUME
    \A latest, req \in SnapIDs, aborted \in BOOLEAN :
        /\ (req = "" \/ req # latest) => ~ResolveLatestSnapOk(latest, req)
        /\ (latest # "") => ResolveLatestSnapOk(latest, latest)
        /\ (~aborted /\ latest # "" /\ req # latest) => ~DeliverToolResultOk(latest, req, aborted)
        /\ aborted => DeliverToolResultOk(latest, req, aborted)

\* Faithful model of backend/internal/ai/agent/dom_policy.go:555-619 (post PR #557).
DOMModes == {"none", "readonly", "full"}
DOMCategories == {"read", "like_favorite", "comment_post", "hard_forbidden"}
DefaultAllowedDOMActions == {"like_favorite"}

EvalDOMClick(mode, allowed, cat) ==
    IF mode = "none" THEN "deny"
    ELSE IF cat = "hard_forbidden" THEN "deny"
    ELSE IF cat = "read" THEN "auto"
    ELSE IF cat \notin allowed THEN "deny"
    ELSE IF cat = "like_favorite" THEN "auto"
    ELSE "confirm"

IsTerminalType(t) == t \in {"done", "error", "canceled"}
IsTerminalStatus(s) == s \in {"done", "error", "canceled"}

CountTerminals(seq) ==
    Cardinality({i \in 1..Len(seq) : IsTerminalType(seq[i])})

\* Append events with index > cursor from stream s into delivered sequence.
RECURSIVE ReplayFrom(_, _, _)
ReplayFrom(s, cur, acc) ==
    IF cur >= Len(s) THEN acc
    ELSE
        LET nextIdx == cur + 1
            ev == [cursor |-> nextIdx, kind |-> s[nextIdx]]
            acc2 == Append(acc, ev)
        IN IF IsTerminalType(s[nextIdx]) THEN acc2
           ELSE ReplayFrom(s, nextIdx, acc2)

HasTerminalDelivered(deliv) ==
    \E i \in 1..Len(deliv) : IsTerminalType(deliv[i].kind)

LastCursorOf(deliv, fallback) ==
    IF Len(deliv) = 0 THEN fallback ELSE deliv[Len(deliv)].cursor

VARIABLES
    runPc,              \* Lifecycle stage of primary run r1
    inActiveRuns,       \* r1 \in m.activeRuns
    inFinishing,        \* r1 \in m.finishingRuns (used when FixDualTerminal = TRUE)
    cancelWired,        \* active.cancel != nil
    canceledByUser,     \* active.canceledByUser atomic.Bool
    ctxCanceled,        \* runCtx has been canceled
    hubActive,          \* m.hub.active[r1]
    metaStatus,         \* Redis blogx:ai:run:r1:meta status ("none"|"running"|"done"|"error"|"canceled")
    stream,             \* Redis Stream sequence of event kinds ("delta"|"ui_action"|"done"|"error"|"canceled")
    streamHasTTL,       \* Whether blogx:ai:run:r1:events carries EX 300s TTL
    userLock,           \* Redis blogx:ai:user_run:u1 value ("none" | "r1" | "r2")
    r2LockStolen,       \* Latched if r1 ever removed r2's lock
    lockExpired,        \* Bounded single lock TTL expiry toggle
    deltasProduced,     \* Count of delta chunks submitted to batchingEmitter (0..MaxDeltas)
    batchBuf,           \* Unflushed buffered chunk count in batchingEmitter
    firstFlushed,       \* ~lastFlush.IsZero()
    emittedAction,      \* Whether structured ui_action was emitted
    isOrphan,           \* Whether server restarted mid-run leaving metaStatus="running"
    cancelPc,           \* "idle" | "verified" | "done"
    cancelSeenMeta,     \* Meta snapshot cached by VerifyAccess before locking m.mu
    cancelDataRace,     \* Latched if CancelRun reads active.cancel outside m.mu while unwired
    earlyCancelMissed,  \* Latched if early CancelRun failed to cancel runCtx once wired
    subPc,              \* "init" | "subscribed" | "streaming" | "closed_ok" | "hung_orphan"
    subRegistered,      \* Subscriber currently registered in RunHub
    subBuf,             \* Buffered live events <<[cursor, kind], ...>> (Len <= BufCap)
    subOverflow,        \* Subscriber overflow channel closed
    subClosed,          \* Subscriber events channel closed
    subLastCursor,      \* Last delivered stream cursor (0 = start)
    subDelivered,       \* Sequence of delivered [cursor, kind] records
    subTruncatedNoTerm, \* Latched if Subscribe returned cleanly while run still active without terminal
    autoActCount,       \* Execution count for Tier 2 auto action_id across replay/duplicates
    autoActRecorded,    \* action_id present in executedActionIds
    writeCardCount,     \* Execution count for Tier 3 write card across Tab A + Tab B
    writeCardTabBDone,  \* Whether Tab B's local card.status synced to "confirmed"
    writeActRecorded    \* Tier 3 action_id present in executedActionIds (broadcast from Tab A)

vars == <<
    runPc, inActiveRuns, inFinishing, cancelWired, canceledByUser, ctxCanceled,
    hubActive, metaStatus, stream, streamHasTTL,
    userLock, r2LockStolen, lockExpired,
    deltasProduced, batchBuf, firstFlushed, emittedAction, isOrphan,
    cancelPc, cancelSeenMeta, cancelDataRace, earlyCancelMissed,
    subPc, subRegistered, subBuf, subOverflow, subClosed, subLastCursor, subDelivered, subTruncatedNoTerm,
    autoActCount, autoActRecorded, writeCardCount, writeCardTabBDone, writeActRecorded
>>

\* Publish one event [cursor, kind] to RunHub (hub.go:92-118).
HubPublish(ev) ==
    IF ~subRegistered \/ subClosed THEN
        UNCHANGED <<subRegistered, subBuf, subOverflow, subClosed>>
    ELSE IF Len(subBuf) < BufCap THEN
        /\ subBuf' = Append(subBuf, ev)
        /\ UNCHANGED <<subRegistered, subOverflow, subClosed>>
    ELSE
        \* Non-blocking overflow: mark overflowed, close channel, remove from hub.
        /\ subOverflow' = TRUE
        /\ subClosed' = TRUE
        /\ subRegistered' = FALSE
        /\ UNCHANGED subBuf

\* CloseRun on RunHub (hub.go:121-134).
HubClose ==
    /\ hubActive' = FALSE
    /\ subClosed' = IF subRegistered THEN TRUE ELSE subClosed
    /\ subRegistered' = FALSE
    /\ UNCHANGED <<subBuf, subOverflow>>

TypeOK ==
    /\ runPc \in {"init", "meta_created", "running", "flushed", "cap_released",
                  "term_emitted", "status_updated", "closed"}
    /\ inActiveRuns \in BOOLEAN
    /\ inFinishing \in BOOLEAN
    /\ cancelWired \in BOOLEAN
    /\ canceledByUser \in BOOLEAN
    /\ ctxCanceled \in BOOLEAN
    /\ hubActive \in BOOLEAN
    /\ metaStatus \in {"none", "running", "done", "error", "canceled"}
    /\ Len(stream) <= MaxDeltas + 3
    /\ streamHasTTL \in BOOLEAN
    /\ userLock \in {"none", "r1", "r2"}
    /\ r2LockStolen \in BOOLEAN
    /\ lockExpired \in BOOLEAN
    /\ deltasProduced \in 0..MaxDeltas
    /\ batchBuf \in 0..MaxDeltas
    /\ firstFlushed \in BOOLEAN
    /\ emittedAction \in BOOLEAN
    /\ isOrphan \in BOOLEAN
    /\ cancelPc \in {"idle", "verified", "done"}
    /\ cancelSeenMeta \in {"none", "running", "done", "error", "canceled"}
    /\ cancelDataRace \in BOOLEAN
    /\ earlyCancelMissed \in BOOLEAN
    /\ subPc \in {"init", "subscribed", "streaming", "closed_ok", "hung_orphan"}
    /\ subRegistered \in BOOLEAN
    /\ Len(subBuf) <= BufCap
    /\ subOverflow \in BOOLEAN
    /\ subClosed \in BOOLEAN
    /\ subLastCursor \in 0..(MaxDeltas + 3)
    /\ subTruncatedNoTerm \in BOOLEAN
    /\ autoActCount \in 0..2
    /\ autoActRecorded \in BOOLEAN
    /\ writeCardCount \in 0..2
    /\ writeCardTabBDone \in BOOLEAN
    /\ writeActRecorded \in BOOLEAN

Init ==
    /\ runPc = "init"
    /\ inActiveRuns = FALSE
    /\ inFinishing = FALSE
    /\ cancelWired = FALSE
    /\ canceledByUser = FALSE
    /\ ctxCanceled = FALSE
    /\ hubActive = FALSE
    /\ metaStatus = "none"
    /\ stream = <<>>
    /\ streamHasTTL = TRUE
    /\ userLock = "none"
    /\ r2LockStolen = FALSE
    /\ lockExpired = FALSE
    /\ deltasProduced = 0
    /\ batchBuf = 0
    /\ firstFlushed = FALSE
    /\ emittedAction = FALSE
    /\ isOrphan = FALSE
    /\ cancelPc = "idle"
    /\ cancelSeenMeta = "none"
    /\ cancelDataRace = FALSE
    /\ earlyCancelMissed = FALSE
    /\ subPc = "init"
    /\ subRegistered = FALSE
    /\ subBuf = <<>>
    /\ subOverflow = FALSE
    /\ subClosed = FALSE
    /\ subLastCursor = 0
    /\ subDelivered = <<>>
    /\ subTruncatedNoTerm = FALSE
    /\ autoActCount = 0
    /\ autoActRecorded = FALSE
    /\ writeCardCount = 0
    /\ writeCardTabBDone = FALSE
    /\ writeActRecorded = FALSE

(* ---- 1. CreateRun & ExecuteRun Lifecycle (manager.go:270-430, 650-740) ---- *)

\* Step 1: reserveGlobalSlot + AcquireUserLock + CreateRun meta (cancel NOT wired yet!).
CreateRunPublishMeta ==
    /\ runPc = "init"
    /\ userLock = "none"
    /\ runPc' = "meta_created"
    /\ inActiveRuns' = TRUE
    /\ userLock' = "r1"
    /\ metaStatus' = "running"
    /\ UNCHANGED <<inFinishing, cancelWired, canceledByUser, ctxCanceled, hubActive,
                   stream, streamHasTTL, r2LockStolen, lockExpired,
                   deltasProduced, batchBuf, firstFlushed, emittedAction, isOrphan,
                   cancelPc, cancelSeenMeta, cancelDataRace, earlyCancelMissed,
                   subPc, subRegistered, subBuf, subOverflow, subClosed, subLastCursor, subDelivered, subTruncatedNoTerm,
                   autoActCount, autoActRecorded, writeCardCount, writeCardTabBDone, writeActRecorded>>

\* Step 2: wire active.cancel under m.mu + hub.OpenRun + spawn executeRun.
CreateRunWireAndStart ==
    /\ runPc = "meta_created"
    /\ runPc' = "running"
    /\ cancelWired' = TRUE
    /\ hubActive' = TRUE
    /\ IF FixCancelRace /\ canceledByUser THEN
        /\ ctxCanceled' = TRUE
        /\ earlyCancelMissed' = earlyCancelMissed
       ELSE
        /\ ctxCanceled' = ctxCanceled
        /\ earlyCancelMissed' = (earlyCancelMissed \/ (canceledByUser /\ ~ctxCanceled))
    /\ UNCHANGED <<inActiveRuns, inFinishing, canceledByUser, metaStatus,
                   stream, streamHasTTL, userLock, r2LockStolen, lockExpired,
                   deltasProduced, batchBuf, firstFlushed, emittedAction, isOrphan,
                   cancelPc, cancelSeenMeta, cancelDataRace,
                   subPc, subRegistered, subBuf, subOverflow, subClosed, subLastCursor, subDelivered, subTruncatedNoTerm,
                   autoActCount, autoActRecorded, writeCardCount, writeCardTabBDone, writeActRecorded>>

\* Runner EmitDelta (batchingEmitter, manager.go:814-840): first chunk flushes immediately;
\* subsequent chunk buffers or flushes on window/512B threshold.
EmitDelta(flushNow, expireOk) ==
    /\ runPc = "running"
    /\ ~ctxCanceled
    /\ deltasProduced < MaxDeltas
    /\ (FixStreamTTL => expireOk)
    /\ LET mustFlush == (~firstFlushed) \/ flushNow IN
        /\ deltasProduced' = deltasProduced + 1
        /\ IF mustFlush THEN
            LET nextCur == Len(stream) + 1
                ev == [cursor |-> nextCur, kind |-> "delta"]
            IN
            /\ stream' = Append(stream, "delta")
            /\ streamHasTTL' = IF Len(stream) = 0 THEN expireOk ELSE (streamHasTTL \/ expireOk)
            /\ batchBuf' = 0
            /\ firstFlushed' = TRUE
            /\ HubPublish(ev)
           ELSE
            /\ batchBuf' = batchBuf + 1
            /\ UNCHANGED <<stream, streamHasTTL, firstFlushed, subRegistered, subBuf, subOverflow, subClosed>>
    /\ UNCHANGED <<runPc, inActiveRuns, inFinishing, cancelWired, canceledByUser, ctxCanceled,
                   hubActive, metaStatus, userLock, r2LockStolen, lockExpired, emittedAction, isOrphan,
                   cancelPc, cancelSeenMeta, cancelDataRace, earlyCancelMissed,
                   subPc, subLastCursor, subDelivered, subTruncatedNoTerm,
                   autoActCount, autoActRecorded, writeCardCount, writeCardTabBDone, writeActRecorded>>

\* Runner stops and calls emitter.Flush (manager.go:714).
RunnerFinishAndFlush ==
    /\ runPc = "running"
    /\ runPc' = "flushed"
    /\ IF batchBuf > 0 THEN
        LET nextCur == Len(stream) + 1
            ev == [cursor |-> nextCur, kind |-> "delta"]
        IN
        /\ stream' = Append(stream, "delta")
        /\ streamHasTTL' = IF Len(stream) = 0 THEN FixStreamTTL ELSE streamHasTTL
        /\ batchBuf' = 0
        /\ firstFlushed' = TRUE
        /\ HubPublish(ev)
       ELSE
        UNCHANGED <<stream, streamHasTTL, batchBuf, firstFlushed, subRegistered, subBuf, subOverflow, subClosed>>
    /\ UNCHANGED <<inActiveRuns, inFinishing, cancelWired, canceledByUser, ctxCanceled,
                   hubActive, metaStatus, userLock, r2LockStolen, lockExpired, deltasProduced, emittedAction, isOrphan,
                   cancelPc, cancelSeenMeta, cancelDataRace, earlyCancelMissed,
                   subPc, subLastCursor, subDelivered, subTruncatedNoTerm,
                   autoActCount, autoActRecorded, writeCardCount, writeCardTabBDone, writeActRecorded>>

\* executeRun releases user lock (Lua compare-and-delete) & global concurrency slot BEFORE terminal fanout
\* so a client receiving EventDone can immediately CreateRun without hitting busy/capacity errors.
\* Post-fix (FixDualTerminal=TRUE) atomically inserts r1 into finishingRuns under m.mu!
ExecuteReleaseCapacity ==
    /\ runPc = "flushed"
    /\ runPc' = "cap_released"
    /\ inActiveRuns' = FALSE
    /\ inFinishing' = FixDualTerminal
    /\ LET nextLock == LuaReleaseLock(userLock, "r1") IN
        /\ r2LockStolen' = (r2LockStolen \/ (userLock = "r2" /\ nextLock # "r2"))
        /\ userLock' = nextLock
    /\ UNCHANGED <<cancelWired, canceledByUser, ctxCanceled, hubActive, metaStatus,
                   stream, streamHasTTL, lockExpired, deltasProduced, batchBuf, firstFlushed, emittedAction, isOrphan,
                   cancelPc, cancelSeenMeta, cancelDataRace, earlyCancelMissed,
                   subPc, subRegistered, subBuf, subOverflow, subClosed, subLastCursor, subDelivered, subTruncatedNoTerm,
                   autoActCount, autoActRecorded, writeCardCount, writeCardTabBDone, writeActRecorded>>

\* executeRun appends single terminal event (canceled / done / error) and publishes to RunHub.
ExecuteEmitTerminal(termKind, expireOk) ==
    /\ runPc = "cap_released"
    /\ termKind = (IF canceledByUser THEN "canceled" ELSE termKind)
    /\ termKind \in (IF canceledByUser THEN {"canceled"} ELSE {"done"})
    /\ (FixStreamTTL => expireOk)
    /\ LET nextCur == Len(stream) + 1
           ev == [cursor |-> nextCur, kind |-> termKind]
       IN
        /\ runPc' = "term_emitted"
        /\ stream' = Append(stream, termKind)
        /\ streamHasTTL' = IF Len(stream) = 0 THEN expireOk ELSE (streamHasTTL \/ expireOk)
        /\ HubPublish(ev)
    /\ UNCHANGED <<inActiveRuns, inFinishing, cancelWired, canceledByUser, ctxCanceled,
                   hubActive, metaStatus, userLock, r2LockStolen, lockExpired,
                   deltasProduced, batchBuf, firstFlushed, emittedAction, isOrphan,
                   cancelPc, cancelSeenMeta, cancelDataRace, earlyCancelMissed,
                   subPc, subLastCursor, subDelivered, subTruncatedNoTerm,
                   autoActCount, autoActRecorded, writeCardCount, writeCardTabBDone, writeActRecorded>>

\* executeRun updates Redis meta hash status to terminal.
ExecuteUpdateMeta ==
    /\ runPc = "term_emitted"
    /\ runPc' = "status_updated"
    /\ metaStatus' = IF canceledByUser THEN "canceled" ELSE "done"
    /\ UNCHANGED <<inActiveRuns, inFinishing, cancelWired, canceledByUser, ctxCanceled,
                   hubActive, stream, streamHasTTL, userLock, r2LockStolen, lockExpired,
                   deltasProduced, batchBuf, firstFlushed, emittedAction, isOrphan,
                   cancelPc, cancelSeenMeta, cancelDataRace, earlyCancelMissed,
                   subPc, subRegistered, subBuf, subOverflow, subClosed, subLastCursor, subDelivered, subTruncatedNoTerm,
                   autoActCount, autoActRecorded, writeCardCount, writeCardTabBDone, writeActRecorded>>

\* executeRun defer: CloseRun, remove from finishingRuns, close(active.done).
ExecuteClose ==
    /\ runPc = "status_updated"
    /\ runPc' = "closed"
    /\ inFinishing' = FALSE
    /\ HubClose
    /\ UNCHANGED <<inActiveRuns, cancelWired, canceledByUser, ctxCanceled, metaStatus,
                   stream, streamHasTTL, userLock, r2LockStolen, lockExpired,
                   deltasProduced, batchBuf, firstFlushed, emittedAction, isOrphan,
                   cancelPc, cancelSeenMeta, cancelDataRace, earlyCancelMissed,
                   subPc, subLastCursor, subDelivered, subTruncatedNoTerm,
                   autoActCount, autoActRecorded, writeCardCount, writeCardTabBDone, writeActRecorded>>

\* Optional server restart mid-run: loses in-memory RunHub/activeRuns while Redis meta stays "running".
ServerRestartOrphan ==
    /\ runPc = "running"
    /\ ~isOrphan
    /\ subPc = "init"
    /\ cancelPc = "idle"
    /\ deltasProduced = 0
    /\ isOrphan' = TRUE
    /\ runPc' = "closed"
    /\ inActiveRuns' = FALSE
    /\ inFinishing' = FALSE
    /\ hubActive' = FALSE
    /\ UNCHANGED <<cancelWired, canceledByUser, ctxCanceled, metaStatus,
                   stream, streamHasTTL, userLock, r2LockStolen, lockExpired,
                   deltasProduced, batchBuf, firstFlushed, emittedAction,
                   cancelPc, cancelSeenMeta, cancelDataRace, earlyCancelMissed,
                   subPc, subRegistered, subBuf, subOverflow, subClosed, subLastCursor, subDelivered, subTruncatedNoTerm,
                   autoActCount, autoActRecorded, writeCardCount, writeCardTabBDone, writeActRecorded>>

(* ---- 2. Single-User Lock TTL Expiry & Concurrent Run r2 ---- *)

UserLockExpire ==
    /\ userLock = "r1"
    /\ ~lockExpired
    /\ runPc \in {"running", "flushed"}
    /\ lockExpired' = TRUE
    /\ userLock' = "r2"  \* Models r1 lock expiring AND r2 immediately acquiring SET NX lock
    /\ UNCHANGED <<runPc, inActiveRuns, inFinishing, cancelWired, canceledByUser, ctxCanceled,
                   hubActive, metaStatus, stream, streamHasTTL, r2LockStolen,
                   deltasProduced, batchBuf, firstFlushed, emittedAction, isOrphan,
                   cancelPc, cancelSeenMeta, cancelDataRace, earlyCancelMissed,
                   subPc, subRegistered, subBuf, subOverflow, subClosed, subLastCursor, subDelivered, subTruncatedNoTerm,
                   autoActCount, autoActRecorded, writeCardCount, writeCardTabBDone, writeActRecorded>>

(* ---- 3. Concurrent CancelRun (manager.go:557-592) ---- *)

\* Step 1: VerifyAccess reads Redis metaStatus BEFORE acquiring m.mu.
CancelVerify ==
    /\ cancelPc = "idle"
    /\ metaStatus # "none"
    /\ cancelPc' = "verified"
    /\ cancelSeenMeta' = metaStatus
    /\ UNCHANGED <<runPc, inActiveRuns, inFinishing, cancelWired, canceledByUser, ctxCanceled,
                   hubActive, metaStatus, stream, streamHasTTL, userLock, r2LockStolen, lockExpired,
                   deltasProduced, batchBuf, firstFlushed, emittedAction, isOrphan,
                   cancelDataRace, earlyCancelMissed,
                   subPc, subRegistered, subBuf, subOverflow, subClosed, subLastCursor, subDelivered, subTruncatedNoTerm,
                   autoActCount, autoActRecorded, writeCardCount, writeCardTabBDone, writeActRecorded>>

\* Step 2: Lock m.mu and act on active / finishing / orphan state.
CancelExec ==
    /\ cancelPc = "verified"
    /\ cancelPc' = "done"
    /\ IF inActiveRuns THEN
        /\ canceledByUser' = TRUE
        /\ ctxCanceled' = IF cancelWired THEN TRUE ELSE ctxCanceled
        /\ cancelDataRace' = (cancelDataRace \/ ((~FixCancelRace) /\ (~cancelWired)))
        /\ UNCHANGED <<hubActive, metaStatus, stream, streamHasTTL, userLock, r2LockStolen,
                       subRegistered, subBuf, subOverflow, subClosed>>
       ELSE IF FixDualTerminal /\ inFinishing THEN
        \* Wait on active.done without emitting a second terminal event!
        /\ UNCHANGED <<canceledByUser, ctxCanceled, cancelDataRace, hubActive, metaStatus,
                       stream, streamHasTTL, userLock, r2LockStolen,
                       subRegistered, subBuf, subOverflow, subClosed>>
       ELSE
        LET observedMeta == IF FixDualTerminal THEN metaStatus ELSE cancelSeenMeta IN
        IF IsTerminalStatus(observedMeta) THEN
            LET nextLock == LuaReleaseLock(userLock, "r1") IN
            /\ r2LockStolen' = (r2LockStolen \/ (userLock = "r2" /\ nextLock # "r2"))
            /\ userLock' = nextLock
            /\ UNCHANGED <<canceledByUser, ctxCanceled, cancelDataRace, hubActive, metaStatus,
                           stream, streamHasTTL, subRegistered, subBuf, subOverflow, subClosed>>
        ELSE
            \* Orphan cancel path: emit canceled, update meta, release lock via Lua CAD, close hub.
            LET nextCur == Len(stream) + 1
                ev == [cursor |-> nextCur, kind |-> "canceled"]
                nextLock == LuaReleaseLock(userLock, "r1")
            IN
            /\ stream' = Append(stream, "canceled")
            /\ streamHasTTL' = IF Len(stream) = 0 THEN FixStreamTTL ELSE streamHasTTL
            /\ metaStatus' = "canceled"
            /\ r2LockStolen' = (r2LockStolen \/ (userLock = "r2" /\ nextLock # "r2"))
            /\ userLock' = nextLock
            /\ hubActive' = FALSE
            /\ subClosed' = IF subRegistered THEN TRUE ELSE subClosed
            /\ subRegistered' = FALSE
            /\ UNCHANGED <<canceledByUser, ctxCanceled, cancelDataRace, subBuf, subOverflow>>
    /\ UNCHANGED <<runPc, inActiveRuns, inFinishing, cancelWired, lockExpired,
                   deltasProduced, batchBuf, firstFlushed, emittedAction, isOrphan,
                   cancelSeenMeta, earlyCancelMissed,
                   subPc, subLastCursor, subDelivered, subTruncatedNoTerm,
                   autoActCount, autoActRecorded, writeCardCount, writeCardTabBDone, writeActRecorded>>

(* ---- 4. SSE Subscribe: Subscribe-Before-XRANGE + Overflow Recovery ---- *)

\* Step 1: hub.Subscribe(runID) FIRST (before XRANGE), either fresh (after=0) or resuming (after=Len(stream)).
SubRegister(afterCur) ==
    /\ subPc = "init"
    /\ metaStatus # "none"
    /\ afterCur \in (IF Len(stream) > 0 THEN {0, Len(stream)} ELSE {0})
    /\ subPc' = "subscribed"
    /\ subRegistered' = TRUE
    /\ subBuf' = <<>>
    /\ subOverflow' = FALSE
    /\ subClosed' = FALSE
    /\ subLastCursor' = afterCur
    /\ UNCHANGED <<runPc, inActiveRuns, inFinishing, cancelWired, canceledByUser, ctxCanceled,
                   hubActive, metaStatus, stream, streamHasTTL, userLock, r2LockStolen, lockExpired,
                   deltasProduced, batchBuf, firstFlushed, emittedAction, isOrphan,
                   cancelPc, cancelSeenMeta, cancelDataRace, earlyCancelMissed,
                   subDelivered, subTruncatedNoTerm,
                   autoActCount, autoActRecorded, writeCardCount, writeCardTabBDone, writeActRecorded>>

\* Step 2: Non-blocking XRANGE replayMissed strictly > subLastCursor + terminal double-check.
SubInitialReplay ==
    /\ subPc = "subscribed"
    /\ LET deliv == ReplayFrom(stream, subLastCursor, subDelivered)
           newCur == LastCursorOf(deliv, subLastCursor)
           sawTerm == HasTerminalDelivered(deliv)
       IN
        /\ subDelivered' = deliv
        /\ subLastCursor' = newCur
        /\ IF sawTerm \/ (IsTerminalStatus(metaStatus) /\ ~hubActive) THEN
            /\ subPc' = "closed_ok"
            /\ subRegistered' = FALSE
            /\ subBuf' = <<>>
            /\ subClosed' = TRUE
           ELSE IF isOrphan /\ metaStatus = "running" /\ ~hubActive THEN
            \* manager.go:519-526 only breaks when meta.Status.IsTerminal() && !hub.IsActive(runID)!
            /\ subPc' = "hung_orphan"
            /\ UNCHANGED <<subRegistered, subBuf, subClosed>>
           ELSE
            /\ subPc' = "streaming"
            /\ UNCHANGED <<subRegistered, subBuf, subClosed>>
    /\ UNCHANGED <<runPc, inActiveRuns, inFinishing, cancelWired, canceledByUser, ctxCanceled,
                   hubActive, metaStatus, stream, streamHasTTL, userLock, r2LockStolen, lockExpired,
                   deltasProduced, batchBuf, firstFlushed, emittedAction, isOrphan,
                   cancelPc, cancelSeenMeta, cancelDataRace, earlyCancelMissed,
                   subOverflow, subTruncatedNoTerm,
                   autoActCount, autoActRecorded, writeCardCount, writeCardTabBDone, writeActRecorded>>

\* Consume head event from RunHub memory channel with strict cursor dedup (CompareStreamCursor > 0).
SubConsumeLive ==
    /\ subPc = "streaming"
    /\ Len(subBuf) > 0
    /\ LET ev == Head(subBuf)
           rest == Tail(subBuf)
           dup == ev.cursor <= subLastCursor
       IN
        /\ subBuf' = rest
        /\ IF dup THEN
            UNCHANGED <<subPc, subLastCursor, subDelivered, subRegistered, subClosed>>
           ELSE
            /\ subDelivered' = Append(subDelivered, ev)
            /\ subLastCursor' = ev.cursor
            /\ IF IsTerminalType(ev.kind) THEN
                /\ subPc' = "closed_ok"
                /\ subRegistered' = FALSE
                /\ subClosed' = TRUE
               ELSE
                UNCHANGED <<subPc, subRegistered, subClosed>>
    /\ UNCHANGED <<runPc, inActiveRuns, inFinishing, cancelWired, canceledByUser, ctxCanceled,
                   hubActive, metaStatus, stream, streamHasTTL, userLock, r2LockStolen, lockExpired,
                   deltasProduced, batchBuf, firstFlushed, emittedAction, isOrphan,
                   cancelPc, cancelSeenMeta, cancelDataRace, earlyCancelMissed,
                   subOverflow, subTruncatedNoTerm,
                   autoActCount, autoActRecorded, writeCardCount, writeCardTabBDone, writeActRecorded>>

\* Handle subscriber buffer overflow (hub.go:103-112, manager.go:532-541).
SubHandleOverflow ==
    /\ subPc = "streaming"
    /\ subOverflow
    /\ LET deliv == ReplayFrom(stream, subLastCursor, subDelivered)
           newCur == LastCursorOf(deliv, subLastCursor)
           sawTerm == HasTerminalDelivered(deliv)
       IN
        /\ subDelivered' = deliv
        /\ subLastCursor' = newCur
        /\ IF FixOverflow THEN
            \* Re-subscribe BEFORE XRANGE catch-up; stay streaming until genuine terminal!
            IF sawTerm \/ (IsTerminalStatus(metaStatus) /\ ~hubActive) THEN
                /\ subPc' = "closed_ok"
                /\ subRegistered' = FALSE
                /\ subBuf' = <<>>
                /\ subOverflow' = FALSE
                /\ subClosed' = TRUE
                /\ subTruncatedNoTerm' = subTruncatedNoTerm
            ELSE
                /\ subPc' = "streaming"
                /\ subRegistered' = TRUE
                /\ subBuf' = <<>>
                /\ subOverflow' = FALSE
                /\ subClosed' = FALSE
                /\ subTruncatedNoTerm' = subTruncatedNoTerm
           ELSE
            \* Pre-fix manager.go:534-535 returns nil cleanly without terminal while run is active!
            /\ subPc' = "closed_ok"
            /\ subRegistered' = FALSE
            /\ subBuf' = <<>>
            /\ subOverflow' = FALSE
            /\ subClosed' = TRUE
            /\ subTruncatedNoTerm' = (subTruncatedNoTerm \/ (~sawTerm /\ ~IsTerminalStatus(metaStatus)))
    /\ UNCHANGED <<runPc, inActiveRuns, inFinishing, cancelWired, canceledByUser, ctxCanceled,
                   hubActive, metaStatus, stream, streamHasTTL, userLock, r2LockStolen, lockExpired,
                   deltasProduced, batchBuf, firstFlushed, emittedAction, isOrphan,
                   cancelPc, cancelSeenMeta, cancelDataRace, earlyCancelMissed,
                   autoActCount, autoActRecorded, writeCardCount, writeCardTabBDone, writeActRecorded>>

\* Handle normal hub channel close (non-overflow): final XRANGE sweep guarantees terminal delivery.
SubHandleHubClosed ==
    /\ subPc = "streaming"
    /\ subClosed
    /\ ~subOverflow
    /\ Len(subBuf) = 0
    /\ LET deliv == ReplayFrom(stream, subLastCursor, subDelivered)
           newCur == LastCursorOf(deliv, subLastCursor)
       IN
        /\ subDelivered' = deliv
        /\ subLastCursor' = newCur
        /\ subPc' = "closed_ok"
        /\ subRegistered' = FALSE
    /\ UNCHANGED <<runPc, inActiveRuns, inFinishing, cancelWired, canceledByUser, ctxCanceled,
                   hubActive, metaStatus, stream, streamHasTTL, userLock, r2LockStolen, lockExpired,
                   deltasProduced, batchBuf, firstFlushed, emittedAction, isOrphan,
                   cancelPc, cancelSeenMeta, cancelDataRace, earlyCancelMissed,
                   subBuf, subOverflow, subClosed, subTruncatedNoTerm,
                   autoActCount, autoActRecorded, writeCardCount, writeCardTabBDone, writeActRecorded>>

(* ---- 5. Frontend action_id Deduplication (useJellyActions.ts) ---- *)

\* Tier 2 auto action received (live AND duplicate/replay deliveries): guarded by executedActionIds.
DeliverAutoAction ==
    /\ runPc = "running"
    /\ IF ~emittedAction THEN
        /\ emittedAction' = TRUE
        /\ autoActRecorded' = TRUE
        /\ autoActCount' = IF autoActRecorded THEN autoActCount ELSE autoActCount + 1
       ELSE
        \* Duplicate / replayed delivery of the same action_id: skipped via executedActionIds.
        /\ UNCHANGED <<emittedAction, autoActRecorded>>
        /\ autoActCount' = IF autoActRecorded THEN autoActCount ELSE autoActCount + 1
    /\ UNCHANGED <<runPc, inActiveRuns, inFinishing, cancelWired, canceledByUser, ctxCanceled,
                   hubActive, metaStatus, stream, streamHasTTL, userLock, r2LockStolen, lockExpired,
                   deltasProduced, batchBuf, firstFlushed, isOrphan,
                   cancelPc, cancelSeenMeta, cancelDataRace, earlyCancelMissed,
                   subPc, subRegistered, subBuf, subOverflow, subClosed, subLastCursor, subDelivered, subTruncatedNoTerm,
                   writeCardCount, writeCardTabBDone, writeActRecorded>>

\* Cross-tab duplicate confirmation of Tier 3 write card (e.g. create_draft_with_outline):
\* Tab A confirms and broadcasts action_executed (writeActRecorded = TRUE), while Tab B still
\* holds card.status = "pending" (writeCardTabBDone = FALSE) and user clicks Confirm on Tab B.
ConfirmWriteCardTabA ==
    /\ writeCardCount = 0
    /\ runPc = "closed"
    /\ ~isOrphan
    /\ writeCardCount' = 1
    /\ writeActRecorded' = TRUE
    /\ UNCHANGED <<runPc, inActiveRuns, inFinishing, cancelWired, canceledByUser, ctxCanceled,
                   hubActive, metaStatus, stream, streamHasTTL, userLock, r2LockStolen, lockExpired,
                   deltasProduced, batchBuf, firstFlushed, emittedAction, isOrphan,
                   cancelPc, cancelSeenMeta, cancelDataRace, earlyCancelMissed,
                   subPc, subRegistered, subBuf, subOverflow, subClosed, subLastCursor, subDelivered, subTruncatedNoTerm,
                   autoActCount, autoActRecorded, writeCardTabBDone>>

ConfirmWriteCardTabB ==
    /\ writeCardCount = 1
    /\ ~writeCardTabBDone
    /\ writeCardTabBDone' = TRUE
    /\ IF FixConfirmDedup /\ writeActRecorded THEN
        UNCHANGED writeCardCount
       ELSE
        writeCardCount' = writeCardCount + 1
    /\ UNCHANGED <<runPc, inActiveRuns, inFinishing, cancelWired, canceledByUser, ctxCanceled,
                   hubActive, metaStatus, stream, streamHasTTL, userLock, r2LockStolen, lockExpired,
                   deltasProduced, batchBuf, firstFlushed, emittedAction, isOrphan,
                   cancelPc, cancelSeenMeta, cancelDataRace, earlyCancelMissed,
                   subPc, subRegistered, subBuf, subOverflow, subClosed, subLastCursor, subDelivered, subTruncatedNoTerm,
                   autoActCount, autoActRecorded, writeActRecorded>>

Terminating ==
    /\ runPc = "closed"
    /\ subPc \in {"closed_ok", "hung_orphan"}
    /\ cancelPc = "done"
    /\ (isOrphan \/ writeCardTabBDone)
    /\ UNCHANGED vars

Next ==
    \/ CreateRunPublishMeta
    \/ CreateRunWireAndStart
    \/ \E fl, ex \in BOOLEAN : EmitDelta(fl, ex)
    \/ RunnerFinishAndFlush
    \/ ExecuteReleaseCapacity
    \/ \E ex \in BOOLEAN : ExecuteEmitTerminal(IF canceledByUser THEN "canceled" ELSE "done", ex)
    \/ ExecuteUpdateMeta
    \/ ExecuteClose
    \/ ServerRestartOrphan
    \/ UserLockExpire
    \/ CancelVerify
    \/ CancelExec
    \/ \E ac \in 0..Len(stream) : SubRegister(ac)
    \/ SubInitialReplay
    \/ SubConsumeLive
    \/ SubHandleOverflow
    \/ SubHandleHubClosed
    \/ DeliverAutoAction
    \/ ConfirmWriteCardTabA
    \/ ConfirmWriteCardTabB
    \/ Terminating

Spec == Init /\ [][Next]_vars

(* ---- Safety Invariants (checked by PR TLC gate) ---- *)

\* INV-RUNHUB-001: Subscribe-before-XRANGE handoff + overflow re-subscribe recovery:
\* strictly ascending cursors (zero duplicates, zero reordering), never truncated cleanly
\* without a terminal event while active, and once closed on a finalized run, delivers terminal.
SubscribeHandoffNoTerminalLossNoDup ==
    /\ ~subTruncatedNoTerm
    /\ \A i \in 1..Len(subDelivered) :
        /\ subDelivered[i].cursor \in 1..Len(stream)
        /\ subDelivered[i].kind = stream[subDelivered[i].cursor]
        /\ \A j \in (i+1)..Len(subDelivered) :
            subDelivered[i].cursor < subDelivered[j].cursor
    /\ (subPc = "closed_ok" /\ CountTerminals(stream) >= 1) =>
        (HasTerminalDelivered(subDelivered) \/ (subLastCursor = Len(stream) /\ IsTerminalType(stream[Len(stream)])))

\* INV-RUNHUB-002: At most ONE terminal event (done / error / canceled) is ever appended to
\* a run's Redis Stream, even under concurrent CancelRun vs executeRun completion.
UniqueTerminalEvent ==
    CountTerminals(stream) <= 1

\* INV-RUNHUB-003: Single-user Redis lock Lua compare-and-delete never removes another run's lock.
UserLockCompareAndDeleteSafe ==
    ~r2LockStolen

\* INV-RUNHUB-004: Once any event exists in blogx:ai:run:<id>:events, the key carries a TTL.
StreamKeyAlwaysHasTTL ==
    (Len(stream) > 0) => streamHasTTL

\* INV-RUNHUB-005: Tier 2 auto client action_id executes at most once; Tier 3 write actions
\* enforce confirm=TRUE on both backend & frontend (plus cross-tab confirm dedup when FixConfirmDedup).
ClientActionTier3MandatoryConfirmAndDedup ==
    /\ autoActCount <= 1
    /\ (FixConfirmDedup => writeCardCount <= 1)

\* INV-RUNHUB-006: Stale / empty DOM snapshot_id is always rejected on non-aborted calls & receipts
\* (strengthening exhaustive ASSUME table above).
StaleDOMSnapshotAlwaysRejected ==
    /\ ~ResolveLatestSnapOk("s2", "s1")
    /\ ~ResolveLatestSnapOk("s2", "")
    /\ ~DeliverToolResultOk("s2", "s1", FALSE)
    /\  DeliverToolResultOk("s2", "s1", TRUE)

\* INV-RUNHUB-007: Zero unsynchronized read of active.cancel and zero missed early cancellation.
CreateCancelNoDataRaceAndEarlyCancel ==
    /\ ~cancelDataRace
    /\ ~earlyCancelMissed

(* ---- Falsified Invariants (NOT enabled in agent_runhub.cfg) ---- *)

\* INV-RUNHUB-008 [已证伪]: ADR-0038 (2026-12-01 revision) spec-vs-code drift after PR #557 (864c327e):
\* dom_policy.go:555-619 ignores DOMAgentModeReadOnly distinction and returns DOMDecisionAuto
\* (confirm=FALSE) for like_favorite when enabled in dom_allowed_actions.
DOMClickMatchesADR0038StrictPolicy ==
    /\ EvalDOMClick("readonly", DefaultAllowedDOMActions, "like_favorite") = "deny"
    /\ EvalDOMClick("full", DefaultAllowedDOMActions, "like_favorite") = "confirm"

\* INV-RUNHUB-009 [已证伪]: Post-restart orphaned run (meta.Status = "running", !hub.IsActive(runID))
\* causes Subscribe (manager.go:519-526) to block indefinitely until client ctx.Done().
OrphanRunningRunSubscribeTerminates ==
    subPc # "hung_orphan"

\* INV-RUNHUB-010 [已证伪 when FixConfirmDedup = FALSE]: Cross-tab stale confirmation card on
\* Tier 3 write action (e.g. create_draft_with_outline) executes twice because
\* useJellyActions.ts:426 checks card.status === "confirmed" without isAlreadyExecuted(card.actionId).
WriteCardCrossTabAtMostOnce ==
    writeCardCount <= 1

=============================================================================
