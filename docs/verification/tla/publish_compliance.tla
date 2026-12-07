------------------------ MODULE publish_compliance ------------------------
(*
  Protocol 1: Article Publish Compliance Chain, Quota-Deferred Review & 24h Sweep
  ADRs: 0023 (quality gate), 0025 (risk-gated publish), 0028 (quota-deferred review),
        0030 (async quality gate), 0037 (serial publish chain & 3-tier keyword filter).

  Faithfully models:
    - backend/internal/article/app/filter.go                (dispositionAfterFilter, maxDisposition)
    - backend/internal/article/app/publish_policy.go        (NeedsAsyncJudge, EffectiveAIFailureAction)
    - backend/internal/article/app/submit_outcome.go        (decideSubmit)
    - backend/internal/article/app/submit_pipeline.go       (prepareSubmit, resolveSubmitLanding)
    - backend/internal/article/app/update.go                (Update, system-rejected guard)
    - backend/internal/article/app/system_rejected.go       (rejectSystemRejectedResubmit)
    - backend/internal/article/app/publish_judge.go         (JudgePendingPublish, retry, deferral)
    - backend/internal/article/app/compliance_transition.go (judgeRevision-guarded transitions)
    - backend/internal/article/app/compliance_sweep.go      (SweepDeferredCompliance, EscalateForReview)
    - backend/app/outbox_wiring.go                          (notifySubscriber guarded by FixNotifyVisibilityGuard)
    - backend/app/publish_judge.go                          (redisQualityFailureCounter returning (0, nil))
    - backend/app/moderation_wiring.go                      (LatestScores dropping content_hash)
    - backend/internal/ai/app/service.go                    (EnsureScoreIfMissing skipping existing/unpublished)
*)

EXTENDS Naturals, TLC

CONSTANTS
    AllowSnapshotSkew,      \* FALSE in serialized model; TRUE reproduces MySQL RR write-skew (INV-PUB-007)
    FailureCounterDown,     \* FALSE when Redis healthy; TRUE reproduces (0, nil) swallow liveness bug (INV-PUB-011)
    FixSystemRejectGuard,   \* TRUE in committed fixed code (INV-PUB-004); FALSE reproduces pre-fix draft bypass
    FixStaleVerdictGuard,   \* TRUE in committed fixed code (INV-PUB-005); FALSE reproduces pre-fix TOCTOU
    FixNotifyVisibilityGuard \* TRUE in committed fixed code (INV-PUB-010, T4); FALSE reproduces pre-fix premature notice

(* ---- Pure Combinational Domain Functions (Exhaustively Checked via ASSUME) ---- *)

\* Legacy "mask", "", and unknown strings normalize to "release" (conf.EffectiveContentFilterAction).
NormalizeAction(a) ==
    IF a \in {"release", "draft", "reject"} THEN a ELSE "release"

ActionRank(a) ==
    CASE a = "reject"  -> 3
      [] a = "draft"   -> 2
      [] a = "release" -> 1
      [] OTHER         -> 0

MaxDisposition(a, b) ==
    IF ActionRank(b) > ActionRank(a) THEN b ELSE a

\* Matches Service.dispositionAfterFilter (article/app/filter.go:210-223).
DispositionAfterFilter(blockHit, watchHit, blockCfg, watchCfg) ==
    LET d1 == IF blockHit THEN MaxDisposition("release", NormalizeAction(blockCfg)) ELSE "release"
        d2 == IF watchHit THEN MaxDisposition(d1, NormalizeAction(watchCfg)) ELSE d1
    IN d2

\* Exhaustive check of keyword 3-tier rules (ADR-0037 §2): 2*2*5*4 = 80 cases.
ASSUME
    \A bHit, wHit \in BOOLEAN :
        \A bCfg \in {"release", "draft", "reject", "mask", ""} :
            \A wCfg \in {"release", "draft", "mask", ""} :
                LET d == DispositionAfterFilter(bHit, wHit, bCfg, wCfg) IN
                /\ d \in {"release", "draft", "reject"}
                /\ (~bHit /\ ~wHit) => (d = "release")
                /\ (bHit /\ bCfg = "reject") => (d = "reject")
                /\ (d = "reject") => (bHit /\ bCfg = "reject")
                /\ (bHit /\ bCfg = "draft") => (d = "draft")
                /\ (wHit /\ wCfg = "draft" /\ ~(bHit /\ bCfg = "reject")) => (d = "draft")
                /\ (bCfg \in {"mask", ""} /\ wCfg \in {"mask", ""}) => (d = "release")

\* Policy predicates matching PublishPolicy (article/app/publish_policy.go:27-59).
EffectiveGateEnabled(scoreOn, gateOn) == scoreOn /\ gateOn
NeedsDeferredGate(skip, scoreOn, gateOn, deferred) ==
    (~skip) /\ EffectiveGateEnabled(scoreOn, gateOn) /\ deferred
NeedsSyncGate(scoreOn, gateOn, deferred) ==
    EffectiveGateEnabled(scoreOn, gateOn) /\ (~deferred)
NeedsAsyncJudge(skip, scoreOn, gateOn, deferred, aiOn) ==
    (~skip) /\ (NeedsDeferredGate(skip, scoreOn, gateOn, deferred) \/ aiOn)

EffectiveFailureAction(a) ==
    IF a \in {"manual", "hold", "draft", "release"} THEN a ELSE "manual"

\* Pure submit outcome matching decideSubmit (article/app/submit_outcome.go:41-61).
DecideSubmitVis(skip, scoreOn, gateOn, deferred, aiOn, gateRej, riskRej) ==
    IF riskRej \/ gateRej THEN "visible"
    ELSE IF ~NeedsAsyncJudge(skip, scoreOn, gateOn, deferred, aiOn) THEN "visible"
    ELSE "pending_review"

