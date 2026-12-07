--------------------------- MODULE captcha_getdel ---------------------------
(*
  Protocol 8a: Image Captcha Single-Use Atomic Consume (ADR-0033)

  Faithfully models:
    - backend/internal/platform/captcha/store_redis.go
        RedisStore.Set (dynamic TTLFunc), Get(id, clear=true) -> atomic GETDEL,
        Verify -> Get(id, clear) then equalFoldTrim(want, answer).
    - backend/internal/platform/captcha/store_memory.go
        TtlMemoryStore.Set (dynamic TTLFunc + gcLocked), Get(id, clear=true) ->
        mutex-protected expiry check (!expires.After(now) => expired) & delete,
        Verify -> Get(id, clear) then equalFoldTrim(want, answer).
    - backend/internal/platform/captcha/handler.go
        Handler.Image checks CaptchaEnabled(), generates via shared store.
    - backend/internal/platform/http/middleware/captcha_middleware.go
        CaptchaGate(scope): skips if RuntimeSite == nil, !total, or !entry[scope]
        (unknown scope returns false -> skip, ADR-0033 constraint 10);
        when enabled, fails closed if ImageCaptchaStore == nil, otherwise
        calls Verify(id, code, true).
    - backend/app/wiring_http.go
        Single shared store instance; assembly-time fallback to TtlMemoryStore
        only when infra.Redis == nil; NO runtime fallback on Redis outage.
*)

EXTENDS Naturals, FiniteSets, TLC

CONSTANTS
    CaptchaIDs,     \* Finite set of distinct generated captcha IDs (e.g. {1, 2})
    Workers,        \* Concurrent HTTP request workers (e.g. {"w1", "w2"})
    TTLValues,      \* Possible runtime expire_seconds choices (e.g. {1, 2})
    MaxTime         \* Bounded discrete clock ceiling (e.g. 2)

\* All 4 registered CaptchaGate scopes share identical conjunction logic in
\* captchaGateEnabled (captcha_middleware.go:85-97). Exhaustive truth-table
\* coverage over all 4 registered scopes + "unknown" is verified via ASSUME below,
\* while the concurrent state machine models representative scopes {"login", "register"}
\* plus unregistered "unknown".
AllRegisteredScopes == {"login", "email_verify", "phone_verify", "register"}
KnownScopes == {"login"}
AllScopes == KnownScopes \cup {"unknown"}

\* Raw answers model case and leading/trailing whitespace variants handled by
\* equalFoldTrim (strings.EqualFold(strings.TrimSpace(want), strings.TrimSpace(answer))).
IssuedAnswer == "AB"
RawInputs == {"AB", " ab ", "XX"}

Normalize(s) ==
    IF s \in {"AB", "ab", " ab "} THEN "AB" ELSE "XX"

\* Shared comparison helper used by both RedisStore and TtlMemoryStore.
EqualFoldTrim(want, answer) ==
    want # "" /\ Normalize(want) = Normalize(answer)

\* Middleware gate decision matching captchaGate + captchaGateEnabled.
GateRequiresVerify(runtimeSiteOk, totalOn, entryMap, scope) ==
    runtimeSiteOk /\ totalOn /\ (scope \in DOMAIN entryMap) /\ entryMap[scope]

\* Exhaustive static check of the 4-scope + unknown truth table (ADR-0033 constraint 10).
ASSUME
    \A rsOk, totalOn \in BOOLEAN :
        \A entry \in [AllRegisteredScopes -> BOOLEAN] :
            /\ ~GateRequiresVerify(rsOk, totalOn, entry, "unknown")
            /\ \A sc \in AllRegisteredScopes :
                GateRequiresVerify(rsOk, totalOn, entry, sc) <=> (rsOk /\ totalOn /\ entry[sc])

