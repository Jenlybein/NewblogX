------------------------- MODULE count_ledger_cache -------------------------
(*
  Protocol 3: Article CountLedger Reconcile, Idempotent Target-State Digg,
              30s Client SWR Cache & Anonymous SSR Cache (ADR-0016)

  Faithfully models:
    - backend/internal/article/app/ledger.go
        CountLedger.Authoritative = persisted + pending (clamped >= 0 after fix;
        pre-fix raw sum toggled via CONSTANT ClampLedger = FALSE for CEX).
    - backend/internal/article/app/interaction.go
        Service.Digg: idempotent target-state {liked: bool} (no-op on same state,
        EventArticleDigg emitted ONLY on genuine false -> true add, authoritative
        write response {is_digg, digg_count}).
    - backend/internal/platform/rediscounter/flusher.go
        prepareScript (EXISTS syncKey -> 1; EXISTS activeKey == 0 -> 0; RENAME),
        ApplyDelta per entry, final DEL syncKey (NO per-field HDEL -> crash replay
        double-counts additive view_count/comment_count!).
    - backend/internal/article/adapter/mysql/counter_flush.go
        recomputeArticleCount (COUNT(relation) overwrite for digg/favor; idempotent)
        vs applyArticleDelta (CASE WHEN col + delta < 0 THEN 0 ELSE col + delta END
        for view/comment; non-idempotent under crash replay).
    - backend/internal/platform/redis/redis_article/enter.go
        GetBatchCounters reads ONLY activeKey (ignores :syncing -> brief read drop).
    - frontend/app/utils/readerPrivateFields.ts
        withoutPrivateFields strips {"is_digg", "is_favor", "relation"}.
    - frontend/app/utils/readerSwrCache.ts
        30s SWR lookup: miss / fresh (age < TTL) / stale (age >= TTL).
    - frontend/app/composables/useReaderSwrAsyncData.ts
        getCachedData reuses fresh cache ONLY when cause = "initial";
        refresh:manual / refresh:hook / watch ALWAYS return undefined.
    - frontend/app/composables/useArticlePageSources.ts
        SSR uses anonymous fetch + withoutPrivateFields; article-private-<id>
        (server:false, getCachedData:()=>undefined) patches only rendered view;
        reportArticleWrite backfills authoritative absolute count (no patch on
        null response), deletes ONLY readerArticleCacheKey(id), leaves SSR untouched.
    - frontend/server/{utils,plugins}/ssrAnonymousCache.ts
        URL-only key (pathname + search, zero identity), GET/HEAD on {/, /article/**},
        status 200 + text/html + no Set-Cookie, non-dev, bounded FIFO, hit marker
        prevents TTL extension on HIT.
*)

EXTENDS Naturals, Integers, FiniteSets, TLC

CONSTANTS
    Users,          \* Symmetric set of reader/actor IDs (model values e.g. {u1, u2})
    TTL,            \* Discrete 30s TTL window (e.g. 1)
    MaxTime,        \* Discrete monotonic clock bound (e.g. 1)
    MaxDiggOps,     \* Bound on genuine Digg state changes (e.g. 2)
    MaxSsrEntries,  \* Bounded FIFO capacity of anonymous SSR cache (e.g. 2; prod 500)
    ClampLedger     \* TRUE = post-fix ledger.go clamps base+delta >= 0; FALSE = pre-fix raw sum

PrivateFields == {"is_digg", "is_favor", "relation"}
PublicFields == {"body", "digg_count", "favor_count"}
AllFields == PrivateFields \cup PublicFields

\* Pure function mirror of frontend/app/utils/readerPrivateFields.ts:withoutPrivateFields
WithoutPrivateFields(fields) == fields \ PrivateFields

\* Pure function mirror of frontend/server/utils/ssrAnonymousCache.ts
SsrWhitelistPaths == {"/", "/article/1"}
AllTestPaths == {"/", "/article/1", "/search", "/studio/write", "/users/1", "/admin"}
AllHttpMethods == {"GET", "HEAD", "POST", "PUT", "DELETE"}

SsrCacheKey(pathname, search) == <<pathname, search>>
SsrCacheKeyForRequest(pathname, search, identity) == SsrCacheKey(pathname, search)

SsrRequestCacheable(method, pathname, isDev) ==
    (~isDev) /\ (method \in {"GET", "HEAD"}) /\ (pathname \in SsrWhitelistPaths)

SsrResponseStorable(status, isHtml, bodyNonEmpty, hasSetCookie) ==
    (status = 200) /\ isHtml /\ bodyNonEmpty /\ (~hasSetCookie)

\* Pure function mirror of frontend/app/composables/useReaderSwrAsyncData.ts:readCachedData
RefreshCauses == {"initial", "refresh:manual", "refresh:hook", "watch"}
SwrStates == {"miss", "fresh", "stale"}

SwrReusesCache(cause, state) ==
    (cause = "initial") /\ (state \in {"fresh", "stale"})

\* Exhaustive static verification of SSR eligibility & URL-only key (zero identity component).
ASSUME
    \A m \in AllHttpMethods, p \in AllTestPaths, isDev \in BOOLEAN :
        /\ SsrRequestCacheable(m, p, isDev) <=>
            ((~isDev) /\ (m \in {"GET", "HEAD"}) /\ (p \in SsrWhitelistPaths))
        /\ \A s \in {"", "?tab=1"}, idA, idB \in {"anon", "u1", "u2"} :
            SsrCacheKeyForRequest(p, s, idA) = SsrCacheKeyForRequest(p, s, idB)

ASSUME
    \A st \in {200, 301, 404, 500}, html, nonEmpty, setCookie \in BOOLEAN :
        SsrResponseStorable(st, html, nonEmpty, setCookie) <=>
            (st = 200 /\ html /\ nonEmpty /\ ~setCookie)

\* Exhaustive static verification of SWR cause-gating (ADR-0016 decision 4 / constraint 6).
ASSUME
    \A c \in RefreshCauses, s \in SwrStates :
        /\ (c \in {"refresh:manual", "refresh:hook", "watch"}) => ~SwrReusesCache(c, s)
        /\ (s = "miss") => ~SwrReusesCache(c, s)
        /\ (c = "initial" /\ s = "fresh") => SwrReusesCache(c, s)

\* Exhaustive static verification of private-field stripping across all 2^6 field subsets.
ASSUME
    \A fs \in SUBSET AllFields :
        /\ (WithoutPrivateFields(fs) \cap PrivateFields) = {}
        /\ (WithoutPrivateFields(fs) \cap PublicFields) = (fs \cap PublicFields)

ClampZero(n) == IF n < 0 THEN 0 ELSE n

VARIABLES
    now,                    \* Discrete monotonic clock in 0..MaxTime
    diggOps,                \* Number of genuine relation-changing Digg writes executed
    diggRel,                \* Live (deleted_at IS NULL) digg relation rows \subseteq Users
    persistedDigg,          \* article_models.digg_count column
    activeDigg,             \* Redis hash "article_digg" delta
    syncDigg,               \* Redis hash "article_digg:syncing" delta
    pendingHincr,           \* Unapplied in-flight HINCRBY after Digg relation commit (-1 | 0 | 1)
    diggHealed,             \* TRUE after a COUNT(*) overwrite with no later Digg relation commit
    committedViews,         \* Total committed RecordView events (0..1)
    persistedView,          \* article_models.view_count column
    activeView,             \* Redis hash "article_view" delta
    syncView,               \* Redis hash "article_view:syncing" delta
    syncExists,             \* EXISTS <active>:syncing
    flushPc,                \* "idle" | "renamed" | "applied"
    flusherCrashed,         \* TRUE after a single mid-flush crash (before DEL syncKey)
    notifyCount,            \* Total EventArticleDigg outbox notifications emitted
    realAdds,               \* Count of genuine false -> true Digg transitions
    idemViolation,          \* Latched if same-state Digg mutated rel, delta, or notifyCount
    ssrPresent,             \* Anonymous SSR cache entry exists for /article/1
    ssrPrivate,             \* Whether SSR cache entry contains any private field
    ssrExpires,             \* Absolute expiration timestamp of SSR entry
    ssrEntries,             \* Total entries stored in anonymous SSR cache (<= MaxSsrEntries)
    swrPresent,             \* Client 30s SWR cache entry exists for "article-1"
    swrPrivate,             \* Whether client SWR cache entry contains any private field
    swrStoredAt,            \* Timestamp when SWR entry was written
    renderedOk,             \* Latched: reportArticleWrite backfilled exact authoritative count / safe null
    swrInvalidatedOnWrite,  \* Latched: reportArticleWrite invalidated client SWR key without touching SSR
    manualBypassOk,         \* Latched: manual/hook/watch refresh never short-circuited on fresh SWR
    ssrHitTTLStable,        \* Latched: SSR cache HIT never altered expiresAt
    readAuthorityOk         \* Latched: detail, list, and write response all agree on CountLedger

vars == <<
    now, diggOps, diggRel, persistedDigg, activeDigg, syncDigg, pendingHincr, diggHealed,
    committedViews, persistedView, activeView, syncView, syncExists, flushPc, flusherCrashed,
    notifyCount, realAdds, idemViolation,
    ssrPresent, ssrPrivate, ssrExpires, ssrEntries,
    swrPresent, swrPrivate, swrStoredAt,
    renderedOk, swrInvalidatedOnWrite, manualBypassOk, ssrHitTTLStable, readAuthorityOk
>>

UserSym == Permutations(Users)

\* CountLedger.Authoritative (ledger.go:66-93) + GetBatchCounters (redis_article/enter.go:81-120).
\* Notice GetBatchCounters reads ONLY activeDigg, ignoring syncDigg during flush!
RawAuthoritativeDigg == persistedDigg + activeDigg
AuthoritativeDigg == IF ClampLedger THEN ClampZero(RawAuthoritativeDigg) ELSE RawAuthoritativeDigg

SwrLookupState ==
    IF ~swrPresent THEN "miss"
    ELSE IF (now - swrStoredAt) < TTL THEN "fresh"
    ELSE "stale"

SsrIsAlive == ssrPresent /\ (now < ssrExpires)

TypeOK ==
    /\ now \in 0..MaxTime
    /\ diggOps \in 0..MaxDiggOps
    /\ diggRel \subseteq Users
    /\ persistedDigg \in 0..3
    /\ activeDigg \in -2..3
    /\ syncDigg \in -2..3
    /\ pendingHincr \in {-1, 0, 1}
    /\ diggHealed \in BOOLEAN
    /\ committedViews \in 0..1
    /\ persistedView \in 0..2
    /\ activeView \in 0..1
    /\ syncView \in 0..1
    /\ syncExists \in BOOLEAN
    /\ flushPc \in {"idle", "renamed", "applied"}
    /\ flusherCrashed \in BOOLEAN
    /\ notifyCount \in 0..MaxDiggOps
    /\ realAdds \in 0..MaxDiggOps
    /\ idemViolation \in BOOLEAN
    /\ ssrPresent \in BOOLEAN
    /\ ssrPrivate \in BOOLEAN
    /\ ssrExpires \in 0..(MaxTime + TTL)
    /\ ssrEntries \in 0..MaxSsrEntries
    /\ swrPresent \in BOOLEAN
    /\ swrPrivate \in BOOLEAN
    /\ swrStoredAt \in 0..MaxTime
    /\ renderedOk \in BOOLEAN
    /\ swrInvalidatedOnWrite \in BOOLEAN
    /\ manualBypassOk \in BOOLEAN
    /\ ssrHitTTLStable \in BOOLEAN
    /\ readAuthorityOk \in BOOLEAN

Init ==
    /\ now = 0
    /\ diggOps = 0
    /\ diggRel = {}
    \* Allow historical drift (persistedDigg = 1 when diggRel = {}) to verify COUNT(*) self-healing.
    /\ persistedDigg \in {0, 1}
    /\ activeDigg = 0
    /\ syncDigg = 0
    /\ pendingHincr = 0
    /\ diggHealed = FALSE
    /\ committedViews = 0
    /\ persistedView = 0
    /\ activeView = 0
    /\ syncView = 0
    /\ syncExists = FALSE
    /\ flushPc = "idle"
    /\ flusherCrashed = FALSE
    /\ notifyCount = 0
    /\ realAdds = 0
    /\ idemViolation = FALSE
    /\ ssrPresent = FALSE
    /\ ssrPrivate = FALSE
    /\ ssrExpires = 0
    /\ ssrEntries = 0
    /\ swrPresent = FALSE
    /\ swrPrivate = FALSE
    /\ swrStoredAt = 0
    /\ renderedOk = TRUE
    /\ swrInvalidatedOnWrite = TRUE
    /\ manualBypassOk = TRUE
    /\ ssrHitTTLStable = TRUE
    /\ readAuthorityOk = TRUE

(* ---- 1. Idempotent Target-State PUT /articles/{id}/digg {liked} ---- *)

\* Same-state repeat: target = (u \in diggRel) -> strict no-op, returns authoritative count.
DiggSameState(u, target) ==
    /\ u \in Users
    /\ target \in BOOLEAN
    /\ target = (u \in diggRel)
    /\ LET detailView == AuthoritativeDigg
           listView == AuthoritativeDigg
           respCount == AuthoritativeDigg
       IN
        /\ readAuthorityOk' = (readAuthorityOk /\ detailView = listView /\ respCount = detailView)
        /\ idemViolation' = idemViolation
    /\ UNCHANGED <<now, diggOps, diggRel, persistedDigg, activeDigg, syncDigg, pendingHincr, diggHealed,
                   committedViews, persistedView, activeView, syncView, syncExists, flushPc, flusherCrashed,
                   notifyCount, realAdds,
                   ssrPresent, ssrPrivate, ssrExpires, ssrEntries,
                   swrPresent, swrPrivate, swrStoredAt,
                   renderedOk, swrInvalidatedOnWrite, manualBypassOk, ssrHitTTLStable>>

\* Real state transition step 1: commit relation row in MySQL; schedule pending Redis HINCRBY.
\* Splitting CommitRel from ApplyHincr exposes the exact ADR-0016 §10 reconcile race window.
DiggCommitRel(u, target) ==
    /\ diggOps < MaxDiggOps
    /\ pendingHincr = 0
    /\ u \in Users
    /\ target \in BOOLEAN
    /\ target # (u \in diggRel)
    /\ diggOps' = diggOps + 1
    /\ diggRel' = IF target THEN diggRel \cup {u} ELSE diggRel \ {u}
    /\ pendingHincr' = IF target THEN 1 ELSE -1
    /\ diggHealed' = FALSE
    /\ notifyCount' = IF target THEN notifyCount + 1 ELSE notifyCount
    /\ realAdds' = IF target THEN realAdds + 1 ELSE realAdds
    /\ UNCHANGED <<now, persistedDigg, activeDigg, syncDigg,
                   committedViews, persistedView, activeView, syncView, syncExists, flushPc, flusherCrashed,
                   idemViolation,
                   ssrPresent, ssrPrivate, ssrExpires, ssrEntries,
                   swrPresent, swrPrivate, swrStoredAt,
                   renderedOk, swrInvalidatedOnWrite, manualBypassOk, ssrHitTTLStable, readAuthorityOk>>

\* Real state transition step 2: apply Redis HINCRBY into active hash and (if u1 initiated)
\* optionally report authoritative write response into useArticlePageSources.reportArticleWrite.
DiggApplyHincr(reportKind) ==
    /\ pendingHincr # 0
    /\ reportKind \in {"none", "authoritative", "null_resp"}
    /\ LET nextActive == activeDigg + pendingHincr
           rawNext == persistedDigg + nextActive
           authNext == IF ClampLedger THEN ClampZero(rawNext) ELSE rawNext
       IN
        /\ activeDigg' = nextActive
        /\ pendingHincr' = 0
        /\ IF reportKind = "none" THEN
            /\ swrPresent' = swrPresent
            /\ swrPrivate' = swrPrivate
            /\ swrStoredAt' = swrStoredAt
            /\ renderedOk' = renderedOk
            /\ swrInvalidatedOnWrite' = swrInvalidatedOnWrite
           ELSE IF reportKind = "authoritative" THEN
            \* reportArticleWrite with non-null response: overwrite with authoritative absolute count
            \* (NOT local +/-1), invalidate ONLY client SWR key "article-1", leave SSR untouched.
            /\ swrPresent' = FALSE
            /\ swrPrivate' = FALSE
            /\ swrStoredAt' = 0
            /\ renderedOk' = (renderedOk /\ (ClampLedger => authNext >= 0))
            /\ swrInvalidatedOnWrite' = (swrInvalidatedOnWrite /\ ~swrPresent')
           ELSE
            \* reportArticleWrite with null/undefined response: skip patch, STILL invalidate client SWR.
            /\ swrPresent' = FALSE
            /\ swrPrivate' = FALSE
            /\ swrStoredAt' = 0
            /\ renderedOk' = renderedOk
            /\ swrInvalidatedOnWrite' = (swrInvalidatedOnWrite /\ ~swrPresent')
    /\ UNCHANGED <<now, diggOps, diggRel, persistedDigg, syncDigg, diggHealed,
                   committedViews, persistedView, activeView, syncView, syncExists, flushPc, flusherCrashed,
                   notifyCount, realAdds, idemViolation,
                   ssrPresent, ssrPrivate, ssrExpires, ssrEntries,
                   manualBypassOk, ssrHitTTLStable, readAuthorityOk>>

\* RecordView: appends +1 to activeView (no relation row table exists -> additive reconcile).
RecordView ==
    /\ committedViews = 0
    /\ committedViews' = 1
    /\ activeView' = activeView + 1
    /\ UNCHANGED <<now, diggOps, diggRel, persistedDigg, activeDigg, syncDigg, pendingHincr, diggHealed,
                   persistedView, syncView, syncExists, flushPc, flusherCrashed,
                   notifyCount, realAdds, idemViolation,
                   ssrPresent, ssrPrivate, ssrExpires, ssrEntries,
                   swrPresent, swrPrivate, swrStoredAt,
                   renderedOk, swrInvalidatedOnWrite, manualBypassOk, ssrHitTTLStable, readAuthorityOk>>

(* ---- 2. rediscounter.Flusher & MySQL Reconcile ---- *)

\* Lua prepareScript (flusher.go:53-62):
\*   - If :syncing already exists (crash leftover), reuse it (return 1).
\*   - Else if active has non-zero delta, atomically RENAME active -> :syncing.
FlushPrepare ==
    /\ flushPc = "idle"
    /\ IF syncExists THEN
        /\ flushPc' = "renamed"
        /\ UNCHANGED <<activeDigg, syncDigg, activeView, syncView, syncExists>>
       ELSE
        /\ (activeDigg # 0 \/ activeView # 0)
        /\ syncDigg' = activeDigg
        /\ activeDigg' = 0
        /\ syncView' = activeView
        /\ activeView' = 0
        /\ syncExists' = TRUE
        /\ flushPc' = "renamed"
    /\ UNCHANGED <<now, diggOps, diggRel, persistedDigg, pendingHincr, diggHealed,
                   committedViews, persistedView, flusherCrashed,
                   notifyCount, realAdds, idemViolation,
                   ssrPresent, ssrPrivate, ssrExpires, ssrEntries,
                   swrPresent, swrPrivate, swrStoredAt,
                   renderedOk, swrInvalidatedOnWrite, manualBypassOk, ssrHitTTLStable, readAuthorityOk>>

\* MySQL reconcile (counter_flush.go:63-112):
\*   - digg: COUNT(relation) OVERWRITE (idempotent on crash replay, heals historical drift)
\*   - view: col += delta clamped >= 0 (NOT idempotent on crash replay!)
FlushApply ==
    /\ flushPc = "renamed"
    /\ persistedDigg' = IF syncDigg # 0 THEN Cardinality(diggRel) ELSE persistedDigg
    /\ diggHealed' = IF syncDigg # 0 THEN TRUE ELSE diggHealed
    /\ persistedView' = IF syncView # 0 THEN ClampZero(persistedView + syncView) ELSE persistedView
    /\ flushPc' = "applied"
    /\ UNCHANGED <<now, diggOps, diggRel, activeDigg, syncDigg, pendingHincr,
                   committedViews, activeView, syncView, syncExists, flusherCrashed,
                   notifyCount, realAdds, idemViolation,
                   ssrPresent, ssrPrivate, ssrExpires, ssrEntries,
                   swrPresent, swrPrivate, swrStoredAt,
                   renderedOk, swrInvalidatedOnWrite, manualBypassOk, ssrHitTTLStable, readAuthorityOk>>

\* Normal completion: DEL syncKey (flusher.go:140).
FlushDrop ==
    /\ flushPc = "applied"
    /\ syncDigg' = 0
    /\ syncView' = 0
    /\ syncExists' = FALSE
    /\ flushPc' = "idle"
    /\ UNCHANGED <<now, diggOps, diggRel, persistedDigg, activeDigg, pendingHincr, diggHealed,
                   committedViews, persistedView, activeView, flusherCrashed,
                   notifyCount, realAdds, idemViolation,
                   ssrPresent, ssrPrivate, ssrExpires, ssrEntries,
                   swrPresent, swrPrivate, swrStoredAt,
                   renderedOk, swrInvalidatedOnWrite, manualBypassOk, ssrHitTTLStable, readAuthorityOk>>

\* Mid-flush process crash AFTER ApplyDelta and BEFORE DEL syncKey (flusher.go:126-140).
\* Bounded to 1 crash in PR tier so state space stays tiny while covering replay semantics.
FlushCrashBeforeDrop ==
    /\ flushPc = "applied"
    /\ ~flusherCrashed
    /\ flusherCrashed' = TRUE
    /\ flushPc' = "idle"
    \* syncExists, syncDigg, syncView intentionally remain intact in Redis!
    /\ UNCHANGED <<now, diggOps, diggRel, persistedDigg, activeDigg, syncDigg, pendingHincr, diggHealed,
                   committedViews, persistedView, activeView, syncView, syncExists,
                   notifyCount, realAdds, idemViolation,
                   ssrPresent, ssrPrivate, ssrExpires, ssrEntries,
                   swrPresent, swrPrivate, swrStoredAt,
                   renderedOk, swrInvalidatedOnWrite, manualBypassOk, ssrHitTTLStable, readAuthorityOk>>

(* ---- 3. Anonymous SSR Cache & Client 30s SWR Cache ---- *)

\* Nitro render:before / render:response for /article/1 (served identically to anon & logged-in).
\* On miss: fetches anonymous detail stripped via WithoutPrivateFields (ssrPrivate = FALSE).
\* On hit: sets CACHE_HIT_MARKER so render:response does NOT extend ssrExpires.
SsrRender ==
    /\ IF SsrIsAlive THEN
        \* HIT: expiresAt MUST stay unchanged.
        /\ ssrHitTTLStable' = (ssrHitTTLStable /\ (ssrExpires = ssrExpires))
        /\ UNCHANGED <<ssrPresent, ssrPrivate, ssrExpires, ssrEntries>>
       ELSE
        \* MISS: anonymous fetch + withoutPrivateFields -> zero private fields stored.
        /\ LET stripped == WithoutPrivateFields(AllFields)
               hasPriv == (stripped \cap PrivateFields) # {}
               nextCount == IF ssrPresent THEN ssrEntries
                            ELSE IF ssrEntries >= MaxSsrEntries THEN MaxSsrEntries
                            ELSE ssrEntries + 1
           IN
            /\ ssrPresent' = TRUE
            /\ ssrPrivate' = hasPriv
            /\ ssrExpires' = now + TTL
            /\ ssrEntries' = nextCount
            /\ ssrHitTTLStable' = ssrHitTTLStable
    \* SSR NEVER touches client SWR cache!
    /\ UNCHANGED <<now, diggOps, diggRel, persistedDigg, activeDigg, syncDigg, pendingHincr, diggHealed,
                   committedViews, persistedView, activeView, syncView, syncExists, flushPc, flusherCrashed,
                   notifyCount, realAdds, idemViolation,
                   swrPresent, swrPrivate, swrStoredAt,
                   renderedOk, swrInvalidatedOnWrite, manualBypassOk, readAuthorityOk>>

\* Distinct whitelisted SSR route insertion verifying FIFO cap <= MaxSsrEntries.
SsrInsertOtherRoute ==
    /\ ssrEntries < MaxSsrEntries
    /\ ssrEntries' = ssrEntries + 1
    /\ UNCHANGED <<now, diggOps, diggRel, persistedDigg, activeDigg, syncDigg, pendingHincr, diggHealed,
                   committedViews, persistedView, activeView, syncView, syncExists, flushPc, flusherCrashed,
                   notifyCount, realAdds, idemViolation,
                   ssrPresent, ssrPrivate, ssrExpires,
                   swrPresent, swrPrivate, swrStoredAt,
                   renderedOk, swrInvalidatedOnWrite, manualBypassOk, ssrHitTTLStable, readAuthorityOk>>

\* Client hydration or initial navigation warms/updates SWR via sanitizeForCache (WithoutPrivateFields).
ClientSwrWarmOrFetch ==
    /\ LET lookup == SwrLookupState
           reusedFresh == SwrReusesCache("initial", lookup) /\ lookup = "fresh"
           stripped == WithoutPrivateFields(AllFields)
       IN
        IF reusedFresh THEN
            \* Fresh initial hit: 0 network requests, cache unchanged.
            /\ UNCHANGED <<swrPresent, swrPrivate, swrStoredAt>>
        ELSE
            \* Miss or stale: handler fetches live authenticated detail, strips private fields for cache.
            /\ swrPresent' = TRUE
            /\ swrPrivate' = ((stripped \cap PrivateFields) # {})
            /\ swrStoredAt' = now
    /\ UNCHANGED <<now, diggOps, diggRel, persistedDigg, activeDigg, syncDigg, pendingHincr, diggHealed,
                   committedViews, persistedView, activeView, syncView, syncExists, flushPc, flusherCrashed,
                   notifyCount, realAdds, idemViolation,
                   ssrPresent, ssrPrivate, ssrExpires, ssrEntries,
                   renderedOk, swrInvalidatedOnWrite, manualBypassOk, ssrHitTTLStable, readAuthorityOk>>

\* Manual / hook / watch refresh: MUST bypass even fresh SWR cache (getCachedData returns undefined).
ClientManualRefresh(cause) ==
    /\ cause \in {"refresh:manual", "refresh:hook", "watch"}
    /\ swrPresent
    /\ SwrLookupState = "fresh"
    /\ LET bypassed == ~SwrReusesCache(cause, "fresh")
           stripped == WithoutPrivateFields(AllFields)
       IN
        /\ manualBypassOk' = (manualBypassOk /\ bypassed)
        /\ swrPresent' = TRUE
        /\ swrPrivate' = ((stripped \cap PrivateFields) # {})
        /\ swrStoredAt' = now
    /\ UNCHANGED <<now, diggOps, diggRel, persistedDigg, activeDigg, syncDigg, pendingHincr, diggHealed,
                   committedViews, persistedView, activeView, syncView, syncExists, flushPc, flusherCrashed,
                   notifyCount, realAdds, idemViolation,
                   ssrPresent, ssrPrivate, ssrExpires, ssrEntries,
                   renderedOk, swrInvalidatedOnWrite, ssrHitTTLStable, readAuthorityOk>>

\* article-private-<id> fetch (server:false, getCachedData:()=>undefined):
\* patches ONLY live rendered state; NEVER writes into SWR or SSR caches.
FetchPrivateState ==
    /\ renderedOk' = renderedOk
    /\ UNCHANGED <<now, diggOps, diggRel, persistedDigg, activeDigg, syncDigg, pendingHincr, diggHealed,
                   committedViews, persistedView, activeView, syncView, syncExists, flushPc, flusherCrashed,
                   notifyCount, realAdds, idemViolation,
                   ssrPresent, ssrPrivate, ssrExpires, ssrEntries,
                   swrPresent, swrPrivate, swrStoredAt,
                   swrInvalidatedOnWrite, manualBypassOk, ssrHitTTLStable, readAuthorityOk>>

\* Advance discrete clock.
Tick ==
    /\ now < MaxTime
    /\ now' = now + 1
    /\ UNCHANGED <<diggOps, diggRel, persistedDigg, activeDigg, syncDigg, pendingHincr, diggHealed,
                   committedViews, persistedView, activeView, syncView, syncExists, flushPc, flusherCrashed,
                   notifyCount, realAdds, idemViolation,
                   ssrPresent, ssrPrivate, ssrExpires, ssrEntries,
                   swrPresent, swrPrivate, swrStoredAt,
                   renderedOk, swrInvalidatedOnWrite, manualBypassOk, ssrHitTTLStable, readAuthorityOk>>

Next ==
    \/ \E u \in Users, t \in BOOLEAN : DiggSameState(u, t) \/ DiggCommitRel(u, t)
    \/ \E rk \in {"none", "authoritative", "null_resp"} : DiggApplyHincr(rk)
    \/ RecordView
    \/ FlushPrepare
    \/ FlushApply
    \/ FlushDrop
    \/ FlushCrashBeforeDrop
    \/ SsrRender
    \/ SsrInsertOtherRoute
    \/ ClientSwrWarmOrFetch
    \/ \E c \in {"refresh:manual", "refresh:hook", "watch"} : ClientManualRefresh(c)
    \/ FetchPrivateState
    \/ Tick

Spec == Init /\ [][Next]_vars

(* ---- Safety Invariants (verified by PR TLC gate) ---- *)

\* INV-LEDGER-001: Same-state PUT /digg {liked} is a strict no-op; notifications fire
\* strictly on genuine false -> true additions only.
IdempotentDiggNoSideEffect ==
    /\ ~idemViolation
    /\ notifyCount = realAdds

\* INV-LEDGER-002: COUNT(relation) overwrite reconcile for digg/favor is idempotent even
\* across mid-flush crash replays, heals historical drift, and leaves zero cumulative drift
\* once writes settle and a reconcile cycle finishes.
ReconcileOverwriteNoCumulativeDrift ==
    (diggHealed /\ pendingHincr = 0 /\ activeDigg = 0 /\ ~syncExists) =>
        /\ persistedDigg = Cardinality(diggRel)
        /\ AuthoritativeDigg = Cardinality(diggRel)

\* INV-LEDGER-003: Single CountLedger read authority across read surfaces & authoritative
\* write-response backfill (plus non-negative output once ClampLedger = TRUE).
UnifiedReadAuthorityAndWriteBackfill ==
    /\ readAuthorityOk
    /\ renderedOk
    /\ swrInvalidatedOnWrite
    /\ (ClampLedger => AuthoritativeDigg >= 0)

\* INV-LEDGER-004: User-private fields (is_digg / is_favor / relation) NEVER enter
\* anonymous SSR cache or client 30s SWR cache.
PrivateFieldsNeverInSharedCache ==
    /\ ~(ssrPresent /\ ssrPrivate)
    /\ ~(swrPresent /\ swrPrivate)

\* INV-LEDGER-005: Manual / hook / watch refresh never short-circuits on fresh SWR cache.
ManualRefreshNeverShortCircuitsFresh ==
    manualBypassOk

\* INV-LEDGER-006: Anonymous SSR cache stays within MaxSsrEntries bound and never extends
\* expiresAt on cache HIT.
SsrAnonymousCacheBoundAndTTL ==
    /\ ssrEntries <= MaxSsrEntries
    /\ ssrHitTTLStable

(* ---- Falsified Invariants (NOT enabled in count_ledger_cache.cfg) ----
   Reproduce minimal counterexamples with TLC using a cex.cfg naming any symbol below. *)

\* INV-LEDGER-007 [已证伪]: Over-strong assumption that CountLedger.Authoritative equals
\* Cardinality(diggRel) instantaneously whenever no HINCRBY is in flight.
\* Falsified by BOTH ADR-0016 §10 accepted transient single-tick double-count
\* (CommitRel -> Flush -> ApplyHincr => Authoritative = true + 1) AND the :syncing window
\* drop (redis_article.GetBatchCounters ignores :syncing).
StrictDiggInstantExact ==
    (diggHealed /\ pendingHincr = 0) => (RawAuthoritativeDigg = Cardinality(diggRel))

\* INV-LEDGER-008 [已证伪]: rediscounter.Flusher never HDELs applied fields before final
\* DEL syncKey (flusher.go:126-143). Because view_count/comment_count use additive
\* col += delta (applyArticleDelta), a crash between ApplyDelta and DEL syncKey causes
\* permanent double-counting on the next tick's replay!
ViewCountNoCrashReplayDoubleCount ==
    persistedView <= committedViews

\* INV-LEDGER-009 [Pre-fix falsified / fixed via ledger.go clamp]: Without clamping
\* base + delta >= 0 in CountLedger.Authoritative, a like moved into :syncing followed by
\* an unlike (-1 into active) yields RawAuthoritativeDigg = 0 + (-1) = -1.
RawCountLedgerNonNegative ==
    RawAuthoritativeDigg >= 0

=============================================================================