DecideSubmitStatus(skip, scoreOn, gateOn, deferred, aiOn, gateRej, riskRej) ==
    IF riskRej THEN "rejected"
    ELSE IF gateRej THEN "draft"
    ELSE "published"

\* Exhaustive static check of all 2^5 = 32 policy toggle combinations + risk/gate priority.
ASSUME
    \A skip, scoreOn, gateOn, deferred, aiOn \in BOOLEAN :
        /\ (~scoreOn) => ~EffectiveGateEnabled(scoreOn, gateOn)
        /\ (~scoreOn) => ~NeedsDeferredGate(skip, scoreOn, gateOn, deferred)
        /\ skip => ~NeedsAsyncJudge(skip, scoreOn, gateOn, deferred, aiOn)
        /\ (DecideSubmitStatus(skip, scoreOn, gateOn, deferred, aiOn, TRUE, TRUE) = "rejected")
        /\ (DecideSubmitStatus(skip, scoreOn, gateOn, deferred, aiOn, TRUE, FALSE) = "draft")
        /\ (DecideSubmitVis(skip, scoreOn, gateOn, deferred, aiOn, FALSE, FALSE) = "pending_review"
            <=> NeedsAsyncJudge(skip, scoreOn, gateOn, deferred, aiOn))

\* Exhaustive check of EffectiveFailureAction fail-closed fallback to "manual".
ASSUME
    \A a \in {"manual", "hold", "draft", "release", "", "RELEASE_NOW"} :
        /\ EffectiveFailureAction(a) \in {"manual", "hold", "draft", "release"}
        /\ (a \notin {"manual", "hold", "draft", "release"}) => (EffectiveFailureAction(a) = "manual")

\* Exhaustive check of compliance verdict dispatch (ADR-0025: violation /\ riskLevel >= 2).
NormalizeVerdict(v) ==
    IF v \in {"clean", "suspect", "violation"} THEN v ELSE "suspect"

ComplianceDispatch(v, riskLevel) ==
    LET nv == NormalizeVerdict(v) IN
    IF nv = "clean" THEN "publish"
    ELSE IF nv = "violation" /\ riskLevel >= 2 THEN "auto_reject"
    ELSE "manual_suspect"

ASSUME
    \A v \in {"clean", "suspect", "violation", "weird"} :
        \A lvl \in 0..3 :
            /\ (ComplianceDispatch(v, lvl) = "auto_reject") <=> (v = "violation" /\ lvl >= 2)
            /\ (ComplianceDispatch(v, lvl) = "publish") <=> (v = "clean")
            /\ (v \in {"suspect", "weird"}) => (ComplianceDispatch(v, lvl) = "manual_suspect")
            /\ (v = "violation" /\ lvl < 2) => (ComplianceDispatch(v, lvl) = "manual_suspect")

\* Quality gate barrel rule (article/app/quality_deferred.go:16-42).
BarrelPassed(total, passScore, grayBand, minDim) ==
    (total >= passScore + grayBand) /\ (minDim >= passScore)

ASSUME
    /\ BarrelPassed(70, 60, 5, 60)
    /\ ~BarrelPassed(64, 60, 5, 64)   \* Below publish line (60 + 5 = 65)
    /\ ~BarrelPassed(90, 60, 5, 59)   \* Total high, one weak dimension < 60

\* Sync pipeline short-circuit & event naming (article/app/submit_pipeline.go:105,168-205).
ShortCircuitsDownstream(disp) == disp # "release"
SyncQuotaKept(isSubmit, disp) == isSubmit /\ disp \in {"release", "draft", "reject"}
EmitsFilterDrafted(isSubmit, disp) == isSubmit /\ disp = "draft"