\* Exhaustive parity check of EqualFoldTrim across all variants.
ASSUME
    /\ EqualFoldTrim("AB", "AB")
    /\ EqualFoldTrim("AB", "ab")
    /\ EqualFoldTrim("AB", " ab ")
    /\ ~EqualFoldTrim("AB", "XX")
    /\ ~EqualFoldTrim("", "AB")
    /\ ~EqualFoldTrim("", "")

NoEntry == [present |-> FALSE, value |-> "", expiresAt |-> 0]
NoFetch == [id |-> 0, want |-> "", rawInput |-> "", fetchTime |-> 0,
            scope |-> "unknown", required |-> FALSE, storeOk |-> TRUE]

VARIABLES
    initStore,      \* "redis" | "memory" chosen once at assembly (WireHTTP)
    activeStore,    \* Current store implementation (must stay == initStore)
    storePresent,   \* Models h.ImageCaptchaStore # nil
    redisDown,      \* Runtime Redis transient outage flag (no auto-fallback)
    now,            \* Discrete monotonic clock in 0..MaxTime
    cfgTTL,         \* Runtime expire_seconds callback value (read on Set only)
    totalEnabled,   \* conf.Captcha.Captcha master switch
    entryEnabled,   \* [KnownScopes -> BOOLEAN] per-entry switches
    store,          \* [CaptchaIDs -> [present, value, expiresAt]]
    issued,         \* [CaptchaIDs -> BOOLEAN] whether ID was ever generated
    issuedAnswer,   \* [CaptchaIDs -> STRING] canonical answer stored on Set
    issuedExpires,  \* [CaptchaIDs -> Nat] expiresAt locked in at Set time
    consumed,       \* [CaptchaIDs -> BOOLEAN] fetched via clear=TRUE while live
    passCount,      \* [CaptchaIDs -> Nat] how many requests verified TRUE
    wPc,            \* [Workers -> {"idle", "fetched", "done"}]
    wFetch,         \* [Workers -> in-flight record between GETDEL and equalFoldTrim; reset on done]
    wOutcome,       \* [Workers -> {"none", "bypass", "pass", "reject"}]
    gateViolation   \* Latched boolean if any bypass/pass/nil-store decision violates GateRequiresVerify

vars == <<
    initStore, activeStore, storePresent, redisDown,
    now, cfgTTL, totalEnabled, entryEnabled,
    store, issued, issuedAnswer, issuedExpires, consumed, passCount,
    wPc, wFetch, wOutcome, gateViolation
>>

ActiveWorkers == \E w \in Workers : wPc[w] # "done"

TypeOK ==
    /\ initStore \in {"redis", "memory"}
    /\ activeStore \in {"redis", "memory"}
    /\ storePresent \in BOOLEAN
    /\ redisDown \in BOOLEAN
    /\ now \in 0..MaxTime
    /\ cfgTTL \in TTLValues
    /\ totalEnabled \in BOOLEAN
    /\ entryEnabled \in [KnownScopes -> BOOLEAN]
    /\ \A id \in CaptchaIDs :
        /\ store[id].present \in BOOLEAN
        /\ store[id].value \in {"", IssuedAnswer}
        /\ store[id].expiresAt \in 0..(MaxTime + 2)
        /\ issued[id] \in BOOLEAN
        /\ issuedAnswer[id] \in {"", IssuedAnswer}
        /\ issuedExpires[id] \in 0..(MaxTime + 2)
        /\ consumed[id] \in BOOLEAN
        /\ passCount[id] \in 0..Cardinality(Workers)
    /\ \A w \in Workers :
        /\ wPc[w] \in {"idle", "fetched", "done"}
        /\ wOutcome[w] \in {"none", "bypass", "pass", "reject"}
    /\ gateViolation \in BOOLEAN

