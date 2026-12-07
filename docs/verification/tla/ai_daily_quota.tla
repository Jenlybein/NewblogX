-------------------------- MODULE ai_daily_quota --------------------------
(*
  Protocol 5: AI Daily Quota — Action-Level Precharge, Fail-Closed & Redis Lua Atomicity
  ADR: 0028 (AI daily quota: per-scene, per-user, per-day; BillingPrecharged; fail-closed).

  Faithfully models:
    - backend/internal/ai/callmeta.go                         (Billing enum, 11 Scene* constants, WithCallMeta merge)
    - backend/internal/ai/quota.go                            (SceneDailyLimit, quotaBucketScene, chargeCall, BuyActionQuota)
    - backend/internal/ai/llm.go                              (ChatWithLimit, ChatStream outbound reserve & error release)
    - backend/internal/ai/app/service.go                      (ScoreForGate / Rescore BillingPrecharged, EnsureScoreIfMissing BillingUnmetered)
    - backend/internal/ai/agent/manager.go                    (CreateRun agent_chat BillingPrecharged, agent_router inside runCtx, cancel retains)
    - backend/internal/platform/redis/redis_ai_quota/quota.go (reserveScript, releaseScript, atomic.Bool Swap(true), dailyKey, 26h TTL)
*)

EXTENDS Naturals, FiniteSets, TLC

CONSTANTS
    Workers,                \* Concurrent callers (e.g. {w1, w2})
    DailyLimit,             \* Per-bucket daily cap in PR bound (e.g. 1)
    MaxDay,                 \* Discrete local-TZ calendar day ceiling (e.g. 1)
    FixCompanionBucket      \* TRUE in committed fixed code (INV-QUOTA-004); FALSE reproduces 2x double-bucket leak

(* ---- Pure Combinational Rules (Exhaustively Checked via ASSUME) ---- *)

Billings == {"normal", "precharged", "unmetered"}

AllScenes == {
    "scoring", "metainfo", "overwrite", "diagnose",
    "search_rewrite", "search_answer", "moderation",
    "agent_chat", "article_companion", "agent_router", "agent_dom"
}

