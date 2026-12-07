------------------------ MODULE media_audit_imageref ------------------------
(*
  Protocol 6: Unified Image Upload, 7-State Audit Machine, Early Callback Handoff,
  ImageRef Ledger Lag & Orphan GC Delete Window (ADR-0034 / #564)

  Faithfully models:
    - backend/internal/media/domain/image.go
        7 image statuses: unknown(0), pass(1), deleted(2), orphaned(3),
        review(4), block(5), pending(6); Displayable() = (pass);
        Attachable() = (pass | review | pending).
    - backend/internal/media/domain/audit.go
        CanTransition(cur, next, source) across all 5 sources:
        callback, callback-pending, api, timeout, manual;
        monotonic severity lattice block(3) > review(2) > pass(1);
        block is irreversible terminal state.
    - backend/internal/media/app/service.go
        Single persist() entry point: Create -> applyPendingAudit (GetDel) ->
        sync CensorNow (api) -> TaskReady + UploadSnapshot (resolveUploadURL).
        HandleAuditCallback: FindByObjectKey -> if missing, Store(redis) +
        Dekker post-Store FindByObjectKey re-check; if found, applyTransition.
        applyTransition: CompareAndUpdateStatus CAS (WHERE id=? AND status=?)
        with bounded reload/re-check so stale snapshots never overwrite stricter
        or terminal statuses and never emit duplicate violation scores (+20).
    - backend/internal/platform/redis/redis_image/enter.go
        StoreAuditStatus atomic Lua script (strictest verdict wins: block > review > pass);
        ConsumeAuditStatus atomic GETDEL.
    - backend/internal/media/app/audit.go
        ApproveAudit / RejectAudit (CAS-safe manual review);
        SweepAuditTimeout (targets only pending, EndAt cutoff prevents starvation).
    - backend/internal/platform/cdc/imageref/{river,article_refs}.go
        Async CDC image_ref_models ledger covering ONLY 4 tables:
        article_models, user_models, banner_models, favorite_models.
        On article soft-delete (deleted_at IS NOT NULL), immediately executes
        DeleteOwnerRefs (hard-delete image_ref_models rows!).
    - backend/internal/media/adapter/mysql/orphan.go
    - backend/internal/media/app/orphan_purge.go
        OrphanPurger.Purge gated by image_gc.enabled (default false);
        rescan reads LedgerSnapshot (avatar flag), LiveRefs (4 tables only,
        deleted_at IS NULL scope), DeletedArticleRefs (JOIN image_ref_models),
        then calls Service.Remove (no cross-table lock between rescan & Remove).

  Mode constants (all TRUE in media_audit_imageref.cfg matching fixed code;
  flip individually to FALSE in a temporary cex.cfg to reproduce pre-fix
  counterexamples recorded in docs/verification/counterexamples/INV-MEDIA-*.md):
    - UseStatusCAS           : applyTransition uses WHERE id=? AND status=? CAS + reload
    - UseStrictestEarlyCache : StoreAuditStatus uses atomic Lua strictest-wins (block>review>pass)
    - UseDekkerRecheck       : HandleAuditCallback re-checks FindByObjectKey after Store
*)

EXTENDS Naturals, FiniteSets, TLC

CONSTANTS
    CbIds,                   \* Set of concurrent Qiniu callback IDs (PR: {1, 2}; nightly: {1, 2, 3})
    CensorVerdicts,          \* Sync CensorNow verdicts (PR: {"pass", "block"}; nightly: {"pass", "review", "block"})
    UseStatusCAS,            \* BOOLEAN
    UseStrictestEarlyCache,  \* BOOLEAN
    UseDekkerRecheck         \* BOOLEAN

ASSUME
    /\ CbIds # {}
    /\ 1 \in CbIds
    /\ CensorVerdicts # {}
    /\ CensorVerdicts \subseteq {"pass", "review", "block"}
    /\ UseStatusCAS \in BOOLEAN
    /\ UseStrictestEarlyCache \in BOOLEAN
    /\ UseDekkerRecheck \in BOOLEAN

AllStatuses == {"unknown", "pass", "deleted", "orphaned", "review", "block", "pending"}
Verdicts    == {"pass", "review", "block"}
AllSources  == {"callback", "callback-pending", "api", "timeout", "manual"}
AutoSources == {"callback", "callback-pending", "api"}
CleanableStatuses == {"pass", "orphaned"}

Displayable(s) == s = "pass"
Attachable(s)  == s \in {"pass", "review", "pending"}

VerdictRank(s) ==
    CASE s = "pass"   -> 1
      [] s = "review" -> 2
      [] s = "block"  -> 3
      [] OTHER        -> 0

\* Exact mirror of media/domain/audit.go:34-71 (Status.CanTransition).
CanTransition(cur, next, src) ==
    IF cur = next \/ cur = "block" \/ next = "unknown" THEN FALSE
    ELSE IF src \in AutoSources THEN
        IF VerdictRank(next) = 0 THEN FALSE
        ELSE IF cur \in {"pending", "unknown"} THEN TRUE
        ELSE IF VerdictRank(cur) = 0 THEN FALSE
        ELSE VerdictRank(next) > VerdictRank(cur)
    ELSE IF src = "timeout" THEN
        cur = "pending" /\ next = "review"
    ELSE IF src = "manual" THEN
        IF next = "pass" THEN cur \in {"pending", "review"}
        ELSE IF next = "block" THEN TRUE
        ELSE FALSE
    ELSE FALSE

\* Exact mirror of media/app/service.go:124-146 (resolveUploadURL).
\* Returns TRUE iff a non-empty URL is exposed.
ResolveUploadURLNonEmpty(auditEnabled, gateEnabled, status) ==
    IF auditEnabled /\ gateEnabled THEN Displayable(status)
    ELSE Attachable(status)

\* Exhaustive static check of all 7 * 7 * 5 = 245 CanTransition triples (ADR-0034).
ASSUME
    \A cur, next \in AllStatuses, src \in AllSources :
        /\ ~CanTransition(cur, cur, src)
        /\ ~CanTransition("block", next, src)
        /\ ~CanTransition(cur, "unknown", src)
        /\ (src \in AutoSources /\ CanTransition(cur, next, src)) =>
            /\ next \in Verdicts
            /\ cur \notin {"deleted", "orphaned"}
            /\ (cur \in Verdicts => VerdictRank(next) > VerdictRank(cur))
        /\ (src = "timeout") => (CanTransition(cur, next, src) <=> (cur = "pending" /\ next = "review"))
        /\ (src = "manual" /\ next = "pass") =>
            (CanTransition(cur, next, src) <=> cur \in {"pending", "review"})
        /\ (src = "manual" /\ next = "block") =>
            (CanTransition(cur, next, src) <=> cur # "block")

\* Exhaustive static check of all 2 * 2 * 7 = 28 ResolveUploadURL combinations (ADR-0034).
ASSUME
    \A ae, ge \in BOOLEAN, s \in AllStatuses :
        /\ ((ae /\ ge) => (ResolveUploadURLNonEmpty(ae, ge, s) <=> (s = "pass")))
        /\ (s \in {"block", "deleted", "orphaned", "unknown"} => ~ResolveUploadURLNonEmpty(ae, ge, s))

\* Concurrent Qiniu callback IDs are supplied via CONSTANT CbIds
\* (PR: {1, 2}; nightly: {1, 2, 3}).

VARIABLES
    \* ---- Upload & 7-state audit phase ----
    imgExists,          \* Whether image row has been inserted by persist() (only writer!)
    imgStatus,          \* DB image_models.status
    everBlocked,        \* Ghost: DB image_models.status has ever reached "block"
    maxAutoRank,        \* Ghost: highest auto verdict rank applied since last manual approve
    manualApproved,     \* Ghost: whether manual approve occurred (allows review -> pass)
    autoDowngraded,     \* Ghost: latched TRUE if DB auto-verdict rank decreased without manual approve
    violationCount,     \* Ghost: number of +20 violation side effects triggered
    persistPc,          \* "init" | "created" | "consumed" | "censoring" | "ready"
    persistLocal,       \* In-memory image.Status held by persist()
    censorVerdict,      \* Verdict returned by sync CensorNow ("none"|"pass"|"review"|"block")
    taskStatus,         \* "pending" | "ready"
    snapURLVisible,     \* Whether UploadSnapshot exposed a non-empty URL (under GateActive=TRUE)
    exposedNonPass,     \* Ghost: latched TRUE if URL exposed while DB status # "pass" or task ready early
    \* ---- Early callback Redis cache (image:audit:<objectKey>) ----
    earlyCache,         \* "none" | "pass" | "review" | "block"
    earlyOverwriteBad,  \* Ghost: latched TRUE if weaker early verdict overwrote stricter cached verdict
    cbPc,               \* [CbIds -> "idle"|"miss_db"|"stored"|"read_db"|"done"]
    cbVerdict,          \* [CbIds -> "none"|"pass"|"review"|"block"]
    cbSnap,             \* [CbIds -> AllStatuses]
    cbDeliveredRank,    \* Ghost: max verdict rank of callbacks that completed ("done")
    \* ---- Timeout & manual admin channels ----
    toPc,               \* "idle" | "read" | "done"
    toSnap,             \* AllStatuses
    manPc,              \* "idle" | "read_approve" | "read_reject" | "done"
    manSnap,            \* AllStatuses
    \* ---- ImageRef ledger lag & Orphan GC window (phase active after pass & grace) ----
    gcEnabled,          \* runtime image_gc.enabled flag
    pastGrace,          \* Whether image is older than 14-day DefaultOrphanGraceDays
    coveredLive,        \* Live ref exists in 4 covered tables (article/user/banner/favorite, deleted_at IS NULL)
    ledgerRef,          \* image_ref_models row exists (lagging async CDC projection of coveredLive)
    trashedArticle,     \* Soft-deleted recoverable article in article_models referencing this image
    uncoveredLive,      \* Live ref exists in collection_models / project_models / chat_msg_models
    gcPc,               \* "idle" | "rescanned" | "purged"
    gcRescanLive,       \* LiveRefs count observed during Purge rescan (4 tables, deleted_at IS NULL)
    gcRescanProtected,  \* DeletedArticleRefs count observed during Purge rescan (JOIN image_ref_models)
    gcAttachedAfterScan \* Ghost: coveredLive attached between GcRescan and GcRemove (TOCTOU)

vars == <<
    imgExists, imgStatus, everBlocked, maxAutoRank, manualApproved, autoDowngraded,
    violationCount, persistPc, persistLocal, censorVerdict, taskStatus,
    snapURLVisible, exposedNonPass,
    earlyCache, earlyOverwriteBad, cbPc, cbVerdict, cbSnap, cbDeliveredRank,
    toPc, toSnap, manPc, manSnap,
    gcEnabled, pastGrace, coveredLive, ledgerRef, trashedArticle, uncoveredLive,
    gcPc, gcRescanLive, gcRescanProtected, gcAttachedAfterScan
>>

Max2(a, b) == IF a >= b THEN a ELSE b

TypeOK ==
    /\ imgExists \in BOOLEAN
    /\ imgStatus \in AllStatuses
    /\ everBlocked \in BOOLEAN
    /\ maxAutoRank \in 0..3
    /\ manualApproved \in BOOLEAN
    /\ autoDowngraded \in BOOLEAN
    /\ violationCount \in 0..5
    /\ persistPc \in {"init", "created", "consumed", "censoring", "ready"}
    /\ persistLocal \in AllStatuses
    /\ censorVerdict \in {"none"} \cup Verdicts
    /\ taskStatus \in {"pending", "ready"}
    /\ snapURLVisible \in BOOLEAN
    /\ exposedNonPass \in BOOLEAN
    /\ earlyCache \in {"none"} \cup Verdicts
    /\ earlyOverwriteBad \in BOOLEAN
    /\ cbPc \in [CbIds -> {"idle", "miss_db", "stored", "read_db", "done"}]
    /\ cbVerdict \in [CbIds -> {"none"} \cup Verdicts]
    /\ cbSnap \in [CbIds -> AllStatuses]
    /\ cbDeliveredRank \in 0..3
    /\ toPc \in {"idle", "read", "done"}
    /\ toSnap \in AllStatuses
    /\ manPc \in {"idle", "read_approve", "read_reject", "done"}
    /\ manSnap \in AllStatuses
    /\ gcEnabled \in BOOLEAN
    /\ pastGrace \in BOOLEAN
    /\ coveredLive \in BOOLEAN
    /\ ledgerRef \in BOOLEAN
    /\ trashedArticle \in BOOLEAN
    /\ uncoveredLive \in BOOLEAN
    /\ gcPc \in {"idle", "rescanned", "purged"}
    /\ gcRescanLive \in BOOLEAN
    /\ gcRescanProtected \in BOOLEAN
    /\ gcAttachedAfterScan \in BOOLEAN

Init ==
    /\ imgExists = FALSE
    /\ imgStatus = "unknown"
    /\ everBlocked = FALSE
    /\ maxAutoRank = 0
    /\ manualApproved = FALSE
    /\ autoDowngraded = FALSE
    /\ violationCount = 0
    /\ persistPc = "init"
    /\ persistLocal = "unknown"
    /\ censorVerdict = "none"
    /\ taskStatus = "pending"
    /\ snapURLVisible = FALSE
    /\ exposedNonPass = FALSE
    /\ earlyCache = "none"
    /\ earlyOverwriteBad = FALSE
    /\ cbPc = [c \in CbIds |-> "idle"]
    /\ cbVerdict = [c \in CbIds |-> "none"]
    /\ cbSnap = [c \in CbIds |-> "unknown"]
    /\ cbDeliveredRank = 0
    /\ toPc = "idle"
    /\ toSnap = "unknown"
    /\ manPc = "idle"
    /\ manSnap = "unknown"
    /\ gcEnabled = FALSE
    /\ pastGrace = FALSE
    /\ coveredLive = FALSE
    /\ ledgerRef = FALSE
    /\ trashedArticle = FALSE
    /\ uncoveredLive = FALSE
    /\ gcPc = "idle"
    /\ gcRescanLive = FALSE
    /\ gcRescanProtected = FALSE
    /\ gcAttachedAfterScan = FALSE

\* Helper: applies a transition with either CAS+reload (fixed) or unconditional UPDATE (pre-fix).
\* Returns [applied, nextDb, nextViolation, nextAutoRank, downgraded]
ApplyResult(snap, next, src, curDb) ==
    IF UseStatusCAS THEN
        \* Bounded CAS loop converges against current DB row status `curDb`.
        IF CanTransition(curDb, next, src) THEN
            [applied |-> TRUE, nextDb |-> next,
             addViol |-> IF next = "block" THEN 1 ELSE 0,
             downgraded |-> FALSE]
        ELSE
            [applied |-> FALSE, nextDb |-> curDb, addViol |-> 0, downgraded |-> FALSE]
    ELSE
        \* Pre-fix bug: CanTransition checked only against stale `snap`, then unconditional UPDATE!
        IF CanTransition(snap, next, src) THEN
            [applied |-> TRUE, nextDb |-> next,
             addViol |-> IF next = "block" THEN 1 ELSE 0,
             downgraded |-> (src # "manual" /\ VerdictRank(curDb) > VerdictRank(next))]
        ELSE
            [applied |-> FALSE, nextDb |-> curDb, addViol |-> 0, downgraded |-> FALSE]

CommitApply(res, src) ==
    /\ imgStatus' = res.nextDb
    /\ everBlocked' = (everBlocked \/ res.nextDb = "block")
    /\ violationCount' = violationCount + res.addViol
    /\ autoDowngraded' = (autoDowngraded \/ res.downgraded)
    /\ manualApproved' = (manualApproved \/ (res.applied /\ src = "manual" /\ res.nextDb = "pass"))
    /\ maxAutoRank' =
        IF res.applied /\ src = "manual" /\ res.nextDb = "pass" THEN 1
        ELSE IF res.applied THEN Max2(maxAutoRank, VerdictRank(res.nextDb))
        ELSE maxAutoRank

\* ---- 1. Unified Upload persist() (only writer of image_models) ----

\* AuditEnabled = TRUE: new image lands in DB as "pending".
PersistCreate ==
    /\ persistPc = "init"
    /\ imgExists' = TRUE
    /\ imgStatus' = "pending"
    /\ persistPc' = "created"
    /\ persistLocal' = "pending"
    /\ UNCHANGED <<everBlocked, maxAutoRank, manualApproved, autoDowngraded,
                   violationCount, censorVerdict, taskStatus, snapURLVisible, exposedNonPass,
                   earlyCache, earlyOverwriteBad, cbPc, cbVerdict, cbSnap, cbDeliveredRank,
                   toPc, toSnap, manPc, manSnap,
                   gcEnabled, pastGrace, coveredLive, ledgerRef, trashedArticle, uncoveredLive,
                   gcPc, gcRescanLive, gcRescanProtected, gcAttachedAfterScan>>

\* applyPendingAudit: atomic GETDEL on image:audit:<objectKey> and applyTransition.
PersistConsumePending ==
    /\ persistPc = "created"
    /\ persistPc' = "consumed"
    /\ IF earlyCache # "none"
       THEN LET res == ApplyResult(persistLocal, earlyCache, "callback-pending", imgStatus) IN
            /\ earlyCache' = "none"
            /\ CommitApply(res, "callback-pending")
            /\ persistLocal' = res.nextDb
       ELSE /\ UNCHANGED <<earlyCache, imgStatus, everBlocked, violationCount,
                           autoDowngraded, manualApproved, maxAutoRank, persistLocal>>
    /\ UNCHANGED <<imgExists, censorVerdict, taskStatus, snapURLVisible, exposedNonPass,
                   earlyOverwriteBad, cbPc, cbVerdict, cbSnap, cbDeliveredRank,
                   toPc, toSnap, manPc, manSnap,
                   gcEnabled, pastGrace, coveredLive, ledgerRef, trashedArticle, uncoveredLive,
                   gcPc, gcRescanLive, gcRescanProtected, gcAttachedAfterScan>>

\* CensorNow step 1: sync HTTP call to Qiniu (while persistLocal is still "pending").
\* Separated from PersistCensorApply so callbacks/timeout/manual interleave concurrently!
PersistCensorStart(v) ==
    /\ persistPc = "consumed"
    /\ persistLocal = "pending"
    /\ v \in CensorVerdicts
    /\ persistPc' = "censoring"
    /\ censorVerdict' = v
    /\ UNCHANGED <<imgExists, imgStatus, everBlocked, maxAutoRank, manualApproved, autoDowngraded,
                   violationCount, persistLocal, taskStatus, snapURLVisible, exposedNonPass,
                   earlyCache, earlyOverwriteBad, cbPc, cbVerdict, cbSnap, cbDeliveredRank,
                   toPc, toSnap, manPc, manSnap,
                   gcEnabled, pastGrace, coveredLive, ledgerRef, trashedArticle, uncoveredLive,
                   gcPc, gcRescanLive, gcRescanProtected, gcAttachedAfterScan>>

\* CensorNow step 2: applyTransition("api") and finalize TaskReady.
PersistCensorApply ==
    /\ persistPc = "censoring"
    /\ LET res == ApplyResult(persistLocal, censorVerdict, "api", imgStatus)
           urlVis == ResolveUploadURLNonEmpty(TRUE, TRUE, res.nextDb)
       IN
        /\ CommitApply(res, "api")
        /\ persistLocal' = res.nextDb
        /\ censorVerdict' = "none"
        /\ persistPc' = "ready"
        /\ taskStatus' = "ready"
        /\ snapURLVisible' = urlVis
        /\ exposedNonPass' = (exposedNonPass \/ (urlVis /\ res.nextDb # "pass"))
    /\ UNCHANGED <<imgExists, earlyCache, earlyOverwriteBad, cbPc, cbVerdict, cbSnap, cbDeliveredRank,
                   toPc, toSnap, manPc, manSnap,
                   gcEnabled, pastGrace, coveredLive, ledgerRef, trashedArticle, uncoveredLive,
                   gcPc, gcRescanLive, gcRescanProtected, gcAttachedAfterScan>>

\* CensorNow failed (network/API error) or skipped because pending callback already settled image:
\* fail closed (stays pending/current), mark TaskReady with current status snapshot.
PersistFinalizeWithoutCensor ==
    /\ persistPc = "consumed"
    /\ LET urlVis == ResolveUploadURLNonEmpty(TRUE, TRUE, persistLocal) IN
        /\ persistPc' = "ready"
        /\ taskStatus' = "ready"
        /\ snapURLVisible' = urlVis
        /\ exposedNonPass' = (exposedNonPass \/ (urlVis /\ persistLocal # "pass"))
    /\ UNCHANGED <<imgExists, imgStatus, everBlocked, maxAutoRank, manualApproved, autoDowngraded,
                   violationCount, persistLocal, censorVerdict,
                   earlyCache, earlyOverwriteBad, cbPc, cbVerdict, cbSnap, cbDeliveredRank,
                   toPc, toSnap, manPc, manSnap,
                   gcEnabled, pastGrace, coveredLive, ledgerRef, trashedArticle, uncoveredLive,
                   gcPc, gcRescanLive, gcRescanProtected, gcAttachedAfterScan>>

\* ---- 2. Async Qiniu Audit Callbacks (2 concurrent arrivals) ----

\* Canonical verdict assignment keeps state space minimal while covering all strictness pairs:
\*   callback 1 carries "block" (strictest), callback 2 carries "pass" or "review",
\*   and any extra nightly callback IDs (e.g. 3) cover the full verdict lattice.
AllowedCbVerdicts(c) ==
    IF c = 1 THEN {"block"}
    ELSE IF c = 2 THEN {"pass", "review"}
    ELSE Verdicts

\* Step 1: FindByObjectKey in HandleAuditCallback (service.go:533).
CbLookup(c, v) ==
    /\ ~pastGrace
    /\ cbPc[c] = "idle"
    /\ v \in AllowedCbVerdicts(c)
    /\ cbVerdict' = [cbVerdict EXCEPT ![c] = v]
    /\ IF ~imgExists
       THEN /\ cbPc' = [cbPc EXCEPT ![c] = "miss_db"]
            /\ UNCHANGED cbSnap
       ELSE /\ cbPc' = [cbPc EXCEPT ![c] = "read_db"]
            /\ cbSnap' = [cbSnap EXCEPT ![c] = imgStatus]
    /\ UNCHANGED <<imgExists, imgStatus, everBlocked, maxAutoRank, manualApproved, autoDowngraded,
                   violationCount, persistPc, persistLocal, censorVerdict, taskStatus,
                   snapURLVisible, exposedNonPass,
                   earlyCache, earlyOverwriteBad, cbDeliveredRank,
                   toPc, toSnap, manPc, manSnap,
                   gcEnabled, pastGrace, coveredLive, ledgerRef, trashedArticle, uncoveredLive,
                   gcPc, gcRescanLive, gcRescanProtected, gcAttachedAfterScan>>

\* Step 2a (early callback): StoreAuditStatus in Redis (redis_image/enter.go:111-119).
CbStoreEarly(c) ==
    /\ cbPc[c] = "miss_db"
    /\ LET v == cbVerdict[c]
           curRank == IF earlyCache = "none" THEN 0 ELSE VerdictRank(earlyCache)
           newRank == VerdictRank(v)
       IN
        IF UseStrictestEarlyCache THEN
            /\ earlyCache' = IF newRank > curRank THEN v ELSE earlyCache
            /\ UNCHANGED earlyOverwriteBad
        ELSE
            \* Pre-fix plain SET: weaker verdict overwrites stricter cached verdict!
            /\ earlyCache' = v
            /\ earlyOverwriteBad' = (earlyOverwriteBad \/ (curRank > newRank))
    /\ IF UseDekkerRecheck
       THEN /\ cbPc' = [cbPc EXCEPT ![c] = "stored"]
            /\ UNCHANGED cbDeliveredRank
       ELSE \* Pre-fix: returns immediately after Store without re-checking DB!
            /\ cbPc' = [cbPc EXCEPT ![c] = "done"]
            /\ cbDeliveredRank' = Max2(cbDeliveredRank, VerdictRank(cbVerdict[c]))
    /\ UNCHANGED <<imgExists, imgStatus, everBlocked, maxAutoRank, manualApproved, autoDowngraded,
                   violationCount, persistPc, persistLocal, censorVerdict, taskStatus,
                   snapURLVisible, exposedNonPass, cbVerdict, cbSnap,
                   toPc, toSnap, manPc, manSnap,
                   gcEnabled, pastGrace, coveredLive, ledgerRef, trashedArticle, uncoveredLive,
                   gcPc, gcRescanLive, gcRescanProtected, gcAttachedAfterScan>>

\* Step 2b (Dekker double-check after Store): re-run FindByObjectKey; if row now exists,
\* consume cache (if still present) and apply strictest verdict via CAS.
CbDekkerRecheck(c) ==
    /\ cbPc[c] = "stored"
    /\ IF imgExists
       THEN LET cached == earlyCache
                pick == IF cached # "none" /\ VerdictRank(cached) > VerdictRank(cbVerdict[c])
                        THEN cached ELSE cbVerdict[c]
                res == ApplyResult(imgStatus, pick, "callback", imgStatus)
            IN
             /\ earlyCache' = "none"
             /\ CommitApply(res, "callback")
       ELSE UNCHANGED <<earlyCache, imgStatus, everBlocked, violationCount,
                        autoDowngraded, manualApproved, maxAutoRank>>
    /\ cbPc' = [cbPc EXCEPT ![c] = "done"]
    /\ cbVerdict' = [cbVerdict EXCEPT ![c] = "none"]
    /\ cbSnap' = [cbSnap EXCEPT ![c] = "unknown"]
    /\ cbDeliveredRank' = Max2(cbDeliveredRank, VerdictRank(cbVerdict[c]))
    /\ UNCHANGED <<imgExists, persistPc, persistLocal, censorVerdict, taskStatus,
                   snapURLVisible, exposedNonPass, earlyOverwriteBad,
                   toPc, toSnap, manPc, manSnap,
                   gcEnabled, pastGrace, coveredLive, ledgerRef, trashedArticle, uncoveredLive,
                   gcPc, gcRescanLive, gcRescanProtected, gcAttachedAfterScan>>

\* Step 2c (normal callback): row existed on lookup -> applyTransition("callback").
CbApply(c) ==
    /\ cbPc[c] = "read_db"
    /\ LET res == ApplyResult(cbSnap[c], cbVerdict[c], "callback", imgStatus) IN
        CommitApply(res, "callback")
    /\ cbPc' = [cbPc EXCEPT ![c] = "done"]
    /\ cbVerdict' = [cbVerdict EXCEPT ![c] = "none"]
    /\ cbSnap' = [cbSnap EXCEPT ![c] = "unknown"]
    /\ cbDeliveredRank' = Max2(cbDeliveredRank, VerdictRank(cbVerdict[c]))
    /\ UNCHANGED <<imgExists, persistPc, persistLocal, censorVerdict, taskStatus,
                   snapURLVisible, exposedNonPass, earlyCache, earlyOverwriteBad,
                   toPc, toSnap, manPc, manSnap,
                   gcEnabled, pastGrace, coveredLive, ledgerRef, trashedArticle, uncoveredLive,
                   gcPc, gcRescanLive, gcRescanProtected, gcAttachedAfterScan>>

\* ---- 3. Timeout Sweep & Manual Admin Channels ----

TimeoutRead ==
    /\ ~pastGrace
    /\ imgExists
    /\ imgStatus = "pending"
    /\ toPc = "idle"
    /\ toPc' = "read"
    /\ toSnap' = imgStatus
    /\ UNCHANGED <<imgExists, imgStatus, everBlocked, maxAutoRank, manualApproved, autoDowngraded,
                   violationCount, persistPc, persistLocal, censorVerdict, taskStatus,
                   snapURLVisible, exposedNonPass,
                   earlyCache, earlyOverwriteBad, cbPc, cbVerdict, cbSnap, cbDeliveredRank,
                   manPc, manSnap,
                   gcEnabled, pastGrace, coveredLive, ledgerRef, trashedArticle, uncoveredLive,
                   gcPc, gcRescanLive, gcRescanProtected, gcAttachedAfterScan>>

TimeoutApply ==
    /\ toPc = "read"
    /\ LET res == ApplyResult(toSnap, "review", "timeout", imgStatus) IN
        CommitApply(res, "timeout")
    /\ toPc' = "done"
    /\ toSnap' = "unknown"
    /\ UNCHANGED <<imgExists, persistPc, persistLocal, censorVerdict, taskStatus,
                   snapURLVisible, exposedNonPass,
                   earlyCache, earlyOverwriteBad, cbPc, cbVerdict, cbSnap, cbDeliveredRank,
                   manPc, manSnap,
                   gcEnabled, pastGrace, coveredLive, ledgerRef, trashedArticle, uncoveredLive,
                   gcPc, gcRescanLive, gcRescanProtected, gcAttachedAfterScan>>

ManualReadApprove ==
    /\ ~pastGrace
    /\ imgExists
    /\ imgStatus \in {"pending", "review"}
    /\ manPc = "idle"
    /\ manPc' = "read_approve"
    /\ manSnap' = imgStatus
    /\ UNCHANGED <<imgExists, imgStatus, everBlocked, maxAutoRank, manualApproved, autoDowngraded,
                   violationCount, persistPc, persistLocal, censorVerdict, taskStatus,
                   snapURLVisible, exposedNonPass,
                   earlyCache, earlyOverwriteBad, cbPc, cbVerdict, cbSnap, cbDeliveredRank,
                   toPc, toSnap,
                   gcEnabled, pastGrace, coveredLive, ledgerRef, trashedArticle, uncoveredLive,
                   gcPc, gcRescanLive, gcRescanProtected, gcAttachedAfterScan>>

ManualApplyApprove ==
    /\ manPc = "read_approve"
    /\ LET res == ApplyResult(manSnap, "pass", "manual", imgStatus) IN
        CommitApply(res, "manual")
    /\ manPc' = "done"
    /\ manSnap' = "unknown"
    /\ UNCHANGED <<imgExists, persistPc, persistLocal, censorVerdict, taskStatus,
                   snapURLVisible, exposedNonPass,
                   earlyCache, earlyOverwriteBad, cbPc, cbVerdict, cbSnap, cbDeliveredRank,
                   toPc, toSnap,
                   gcEnabled, pastGrace, coveredLive, ledgerRef, trashedArticle, uncoveredLive,
                   gcPc, gcRescanLive, gcRescanProtected, gcAttachedAfterScan>>

ManualReadReject ==
    /\ ~pastGrace
    /\ imgExists
    /\ imgStatus # "block"
    /\ manPc = "idle"
    /\ manPc' = "read_reject"
    /\ manSnap' = imgStatus
    /\ UNCHANGED <<imgExists, imgStatus, everBlocked, maxAutoRank, manualApproved, autoDowngraded,
                   violationCount, persistPc, persistLocal, censorVerdict, taskStatus,
                   snapURLVisible, exposedNonPass,
                   earlyCache, earlyOverwriteBad, cbPc, cbVerdict, cbSnap, cbDeliveredRank,
                   toPc, toSnap,
                   gcEnabled, pastGrace, coveredLive, ledgerRef, trashedArticle, uncoveredLive,
                   gcPc, gcRescanLive, gcRescanProtected, gcAttachedAfterScan>>

ManualApplyReject ==
    /\ manPc = "read_reject"
    /\ LET res == ApplyResult(manSnap, "block", "manual", imgStatus) IN
        CommitApply(res, "manual")
    /\ manPc' = "done"
    /\ manSnap' = "unknown"
    /\ UNCHANGED <<imgExists, persistPc, persistLocal, censorVerdict, taskStatus,
                   snapURLVisible, exposedNonPass,
                   earlyCache, earlyOverwriteBad, cbPc, cbVerdict, cbSnap, cbDeliveredRank,
                   toPc, toSnap,
                   gcEnabled, pastGrace, coveredLive, ledgerRef, trashedArticle, uncoveredLive,
                   gcPc, gcRescanLive, gcRescanProtected, gcAttachedAfterScan>>

\* ---- 4. Post-Grace Phase: ImageRef Ledger Lag & Orphan GC Window ----
\* Decoupled via `pastGrace` once audit transitions settle on a pass image so the
\* product state space stays tiny (< 2s) while covering every GC/CDC interleaving!

AuditSettled ==
    /\ persistPc = "ready"
    /\ \A c \in CbIds : cbPc[c] \in {"idle", "done"}
    /\ toPc \in {"idle", "done"}
    /\ manPc \in {"idle", "done"}

EnterGracePassed(en, cov, leg, trash, uncov) ==
    /\ ~pastGrace
    /\ AuditSettled
    /\ imgExists
    /\ imgStatus = "pass"
    /\ en \in BOOLEAN
    /\ cov \in BOOLEAN
    /\ leg \in BOOLEAN
    /\ trash \in BOOLEAN
    /\ uncov \in BOOLEAN
    \* Ledger only tracks covered tables (or trashed article before CDC hard-deletes it);
    \* a freshly soft-deleted article starts with ledgerRef=TRUE until CdcArticleSoftDeleteHardDeletesLedger runs.
    /\ leg => (cov \/ trash)
    /\ trash => leg
    /\ gcEnabled' = en
    /\ pastGrace' = TRUE
    /\ coveredLive' = cov
    /\ ledgerRef' = leg
    /\ trashedArticle' = trash
    /\ uncoveredLive' = uncov
    /\ UNCHANGED <<imgExists, imgStatus, everBlocked, maxAutoRank, manualApproved, autoDowngraded,
                   violationCount, persistPc, persistLocal, censorVerdict, taskStatus,
                   snapURLVisible, exposedNonPass,
                   earlyCache, earlyOverwriteBad, cbPc, cbVerdict, cbSnap, cbDeliveredRank,
                   toPc, toSnap, manPc, manSnap,
                   gcPc, gcRescanLive, gcRescanProtected, gcAttachedAfterScan>>

\* imageref CDC processes article soft-delete: RebuildArticleRefsByRow calls DeleteOwnerRefs
\* (hard-deletes image_ref_models row!), defeating DeletedArticleRefs (article_refs.go:29-31).
CdcArticleSoftDeleteHardDeletesLedger ==
    /\ pastGrace
    /\ gcPc = "idle"
    /\ trashedArticle
    /\ ~coveredLive
    /\ ledgerRef
    /\ ledgerRef' = FALSE
    /\ UNCHANGED <<imgExists, imgStatus, everBlocked, maxAutoRank, manualApproved, autoDowngraded,
                   violationCount, persistPc, persistLocal, censorVerdict, taskStatus,
                   snapURLVisible, exposedNonPass,
                   earlyCache, earlyOverwriteBad, cbPc, cbVerdict, cbSnap, cbDeliveredRank,
                   toPc, toSnap, manPc, manSnap,
                   gcEnabled, pastGrace, coveredLive, trashedArticle, uncoveredLive,
                   gcPc, gcRescanLive, gcRescanProtected, gcAttachedAfterScan>>

\* OrphanPurger.Purge step 1: batch rescan (LedgerSnapshot + LiveRefs + DeletedArticleRefs).
GcRescan ==
    /\ pastGrace
    /\ gcEnabled
    /\ gcPc = "idle"
    /\ imgStatus \in CleanableStatuses
    /\ gcPc' = "rescanned"
    \* LiveRefs scans ONLY the 4 covered tables with deleted_at IS NULL!
    /\ gcRescanLive' = coveredLive
    \* DeletedArticleRefs joins image_ref_models against soft-deleted articles!
    /\ gcRescanProtected' = (trashedArticle /\ ledgerRef)
    /\ UNCHANGED <<imgExists, imgStatus, everBlocked, maxAutoRank, manualApproved, autoDowngraded,
                   violationCount, persistPc, persistLocal, censorVerdict, taskStatus,
                   snapURLVisible, exposedNonPass,
                   earlyCache, earlyOverwriteBad, cbPc, cbVerdict, cbSnap, cbDeliveredRank,
                   toPc, toSnap, manPc, manSnap,
                   gcEnabled, pastGrace, coveredLive, ledgerRef, trashedArticle, uncoveredLive,
                   gcAttachedAfterScan>>

\* Concurrent business write attaches the old pass image between GcRescan and GcRemove (TOCTOU).
AttachCoveredAfterRescan ==
    /\ pastGrace
    /\ gcPc = "rescanned"
    /\ ~coveredLive
    /\ ~gcRescanLive
    /\ ~gcRescanProtected
    /\ coveredLive' = TRUE
    /\ gcAttachedAfterScan' = TRUE
    /\ UNCHANGED <<imgExists, imgStatus, everBlocked, maxAutoRank, manualApproved, autoDowngraded,
                   violationCount, persistPc, persistLocal, censorVerdict, taskStatus,
                   snapURLVisible, exposedNonPass,
                   earlyCache, earlyOverwriteBad, cbPc, cbVerdict, cbSnap, cbDeliveredRank,
                   toPc, toSnap, manPc, manSnap,
                   gcEnabled, pastGrace, ledgerRef, trashedArticle, uncoveredLive,
                   gcPc, gcRescanLive, gcRescanProtected>>

\* OrphanPurger.Purge step 2: calls Service.Remove (storage.Delete then DeleteWithRefs).
GcRemove ==
    /\ pastGrace
    /\ gcEnabled
    /\ gcPc = "rescanned"
    /\ ~gcRescanLive
    /\ ~gcRescanProtected
    /\ gcPc' = "purged"
    /\ imgExists' = FALSE
    /\ imgStatus' = "deleted"
    /\ ledgerRef' = FALSE
    /\ UNCHANGED <<everBlocked, maxAutoRank, manualApproved, autoDowngraded,
                   violationCount, persistPc, persistLocal, censorVerdict, taskStatus,
                   snapURLVisible, exposedNonPass,
                   earlyCache, earlyOverwriteBad, cbPc, cbVerdict, cbSnap, cbDeliveredRank,
                   toPc, toSnap, manPc, manSnap,
                   gcEnabled, pastGrace, coveredLive, trashedArticle, uncoveredLive,
                   gcRescanLive, gcRescanProtected, gcAttachedAfterScan>>

Terminating ==
    /\ \/ (pastGrace /\ (gcPc = "purged" \/ ~gcEnabled \/ (gcPc = "rescanned" /\ (gcRescanLive \/ gcRescanProtected))))
       \/ (AuditSettled /\ imgStatus \in {"block", "review", "pending"} /\ toPc = "done" /\ manPc = "done" /\ \A c \in CbIds : cbPc[c] = "done")
       \/ (AuditSettled /\ imgStatus = "block" /\ \A c \in CbIds : cbPc[c] = "done")
    /\ UNCHANGED vars

Next ==
    \/ PersistCreate
    \/ PersistConsumePending
    \/ \E v \in CensorVerdicts : PersistCensorStart(v)
    \/ PersistCensorApply
    \/ PersistFinalizeWithoutCensor
    \/ \E c \in CbIds : \E v \in AllowedCbVerdicts(c) : CbLookup(c, v)
    \/ \E c \in CbIds : CbStoreEarly(c) \/ CbDekkerRecheck(c) \/ CbApply(c)
    \/ TimeoutRead
    \/ TimeoutApply
    \/ ManualReadApprove
    \/ ManualApplyApprove
    \/ ManualReadReject
    \/ ManualApplyReject
    \/ \E en, cov, leg, trash, uncov \in BOOLEAN : EnterGracePassed(en, cov, leg, trash, uncov)
    \/ CdcArticleSoftDeleteHardDeletesLedger
    \/ GcRescan
    \/ AttachCoveredAfterRescan
    \/ GcRemove
    \/ Terminating

Spec == Init /\ [][Next]_vars

(* ---- Safety Invariants (checked by PR TLC gate) ---- *)

\* INV-MEDIA-001: block is an irreversible terminal state, and violation score (+20)
\* is recorded at most once even under concurrent block arrivals.
BlockIsTerminalAndSingleViolation ==
    /\ (everBlocked => imgStatus = "block")
    /\ violationCount <= 1

\* INV-MEDIA-002: Three automatic channels (api / callback / timeout) strictly follow
\* monotonic lattice block > review > pass; without manual approve, DB verdict rank never drops.
ThreeChannelsStrictestWins ==
    /\ ~autoDowngraded
    /\ (imgExists /\ ~manualApproved /\ imgStatus \in Verdicts) =>
        (VerdictRank(imgStatus) >= maxAutoRank)

\* INV-MEDIA-003: Under GateActive (AuditEnabled /\ AuditGateEnabled), non-pass images never
\* expose a visible URL; task never becomes ready before pending-audit + sync censor settle.
NoVisibleURLBeforePass ==
    /\ ~exposedNonPass
    /\ (taskStatus = "ready" => persistPc = "ready")
    /\ (snapURLVisible /\ ~pastGrace /\ ~everBlocked => (imgStatus = "pass" \/ maxAutoRank >= 1))

\* INV-MEDIA-004: Early callback Redis cache preserves strictest verdict (no pass overwriting block)
\* and Dekker post-Store re-check eliminates lost wakeups between persist() and HandleAuditCallback.
EarlyCallbackNoOverwriteNoLostWakeup ==
    /\ ~earlyOverwriteBad
    /\ (AuditSettled /\ imgExists /\ ~manualApproved /\ cbDeliveredRank > 0) =>
        (VerdictRank(imgStatus) >= cbDeliveredRank)

\* INV-MEDIA-005: For the 4 covered tables (deleted_at IS NULL) without concurrent post-rescan
\* attach, OrphanPurger is safe regardless of arbitrary imageref CDC ledger lag, and performs
\* zero deletions when image_gc.enabled = FALSE.
GcSafeUnderLedgerLagCoveredStatic ==
    /\ (~gcEnabled => gcPc # "purged")
    /\ (gcPc = "purged" /\ ~gcAttachedAfterScan) => ~coveredLive
    /\ (gcPc = "purged") => pastGrace

(* ---- Over-strong / Falsified Invariants (NOT in PR .cfg; real counterexamples recorded) ---- *)

\* INV-MEDIA-006 (已证伪): GC never deletes a live image referenced by uncovered ADR-0034 tables
\* (collection_models.cover, project_models.cover, chat_msg_models.content).
GcNeverDeletesUncoveredLiveRef ==
    (gcPc = "purged") => ~uncoveredLive

\* INV-MEDIA-007 (已证伪): DeletedArticleRefs protects images referenced by soft-deleted articles
\* even after imageref CDC processes the article soft-delete event.
GcProtectsSoftDeletedArticleRefs ==
    (gcPc = "purged") => ~trashedArticle

\* INV-MEDIA-008 (已证伪): GC never deletes an image attached to a covered table between
\* LiveRefs rescan and Service.Remove (batch TOCTOU window).
GcSafeUnderConcurrentAttachToctou ==
    (gcPc = "purged") => ~coveredLive

=============================================================================