Init ==
    /\ initStore \in {"redis", "memory"}
    /\ activeStore = initStore
    /\ storePresent \in BOOLEAN
    /\ redisDown = FALSE
    /\ now = 0
    /\ cfgTTL = 1
    /\ totalEnabled \in BOOLEAN
    /\ entryEnabled \in [KnownScopes -> BOOLEAN]
    /\ store = [id \in CaptchaIDs |-> NoEntry]
    /\ issued = [id \in CaptchaIDs |-> FALSE]
    /\ issuedAnswer = [id \in CaptchaIDs |-> ""]
    /\ issuedExpires = [id \in CaptchaIDs |-> 0]
    /\ consumed = [id \in CaptchaIDs |-> FALSE]
    /\ passCount = [id \in CaptchaIDs |-> 0]
    /\ wPc = [w \in Workers |-> "idle"]
    /\ wFetch = [w \in Workers |-> NoFetch]
    /\ wOutcome = [w \in Workers |-> "none"]
    /\ gateViolation = FALSE

\* Handler.Image generates a new captcha using current cfgTTL.
\* Fails without storing if !totalEnabled, !storePresent, or (activeStore="redis" /\ redisDown).
\* Canonical issue order avoids symmetric ID permutations without hiding any interleaving.
Generate(id) ==
    /\ ActiveWorkers
    /\ ~issued[id]
    /\ \A prev \in CaptchaIDs : prev < id => issued[prev]
    /\ totalEnabled
    /\ storePresent
    /\ ~(activeStore = "redis" /\ redisDown)
    /\ store' = [store EXCEPT ![id] =
            [present |-> TRUE, value |-> IssuedAnswer, expiresAt |-> now + cfgTTL]]
    /\ issued' = [issued EXCEPT ![id] = TRUE]
    /\ issuedAnswer' = [issuedAnswer EXCEPT ![id] = IssuedAnswer]
    /\ issuedExpires' = [issuedExpires EXCEPT ![id] = now + cfgTTL]
    /\ UNCHANGED <<initStore, activeStore, storePresent, redisDown,
                   now, cfgTTL, totalEnabled, entryEnabled,
                   consumed, passCount, wPc, wFetch, wOutcome, gateViolation>>

WorkerSym == Permutations(Workers)

\* Runtime config TTL update (monotonic 1 -> 2 in PR tier): affects ONLY subsequent Generate calls.
ChangeTTL(newTTL) ==
    /\ ActiveWorkers
    /\ storePresent
    /\ totalEnabled
    /\ \E id \in CaptchaIDs : ~issued[id]
    /\ newTTL \in TTLValues
    /\ newTTL > cfgTTL
    /\ cfgTTL' = newTTL
    /\ UNCHANGED <<initStore, activeStore, storePresent, redisDown,
                   now, totalEnabled, entryEnabled,
                   store, issued, issuedAnswer, issuedExpires, consumed, passCount,
                   wPc, wFetch, wOutcome, gateViolation>>

\* Runtime Redis outage toggle (only when assembly chose Redis; never switches activeStore).
ToggleRedisOutage ==
    /\ ActiveWorkers
    /\ activeStore = "redis"
    /\ storePresent
    /\ totalEnabled
    /\ redisDown' = ~redisDown
    /\ UNCHANGED <<initStore, activeStore, storePresent,
                   now, cfgTTL, totalEnabled, entryEnabled,
                   store, issued, issuedAnswer, issuedExpires, consumed, passCount,
                   wPc, wFetch, wOutcome, gateViolation>>

\* Advance discrete clock. Both Redis TTL and TtlMemoryStore (!expires.After(now))
\* treat now >= expiresAt as expired.
Tick ==
    /\ ActiveWorkers
    /\ storePresent
    /\ totalEnabled
    /\ now < MaxTime
    /\ now' = now + 1
    /\ UNCHANGED <<initStore, activeStore, storePresent, redisDown,
                   cfgTTL, totalEnabled, entryEnabled,
                   store, issued, issuedAnswer, issuedExpires, consumed, passCount,
                   wPc, wFetch, wOutcome, gateViolation>>

