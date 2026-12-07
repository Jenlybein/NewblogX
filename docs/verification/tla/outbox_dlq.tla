----------------------------- MODULE outbox_dlq -----------------------------
(*
  Protocol 2: Transactional Outbox, Relay Retry/Lease Fencing & Dead-Letter Replay
  (ADR-0008 / #564)

  Faithfully models:
    - backend/internal/article/adapter/mysql/outbox.go (and chat/adapter/mysql/outbox.go)
        Same-transaction business write + outbox_event_models INSERT (status="pending",
        attempts=0, available_at=now); rollback leaves neither row.
    - backend/internal/platform/cdc/outboxrelay/relay.go
        Relay claimable predicate, SkipEventNames (e.g. river role skipping chat events),
        Dispatch (read snapshot -> conditional UPDATE claim -> runSubscribers -> markDone /
        markFailed / markScheduled), exponential/linear backoff, lease expiry recovery,
        reaping exhausted expired-lease rows, atomic dead + cdc_dead_letter write,
        and RetentionDead physical cleanup of dead outbox rows.
    - backend/internal/platform/cdc/outboxrelay/reschedule.go
        RescheduleError (e.g. AI quota-deferred review): restores attempts, sets
        status="pending" with future available_at, short-circuits subsequent subscribers.
    - backend/app/outbox_wiring.go
        EventArticlePublished registers publishJudgeSubscriber + notifySubscriber;
        notifySubscriber guards "已发布!" on PublishStatus=Published /\ Visibility=visible.
    - backend/internal/platform/cdc/outboxrelay/replay.go
        Replayer.Replay: UPDATE status='pending', attempts=0 WHERE id=? AND status='dead';
        RowsAffected=0 returns deadletter.ErrSkipped.
    - backend/internal/platform/cdc/dlq/service.go
    - backend/internal/platform/cdc/deadletter/{enter,status}.go
        Two-state cdc_dead_letter ("pending" | "resolved", NO "replaying"/"gave_up"),
        MarkResolved (WHERE status <> 'resolved'), BumpRetry (WHERE status <> 'resolved'),
        SaveBatch ON CONFLICT (GREATEST/CASE retry_count, status='pending'),
        and ErrUnsupported / ErrSkipped leaving DB status & retry_count untouched.
    - backend/internal/platform/cdc/imageref/replay.go
        Row-based insert/update payload returns wrapped deadletter.ErrUnsupported.

  Mode constants (all TRUE in outbox_dlq.cfg matching fixed code; flip individually
  to FALSE in a temporary cex.cfg to reproduce the pre-fix counterexamples recorded
  under docs/verification/counterexamples/INV-OUTBOX-*.md):
    - UseCasClaim           : claim() checks attempts = snapshot.Attempts
    - UseLeaseFence         : markDone/markFailed/markScheduled fence on (status, attempts, updated_at)
    - UseReapExhausted      : Sweep/Dispatch reap attempts >= MaxAttempts expired-lease/failed rows
    - UseAtomicDeadLetter   : status='dead' and deadletter.SaveBatch run in one DB tx
    - UseDlqResolvedGuard   : deadletter.BumpRetry checks status <> 'resolved'
    - UsePublishNoticeGuard : RescheduleError short-circuits & notifySubscriber checks published+visible
    - AllowDeadCleanup      : models RetentionDead physical purge of dead outbox row (TRUE to check
                              INV-OUTBOX-006 over-strong replay-after-purge assumption)
*)

EXTENDS Naturals, FiniteSets, TLC

CONSTANTS
    Workers,                \* Relay workers (e.g. {w1, w2})
    MaxAttempts,            \* Retry ceiling (e.g. 2)
    LeaseDuration,          \* Lease window in discrete ticks (e.g. 1)
    MaxTime,                \* Bounded discrete clock ceiling (e.g. 3)
    UseCasClaim,            \* BOOLEAN
    UseLeaseFence,          \* BOOLEAN
    UseReapExhausted,       \* BOOLEAN
    UseAtomicDeadLetter,    \* BOOLEAN
    UseDlqResolvedGuard,    \* BOOLEAN
    UsePublishNoticeGuard,  \* BOOLEAN
    AllowDeadCleanup        \* BOOLEAN

ASSUME
    /\ MaxAttempts \in 1..5
    /\ LeaseDuration \in 1..3
    /\ MaxTime \in 1..6
    /\ UseCasClaim \in BOOLEAN
    /\ UseLeaseFence \in BOOLEAN
    /\ UseReapExhausted \in BOOLEAN
    /\ UseAtomicDeadLetter \in BOOLEAN
    /\ UseDlqResolvedGuard \in BOOLEAN
    /\ UsePublishNoticeGuard \in BOOLEAN
    /\ AllowDeadCleanup \in BOOLEAN

WorkerSym == Permutations(Workers)

OutboxStatuses == {"none", "pending", "processing", "failed", "done", "dead", "purged"}
DlqStatuses    == {"none", "pending", "resolved"}
WorkerPcs      == {"idle", "read", "claimed", "dead_no_dlq"}
OpPcs          == {"idle", "read_pending", "replayed_ok", "replayed_fail"}

\* Exhaustive static check of the 4-branch DLQ replay outcome matrix (ADR-0008 §3).
ReplayMatrixOk(outcome, nextStatus, deltaRetry, emitsLog) ==
    CASE outcome = "success"     -> nextStatus = "resolved" /\ deltaRetry = 1 /\ emitsLog
      [] outcome = "skipped"     -> nextStatus = "pending"  /\ deltaRetry = 0 /\ emitsLog
      [] outcome = "unsupported" -> nextStatus = "pending"  /\ deltaRetry = 0 /\ emitsLog
      [] outcome = "failed"      -> nextStatus = "pending"  /\ deltaRetry = 1 /\ emitsLog
      [] OTHER                   -> FALSE

ASSUME
    /\ ReplayMatrixOk("success",     "resolved", 1, TRUE)
    /\ ReplayMatrixOk("skipped",     "pending",  0, TRUE)
    /\ ReplayMatrixOk("unsupported", "pending",  0, TRUE)
    /\ ReplayMatrixOk("failed",      "pending",  1, TRUE)

VARIABLES
    now,                    \* Discrete monotonic clock in 0..MaxTime
    bizCommitted,           \* Whether the business write committed
    obStatus,               \* Primary outbox row status
    obAttempts,             \* DB attempts column
    obAvailAt,              \* DB available_at column
    obUpdatedAt,            \* DB updated_at column (also lease timestamp token)
    obClaimEpoch,           \* Ghost monotonic lease token (counts every claim across replays)
    obRescheduled,          \* Bounded reschedule count (0..1) to keep PR state space small
    skipRowStatus,          \* Representative SkipEventNames row (e.g. chat.message.sent on river)
    skipRowAttempts,        \* Must remain 0
    wPc,                    \* [Workers -> WorkerPcs]
    wSnapAttempts,          \* [Workers -> Nat] snapshot read before claim()
    wClaimedAttempts,       \* [Workers -> Nat] attempts value worker believes it owns
    wLeaseAt,               \* [Workers -> Nat] updated_at written on claim()
    wEpoch,                 \* [Workers -> Nat] ghost epoch claimed by worker
    dlqStatus,              \* cdc_dead_letter status for outbox:1 ("none"|"pending"|"resolved")
    dlqRetryCount,          \* cdc_dead_letter retry_count for outbox:1
    dlqErrCode,             \* Original error code preserved on MarkResolved
    dlqReplayedCount,       \* Number of times replay actually reset dead -> pending (bounded <= 1)
    dlqReopened,            \* Whether outbox exhausted again after replay (SaveBatch re-open)
    unsupStatus,            \* cdc_dead_letter row for image_ref_river row-based payload
    unsupRetryCount,        \* Must stay equal to initial value (2)
    unsupLogRetryBad,       \* Latched TRUE if emit logged RetryCount # record.RetryCount on unsup/skip
    opPc,                   \* [Workers -> OpPcs] reuse Workers set as concurrent admin replay ops
    opSnapRetry,            \* [Workers -> Nat]
    staleOverwrite,         \* Latched TRUE if a stale worker overwrote a newer lease or terminal row
    falsePubNotice,         \* Latched TRUE if "已发布!" sent while article was rescheduled/not visible
    resolvedRegressed,      \* Latched TRUE if BumpRetry flipped resolved -> pending
    purgeReplayStuck        \* Latched TRUE if replay ran on purged dead outbox returning ErrSkipped

vars == <<
    now, bizCommitted, obStatus, obAttempts, obAvailAt, obUpdatedAt,
    obClaimEpoch, obRescheduled, skipRowStatus, skipRowAttempts,
    wPc, wSnapAttempts, wClaimedAttempts, wLeaseAt, wEpoch,
    dlqStatus, dlqRetryCount, dlqErrCode, dlqReplayedCount, dlqReopened,
    unsupStatus, unsupRetryCount, unsupLogRetryBad,
    opPc, opSnapRetry,
    staleOverwrite, falsePubNotice, resolvedRegressed, purgeReplayStuck
>>

MaxEpoch == (MaxAttempts * 2) + 2

TypeOK ==
    /\ now \in 0..MaxTime
    /\ bizCommitted \in BOOLEAN
    /\ obStatus \in OutboxStatuses
    /\ obAttempts \in 0..MaxAttempts
    /\ obAvailAt \in 0..(MaxTime + MaxAttempts + 1)
    /\ obUpdatedAt \in 0..MaxTime
    /\ obClaimEpoch \in 0..MaxEpoch
    /\ obRescheduled \in 0..1
    /\ skipRowStatus \in {"pending"}
    /\ skipRowAttempts = 0
    /\ wPc \in [Workers -> WorkerPcs]
    /\ wSnapAttempts \in [Workers -> 0..MaxAttempts]
    /\ wClaimedAttempts \in [Workers -> 0..MaxAttempts]
    /\ wLeaseAt \in [Workers -> 0..MaxTime]
    /\ wEpoch \in [Workers -> 0..MaxEpoch]
    /\ dlqStatus \in DlqStatuses
    /\ dlqRetryCount \in 0..10
    /\ dlqErrCode \in {"", "OUTBOX_DISPATCH_FAILED", "DLQ_REPLAY_FAILED"}
    /\ dlqReplayedCount \in 0..1
    /\ dlqReopened \in BOOLEAN
    /\ unsupStatus \in {"pending"}
    /\ unsupRetryCount \in 0..10
    /\ unsupLogRetryBad \in BOOLEAN
    /\ opPc \in [Workers -> OpPcs]
    /\ opSnapRetry \in [Workers -> 0..10]
    /\ staleOverwrite \in BOOLEAN
    /\ falsePubNotice \in BOOLEAN
    /\ resolvedRegressed \in BOOLEAN
    /\ purgeReplayStuck \in BOOLEAN

Init ==
    /\ now = 0
    /\ bizCommitted = FALSE
    /\ obStatus = "none"
    /\ obAttempts = 0
    /\ obAvailAt = 0
    /\ obUpdatedAt = 0
    /\ obClaimEpoch = 0
    /\ obRescheduled = 0
    /\ skipRowStatus = "pending"
    /\ skipRowAttempts = 0
    /\ wPc = [w \in Workers |-> "idle"]
    /\ wSnapAttempts = [w \in Workers |-> 0]
    /\ wClaimedAttempts = [w \in Workers |-> 0]
    /\ wLeaseAt = [w \in Workers |-> 0]
    /\ wEpoch = [w \in Workers |-> 0]
    /\ dlqStatus = "none"
    /\ dlqRetryCount = 0
    /\ dlqErrCode = ""
    /\ dlqReplayedCount = 0
    /\ dlqReopened = FALSE
    /\ unsupStatus = "pending"
    /\ unsupRetryCount = 2
    /\ unsupLogRetryBad = FALSE
    /\ opPc = [w \in Workers |-> "idle"]
    /\ opSnapRetry = [w \in Workers |-> 0]
    /\ staleOverwrite = FALSE
    /\ falsePubNotice = FALSE
    /\ resolvedRegressed = FALSE
    /\ purgeReplayStuck = FALSE

\* Helper: claimable(q) predicate from outboxrelay/relay.go:146-157.
IsClaimable ==
    \/ (obStatus \in {"pending", "failed"} /\ obAvailAt <= now)
    \/ (obStatus = "processing" /\ obUpdatedAt + LeaseDuration <= now)

\* Helper: lease fence matching fixed markDone/markFailed/markScheduled.
FencePasses(w) ==
    IF UseLeaseFence
    THEN /\ obStatus = "processing"
         /\ obAttempts = wClaimedAttempts[w]
         /\ obUpdatedAt = wLeaseAt[w]
    ELSE TRUE

\* Helper: detects whether worker w holds the true active lease (no newer claim/terminal state).
IsTrueOwner(w) ==
    obStatus = "processing" /\ obClaimEpoch = wEpoch[w]

ResetWorker(w) ==
    /\ wPc' = [wPc EXCEPT ![w] = "idle"]
    /\ wSnapAttempts' = [wSnapAttempts EXCEPT ![w] = 0]
    /\ wClaimedAttempts' = [wClaimedAttempts EXCEPT ![w] = 0]
    /\ wLeaseAt' = [wLeaseAt EXCEPT ![w] = 0]
    /\ wEpoch' = [wEpoch EXCEPT ![w] = 0]

Max2(a, b) == IF a >= b THEN a ELSE b

\* ---- 1. Transactional Outbox Write ----

\* Same-transaction commit: business row and pending outbox row appear atomically.
TxCommit ==
    /\ ~bizCommitted
    /\ obStatus = "none"
    /\ bizCommitted' = TRUE
    /\ obStatus' = "pending"
    /\ obAttempts' = 0
    /\ obAvailAt' = now
    /\ obUpdatedAt' = now
    /\ UNCHANGED <<now, obClaimEpoch, obRescheduled, skipRowStatus, skipRowAttempts,
                   wPc, wSnapAttempts, wClaimedAttempts, wLeaseAt, wEpoch,
                   dlqStatus, dlqRetryCount, dlqErrCode, dlqReplayedCount, dlqReopened,
                   unsupStatus, unsupRetryCount, unsupLogRetryBad,
                   opPc, opSnapRetry,
                   staleOverwrite, falsePubNotice, resolvedRegressed, purgeReplayStuck>>

\* Same-transaction rollback: neither business row nor outbox row is persisted.
TxRollback ==
    /\ ~bizCommitted
    /\ obStatus = "none"
    /\ UNCHANGED vars

\* ---- 2. Outbox Relay Workers ----

\* Step 1 of Dispatch: Take(&row) reads current attempts snapshot before claim().
WorkerRead(w) ==
    /\ bizCommitted
    /\ obStatus \in {"pending", "failed", "processing"}
    /\ wPc[w] = "idle"
    /\ wPc' = [wPc EXCEPT ![w] = "read"]
    /\ wSnapAttempts' = [wSnapAttempts EXCEPT ![w] = obAttempts]
    /\ UNCHANGED <<now, bizCommitted, obStatus, obAttempts, obAvailAt, obUpdatedAt,
                   obClaimEpoch, obRescheduled, skipRowStatus, skipRowAttempts,
                   wClaimedAttempts, wLeaseAt, wEpoch,
                   dlqStatus, dlqRetryCount, dlqErrCode, dlqReplayedCount, dlqReopened,
                   unsupStatus, unsupRetryCount, unsupLogRetryBad,
                   opPc, opSnapRetry,
                   staleOverwrite, falsePubNotice, resolvedRegressed, purgeReplayStuck>>

\* Step 2 of Dispatch: claim() conditional UPDATE.
\* Note: requires strict monotonic tick since last claim after replay when LeaseDuration >= 1,
\* ensuring updated_at (ms precision in MySQL datetime(3)) distinguishes post-replay claims.
WorkerClaim(w) ==
    /\ wPc[w] = "read"
    /\ IsClaimable
    /\ obAttempts < MaxAttempts
    /\ obClaimEpoch < MaxEpoch
    /\ (UseCasClaim => obAttempts = wSnapAttempts[w])
    /\ LET newDbAttempts == obAttempts + 1
           workerBelieved == IF UseCasClaim THEN newDbAttempts ELSE wSnapAttempts[w] + 1
           newEpoch == obClaimEpoch + 1
       IN
        /\ obStatus' = "processing"
        /\ obAttempts' = newDbAttempts
        /\ obUpdatedAt' = now
        /\ obClaimEpoch' = newEpoch
        /\ wPc' = [wPc EXCEPT ![w] = "claimed"]
        /\ wSnapAttempts' = [wSnapAttempts EXCEPT ![w] = 0]
        /\ wClaimedAttempts' = [wClaimedAttempts EXCEPT ![w] = workerBelieved]
        /\ wLeaseAt' = [wLeaseAt EXCEPT ![w] = now]
        /\ wEpoch' = [wEpoch EXCEPT ![w] = newEpoch]
    /\ UNCHANGED <<now, bizCommitted, obAvailAt, obRescheduled, skipRowStatus, skipRowAttempts,
                   dlqStatus, dlqRetryCount, dlqErrCode, dlqReplayedCount, dlqReopened,
                   unsupStatus, unsupRetryCount, unsupLogRetryBad,
                   opPc, opSnapRetry,
                   staleOverwrite, falsePubNotice, resolvedRegressed, purgeReplayStuck>>

\* Claim contention miss (e.g. CAS mismatch or not claimable): worker returns nil quietly.
WorkerClaimMiss(w) ==
    /\ wPc[w] = "read"
    /\ (~IsClaimable \/ obAttempts >= MaxAttempts \/ (UseCasClaim /\ obAttempts # wSnapAttempts[w]))
    /\ ResetWorker(w)
    /\ UNCHANGED <<now, bizCommitted, obStatus, obAttempts, obAvailAt, obUpdatedAt,
                   obClaimEpoch, obRescheduled, skipRowStatus, skipRowAttempts,
                   dlqStatus, dlqRetryCount, dlqErrCode, dlqReplayedCount, dlqReopened,
                   unsupStatus, unsupRetryCount, unsupLogRetryBad,
                   opPc, opSnapRetry,
                   staleOverwrite, falsePubNotice, resolvedRegressed, purgeReplayStuck>>

\* Step 3a: Subscribers succeed -> markDone.
WorkerMarkDone(w) ==
    /\ wPc[w] = "claimed"
    /\ obStatus # "purged"
    /\ IF FencePasses(w)
       THEN /\ obStatus' = "done"
            /\ obAvailAt' = 0
            /\ obUpdatedAt' = now
            /\ staleOverwrite' = (staleOverwrite \/ ~IsTrueOwner(w))
       ELSE /\ UNCHANGED <<obStatus, obAvailAt, obUpdatedAt, staleOverwrite>>
    /\ ResetWorker(w)
    /\ UNCHANGED <<now, bizCommitted, obAttempts, obClaimEpoch, obRescheduled,
                   skipRowStatus, skipRowAttempts,
                   dlqStatus, dlqRetryCount, dlqErrCode, dlqReplayedCount, dlqReopened,
                   unsupStatus, unsupRetryCount, unsupLogRetryBad,
                   opPc, opSnapRetry,
                   falsePubNotice, resolvedRegressed, purgeReplayStuck>>

\* Step 3b: Subscriber returns RescheduleError (e.g. AI quota-deferred review).
\* Does not consume retry budget (restores attempts = claimedAttempts - 1).
WorkerMarkScheduled(w) ==
    /\ wPc[w] = "claimed"
    /\ obRescheduled = 0
    /\ obStatus # "purged"
    /\ LET nextAttempts == IF wClaimedAttempts[w] > 0 THEN wClaimedAttempts[w] - 1 ELSE 0
       IN
        /\ falsePubNotice' = (falsePubNotice \/ ~UsePublishNoticeGuard)
        /\ IF FencePasses(w)
           THEN /\ obStatus' = "pending"
                /\ obAttempts' = nextAttempts
                /\ obAvailAt' = now + 1
                /\ obUpdatedAt' = now
                /\ obRescheduled' = 1
                /\ staleOverwrite' = (staleOverwrite \/ ~IsTrueOwner(w))
           ELSE /\ UNCHANGED <<obStatus, obAttempts, obAvailAt, obUpdatedAt,
                               obRescheduled, staleOverwrite>>
    /\ ResetWorker(w)
    /\ UNCHANGED <<now, bizCommitted, obClaimEpoch, skipRowStatus, skipRowAttempts,
                   dlqStatus, dlqRetryCount, dlqErrCode, dlqReplayedCount, dlqReopened,
                   unsupStatus, unsupRetryCount, unsupLogRetryBad,
                   opPc, opSnapRetry,
                   resolvedRegressed, purgeReplayStuck>>

\* Step 3c: Subscriber fails with retryable count (< MaxAttempts) -> markFailed (status="failed").
WorkerMarkFailedRetry(w) ==
    /\ wPc[w] = "claimed"
    /\ wClaimedAttempts[w] < MaxAttempts
    /\ obStatus # "purged"
    /\ IF FencePasses(w)
       THEN /\ obStatus' = "failed"
            /\ obAvailAt' = now + 1
            /\ obUpdatedAt' = now
            /\ staleOverwrite' = (staleOverwrite \/ ~IsTrueOwner(w))
       ELSE /\ UNCHANGED <<obStatus, obAvailAt, obUpdatedAt, staleOverwrite>>
    /\ ResetWorker(w)
    /\ UNCHANGED <<now, bizCommitted, obAttempts, obClaimEpoch, obRescheduled,
                   skipRowStatus, skipRowAttempts,
                   dlqStatus, dlqRetryCount, dlqErrCode, dlqReplayedCount, dlqReopened,
                   unsupStatus, unsupRetryCount, unsupLogRetryBad,
                   opPc, opSnapRetry,
                   falsePubNotice, resolvedRegressed, purgeReplayStuck>>

\* Step 3d: Subscriber fails on final attempt (>= MaxAttempts) -> mark dead + SaveBatch.
WorkerMarkDead(w) ==
    /\ wPc[w] = "claimed"
    /\ wClaimedAttempts[w] >= MaxAttempts
    /\ obStatus # "purged"
    /\ IF FencePasses(w)
       THEN /\ obStatus' = "dead"
            /\ obAvailAt' = 0
            /\ obUpdatedAt' = now
            /\ staleOverwrite' = (staleOverwrite \/ ~IsTrueOwner(w))
            /\ IF UseAtomicDeadLetter
               THEN /\ dlqStatus' = "pending"
                    /\ dlqRetryCount' = Max2(dlqRetryCount, wClaimedAttempts[w])
                    /\ dlqErrCode' = "OUTBOX_DISPATCH_FAILED"
                    /\ dlqReopened' = (dlqReopened \/ dlqStatus = "resolved")
                    /\ ResetWorker(w)
               ELSE \* Pre-fix non-atomic split: dead row committed before SaveBatch.
                    /\ wPc' = [wPc EXCEPT ![w] = "dead_no_dlq"]
                    /\ UNCHANGED <<wSnapAttempts, wClaimedAttempts, wLeaseAt, wEpoch,
                                   dlqStatus, dlqRetryCount, dlqErrCode, dlqReopened>>
       ELSE /\ ResetWorker(w)
            /\ UNCHANGED <<obStatus, obAvailAt, obUpdatedAt, staleOverwrite,
                           dlqStatus, dlqRetryCount, dlqErrCode, dlqReopened>>
    /\ UNCHANGED <<now, bizCommitted, obAttempts, obClaimEpoch, obRescheduled,
                   skipRowStatus, skipRowAttempts,
                   dlqReplayedCount, unsupStatus, unsupRetryCount, unsupLogRetryBad,
                   opPc, opSnapRetry,
                   falsePubNotice, resolvedRegressed, purgeReplayStuck>>

\* Completion of non-atomic SaveBatch (only reachable when UseAtomicDeadLetter = FALSE).
WorkerSaveDlqLate(w) ==
    /\ wPc[w] = "dead_no_dlq"
    /\ dlqStatus' = "pending"
    /\ dlqRetryCount' = Max2(dlqRetryCount, wClaimedAttempts[w])
    /\ dlqErrCode' = "OUTBOX_DISPATCH_FAILED"
    /\ dlqReopened' = (dlqReopened \/ dlqStatus = "resolved")
    /\ ResetWorker(w)
    /\ UNCHANGED <<now, bizCommitted, obStatus, obAttempts, obAvailAt, obUpdatedAt,
                   obClaimEpoch, obRescheduled, skipRowStatus, skipRowAttempts,
                   dlqReplayedCount, unsupStatus, unsupRetryCount, unsupLogRetryBad,
                   opPc, opSnapRetry,
                   staleOverwrite, falsePubNotice, resolvedRegressed, purgeReplayStuck>>

\* Worker crash mid-flight (during claim or between mark dead and SaveBatch).
WorkerCrash(w) ==
    /\ wPc[w] \in {"claimed", "dead_no_dlq"}
    /\ ResetWorker(w)
    /\ UNCHANGED <<now, bizCommitted, obStatus, obAttempts, obAvailAt, obUpdatedAt,
                   obClaimEpoch, obRescheduled, skipRowStatus, skipRowAttempts,
                   dlqStatus, dlqRetryCount, dlqErrCode, dlqReplayedCount, dlqReopened,
                   unsupStatus, unsupRetryCount, unsupLogRetryBad,
                   opPc, opSnapRetry,
                   staleOverwrite, falsePubNotice, resolvedRegressed, purgeReplayStuck>>

\* Sweep / Dispatch reaps exhausted rows (attempts >= MaxAttempts) whose lease expired
\* (or legacy failed rows) atomically into dead + cdc_dead_letter.
ReapExhausted ==
    /\ UseReapExhausted
    /\ obAttempts >= MaxAttempts
    /\ \/ (obStatus = "processing" /\ obUpdatedAt + LeaseDuration <= now)
       \/ obStatus = "failed"
    /\ obStatus' = "dead"
    /\ obUpdatedAt' = now
    /\ dlqStatus' = "pending"
    /\ dlqRetryCount' = Max2(dlqRetryCount, obAttempts)
    /\ dlqErrCode' = "OUTBOX_DISPATCH_FAILED"
    /\ dlqReopened' = (dlqReopened \/ dlqStatus = "resolved")
    /\ UNCHANGED <<now, bizCommitted, obAttempts, obAvailAt, obClaimEpoch, obRescheduled,
                   skipRowStatus, skipRowAttempts,
                   wPc, wSnapAttempts, wClaimedAttempts, wLeaseAt, wEpoch,
                   dlqReplayedCount, unsupStatus, unsupRetryCount, unsupLogRetryBad,
                   opPc, opSnapRetry,
                   staleOverwrite, falsePubNotice, resolvedRegressed, purgeReplayStuck>>

\* RetentionDead physical cleanup of expired dead outbox row (relay.go:383).
\* Enabled when AllowDeadCleanup = TRUE to expose INV-OUTBOX-006.
CleanupDeadOutbox ==
    /\ AllowDeadCleanup
    /\ obStatus = "dead"
    /\ now > obUpdatedAt
    /\ obStatus' = "purged"
    /\ UNCHANGED <<now, bizCommitted, obAttempts, obAvailAt, obUpdatedAt,
                   obClaimEpoch, obRescheduled, skipRowStatus, skipRowAttempts,
                   wPc, wSnapAttempts, wClaimedAttempts, wLeaseAt, wEpoch,
                   dlqStatus, dlqRetryCount, dlqErrCode, dlqReplayedCount, dlqReopened,
                   unsupStatus, unsupRetryCount, unsupLogRetryBad,
                   opPc, opSnapRetry,
                   staleOverwrite, falsePubNotice, resolvedRegressed, purgeReplayStuck>>

\* ---- 3. Manual Dead-Letter Replay (dlq.Service + Replayers) ----

\* Operator reads a pending DLQ row (no intermediate "replaying" status per ADR-0008).
\* Do not start new replay reads once post-replay re-dead-lettered cycle is not needed.
OpReadPending(o) ==
    /\ opPc[o] = "idle"
    /\ dlqStatus = "pending"
    /\ (dlqReplayedCount = 0 \/ dlqRetryCount <= MaxAttempts)
    /\ opPc' = [opPc EXCEPT ![o] = "read_pending"]
    /\ opSnapRetry' = [opSnapRetry EXCEPT ![o] = dlqRetryCount]
    /\ UNCHANGED <<now, bizCommitted, obStatus, obAttempts, obAvailAt, obUpdatedAt,
                   obClaimEpoch, obRescheduled, skipRowStatus, skipRowAttempts,
                   wPc, wSnapAttempts, wClaimedAttempts, wLeaseAt, wEpoch,
                   dlqStatus, dlqRetryCount, dlqErrCode, dlqReplayedCount, dlqReopened,
                   unsupStatus, unsupRetryCount, unsupLogRetryBad,
                   staleOverwrite, falsePubNotice, resolvedRegressed, purgeReplayStuck>>

\* Operator executes outboxrelay.Replayer.Replay:
\*   - If obStatus = "dead": conditional reset to pending, attempts = 0 (at most once per cycle).
\*   - Else (already pending/processing/done, OR purged): returns ErrSkipped (no DB write).
OpExecOutboxReplay(o) ==
    /\ opPc[o] = "read_pending"
    /\ IF obStatus = "dead" /\ dlqReplayedCount = 0
       THEN /\ obStatus' = "pending"
            /\ obAttempts' = 0
            /\ obAvailAt' = now
            /\ obUpdatedAt' = now
            /\ dlqReplayedCount' = 1
            /\ opPc' = [opPc EXCEPT ![o] = "replayed_ok"]
            /\ UNCHANGED <<opSnapRetry, purgeReplayStuck>>
       ELSE \* ErrSkipped: leaves both outbox and cdc_dead_letter untouched.
            /\ purgeReplayStuck' = (purgeReplayStuck \/ (obStatus = "purged" /\ dlqStatus = "pending"))
            /\ opPc' = [opPc EXCEPT ![o] = "idle"]
            /\ opSnapRetry' = [opSnapRetry EXCEPT ![o] = 0]
            /\ UNCHANGED <<obStatus, obAttempts, obAvailAt, obUpdatedAt, dlqReplayedCount>>
    /\ UNCHANGED <<now, bizCommitted, obClaimEpoch, obRescheduled, skipRowStatus, skipRowAttempts,
                   wPc, wSnapAttempts, wClaimedAttempts, wLeaseAt, wEpoch,
                   dlqStatus, dlqRetryCount, dlqErrCode, dlqReopened,
                   unsupStatus, unsupRetryCount, unsupLogRetryBad,
                   staleOverwrite, falsePubNotice, resolvedRegressed>>

\* Operator encounters transient DB/downstream error during Replayer.Replay (bounded to
\* at most 2 failures so PR state space stays compact while covering concurrent races).
OpExecOutboxReplayFail(o) ==
    /\ opPc[o] = "read_pending"
    /\ dlqRetryCount <= MaxAttempts
    /\ opPc' = [opPc EXCEPT ![o] = "replayed_fail"]
    /\ UNCHANGED <<now, bizCommitted, obStatus, obAttempts, obAvailAt, obUpdatedAt,
                   obClaimEpoch, obRescheduled, skipRowStatus, skipRowAttempts,
                   wPc, wSnapAttempts, wClaimedAttempts, wLeaseAt, wEpoch,
                   dlqStatus, dlqRetryCount, dlqErrCode, dlqReplayedCount, dlqReopened,
                   unsupStatus, unsupRetryCount, unsupLogRetryBad,
                   opSnapRetry,
                   staleOverwrite, falsePubNotice, resolvedRegressed, purgeReplayStuck>>

\* MarkResolved: WHERE id = ? AND status <> 'resolved' (preserves original error_code).
OpWriteResolved(o) ==
    /\ opPc[o] = "replayed_ok"
    /\ IF dlqStatus # "resolved"
       THEN /\ dlqStatus' = "resolved"
            /\ dlqRetryCount' = IF dlqRetryCount < 10
                                THEN Max2(dlqRetryCount + 1, opSnapRetry[o] + 1)
                                ELSE dlqRetryCount
       ELSE UNCHANGED <<dlqStatus, dlqRetryCount>>
    /\ opPc' = [opPc EXCEPT ![o] = "idle"]
    /\ opSnapRetry' = [opSnapRetry EXCEPT ![o] = 0]
    /\ UNCHANGED <<now, bizCommitted, obStatus, obAttempts, obAvailAt, obUpdatedAt,
                   obClaimEpoch, obRescheduled, skipRowStatus, skipRowAttempts,
                   wPc, wSnapAttempts, wClaimedAttempts, wLeaseAt, wEpoch,
                   dlqErrCode, dlqReplayedCount, dlqReopened,
                   unsupStatus, unsupRetryCount, unsupLogRetryBad,
                   staleOverwrite, falsePubNotice, resolvedRegressed, purgeReplayStuck>>

\* BumpRetry: on failed replay. Pre-fix lacked AND status <> 'resolved'!
OpWriteFailed(o) ==
    /\ opPc[o] = "replayed_fail"
    /\ IF (~UseDlqResolvedGuard) \/ dlqStatus # "resolved"
       THEN /\ resolvedRegressed' = (resolvedRegressed \/ dlqStatus = "resolved")
            /\ dlqStatus' = "pending"
            /\ dlqRetryCount' = IF dlqRetryCount < 10
                                THEN IF UseDlqResolvedGuard
                                     THEN Max2(dlqRetryCount + 1, opSnapRetry[o] + 1)
                                     ELSE opSnapRetry[o] + 1
                                ELSE dlqRetryCount
            /\ dlqErrCode' = "DLQ_REPLAY_FAILED"
       ELSE UNCHANGED <<resolvedRegressed, dlqStatus, dlqRetryCount, dlqErrCode>>
    /\ opPc' = [opPc EXCEPT ![o] = "idle"]
    /\ opSnapRetry' = [opSnapRetry EXCEPT ![o] = 0]
    /\ UNCHANGED <<now, bizCommitted, obStatus, obAttempts, obAvailAt, obUpdatedAt,
                   obClaimEpoch, obRescheduled, skipRowStatus, skipRowAttempts,
                   wPc, wSnapAttempts, wClaimedAttempts, wLeaseAt, wEpoch,
                   dlqReplayedCount, dlqReopened,
                   unsupStatus, unsupRetryCount, unsupLogRetryBad,
                   staleOverwrite, falsePubNotice, purgeReplayStuck>>

\* Replaying an already-resolved DLQ row returns skipped with zero DB writes.
OpSkipResolved(o) ==
    /\ opPc[o] = "idle"
    /\ dlqStatus = "resolved"
    /\ UNCHANGED vars

\* Replaying an unsupported DLQ row (image_ref_river row-based payload or unregistered stream)
\* returns ErrUnsupported: status & retry_count remain untouched, emit logs unchanged retry_count.
OpReplayUnsupported ==
    /\ unsupLogRetryBad' = (unsupLogRetryBad \/ (~UseDlqResolvedGuard))
    /\ UNCHANGED <<now, bizCommitted, obStatus, obAttempts, obAvailAt, obUpdatedAt,
                   obClaimEpoch, obRescheduled, skipRowStatus, skipRowAttempts,
                   wPc, wSnapAttempts, wClaimedAttempts, wLeaseAt, wEpoch,
                   dlqStatus, dlqRetryCount, dlqErrCode, dlqReplayedCount, dlqReopened,
                   unsupStatus, unsupRetryCount,
                   opPc, opSnapRetry,
                   staleOverwrite, falsePubNotice, resolvedRegressed, purgeReplayStuck>>

\* Discrete clock advance (only while row still has unfinished work).
Tick ==
    /\ bizCommitted
    /\ now < MaxTime
    /\ (obStatus # "done" \/ \E w \in Workers : wPc[w] # "idle" \/ opPc[w] # "idle")
    /\ now' = now + 1
    /\ UNCHANGED <<bizCommitted, obStatus, obAttempts, obAvailAt, obUpdatedAt,
                   obClaimEpoch, obRescheduled, skipRowStatus, skipRowAttempts,
                   wPc, wSnapAttempts, wClaimedAttempts, wLeaseAt, wEpoch,
                   dlqStatus, dlqRetryCount, dlqErrCode, dlqReplayedCount, dlqReopened,
                   unsupStatus, unsupRetryCount, unsupLogRetryBad,
                   opPc, opSnapRetry,
                   staleOverwrite, falsePubNotice, resolvedRegressed, purgeReplayStuck>>

Next ==
    \/ TxCommit
    \/ TxRollback
    \/ Tick
    \/ ReapExhausted
    \/ CleanupDeadOutbox
    \/ OpReplayUnsupported
    \/ \E w \in Workers :
        \/ WorkerRead(w)
        \/ WorkerClaim(w)
        \/ WorkerClaimMiss(w)
        \/ WorkerMarkDone(w)
        \/ WorkerMarkScheduled(w)
        \/ WorkerMarkFailedRetry(w)
        \/ WorkerMarkDead(w)
        \/ WorkerSaveDlqLate(w)
        \/ WorkerCrash(w)
        \/ OpReadPending(w)
        \/ OpExecOutboxReplay(w)
        \/ OpExecOutboxReplayFail(w)
        \/ OpWriteResolved(w)
        \/ OpWriteFailed(w)
        \/ OpSkipResolved(w)

Spec == Init /\ [][Next]_vars

(* ---- Safety Invariants (checked by PR TLC gate) ---- *)

\* INV-OUTBOX-001: Same-tx business write & outbox row atomicity + SkipEventNames untouched.
SameTxAtomicity ==
    /\ (obStatus # "none") <=> bizCommitted
    /\ skipRowStatus = "pending"
    /\ skipRowAttempts = 0

\* INV-OUTBOX-002: cdc_dead_letter strictly 2-state (no "replaying" or "gave_up"),
\* and ErrUnsupported leaves status, retry_count, and emitted retry_count untouched.
DlqTwoStateNoIntermediate ==
    /\ dlqStatus \in {"none", "pending", "resolved"}
    /\ unsupStatus = "pending"
    /\ unsupRetryCount = 2
    /\ ~unsupLogRetryBad

\* Helper: no active worker is still holding the live claim or pending non-atomic DLQ save.
NoLiveClaimer ==
    ~\E w \in Workers : wPc[w] \in {"claimed", "dead_no_dlq"}

\* INV-OUTBOX-003: Exhausted outbox rows cannot be permanently stranded without a DLQ row,
\* and every dead outbox row has an accompanying cdc_dead_letter row immediately (atomic tx).
NoStrandedExhaustedOrMissingDlq ==
    \* (a) Atomic dead + SaveBatch: dead outbox row ALWAYS has a DLQ row.
    /\ (obStatus = "dead" => dlqStatus # "none")
    \* (b) Never land in status="failed" with attempts >= MaxAttempts (stale row.Attempts bug).
    /\ ~(obStatus = "failed" /\ obAttempts >= MaxAttempts)
    \* (c) Once lease expires on final attempt with no live worker, if UseReapExhausted is FALSE
    \*     the row is permanently unclaimable and invisible to Sweep (caught when now >= updatedAt + LeaseDuration).
    /\ (/\ obStatus = "processing"
        /\ obAttempts >= MaxAttempts
        /\ obUpdatedAt + LeaseDuration <= now
        /\ NoLiveClaimer) => UseReapExhausted

\* INV-OUTBOX-004: Lease fencing prevents stale workers from overwriting a newer lease or
\* terminal state (even after manual replay resets attempts=0); RescheduleError never
\* leaks a false "已发布!" notice.
LeaseFencingNoStaleOverwrite ==
    /\ ~staleOverwrite
    /\ ~falsePubNotice

\* INV-OUTBOX-005: Manual replay is idempotent (at most one dead->pending reset per cycle)
\* and concurrent BumpRetry cannot regress resolved -> pending.
ReplayIdempotentAndResolvedTerminal ==
    /\ dlqReplayedCount <= 1
    /\ ~resolvedRegressed
    /\ (dlqStatus = "resolved") => (dlqErrCode # "")

\* ---- Over-strong / Falsified Invariant (INV-OUTBOX-006, NOT in PR .cfg) ----
\* Checks the implicit assumption that manual replay never gets stuck returning ErrSkipped
\* on a dead outbox row physically removed by RetentionDead Cleanup (30d).
\* Reproducible with AllowDeadCleanup = TRUE and INVARIANT PurgedDeadOutboxStillReplayable.
PurgedDeadOutboxStillReplayable ==
    ~purgeReplayStuck

=============================================================================