ASSUME
    \A isSubmit \in BOOLEAN :
        \A disp \in {"release", "draft", "reject"} :
            /\ (disp # "release") => ShortCircuitsDownstream(disp)
            /\ (~isSubmit) => ~SyncQuotaKept(isSubmit, disp)
            /\ (~isSubmit) => ~EmitsFilterDrafted(isSubmit, disp)

(* ---- Concurrent State Machine ---- *)

MaxRev == 2
MaxDay == 2
MaxOutboxAttempts == 3
ScoreEscalateThreshold == 3

VARIABLES
    status,             \* "none" | "draft" | "examining" | "published" | "rejected"
    vis,                \* "visible" | "pending_review"
    rev,                \* Content revision 0..MaxRev
    lastDisp,           \* Keyword disposition for current rev: "none" | "release" | "draft" | "reject"
    aiRanForRev,        \* 0 if AI compliance has not run for current rev; else rev
    quality,            \* True quality of current revision: "high" | "low"
    scoreVal,           \* Cached score in article_ai_score_record_models: "none" | "high" | "low"
    scoreRev,           \* Revision that scoreVal actually scored (0..MaxRev)
    sysRejectTask,      \* Pending risk_check / compliance review task (locks system-rejected)
    everSysRejected,    \* Latched once article enters system-rejected (author-only model)
    manualTasks,        \* Pending manual review task count (model_suspect / model_failure / quota_deferred)
    clearance,          \* "none" | "gate_passed" | "gate_not_configured"
    judgedCleanRev,     \* Revision genuinely cleared when set to Published + visible
    day,                \* Discrete day clock: 0 (submit), 1 (next day), 2 (day after)
    updatedDay,         \* Day when article_models.updated_at was last bumped
    outbox,             \* "none" | "ready" | "scheduled" | "lost" | "dlq" | "done"
    schedDay,           \* Day when scheduled outbox event becomes ready
    outboxAttempts,     \* Outbox retry attempt count (0..MaxOutboxAttempts)
    scoreFailCount,     \* Redis article:quality:fail:<id> count (0..ScoreEscalateThreshold)
    judgePc,            \* "idle" | "checking" | "read_examining"
    judgeRev,           \* Snapshot revision captured in tx1 (0..MaxRev)
    judgeClearance,     \* Clearance carried into compliance step
    sweepPc,            \* "idle" | "read_examining"
    quotaUsed,          \* Submit quota charged count (0..MaxRev)
    falseNoticeSent,    \* Latched when notifySubscriber fires "已发布!" for non-visible article
    scoreMisjudged,     \* Latched when stale score falsely rejects good draft OR passes bad edit
    prematurelySwept    \* Latched when healthy rescheduled article is swept by 24h 05:10 cron

vars == <<
    status, vis, rev, lastDisp, aiRanForRev, quality, scoreVal, scoreRev,
    sysRejectTask, everSysRejected, manualTasks, clearance, judgedCleanRev,
    day, updatedDay, outbox, schedDay, outboxAttempts, scoreFailCount,
    judgePc, judgeRev, judgeClearance, sweepPc, quotaUsed,
    falseNoticeSent, scoreMisjudged, prematurelySwept
>>

IsPubliclyVisible == status = "published" /\ vis = "visible"
IsPendingOrDeferred ==
    (status = "published" /\ vis = "pending_review")
    \/ (status = "examining" /\ manualTasks = 0)
IsTerminal ==
    status \in {"draft", "rejected"}
    \/ (status = "published" /\ vis = "visible")
    \/ (status = "examining" /\ manualTasks >= 1)

TypeOK ==
    /\ status \in {"none", "draft", "examining", "published", "rejected"}
    /\ vis \in {"visible", "pending_review"}
    /\ rev \in 0..MaxRev
    /\ lastDisp \in {"none", "release", "draft", "reject"}
    /\ aiRanForRev \in 0..MaxRev
    /\ quality \in {"high", "low"}
    /\ scoreVal \in {"none", "high", "low"}
    /\ scoreRev \in 0..MaxRev
    /\ sysRejectTask \in BOOLEAN
    /\ everSysRejected \in BOOLEAN
    /\ manualTasks \in 0..2
    /\ clearance \in {"none", "gate_passed", "gate_not_configured"}
    /\ judgedCleanRev \in 0..MaxRev
    /\ day \in 0..MaxDay
    /\ updatedDay \in 0..MaxDay
    /\ outbox \in {"none", "ready", "scheduled", "lost", "dlq", "done"}
    /\ schedDay \in 0..MaxDay
    /\ outboxAttempts \in 0..MaxOutboxAttempts
    /\ scoreFailCount \in 0..ScoreEscalateThreshold
    /\ judgePc \in {"idle", "checking", "read_examining"}
    /\ judgeRev \in 0..MaxRev
    /\ judgeClearance \in {"none", "gate_passed", "gate_not_configured"}
    /\ sweepPc \in {"idle", "read_examining"}
    /\ quotaUsed \in 0..MaxRev
    /\ falseNoticeSent \in BOOLEAN
    /\ scoreMisjudged \in BOOLEAN
    /\ prematurelySwept \in BOOLEAN

Init ==
    /\ status = "none"
    /\ vis = "visible"
    /\ rev = 0
    /\ lastDisp = "none"
    /\ aiRanForRev = 0
    /\ quality = "high"
    /\ scoreVal = "none"
    /\ scoreRev = 0
    /\ sysRejectTask = FALSE
    /\ everSysRejected = FALSE
    /\ manualTasks = 0
    /\ clearance = "none"
    /\ judgedCleanRev = 0
    /\ day = 0
    /\ updatedDay = 0
    /\ outbox = "none"
    /\ schedDay = 0
    /\ outboxAttempts = 0
    /\ scoreFailCount = 0
    /\ judgePc = "idle"
    /\ judgeRev = 0
    /\ judgeClearance = "none"
    /\ sweepPc = "idle"
    /\ quotaUsed = 0
    /\ falseNoticeSent = FALSE
    /\ scoreMisjudged = FALSE
    /\ prematurelySwept = FALSE

(* ---- Sync Submit & Author Update Actions ---- *)

\* Initial submit (Create with TargetStatus = StatusExamining).
\* Covers keyword 3-tier disposition: "release", "draft", "reject" (quota kept on all submits).
CreateSubmit(disp, q) ==
    /\ status = "none"
    /\ disp \in {"release", "draft", "reject"}
    /\ q \in {"high", "low"}
    /\ rev' = 1
    /\ lastDisp' = disp
    /\ quality' = q
    /\ quotaUsed' = 1
    /\ updatedDay' = day
    /\ CASE disp = "reject" ->
            /\ status' = "rejected"
            /\ vis' = "visible"
            /\ sysRejectTask' = TRUE
            /\ everSysRejected' = TRUE
            /\ outbox' = "done"   \* article.rejected; downstream score & AI skipped
         [] disp = "draft" ->
            /\ status' = "draft"
            /\ vis' = "visible"
            /\ sysRejectTask' = FALSE
            /\ everSysRejected' = FALSE
            /\ outbox' = "done"   \* article.filter_drafted; downstream score & AI skipped
         [] disp = "release" ->
            /\ status' = "published"
            /\ vis' = "pending_review"
            /\ sysRejectTask' = FALSE
            /\ everSysRejected' = FALSE
            /\ outbox' = "ready"  \* article.published -> publishJudgeSubscriber
    /\ UNCHANGED <<aiRanForRev, scoreVal, scoreRev, manualTasks, clearance, judgedCleanRev,
                   day, schedDay, outboxAttempts, scoreFailCount,
                   judgePc, judgeRev, judgeClearance, sweepPc,
                   falseNoticeSent, scoreMisjudged, prematurelySwept>>

\* Direct visible submit when !NeedsAsyncJudge (e.g. skip_examining OR both deferred gate & AI off).
CreateDirectVisible ==
    /\ status = "none"
    /\ rev' = 1
    /\ lastDisp' = "release"
    /\ quality' = "high"
    /\ quotaUsed' = 1
    /\ status' = "published"
    /\ vis' = "visible"
    /\ clearance' = "gate_not_configured"
    /\ judgedCleanRev' = 1
    /\ updatedDay' = day
    /\ outbox' = "done"
    /\ UNCHANGED <<aiRanForRev, scoreVal, scoreRev, sysRejectTask, everSysRejected,
                   manualTasks, day, schedDay, outboxAttempts, scoreFailCount,
                   judgePc, judgeRev, judgeClearance, sweepPc,
                   falseNoticeSent, scoreMisjudged, prematurelySwept>>

\* Author edits & resubmits while in draft or published (including concurrent edit while judge checks v1!).
\* Also allows human-rejected resubmit (status="rejected" /\ ~sysRejectTask, per #303).
\* Models scanSubmitRisk reading stale scoreVal without content_hash (INV-PUB-009).
AuthorEditResubmit(q) ==
    /\ rev = 1
    /\ status \in {"draft", "published", "rejected"}
    /\ q \in {"high", "low"}
    /\ ~sysRejectTask   \* Direct resubmit blocked when risk_check / compliance task is pending.
    /\ LET riskRejected == (scoreVal = "low")
           staleFalseReject == riskRejected /\ (scoreRev < 2) /\ (q = "high")
       IN
        /\ rev' = 2
        /\ lastDisp' = "release"
        /\ quality' = q
        /\ quotaUsed' = quotaUsed + 1
        /\ updatedDay' = day
        /\ manualTasks' = 0
        /\ outboxAttempts' = 0
        /\ scoreFailCount' = 0
        /\ scoreMisjudged' = (scoreMisjudged \/ staleFalseReject)
        /\ IF riskRejected THEN
                /\ status' = "rejected"
                /\ vis' = "visible"
                /\ sysRejectTask' = TRUE
                /\ everSysRejected' = TRUE
                /\ outbox' = "done"
           ELSE
                /\ status' = "published"
                /\ vis' = "pending_review"
                /\ sysRejectTask' = FALSE
                /\ outbox' = "ready"
                /\ UNCHANGED everSysRejected
    /\ UNCHANGED <<aiRanForRev, scoreVal, scoreRev, clearance, judgedCleanRev,
                   day, schedDay, judgePc, judgeRev, judgeClearance, sweepPc,
                   falseNoticeSent, prematurelySwept>>

\* Author calls Update with TargetStatus = StatusDraft OR non-submit HitDraft edit on a system-rejected article.
\* Pre-fix (FixSystemRejectGuard = FALSE): update.go:150 skips rejectSystemRejectedResubmit!
\* Post-fix (FixSystemRejectGuard = TRUE): update.go guards (intent.IsSubmit || landing.ToDraft || landing.CancelTasksReason != "").
AuthorBackToDraftOrHitDraft(mode) ==
    /\ status = "rejected"
    /\ sysRejectTask
    /\ mode \in {"explicit_draft", "hit_draft"}
    /\ ~FixSystemRejectGuard
    /\ status' = "draft"
    /\ vis' = "visible"
    /\ lastDisp' = IF mode = "hit_draft" THEN "draft" ELSE lastDisp
    /\ sysRejectTask' = FALSE     \* cancelPendingReviewTasks wipes risk_check / compliance task!
    /\ updatedDay' = day
    /\ UNCHANGED <<rev, aiRanForRev, quality, scoreVal, scoreRev, everSysRejected, manualTasks,
                   clearance, judgedCleanRev, day, outbox, schedDay, outboxAttempts,
                   scoreFailCount, judgePc, judgeRev, judgeClearance, sweepPc, quotaUsed,
                   falseNoticeSent, scoreMisjudged, prematurelySwept>>

\* Human reviewer rejects an examining article (no sysRejectTask) -> author may revise & resubmit (#303).
HumanReviewerReject ==
    /\ status = "examining"
    /\ manualTasks >= 1
    /\ judgePc = "idle"
    /\ sweepPc = "idle"
    /\ status' = "rejected"
    /\ vis' = "visible"
    /\ manualTasks' = 0
    /\ updatedDay' = day
    /\ UNCHANGED <<rev, lastDisp, aiRanForRev, quality, scoreVal, scoreRev, sysRejectTask,
                   everSysRejected, clearance, judgedCleanRev, day, outbox, schedDay,
                   outboxAttempts, scoreFailCount, judgePc, judgeRev, judgeClearance,
                   sweepPc, quotaUsed, falseNoticeSent, scoreMisjudged, prematurelySwept>>

(* ---- Async Publish Judge Actions (publish_judge.go + compliance_transition.go) ---- *)

\* Step 1 (tx1): Outbox worker loads article (captures judgeRev), runs score/quality gate, enters compliance check.
JudgeStartQualityPass ==
    /\ judgePc = "idle"
    /\ outbox = "ready"
    /\ IsPendingOrDeferred
    /\ LET \* EnsureScoreIfMissing (ai/app/service.go:580-589) skips if existing != nil OR !article.Published.
           effScore == IF scoreVal # "none" THEN scoreVal
                       ELSE IF status = "published" THEN quality
                       ELSE "none"
           effScoreRev == IF scoreVal # "none" THEN scoreRev
                          ELSE IF status = "published" THEN rev
                          ELSE 0
       IN
        /\ effScore = "high"
        /\ scoreVal' = effScore
        /\ scoreRev' = effScoreRev
        /\ scoreFailCount' = 0
        /\ aiRanForRev' = rev
        /\ judgePc' = "checking"
        /\ judgeRev' = rev
        /\ judgeClearance' = "gate_passed"
        /\ scoreMisjudged' = (scoreMisjudged \/ (effScoreRev < rev /\ quality = "low"))
        /\ UNCHANGED <<status, vis, rev, lastDisp, quality, sysRejectTask, everSysRejected,
                       manualTasks, clearance, judgedCleanRev, day, updatedDay,
                       outbox, schedDay, outboxAttempts, sweepPc, quotaUsed,
                       falseNoticeSent, prematurelySwept>>

\* Quality gate fails (low score) -> demote to draft & short-circuit AI compliance (aiRanForRev unchanged!).
\* notifySubscriber still runs on article.published without checking visibility (INV-PUB-010).
JudgeQualityDemote ==
    /\ judgePc = "idle"
    /\ outbox = "ready"
    /\ IsPendingOrDeferred
    /\ LET effScore == IF scoreVal # "none" THEN scoreVal
                       ELSE IF status = "published" THEN quality
                       ELSE "none"
           effScoreRev == IF scoreVal # "none" THEN scoreRev
                          ELSE IF status = "published" THEN rev
                          ELSE 0
       IN
        /\ effScore = "low"
        /\ scoreVal' = effScore
        /\ scoreRev' = effScoreRev
        /\ status' = "draft"
        /\ vis' = "visible"
        /\ scoreFailCount' = 0
        /\ outbox' = "done"
        /\ updatedDay' = day
        /\ falseNoticeSent' = IF FixNotifyVisibilityGuard THEN falseNoticeSent ELSE TRUE
        /\ UNCHANGED <<rev, lastDisp, aiRanForRev, quality, sysRejectTask, everSysRejected,
                       manualTasks, clearance, judgedCleanRev, day, schedDay, outboxAttempts,
                       judgePc, judgeRev, judgeClearance, sweepPc, quotaUsed,
                       scoreMisjudged, prematurelySwept>>

\* Score unavailable during deferred quality gate (publish_judge.go:247-260).
\* When FailureCounterDown = TRUE (Redis returns (0, nil)), count stays 0 < 3 -> DLQ strands pending_review!
JudgeScoreUnavailable ==
    /\ judgePc = "idle"
    /\ outbox = "ready"
    /\ status = "published"
    /\ vis = "pending_review"
    /\ scoreVal = "none"
    /\ LET nextFail == IF FailureCounterDown THEN 0 ELSE scoreFailCount + 1
           nextAtt  == outboxAttempts + 1
       IN
        /\ IF nextFail >= ScoreEscalateThreshold THEN
                /\ status' = "examining"
                /\ vis' = "visible"
                /\ manualTasks' = 1
                /\ scoreFailCount' = 0
                /\ outbox' = "done"
                /\ outboxAttempts' = nextAtt
                /\ updatedDay' = day
                /\ falseNoticeSent' = IF FixNotifyVisibilityGuard THEN falseNoticeSent ELSE TRUE
           ELSE IF nextAtt >= MaxOutboxAttempts THEN
                /\ scoreFailCount' = nextFail
                /\ outboxAttempts' = nextAtt
                /\ outbox' = "dlq"
                /\ falseNoticeSent' = IF FixNotifyVisibilityGuard THEN falseNoticeSent ELSE TRUE
                /\ UNCHANGED <<status, vis, manualTasks, updatedDay>>
           ELSE
                /\ scoreFailCount' = nextFail
                /\ outboxAttempts' = nextAtt
                /\ falseNoticeSent' = IF FixNotifyVisibilityGuard THEN falseNoticeSent ELSE TRUE
                /\ UNCHANGED <<status, vis, manualTasks, outbox, updatedDay>>
    /\ UNCHANGED <<rev, lastDisp, aiRanForRev, quality, scoreVal, scoreRev, sysRejectTask,
                   everSysRejected, clearance, judgedCleanRev, day, schedDay,
                   judgePc, judgeRev, judgeClearance, sweepPc, quotaUsed,
                   scoreMisjudged, prematurelySwept>>

\* Step 2a (tx2): Compliance returns "clean" (or ai_failure_action="release" after retry) -> publishForCompliance.
\* Pre-fix (FixStaleVerdictGuard = FALSE): promotes current article even if rev # judgeRev!
\* Post-fix (FixStaleVerdictGuard = TRUE): skips stale verdict when rev # judgeRev.
JudgeCommitClean ==
    /\ judgePc = "checking"
    /\ judgePc' = "idle"
    /\ judgeRev' = 0
    /\ judgeClearance' = "none"
    /\ LET revOk == (~FixStaleVerdictGuard) \/ (rev = judgeRev)
           canPromote == revOk /\ IsPendingOrDeferred /\ judgeClearance # "none"
       IN
        /\ IF canPromote THEN
                /\ status' = "published"
                /\ vis' = "visible"
                /\ clearance' = judgeClearance
                /\ judgedCleanRev' = judgeRev
                /\ updatedDay' = day
                /\ outbox' = IF rev = judgeRev THEN "done" ELSE outbox
           ELSE
                /\ outbox' = IF rev = judgeRev THEN "done" ELSE outbox
                /\ UNCHANGED <<status, vis, clearance, judgedCleanRev, updatedDay>>
    /\ UNCHANGED <<rev, lastDisp, aiRanForRev, quality, scoreVal, scoreRev, sysRejectTask,
                   everSysRejected, manualTasks, day, schedDay, outboxAttempts,
                   scoreFailCount, sweepPc, quotaUsed, falseNoticeSent, scoreMisjudged,
                   prematurelySwept>>

\* Step 2b (tx2): Compliance returns high-confidence "violation" (risk_level >= 2) -> autoRejectForCompliance.
JudgeCommitAutoReject ==
    /\ judgePc = "checking"
    /\ judgePc' = "idle"
    /\ judgeRev' = 0
    /\ judgeClearance' = "none"
    /\ LET revOk == (~FixStaleVerdictGuard) \/ (rev = judgeRev)
           canReject == revOk /\ status \in {"examining", "published"}
       IN
        /\ IF canReject THEN
                /\ status' = "rejected"
                /\ vis' = "visible"
                /\ sysRejectTask' = TRUE
                /\ everSysRejected' = TRUE
                /\ manualTasks' = 0
                /\ updatedDay' = day
                /\ outbox' = IF rev = judgeRev THEN "done" ELSE outbox
                /\ falseNoticeSent' = IF FixNotifyVisibilityGuard THEN falseNoticeSent ELSE TRUE
           ELSE
                /\ outbox' = IF rev = judgeRev THEN "done" ELSE outbox
                /\ UNCHANGED <<status, vis, sysRejectTask, everSysRejected, manualTasks,
                               updatedDay, falseNoticeSent>>
    /\ UNCHANGED <<rev, lastDisp, aiRanForRev, quality, scoreVal, scoreRev, clearance,
                   judgedCleanRev, day, schedDay, outboxAttempts, scoreFailCount,
                   sweepPc, quotaUsed, scoreMisjudged, prematurelySwept>>

\* Step 2c (tx2): Exhausted AI failure with ai_failure_action="draft" -> demoteForComplianceFailure.
JudgeCommitFailDraft ==
    /\ judgePc = "checking"
    /\ judgePc' = "idle"
    /\ judgeRev' = 0
    /\ judgeClearance' = "none"
    /\ LET revOk == (~FixStaleVerdictGuard) \/ (rev = judgeRev) IN
        IF revOk /\ IsPendingOrDeferred THEN
            /\ status' = "draft"
            /\ vis' = "visible"
            /\ updatedDay' = day
            /\ outbox' = IF rev = judgeRev THEN "done" ELSE outbox
            /\ falseNoticeSent' = IF FixNotifyVisibilityGuard THEN falseNoticeSent ELSE TRUE
        ELSE
            /\ outbox' = IF rev = judgeRev THEN "done" ELSE outbox
            /\ UNCHANGED <<status, vis, updatedDay, falseNoticeSent>>
    /\ UNCHANGED <<rev, lastDisp, aiRanForRev, quality, scoreVal, scoreRev, sysRejectTask,
                   everSysRejected, manualTasks, clearance, judgedCleanRev, day, schedDay,
                   outboxAttempts, scoreFailCount, sweepPc, quotaUsed,
                   scoreMisjudged, prematurelySwept>>

\* Step 2d (tx2): Compliance returns "suspect" / low violation / exhausted error (manual).
\* Serialized atomic path:
JudgeCommitManualAtomic ==
    /\ judgePc = "checking"
    /\ ~AllowSnapshotSkew
    /\ judgePc' = "idle"
    /\ judgeRev' = 0
    /\ judgeClearance' = "none"
    /\ LET revOk == (~FixStaleVerdictGuard) \/ (rev = judgeRev) IN
        IF revOk /\ IsPendingOrDeferred THEN
            /\ status' = "examining"
            /\ vis' = "visible"
            /\ manualTasks' = manualTasks + 1
            /\ updatedDay' = day
            /\ outbox' = IF rev = judgeRev THEN "done" ELSE outbox
            /\ falseNoticeSent' = IF FixNotifyVisibilityGuard THEN falseNoticeSent ELSE TRUE
        ELSE
            /\ outbox' = IF rev = judgeRev THEN "done" ELSE outbox
            /\ UNCHANGED <<status, vis, manualTasks, updatedDay, falseNoticeSent>>
    /\ UNCHANGED <<rev, lastDisp, aiRanForRev, quality, scoreVal, scoreRev, sysRejectTask,
                   everSysRejected, clearance, judgedCleanRev, day, schedDay,
                   outboxAttempts, scoreFailCount, sweepPc, quotaUsed,
                   scoreMisjudged, prematurelySwept>>

\* Split tx2 under MySQL REPEATABLE READ snapshot read (only when AllowSnapshotSkew = TRUE):
\* backToReviewForCompliance reads examining + 0 tasks without FOR UPDATE, then inserts.
JudgeManualSnapshotRead ==
    /\ AllowSnapshotSkew
    /\ judgePc = "checking"
    /\ status = "examining"
    /\ manualTasks = 0
    /\ rev = judgeRev
    /\ judgePc' = "read_examining"
    /\ UNCHANGED <<status, vis, rev, lastDisp, aiRanForRev, quality, scoreVal, scoreRev,
                   sysRejectTask, everSysRejected, manualTasks, clearance, judgedCleanRev,
                   day, updatedDay, outbox, schedDay, outboxAttempts, scoreFailCount,
                   judgeRev, judgeClearance, sweepPc, quotaUsed, falseNoticeSent,
                   scoreMisjudged, prematurelySwept>>

JudgeManualSnapshotInsert ==
    /\ AllowSnapshotSkew
    /\ judgePc = "read_examining"
    /\ manualTasks < 2
    /\ judgePc' = "idle"
    /\ judgeRev' = 0
    /\ judgeClearance' = "none"
    /\ manualTasks' = manualTasks + 1
    /\ outbox' = "done"
    /\ falseNoticeSent' = IF FixNotifyVisibilityGuard THEN falseNoticeSent ELSE TRUE
    /\ UNCHANGED <<status, vis, rev, lastDisp, aiRanForRev, quality, scoreVal, scoreRev,
                   sysRejectTask, everSysRejected, clearance, judgedCleanRev, day,
                   updatedDay, schedDay, outboxAttempts, scoreFailCount, sweepPc,
                   quotaUsed, scoreMisjudged, prematurelySwept>>

\* Step 2e (tx2): Quota exhausted (or AIFailureHold) -> deferForCompliance + RescheduleError to day+1.
\* On Day >= 1 when already StatusExamining, a.BackToReview returns ErrInvalidTransition,
\* so updatedDay is NOT bumped (compliance_transition.go:62-65)!
JudgeCommitDeferQuota ==
    /\ judgePc = "checking"
    /\ day < MaxDay
    /\ judgePc' = "idle"
    /\ judgeRev' = 0
    /\ judgeClearance' = "none"
    /\ LET revOk == (~FixStaleVerdictGuard) \/ (rev = judgeRev) IN
        IF revOk /\ status = "published" /\ vis = "pending_review" THEN
            /\ status' = "examining"
            /\ vis' = "visible"
            /\ manualTasks' = 0
            /\ updatedDay' = day
            /\ outbox' = "scheduled"
            /\ schedDay' = day + 1
            /\ falseNoticeSent' = IF FixNotifyVisibilityGuard THEN falseNoticeSent ELSE TRUE
        ELSE IF revOk /\ status = "examining" /\ manualTasks = 0 THEN
            \* Day 2 consecutive deferral: updatedDay stays stale! (INV-PUB-008)
            /\ outbox' = "scheduled"
            /\ schedDay' = day + 1
            /\ falseNoticeSent' = IF FixNotifyVisibilityGuard THEN falseNoticeSent ELSE TRUE
            /\ UNCHANGED <<status, vis, manualTasks, updatedDay>>
        ELSE
            /\ outbox' = IF rev = judgeRev THEN "done" ELSE outbox
            /\ UNCHANGED <<status, vis, manualTasks, updatedDay, schedDay, falseNoticeSent>>
    /\ UNCHANGED <<rev, lastDisp, aiRanForRev, quality, scoreVal, scoreRev, sysRejectTask,
                   everSysRejected, clearance, judgedCleanRev, day, outboxAttempts,
                   scoreFailCount, sweepPc, quotaUsed, scoreMisjudged, prematurelySwept>>

\* Scheduled outbox row lost (DB restore / accidental delete) -> rescued by 05:10 sweep.
ScheduledEventLost ==
    /\ outbox = "scheduled"
    /\ judgePc = "idle"
    /\ outbox' = "lost"
    /\ UNCHANGED <<status, vis, rev, lastDisp, aiRanForRev, quality, scoreVal, scoreRev,
                   sysRejectTask, everSysRejected, manualTasks, clearance, judgedCleanRev,
                   day, updatedDay, schedDay, outboxAttempts, scoreFailCount,
                   judgePc, judgeRev, judgeClearance, sweepPc, quotaUsed,
                   falseNoticeSent, scoreMisjudged, prematurelySwept>>

\* No-op drain when event arrives for an article already settled.
JudgeNoopDrain ==
    /\ judgePc = "idle"
    /\ outbox = "ready"
    /\ ~IsPendingOrDeferred
    /\ outbox' = "done"
    /\ UNCHANGED <<status, vis, rev, lastDisp, aiRanForRev, quality, scoreVal, scoreRev,
                   sysRejectTask, everSysRejected, manualTasks, clearance, judgedCleanRev,
                   day, updatedDay, schedDay, outboxAttempts, scoreFailCount,
                   judgePc, judgeRev, judgeClearance, sweepPc, quotaUsed,
                   falseNoticeSent, scoreMisjudged, prematurelySwept>>

(* ---- Clock Rollover & Daily 05:10 Sweep (compliance_sweep.go) ---- *)

AdvanceDay ==
    /\ day < MaxDay
    /\ status # "none"
    /\ day' = day + 1
    /\ outbox' = IF outbox = "scheduled" /\ schedDay <= day + 1 THEN "ready" ELSE outbox
    /\ UNCHANGED <<status, vis, rev, lastDisp, aiRanForRev, quality, scoreVal, scoreRev,
                   sysRejectTask, everSysRejected, manualTasks, clearance, judgedCleanRev,
                   updatedDay, schedDay, outboxAttempts, scoreFailCount,
                   judgePc, judgeRev, judgeClearance, sweepPc, quotaUsed,
                   falseNoticeSent, scoreMisjudged, prematurelySwept>>

\* 05:10 cron SweepDeferredCompliance (grace = 24h => updatedDay < day).
SweepEscalateAtomic ==
    /\ ~AllowSnapshotSkew
    /\ status = "examining"
    /\ manualTasks = 0
    /\ updatedDay < day
    /\ manualTasks' = manualTasks + 1
    /\ prematurelySwept' = (prematurelySwept \/ (outbox = "scheduled" /\ schedDay > day))
    /\ UNCHANGED <<status, vis, rev, lastDisp, aiRanForRev, quality, scoreVal, scoreRev,
                   sysRejectTask, everSysRejected, clearance, judgedCleanRev,
                   day, updatedDay, outbox, schedDay, outboxAttempts, scoreFailCount,
                   judgePc, judgeRev, judgeClearance, sweepPc, quotaUsed,
                   falseNoticeSent, scoreMisjudged>>

\* Split sweep escalation under MySQL REPEATABLE READ snapshot read (AllowSnapshotSkew = TRUE):
SweepSnapshotRead ==
    /\ AllowSnapshotSkew
    /\ sweepPc = "idle"
    /\ status = "examining"
    /\ manualTasks = 0
    /\ updatedDay < day
    /\ sweepPc' = "read_examining"
    /\ UNCHANGED <<status, vis, rev, lastDisp, aiRanForRev, quality, scoreVal, scoreRev,
                   sysRejectTask, everSysRejected, manualTasks, clearance, judgedCleanRev,
                   day, updatedDay, outbox, schedDay, outboxAttempts, scoreFailCount,
                   judgePc, judgeRev, judgeClearance, quotaUsed,
                   falseNoticeSent, scoreMisjudged, prematurelySwept>>

SweepSnapshotInsert ==
    /\ AllowSnapshotSkew
    /\ sweepPc = "read_examining"
    /\ manualTasks < 2
    /\ sweepPc' = "idle"
    /\ manualTasks' = manualTasks + 1
    /\ prematurelySwept' = (prematurelySwept \/ (outbox = "scheduled" /\ schedDay > day))
    /\ UNCHANGED <<status, vis, rev, lastDisp, aiRanForRev, quality, scoreVal, scoreRev,
                   sysRejectTask, everSysRejected, clearance, judgedCleanRev,
                   day, updatedDay, outbox, schedDay, outboxAttempts, scoreFailCount,
                   judgePc, judgeRev, judgeClearance, quotaUsed,
                   falseNoticeSent, scoreMisjudged>>

Terminating ==
    /\ status # "none"
    /\ (IsTerminal \/ (outbox = "dlq" /\ day = MaxDay))
    /\ judgePc = "idle"
    /\ sweepPc = "idle"
    /\ outbox \in {"done", "lost", "dlq"}
    /\ UNCHANGED vars

Next ==
    \/ \E d \in {"release", "draft", "reject"}, q \in {"high", "low"} : CreateSubmit(d, q)
    \/ CreateDirectVisible
    \/ \E q \in {"high", "low"} : AuthorEditResubmit(q)
    \/ \E m \in {"explicit_draft", "hit_draft"} : AuthorBackToDraftOrHitDraft(m)
    \/ HumanReviewerReject
    \/ JudgeStartQualityPass
    \/ JudgeQualityDemote
    \/ JudgeScoreUnavailable
    \/ JudgeCommitClean
    \/ JudgeCommitAutoReject
    \/ JudgeCommitFailDraft
    \/ JudgeCommitManualAtomic
    \/ JudgeManualSnapshotRead
    \/ JudgeManualSnapshotInsert
    \/ JudgeCommitDeferQuota
    \/ ScheduledEventLost
    \/ JudgeNoopDrain
    \/ AdvanceDay
    \/ SweepEscalateAtomic
    \/ SweepSnapshotRead
    \/ SweepSnapshotInsert
    \/ Terminating

Fairness ==
    /\ WF_vars(JudgeStartQualityPass)
    /\ WF_vars(JudgeQualityDemote)
    /\ WF_vars(JudgeScoreUnavailable)
    /\ WF_vars(JudgeCommitClean)
    /\ WF_vars(JudgeCommitAutoReject)
    /\ WF_vars(JudgeCommitFailDraft)
    /\ WF_vars(JudgeCommitManualAtomic)
    /\ WF_vars(JudgeManualSnapshotRead)
    /\ WF_vars(JudgeManualSnapshotInsert)
    /\ WF_vars(JudgeNoopDrain)
    /\ WF_vars(AdvanceDay)
    /\ WF_vars(SweepEscalateAtomic)
    /\ WF_vars(SweepSnapshotRead)
    /\ WF_vars(SweepSnapshotInsert)

Spec == Init /\ [][Next]_vars /\ Fairness

(* ---- Safety Invariants (Proved in publish_compliance.cfg) ---- *)

\* INV-PUB-001: Keyword non-release disposition short-circuits downstream AI compliance and keeps submit quota.
KeywordThreeTierShortCircuit ==
    /\ (lastDisp \in {"draft", "reject"} => aiRanForRev # rev)
    /\ (lastDisp = "reject" => status = "rejected" /\ sysRejectTask)
    /\ (status # "none" => quotaUsed = rev)

\* INV-PUB-002: Public visibility requires valid QualityClearance and never exposes pending_review.
PolicyToggleAndQualityClearanceSound ==
    /\ (vis = "pending_review" => ~IsPubliclyVisible)
    /\ (IsPubliclyVisible => clearance \in {"gate_passed", "gate_not_configured"})

\* INV-PUB-004: System-rejected article (pending risk_check/compliance task) is terminal for author updates.
SystemRejectedTerminal ==
    everSysRejected => (status = "rejected" /\ sysRejectTask)

\* INV-PUB-005: A stale compliance verdict for v1 never promotes edited v2 to Published + visible.
NoStaleVerdictPromotion ==
    IsPubliclyVisible => (judgedCleanRev = rev)

\* INV-PUB-006: Under serialized tx execution, concurrent midnight reschedule and 05:10 sweep
\* create at most 1 pending manual review task.
DeferredSweepIdempotentWhenSerialized ==
    manualTasks <= 1

(* ---- Temporal Liveness Property (Proved under healthy Redis failure counter) ---- *)

\* INV-PUB-003: Every article entering pending_review or deferred examining eventually reaches a terminal state.
PendingReviewEventuallyTerminal ==
    IsPendingOrDeferred ~> IsTerminal

(* ---- Falsified Invariants / Properties (Omitted from PR .cfg; reproduced via cex.cfg) ---- *)

\* INV-PUB-007 (FALSIFIED when AllowSnapshotSkew = TRUE):
\* MySQL REPEATABLE READ snapshot read without FOR UPDATE allows 2 concurrent manual review tasks.
NoDoubleManualTaskUnderSnapshotRead ==
    manualTasks <= 1

\* INV-PUB-008 (FALSIFIED):
\* Day-2 consecutive deferral does not bump updated_at, so 05:10 sweep escalates a healthy rescheduled article.
HealthyMultiDayDeferralNotSwept ==
    ~prematurelySwept

\* INV-PUB-009 (FALSIFIED):
\* Missing content_hash validation on LatestScores / EnsureScoreIfMissing causes false rejection & gate bypass.
ScoreFreshnessAcrossEdits ==
    ~scoreMisjudged

\* INV-PUB-010 (fixed in T4 when FixNotifyVisibilityGuard = TRUE; FALSIFIED when FALSE):
\* outbox_wiring.go notifySubscriber checks StatusPublished /\ VisibilityVisible before sending "已发布!".
PublishNoticeOnlyWhenTrulyVisible ==
    ~falseNoticeSent

\* INV-PUB-011 (FALSIFIED when FailureCounterDown = TRUE):
\* Swallowed Redis error in redisQualityFailureCounter returns (0, nil) -> DLQ leaves article stuck in pending_review.
PendingReviewTerminalWhenFailureCounterDegraded ==
    IsPendingOrDeferred ~> IsTerminal

=============================================================================