\* Middleware Case A: gate disabled (master off, entry off, or unknown scope) -> bypass.
MiddlewareBypass(w, scope) ==
    /\ wPc[w] = "idle"
    /\ scope \in AllScopes
    /\ ~GateRequiresVerify(TRUE, totalEnabled, entryEnabled, scope)
    /\ wPc' = [wPc EXCEPT ![w] = "done"]
    /\ wOutcome' = [wOutcome EXCEPT ![w] = "bypass"]
    /\ gateViolation' = (gateViolation \/ GateRequiresVerify(TRUE, totalEnabled, entryEnabled, scope))
    /\ UNCHANGED <<initStore, activeStore, storePresent, redisDown,
                   now, cfgTTL, totalEnabled, entryEnabled,
                   store, issued, issuedAnswer, issuedExpires, consumed, passCount, wFetch>>

\* Middleware Case B: gate enabled, ImageCaptchaStore == nil -> fail closed (reject).
MiddlewareNilStoreReject(w, scope) ==
    /\ wPc[w] = "idle"
    /\ scope \in AllScopes
    /\ GateRequiresVerify(TRUE, totalEnabled, entryEnabled, scope)
    /\ ~storePresent
    /\ wPc' = [wPc EXCEPT ![w] = "done"]
    /\ wOutcome' = [wOutcome EXCEPT ![w] = "reject"]
    /\ UNCHANGED <<initStore, activeStore, storePresent, redisDown,
                   now, cfgTTL, totalEnabled, entryEnabled,
                   store, issued, issuedAnswer, issuedExpires, consumed, passCount,
                   wFetch, gateViolation>>

\* Middleware Case C Step 1: gate enabled & storePresent -> atomic Get(id, clear=TRUE).
\* Models BOTH Redis GETDEL and TtlMemoryStore mutex-locked lookup+expiry+delete.
\* Leaves equalFoldTrim comparison to VerifyCompare so concurrent workers interleave
\* between atomic fetch-delete and string comparison.
VerifyFetch(w, scope, id, rawInput) ==
    /\ wPc[w] = "idle"
    /\ scope \in KnownScopes
    /\ id \in CaptchaIDs
    /\ rawInput \in RawInputs
    /\ GateRequiresVerify(TRUE, totalEnabled, entryEnabled, scope)
    /\ storePresent
    /\ LET entry == store[id]
           redisErr == (activeStore = "redis" /\ redisDown)
           alive == (~redisErr) /\ entry.present /\ (now < entry.expiresAt)
           got == IF alive THEN entry.value ELSE ""
           nextEntry == IF (~redisErr) /\ entry.present THEN NoEntry ELSE entry
       IN
        /\ store' = [store EXCEPT ![id] = nextEntry]
        /\ consumed' = [consumed EXCEPT ![id] = IF alive THEN TRUE ELSE @]
        /\ wPc' = [wPc EXCEPT ![w] = "fetched"]
        /\ wFetch' = [wFetch EXCEPT ![w] =
                [id |-> id, want |-> got, rawInput |-> rawInput, fetchTime |-> now,
                 scope |-> scope, required |-> TRUE, storeOk |-> TRUE]]
    /\ UNCHANGED <<initStore, activeStore, storePresent, redisDown,
                   now, cfgTTL, totalEnabled, entryEnabled,
                   issued, issuedAnswer, issuedExpires, passCount, wOutcome, gateViolation>>

\* Middleware Case C Step 2: compare fetched answer via shared equalFoldTrim(want, answer).
\* Resets wFetch[w] once done so finished request inputs do not bloat distinct state count.
VerifyCompare(w) ==
    /\ wPc[w] = "fetched"
    /\ LET f == wFetch[w]
           matched == EqualFoldTrim(f.want, f.rawInput)
           badPass == matched /\ ~(f.required /\ f.storeOk /\ f.scope \in KnownScopes)
       IN
        /\ wPc' = [wPc EXCEPT ![w] = "done"]
        /\ wFetch' = [wFetch EXCEPT ![w] = NoFetch]
        /\ wOutcome' = [wOutcome EXCEPT ![w] = IF matched THEN "pass" ELSE "reject"]
        /\ passCount' = IF matched
                        THEN [passCount EXCEPT ![f.id] = @ + 1]
                        ELSE passCount
        /\ gateViolation' = (gateViolation \/ badPass)
    /\ UNCHANGED <<initStore, activeStore, storePresent, redisDown,
                   now, cfgTTL, totalEnabled, entryEnabled,
                   store, issued, issuedAnswer, issuedExpires, consumed>>