\* Matches ai.WithCallMeta (backend/internal/ai/callmeta.go:93-122):
\* non-zero fields overwrite; IsAdmin can only flip FALSE -> TRUE;
\* Billing can never revert back to "normal".
MergeCallMeta(cur, patch) ==
    [ scene   |-> IF patch.scene # "" THEN patch.scene ELSE cur.scene,
      user    |-> IF patch.user # 0 THEN patch.user ELSE cur.user,
      isAdmin |-> cur.isAdmin \/ patch.isAdmin,
      billing |-> IF patch.billing # "normal" THEN patch.billing ELSE cur.billing ]

\* Exhaustive check of WithCallMeta monotonicity (ADR-0028 constraint 3).
ASSUME
    \A b1, b2 \in Billings :
        \A a1, a2 \in BOOLEAN :
            \A u1, u2 \in {0, 1} :
                LET m == MergeCallMeta(
                            [scene |-> "agent_chat", user |-> u1, isAdmin |-> a1, billing |-> b1],
                            [scene |-> "agent_router", user |-> u2, isAdmin |-> a2, billing |-> b2])
                IN
                /\ (b1 # "normal") => (m.billing # "normal")
                /\ a1 => m.isAdmin
                /\ (u1 # 0 /\ u2 = 0) => (m.user = u1)

\* Matches ai.SceneDailyLimit (backend/internal/ai/quota.go:54-78).
SceneLimit(scene, domLimit) ==
    CASE scene \in {"scoring", "metainfo", "overwrite", "diagnose",
                    "search_rewrite", "search_answer", "moderation",
                    "agent_chat", "article_companion"} -> DailyLimit
      [] scene = "agent_dom"                           -> domLimit
      [] OTHER                                         -> 0

\* Matches ai.quotaBucketScene (backend/internal/ai/quota.go):
\* post-fix maps SceneArticleCompanion -> SceneAgentChat while keeping raw CallMeta.Scene for logs.
BucketScene(scene) ==
    IF FixCompanionBucket /\ scene = "article_companion" THEN "agent_chat" ELSE scene

IsExemptOutbound(isAdmin, user, billing, limit) ==
    isAdmin \/ (user = 0) \/ (billing # "normal") \/ (limit <= 0)

ASSUME
    \A sc \in AllScenes \cup {"", "unknown"} :
        /\ (sc = "article_companion") => (SceneLimit(sc, 1) = SceneLimit("agent_chat", 1))
        /\ (sc \in {"", "unknown", "agent_router"}) => (SceneLimit(sc, 1) = 0)
        /\ \A adm \in BOOLEAN, u \in {0, 1}, b \in Billings :
            (adm \/ u = 0 \/ b \in {"precharged", "unmetered"})
                => IsExemptOutbound(adm, u, b, SceneLimit(sc, 1))

(* ---- Concurrent State Machine ---- *)

Buckets == {"scoring", "agent_chat", "article_companion", "metainfo"}
Days == 0..MaxDay
MaxSubSteps == 2

NoLease == [held |-> FALSE, bucket |-> "metainfo", day |-> 0, released |-> FALSE]

VARIABLES
    day,                    \* Local calendar day (0..MaxDay)
    redisDown,              \* Transient Redis failure flag
    bucketUsed,             \* [Buckets x Days -> Nat] Redis key ai:daily:<bucket>:<day>:u1
    bucketExists,           \* [Buckets x Days -> BOOLEAN] Redis key presence (expires after 26h TTL)
    bucketKept,             \* [Buckets x Days -> Nat] completed or user-canceled calls charged to key
    redisReserveCalls,      \* Total invocations of QuotaGate.Reserve across all workers
    billableAttempts,       \* Total non-exempt worker starts (must equal redisReserveCalls)
    wPc,                    \* [Workers -> {"idle", "running", "releasing", "done"}]
    wKind,                  \* [Workers -> {"none", "outbound", "scoring_act", "agent_act", "companion_direct", "router_direct", "exempt"}]
    wLogScene,              \* Raw CallMeta.Scene reported to ai_call_logs
    wStepsLeft,             \* Remaining internal LLM sub-calls
    wChargeCount,           \* Redis Reserve grants held/acquired by this action
    wLlmRan,                \* Whether this worker invoked upstream LLM at least once
    wLease,                 \* Per-worker Reservation record with atomic.Bool released flag
    wOutcome,               \* [Workers -> {"none", "ok", "canceled", "err_upstream", "err_limit", "err_unavail"}]
    agentCompanionOk,       \* [Days -> Nat] combined completed/canceled agent_chat + article_companion count
    leakedQuota,            \* Latched when Release hit Redis error after Swap(true), blocking retry
    unmeteredRouterRan      \* Latched when direct BillingNormal agent_router ran with limit=0

vars == <<
    day, redisDown, bucketUsed, bucketExists, bucketKept,
    redisReserveCalls, billableAttempts,
    wPc, wKind, wLogScene, wStepsLeft, wChargeCount, wLlmRan, wLease, wOutcome,
    agentCompanionOk, leakedQuota, unmeteredRouterRan
>>

ActiveWorkers == \E w \in Workers : wPc[w] # "done"

ActiveHeldInBucket(b, d) ==
    Cardinality({w \in Workers : wLease[w].held /\ ~wLease[w].released /\ wLease[w].bucket = b /\ wLease[w].day = d})

TypeOK ==
    /\ day \in Days
    /\ redisDown \in BOOLEAN
    /\ \A b \in Buckets, d \in Days :
        /\ bucketUsed[<<b, d>>] \in 0..(DailyLimit + Cardinality(Workers))
        /\ bucketExists[<<b, d>>] \in BOOLEAN
        /\ bucketKept[<<b, d>>] \in 0..Cardinality(Workers)
    /\ redisReserveCalls \in 0..Cardinality(Workers)
    /\ billableAttempts \in 0..Cardinality(Workers)
    /\ \A w \in Workers :
        /\ wPc[w] \in {"idle", "running", "releasing", "done"}
        /\ wKind[w] \in {"none", "outbound", "scoring_act", "agent_act",
                         "companion_direct", "router_direct", "exempt"}
        /\ wLogScene[w] \in {"", "metainfo", "scoring", "agent_chat", "article_companion", "agent_router"}
        /\ wStepsLeft[w] \in 0..MaxSubSteps
        /\ wChargeCount[w] \in 0..MaxSubSteps
        /\ wLlmRan[w] \in BOOLEAN
        /\ wLease[w].held \in BOOLEAN
        /\ wLease[w].bucket \in Buckets
        /\ wLease[w].day \in Days
        /\ wLease[w].released \in BOOLEAN
        /\ wOutcome[w] \in {"none", "ok", "canceled", "err_upstream", "err_limit", "err_unavail"}
    /\ \A d \in Days : agentCompanionOk[d] \in 0..Cardinality(Workers)
    /\ leakedQuota \in BOOLEAN
    /\ unmeteredRouterRan \in BOOLEAN

Init ==
    /\ day = 0
    /\ redisDown = FALSE
    /\ bucketUsed = [k \in Buckets \X Days |-> 0]
    /\ bucketExists = [k \in Buckets \X Days |-> FALSE]
    /\ bucketKept = [k \in Buckets \X Days |-> 0]
    /\ redisReserveCalls = 0
    /\ billableAttempts = 0
    /\ wPc = [w \in Workers |-> "idle"]
    /\ wKind = [w \in Workers |-> "none"]
    /\ wLogScene = [w \in Workers |-> ""]
    /\ wStepsLeft = [w \in Workers |-> 0]
    /\ wChargeCount = [w \in Workers |-> 0]
    /\ wLlmRan = [w \in Workers |-> FALSE]
    /\ wLease = [w \in Workers |-> NoLease]
    /\ wOutcome = [w \in Workers |-> "none"]
    /\ agentCompanionOk = [d \in Days |-> 0]
    /\ leakedQuota = FALSE
    /\ unmeteredRouterRan = FALSE

WorkerSym == Permutations(Workers)

ToggleRedis ==
    /\ ActiveWorkers
    /\ redisDown' = ~redisDown
    /\ UNCHANGED <<day, bucketUsed, bucketExists, bucketKept, redisReserveCalls, billableAttempts,
                   wPc, wKind, wLogScene, wStepsLeft, wChargeCount, wLlmRan, wLease, wOutcome,
                   agentCompanionOk, leakedQuota, unmeteredRouterRan>>

\* Roll over to next local calendar day (26h TTL may keep or expire yesterday's bucket).
MidnightRollover(expireOld) ==
    /\ ActiveWorkers
    /\ day < MaxDay
    /\ expireOld \in BOOLEAN
    /\ day' = day + 1
    /\ IF expireOld THEN
            /\ bucketUsed' = [k \in Buckets \X Days |-> IF k[2] = day THEN 0 ELSE bucketUsed[k]]
            /\ bucketExists' = [k \in Buckets \X Days |-> IF k[2] = day THEN FALSE ELSE bucketExists[k]]
       ELSE
            UNCHANGED <<bucketUsed, bucketExists>>
    /\ UNCHANGED <<redisDown, bucketKept, redisReserveCalls, billableAttempts,
                   wPc, wKind, wLogScene, wStepsLeft, wChargeCount, wLlmRan, wLease, wOutcome,
                   agentCompanionOk, leakedQuota, unmeteredRouterRan>>

\* Atomic Redis reserveScript (redis_ai_quota/quota.go:39-51).
StartBillable(w, kind, rawScene, steps) ==
    /\ wPc[w] = "idle"
    /\ LET b == BucketScene(rawScene)
           key == <<b, day>>
           lim == SceneLimit(rawScene, DailyLimit)
       IN
        /\ redisReserveCalls' = redisReserveCalls + 1
        /\ billableAttempts' = billableAttempts + 1
        /\ wKind' = [wKind EXCEPT ![w] = kind]
        /\ wLogScene' = [wLogScene EXCEPT ![w] = rawScene]
        /\ IF redisDown THEN
                \* Fail-closed: ai.quota_unavailable, never enters LLM!
                /\ wPc' = [wPc EXCEPT ![w] = "done"]
                /\ wOutcome' = [wOutcome EXCEPT ![w] = "err_unavail"]
                /\ UNCHANGED <<bucketUsed, bucketExists, wStepsLeft, wChargeCount, wLlmRan, wLease>>
           ELSE IF bucketUsed[key] >= lim THEN
                \* Exhausted: ai.daily_limit_exceeded (distinct from quota_unavailable), never enters LLM!
                /\ wPc' = [wPc EXCEPT ![w] = "done"]
                /\ wOutcome' = [wOutcome EXCEPT ![w] = "err_limit"]
                /\ UNCHANGED <<bucketUsed, bucketExists, wStepsLeft, wChargeCount, wLlmRan, wLease>>
           ELSE
                /\ bucketUsed' = [bucketUsed EXCEPT ![key] = @ + 1]
                /\ bucketExists' = [bucketExists EXCEPT ![key] = TRUE]
                /\ wPc' = [wPc EXCEPT ![w] = "running"]
                /\ wStepsLeft' = [wStepsLeft EXCEPT ![w] = steps]
                /\ wChargeCount' = [wChargeCount EXCEPT ![w] = 1]
                /\ wLlmRan' = [wLlmRan EXCEPT ![w] = TRUE]
                /\ wLease' = [wLease EXCEPT ![w] =
                        [held |-> TRUE, bucket |-> b, day |-> day, released |-> FALSE]]
                /\ UNCHANGED wOutcome
    /\ UNCHANGED <<day, redisDown, bucketKept, agentCompanionOk, leakedQuota, unmeteredRouterRan>>

StartOutbound(w)        == StartBillable(w, "outbound", "metainfo", 1)
StartScoringAction(w)   == StartBillable(w, "scoring_act", "scoring", MaxSubSteps)
StartAgentRun(w)        == StartBillable(w, "agent_act", "agent_chat", MaxSubSteps)
StartCompanionDirect(w) == StartBillable(w, "companion_direct", "article_companion", 1)

\* Direct agent_router outbound call with BillingNormal: SceneDailyLimit returns 0 (unmetered, INV-QUOTA-007).
StartRouterDirect(w) ==
    /\ wPc[w] = "idle"
    /\ wPc' = [wPc EXCEPT ![w] = "done"]
    /\ wKind' = [wKind EXCEPT ![w] = "router_direct"]
    /\ wLogScene' = [wLogScene EXCEPT ![w] = "agent_router"]
    /\ wLlmRan' = [wLlmRan EXCEPT ![w] = TRUE]
    /\ wOutcome' = [wOutcome EXCEPT ![w] = "ok"]
    /\ unmeteredRouterRan' = TRUE
    /\ UNCHANGED <<day, redisDown, bucketUsed, bucketExists, bucketKept,
                   redisReserveCalls, billableAttempts, wStepsLeft, wChargeCount,
                   wLease, agentCompanionOk, leakedQuota>>

\* Exempt calls (IsAdmin=TRUE, UserID=0, BillingUnmetered, limit<=0): never touch Redis, work when redisDown.
RunExemptCall(w) ==
    /\ wPc[w] = "idle"
    /\ wPc' = [wPc EXCEPT ![w] = "done"]
    /\ wKind' = [wKind EXCEPT ![w] = "exempt"]
    /\ wLogScene' = [wLogScene EXCEPT ![w] = "scoring"]
    /\ wChargeCount' = [wChargeCount EXCEPT ![w] = 0]
    /\ wLlmRan' = [wLlmRan EXCEPT ![w] = TRUE]
    /\ wOutcome' = [wOutcome EXCEPT ![w] = "ok"]
    /\ UNCHANGED <<day, redisDown, bucketUsed, bucketExists, bucketKept,
                   redisReserveCalls, billableAttempts, wStepsLeft, wLease,
                   agentCompanionOk, leakedQuota, unmeteredRouterRan>>

\* Precharged sub-call inside multi-step action (scoring chunk or agent_router / tool loop):
\* BillingPrecharged skips chargeCall -> redisReserveCalls and wChargeCount unchanged!
PrechargedSubCall(w) ==
    /\ wPc[w] = "running"
    /\ wStepsLeft[w] > 1
    /\ wStepsLeft' = [wStepsLeft EXCEPT ![w] = @ - 1]
    /\ UNCHANGED <<day, redisDown, bucketUsed, bucketExists, bucketKept,
                   redisReserveCalls, billableAttempts, wPc, wKind, wLogScene,
                   wChargeCount, wLlmRan, wLease, wOutcome,
                   agentCompanionOk, leakedQuota, unmeteredRouterRan>>

FinishSuccess(w) ==
    /\ wPc[w] = "running"
    /\ wStepsLeft[w] = 1
    /\ LET l == wLease[w]
           key == <<l.bucket, l.day>>
           isAgent == wKind[w] \in {"agent_act", "companion_direct"}
       IN
        /\ wPc' = [wPc EXCEPT ![w] = "done"]
        /\ wLogScene' = [wLogScene EXCEPT ![w] = ""]
        /\ wStepsLeft' = [wStepsLeft EXCEPT ![w] = 0]
        /\ wLease' = [wLease EXCEPT ![w] = NoLease]
        /\ wOutcome' = [wOutcome EXCEPT ![w] = "ok"]
        /\ bucketKept' = [bucketKept EXCEPT ![key] = @ + 1]
        /\ agentCompanionOk' = IF isAgent THEN [agentCompanionOk EXCEPT ![l.day] = @ + 1] ELSE agentCompanionOk
    /\ UNCHANGED <<day, redisDown, bucketUsed, bucketExists, redisReserveCalls, billableAttempts,
                   wKind, wChargeCount, wLlmRan, leakedQuota, unmeteredRouterRan>>

\* User-initiated stop on agent run retains quota (ADR-0028 decision 6).
FinishUserCancel(w) ==
    /\ wPc[w] = "running"
    /\ wKind[w] = "agent_act"
    /\ LET l == wLease[w]
           key == <<l.bucket, l.day>>
       IN
        /\ wPc' = [wPc EXCEPT ![w] = "done"]
        /\ wStepsLeft' = [wStepsLeft EXCEPT ![w] = 0]
        /\ wLease' = [wLease EXCEPT ![w] = NoLease]
        /\ wOutcome' = [wOutcome EXCEPT ![w] = "canceled"]
        /\ bucketKept' = [bucketKept EXCEPT ![key] = @ + 1]
        /\ agentCompanionOk' = [agentCompanionOk EXCEPT ![l.day] = @ + 1]
    /\ UNCHANGED <<day, redisDown, bucketUsed, bucketExists, redisReserveCalls, billableAttempts,
                   wKind, wLogScene, wChargeCount, wLlmRan, leakedQuota, unmeteredRouterRan>>

FailUpstream(w) ==
    /\ wPc[w] = "running"
    /\ wPc' = [wPc EXCEPT ![w] = "releasing"]
    /\ wStepsLeft' = [wStepsLeft EXCEPT ![w] = 0]
    /\ wOutcome' = [wOutcome EXCEPT ![w] = "err_upstream"]
    /\ UNCHANGED <<day, redisDown, bucketUsed, bucketExists, bucketKept,
                   redisReserveCalls, billableAttempts, wKind, wLogScene,
                   wChargeCount, wLlmRan, wLease, agentCompanionOk,
                   leakedQuota, unmeteredRouterRan>>

\* Reservation.Release (redis_ai_quota/quota.go:74-87):
\*   if r.released.Swap(true) { return nil }
\*   releaseScript: GET key; if used > 0 then DECR key end
ReleaseOnce(w) ==
    /\ wPc[w] = "releasing"
    /\ wLease[w].held
    /\ LET l == wLease[w]
           key == <<l.bucket, l.day>>
       IN
        IF l.released THEN
            \* Duplicate release (explicit + defer, or retry after error): Swap(true) -> strict no-op!
            /\ wPc' = [wPc EXCEPT ![w] = "done"]
            /\ wLease' = [wLease EXCEPT ![w] = NoLease]
            /\ UNCHANGED <<bucketUsed, leakedQuota>>
        ELSE IF redisDown THEN
            \* Swap(true) latched BEFORE releaseScript.Run errored -> 1 quota unit leaked (INV-QUOTA-006).
            /\ wLease' = [wLease EXCEPT ![w].released = TRUE]
            /\ leakedQuota' = TRUE
            /\ UNCHANGED <<wPc, bucketUsed>>
        ELSE
            \* Atomic Lua releaseScript: DECR only when used > 0 (never negative after TTL expiry).
            /\ bucketUsed' = [bucketUsed EXCEPT ![key] = IF @ > 0 THEN @ - 1 ELSE 0]
            /\ wLease' = [wLease EXCEPT ![w].released = TRUE]
            /\ UNCHANGED <<wPc, leakedQuota>>
    /\ UNCHANGED <<day, redisDown, bucketExists, bucketKept, redisReserveCalls, billableAttempts,
                   wKind, wLogScene, wStepsLeft, wChargeCount, wLlmRan, wOutcome,
                   agentCompanionOk, unmeteredRouterRan>>

FinishReleaseDone(w) ==
    /\ wPc[w] = "releasing"
    /\ wLease[w].released
    /\ wPc' = [wPc EXCEPT ![w] = "done"]
    /\ wLease' = [wLease EXCEPT ![w] = NoLease]
    /\ UNCHANGED <<day, redisDown, bucketUsed, bucketExists, bucketKept,
                   redisReserveCalls, billableAttempts, wKind, wLogScene,
                   wStepsLeft, wChargeCount, wLlmRan, wOutcome,
                   agentCompanionOk, leakedQuota, unmeteredRouterRan>>

Terminating ==
    /\ ~ActiveWorkers
    /\ UNCHANGED vars

Next ==
    \/ ToggleRedis
    \/ \E exp \in BOOLEAN : MidnightRollover(exp)
    \/ \E w \in Workers :
        \/ StartOutbound(w)
        \/ StartScoringAction(w)
        \/ StartAgentRun(w)
        \/ StartCompanionDirect(w)
        \/ StartRouterDirect(w)
        \/ RunExemptCall(w)
        \/ PrechargedSubCall(w)
        \/ FinishSuccess(w)
        \/ FinishUserCancel(w)
        \/ FailUpstream(w)
        \/ ReleaseOnce(w)
        \/ FinishReleaseDone(w)
    \/ Terminating

Spec == Init /\ [][Next]_vars

(* ---- Safety Invariants (Proved in ai_daily_quota.cfg) ---- *)

\* INV-QUOTA-001: Redis Lua reserve/release + atomic.Bool Swap(true) guarantees:
\*   - 0 <= used <= DailyLimit (no overshoot, no negative underflow after TTL expiry);
\*   - when key is live (not expired), used >= kept + currently unreleased active leases (no double-DECR!).
AtomicBucketAtMostLimit ==
    \A b \in Buckets, d \in Days :
        /\ bucketUsed[<<b, d>>] >= 0
        /\ bucketUsed[<<b, d>>] <= DailyLimit
        /\ bucketKept[<<b, d>>] <= DailyLimit
        /\ bucketExists[<<b, d>>] =>
            bucketUsed[<<b, d>>] >= bucketKept[<<b, d>>] + ActiveHeldInBucket(b, d)

\* INV-QUOTA-002: Every billable single- or multi-step action (scoring, agent_chat) charges strictly 1 unit.
MultiStepPrechargedSingleCharge ==
    \A w \in Workers :
        (wKind[w] \in {"outbound", "scoring_act", "agent_act", "companion_direct"}
         /\ wPc[w] \in {"running", "releasing"})
            => wChargeCount[w] = 1

\* INV-QUOTA-003: Quota exhaustion & backend failure both fail closed (distinct codes, LLM never called).
FailClosedOnBackendError ==
    \A w \in Workers :
        wOutcome[w] \in {"err_limit", "err_unavail"} => (~wLlmRan[w] /\ wChargeCount[w] = 0)

\* INV-QUOTA-004: SceneArticleCompanion shares SceneAgentChat daily bucket while keeping raw scene log.
SharedAgentCompanionBucket ==
    /\ \A d \in Days : agentCompanionOk[d] <= DailyLimit
    /\ \A w \in Workers :
        (wKind[w] = "companion_direct" /\ wLease[w].held) =>
            (wLease[w].bucket = "agent_chat" /\ wLogScene[w] = "article_companion")

\* INV-QUOTA-005: Exempt calls never touch QuotaGate.Reserve (exact counter equality with billableAttempts).
ExemptionsNeverTouchRedis ==
    /\ redisReserveCalls = billableAttempts
    /\ \A w \in Workers : (wKind[w] = "exempt") => wChargeCount[w] = 0

(* ---- Falsified Invariants (Omitted from PR .cfg; reproduced via cex.cfg) ---- *)

\* INV-QUOTA-006 (FALSIFIED):
\* Reservation.Release swaps atomic.Bool BEFORE releaseScript.Run; transient Redis error leaks 1 quota unit.
NoQuotaLeakOnReleaseError ==
    ~leakedQuota

\* INV-QUOTA-007 (FALSIFIED):
\* Direct BillingNormal call with SceneAgentRouter maps to limit=0 in SceneDailyLimit (bypasses quota).
DirectAgentRouterMetered ==
    ~unmeteredRouterRan

=============================================================================