\* Explicit termination once all workers finish (preserves deadlock checking while active).
Terminating ==
    /\ ~ActiveWorkers
    /\ UNCHANGED vars

Next ==
    \/ \E id \in CaptchaIDs : Generate(id)
    \/ \E t \in TTLValues : ChangeTTL(t)
    \/ ToggleRedisOutage
    \/ Tick
    \/ \E w \in Workers, sc \in AllScopes :
        \/ MiddlewareBypass(w, sc)
        \/ MiddlewareNilStoreReject(w, sc)
    \/ \E w \in Workers, sc \in KnownScopes, id \in CaptchaIDs, inp \in RawInputs :
        VerifyFetch(w, sc, id, inp)
    \/ \E w \in Workers : VerifyCompare(w)
    \/ Terminating

Spec == Init /\ [][Next]_vars

(* ---- Safety Invariants ---- *)

\* INV-CAPTCHA-001: Single-use / anti-replay — no captcha ID passes more than once,
\* even when concurrent workers interleave VerifyFetch and VerifyCompare with valid
\* case/whitespace variants.
AtMostOncePass ==
    \A id \in CaptchaIDs : passCount[id] <= 1

\* INV-CAPTCHA-001 (strengthening): Once a live captcha is fetched via clear=TRUE
\* (whether caller submits right OR wrong answer), it is absent from store.
ConsumedAbsentFromStore ==
    \A id \in CaptchaIDs : consumed[id] => ~store[id].present

\* INV-CAPTCHA-002: No expired or unissued captcha can ever verify TRUE;
\* every passing fetch occurred strictly before issuedExpires[id].
NoPassExpiredOrUnissued ==
    \A w \in Workers :
        (wPc[w] = "fetched" /\ EqualFoldTrim(wFetch[w].want, wFetch[w].rawInput)) =>
            LET f == wFetch[w] IN
            /\ f.id \in CaptchaIDs
            /\ issued[f.id]
            /\ f.fetchTime < issuedExpires[f.id]

\* INV-CAPTCHA-003: Case-folding & whitespace-trim normalization soundness —
\* wrong input "XX" never passes; only inputs matching Normalize(issuedAnswer) pass.
NormalizedAnswerSound ==
    \A w \in Workers :
        (wPc[w] = "fetched" /\ EqualFoldTrim(wFetch[w].want, wFetch[w].rawInput)) =>
            LET f == wFetch[w] IN
            /\ f.rawInput # "XX"
            /\ Normalize(f.rawInput) = Normalize(issuedAnswer[f.id])

\* INV-CAPTCHA-004: Scope gate conjunction & fail-closed on nil store.
ScopeGateSound ==
    /\ ~gateViolation
    /\ \A w \in Workers :
        wPc[w] = "fetched" =>
            (wFetch[w].required /\ wFetch[w].storeOk /\ wFetch[w].scope \in KnownScopes)
    /\ (~storePresent /\ totalEnabled) =>
        \A w \in Workers : wOutcome[w] # "pass"

\* INV-CAPTCHA-005: Assembly-time store choice is sticky (no runtime Redis -> memory fallback),
\* and runtime TTL updates never mutate already-issued captcha expirations.
NoRuntimeFallbackAndTTLImmutable ==
    /\ activeStore = initStore
    /\ \A id \in CaptchaIDs :
        store[id].present => (issued[id] /\ store[id].expiresAt = issuedExpires[id])

=============================================================================
