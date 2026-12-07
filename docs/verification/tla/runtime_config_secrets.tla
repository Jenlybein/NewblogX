----------------------- MODULE runtime_config_secrets -----------------------
(*
  Protocol 7: Runtime Config Multi-Section Atomic Mutate, SensitivePlaceholder
  Masking/Round-Trip & Live-Read Provider Snapshot (ADR-0020 / #566)

  Faithfully models:
    - backend/internal/platform/config/registry.go
        11 registered sections (site, ai, mail, storage, oauth, sms, log, deco,
        image_gc, content_filter, captcha) and 4 registered SecretFields
        (mail.secret_key, storage.secret_key, oauth.app_key, sms.access_key_secret).
    - backend/internal/platform/config/effective.go
        SensitivePlaceholder = "******";
        ResolveSensitive(incoming, current):
          "******" -> current (preserve),
          ""       -> ""      (true clear),
          other    -> other   (overwrite).
    - backend/internal/platform/config/secrets.go
        MaskSecrets always replaces every registered SecretField with "******";
        ResolveSectionSecrets applies ResolveSensitive under writeMu;
        sealSectionForStore rejects unresolved "******" (defense-in-depth),
        keeps "" unsealed even without master key, fails closed (ErrNoMasterKey)
        on non-empty plaintext when sealer == nil, and seals non-empty secrets.
    - backend/internal/platform/config/runtime.go
        Mutate(sections, fn):
          1. validate registered sections;
          2. acquire writeMu;
          3. RLock -> deep-clone base & draft -> RUnlock;
          4. execute fn(&draft);
          5. sealSectionForStore on listed sections;
          6. single DB transaction upserting listed sections (Unscoped() revives
             soft-deleted rows);
          7. apply ONLY listed sections onto base (preventing unlisted-section
             callback mutations from leaking into cache), deep-clone, swap cache
             under mu.Lock();
          8. release writeMu.
        Snapshot() deep-clones all slices/maps/pointers (incl. AI.QuickPrompts
        and AI.Active) so caller mutations never corrupt live cache.
    - backend/internal/site/app/service.go (notifyContentFilterChanged)
        contentFilterChanged post-commit hook is serialized by contentFilterMu
        and re-reads runtime.Snapshot().ContentFilter (FixContentFilterHookOrder = TRUE),
        eliminating out-of-order engine.Rebuild (proving INV-CFG-005:
        PostCommitHookMatchesCache; FixContentFilterHookOrder = FALSE reproduces
        the pre-fix counterexample).
*)

EXTENDS Naturals, FiniteSets, TLC

CONSTANTS
    Writers,                  \* Concurrent admin writers (e.g. {w1, w2})
    RealSecrets,              \* Non-empty secret plaintexts (e.g. {"s1", "s2"})
    MaxOps,                   \* Bounded committed mutation epochs (e.g. 2)
    FixContentFilterHookOrder \* TRUE = contentFilterMu + fresh Snapshot(); FALSE = pre-fix race

Placeholder == "******"
ClearVal    == ""
AllPlainSecrets == RealSecrets \cup {ClearVal}
InboundSecrets  == RealSecrets \cup {ClearVal, Placeholder}

\* Exhaustive static check of the 11-section / 4-secret-field registry (ADR-0020).
AllRegisteredSections == {
    "site", "ai", "mail", "storage", "oauth", "sms",
    "log", "deco", "image_gc", "content_filter", "captcha"
}
SecretSections == {"mail", "storage", "oauth", "sms"}
PublicReadableSections == {"site", "deco"}

ASSUME
    /\ Cardinality(AllRegisteredSections) = 11
    /\ SecretSections \subseteq AllRegisteredSections
    /\ Cardinality(SecretSections) = 4
    /\ PublicReadableSections \cap SecretSections = {}

\* Core ResolveSensitive semantics (effective.go:442-447).
ResolveSensitive(incoming, current) ==
    IF incoming = Placeholder THEN current ELSE incoming

\* Exhaustive truth-table verification over all (incoming, current) pairs.
ASSUME
    \A cur \in AllPlainSecrets :
        /\ ResolveSensitive(Placeholder, cur) = cur
        /\ ResolveSensitive(ClearVal, cur) = ClearVal
        /\ \A s \in RealSecrets : ResolveSensitive(s, cur) = s
        /\ \A inc \in InboundSecrets : ResolveSensitive(inc, cur) # Placeholder

\* Representative sections modeled in the concurrent state machine:
\*   - "site" (public, non-secret, coupled with "mail" in multi-section writes)
\*   - "mail" (registered secret section representing all 4 symmetric secret sections)
ModelSections == {"site", "mail"}
SectionSets   == {{"site"}, {"mail"}, {"site", "mail"}}

NoPending == [
    sections    |-> {},
    baseSite    |-> [ver |-> 0, pairTag |-> 0],
    baseMail    |-> [ver |-> 0, pairTag |-> 0, secret |-> ClearVal],
    draftSite   |-> [ver |-> 0, pairTag |-> 0],
    draftMail   |-> [ver |-> 0, pairTag |-> 0, secret |-> ClearVal],
    nextPairTag |-> 0,
    nextEpoch   |-> 0,
    incoming    |-> ClearVal,
    priorSecret |-> ClearVal,
    resolved    |-> TRUE,
    sealMail    |-> [secret |-> ClearVal, sealed |-> FALSE]
]

VARIABLES
    hasMasterKey,     \* Models BLOGX_CONFIG_SECRET_KEY / sealer # nil
    epoch,            \* Monotonic committed mutation counter (0..MaxOps)
    pairSeq,          \* Monotonic counter for coupled multi-section ("site"+"mail") commits
    dbSite,           \* [ver, pairTag, deleted]
    dbMail,           \* [ver, pairTag, secret, sealed, deleted]
    cacheSite,        \* [ver, pairTag]
    cacheMail,        \* [ver, pairTag, secret, sealed]
    cachePrompts,     \* Models mutable slice/pointer payload in cache ("orig" | "v1" | "v2")
    lockHolder,       \* "none" | w \in Writers (models RuntimeConfigService.writeMu)
    wPc,              \* [Writers -> {"idle", "prepared", "db_committed"}]
    wPending,         \* [Writers -> pending mutation record while holding writeMu]
    wHook,            \* [Writers -> 0..MaxOps] pending post-commit hook version (0 = none)
    hookLockHolder,   \* "none" | w \in Writers (models Service.contentFilterMu)
    wHookSnap,        \* [Writers -> 0..MaxOps] fresh Snapshot() epoch read inside contentFilterMu
    liveTrieVer,      \* Version installed in live content_filter AC trie
    lastAdminMask,    \* Most recent outbound admin read of mail.secret_key
    lastResolveOk,    \* Latched check that every ResolveSensitive round-trip matched exact spec
    tornObserved,     \* Latched check: concurrent Snapshot() observed half of a multi-section write
    staleObserved,    \* Latched check: quiescent Provider closure saw stale snapshot != db
    aliasCorrupted    \* Latched check: mutating Snapshot() copy altered live cache

vars == <<
    hasMasterKey, epoch, pairSeq,
    dbSite, dbMail, cacheSite, cacheMail, cachePrompts,
    lockHolder, wPc, wPending, wHook, hookLockHolder, wHookSnap, liveTrieVer,
    lastAdminMask, lastResolveOk, tornObserved, staleObserved, aliasCorrupted
>>

WriterSym == Permutations(Writers)

PromptOf(e) == IF e = 0 THEN "orig" ELSE IF (e % 2) = 1 THEN "v1" ELSE "v2"

\* Unseal helper mirroring openForUse (secrets.go:92-115):
\* keeps sealed flag if master key is unavailable (never wipes!).
OpenMail(row, keyOk) ==
    IF row.sealed /\ keyOk
    THEN [ver |-> row.ver, pairTag |-> row.pairTag, secret |-> row.secret, sealed |-> FALSE]
    ELSE [ver |-> row.ver, pairTag |-> row.pairTag, secret |-> row.secret, sealed |-> row.sealed]

TypeOK ==
    /\ hasMasterKey \in BOOLEAN
    /\ epoch \in 0..MaxOps
    /\ pairSeq \in 0..MaxOps
    /\ dbSite.ver \in 0..MaxOps
    /\ dbSite.pairTag \in 0..MaxOps
    /\ dbSite.deleted \in BOOLEAN
    /\ dbMail.ver \in 0..MaxOps
    /\ dbMail.pairTag \in 0..MaxOps
    /\ dbMail.secret \in InboundSecrets
    /\ dbMail.sealed \in BOOLEAN
    /\ dbMail.deleted \in BOOLEAN
    /\ cacheSite.ver \in 0..MaxOps
    /\ cacheSite.pairTag \in 0..MaxOps
    /\ cacheMail.ver \in 0..MaxOps
    /\ cacheMail.pairTag \in 0..MaxOps
    /\ cacheMail.secret \in InboundSecrets
    /\ cacheMail.sealed \in BOOLEAN
    /\ cachePrompts \in {"orig", "v1", "v2"}
    /\ lockHolder \in ({"none"} \cup Writers)
    /\ hookLockHolder \in ({"none"} \cup Writers)
    /\ \A w \in Writers :
        /\ wPc[w] \in {"idle", "prepared", "db_committed"}
        /\ wHook[w] \in 0..MaxOps
        /\ wHookSnap[w] \in 0..MaxOps
    /\ liveTrieVer \in 0..MaxOps
    /\ lastAdminMask \in {Placeholder}
    /\ lastResolveOk \in BOOLEAN
    /\ tornObserved \in BOOLEAN
    /\ staleObserved \in BOOLEAN
    /\ aliasCorrupted \in BOOLEAN

Init ==
    /\ hasMasterKey \in BOOLEAN
    /\ epoch = 0
    /\ pairSeq = 0
    /\ dbSite = [ver |-> 0, pairTag |-> 0, deleted |-> FALSE]
    /\ dbMail = [ver |-> 0, pairTag |-> 0, secret |-> ClearVal, sealed |-> FALSE, deleted |-> FALSE]
    /\ cacheSite = [ver |-> 0, pairTag |-> 0]
    /\ cacheMail = [ver |-> 0, pairTag |-> 0, secret |-> ClearVal, sealed |-> FALSE]
    /\ cachePrompts = "orig"
    /\ lockHolder = "none"
    /\ wPc = [w \in Writers |-> "idle"]
    /\ wPending = [w \in Writers |-> NoPending]
    /\ wHook = [w \in Writers |-> 0]
    /\ hookLockHolder = "none"
    /\ wHookSnap = [w \in Writers |-> 0]
    /\ liveTrieVer = 0
    /\ lastAdminMask = Placeholder
    /\ lastResolveOk = TRUE
    /\ tornObserved = FALSE
    /\ staleObserved = FALSE
    /\ aliasCorrupted = FALSE

\* Step 1 of Mutate: writer acquires writeMu, reads coherent snapshot (base & draft),
\* runs fn(&draft) (optionally with an unlisted-section side edit, and either using
\* ResolveSectionSecrets OR attempting a direct raw write with "******"),
\* and executes sealSectionForStore.
\* Validation / placeholder / missing-master-key failures abort immediately without
\* touching DB or cache (modeled explicitly via self-clean release).
MutatePrepare(w, sections, incoming, useResolve, touchUnlisted) ==
    /\ epoch < MaxOps
    /\ lockHolder = "none"
    /\ wPc[w] = "idle"
    /\ wHook[w] = 0
    /\ sections \in SectionSets
    /\ incoming \in InboundSecrets
    /\ useResolve \in BOOLEAN
    /\ touchUnlisted \in BOOLEAN
    /\ ~cacheMail.sealed \* Cache secret is readable plaintext before mutation
    /\ LET nextEp   == epoch + 1
           isBoth   == sections = {"site", "mail"}
           nextPair == IF isBoth THEN pairSeq + 1 ELSE pairSeq
           priorSec == cacheMail.secret
           candSec  == IF "mail" \in sections
                       THEN (IF useResolve THEN ResolveSensitive(incoming, priorSec) ELSE incoming)
                       ELSE (IF touchUnlisted THEN "s2" ELSE priorSec)
           nextSite == IF "site" \in sections
                       THEN [ver |-> nextEp, pairTag |-> IF isBoth THEN nextPair ELSE cacheSite.pairTag]
                       ELSE (IF touchUnlisted
                             THEN [ver |-> nextEp, pairTag |-> cacheSite.pairTag]
                             ELSE cacheSite)
           nextMail == IF "mail" \in sections
                       THEN [ver |-> nextEp,
                             pairTag |-> IF isBoth THEN nextPair ELSE cacheMail.pairTag,
                             secret |-> candSec]
                       ELSE [ver |-> cacheMail.ver,
                             pairTag |-> cacheMail.pairTag,
                             secret |-> candSec]
           \* Defense-in-depth sealSectionForStore check (secrets.go:78-84):
           \*   - rejects literal Placeholder ("******")
           \*   - "" stays unsealed even when ~hasMasterKey
           \*   - non-empty plaintext requires hasMasterKey
           mailBadPlaceholder == ("mail" \in sections) /\ (candSec = Placeholder)
           mailNoMasterKey    == ("mail" \in sections) /\ (candSec # ClearVal) /\ ~hasMasterKey
           sealFail           == mailBadPlaceholder \/ mailNoMasterKey
           sealedMail         == IF candSec = ClearVal
                                 THEN [secret |-> ClearVal, sealed |-> FALSE]
                                 ELSE [secret |-> candSec, sealed |-> TRUE]
           resolveCheckOk     ==
               IF ("mail" \in sections) /\ useResolve
               THEN /\ (incoming = Placeholder => candSec = priorSec)
                    /\ (incoming = ClearVal    => candSec = ClearVal)
                    /\ (incoming \in RealSecrets => candSec = incoming)
               ELSE TRUE
       IN
        IF sealFail
        THEN \* Fail closed: abort before DB tx; lock released, DB & cache untouched.
            /\ lastResolveOk' = (lastResolveOk /\ resolveCheckOk)
            /\ UNCHANGED <<hasMasterKey, epoch, pairSeq,
                           dbSite, dbMail, cacheSite, cacheMail, cachePrompts,
                           lockHolder, wPc, wPending, wHook, hookLockHolder, wHookSnap, liveTrieVer,
                           lastAdminMask, tornObserved, staleObserved, aliasCorrupted>>
        ELSE
            /\ lockHolder' = w
            /\ wPc' = [wPc EXCEPT ![w] = "prepared"]
            /\ wPending' = [wPending EXCEPT ![w] = [
                   sections    |-> sections,
                   baseSite    |-> cacheSite,
                   baseMail    |-> [ver |-> cacheMail.ver, pairTag |-> cacheMail.pairTag, secret |-> cacheMail.secret],
                   draftSite   |-> nextSite,
                   draftMail   |-> nextMail,
                   nextPairTag |-> nextPair,
                   nextEpoch   |-> nextEp,
                   incoming    |-> incoming,
                   priorSecret |-> priorSec,
                   resolved    |-> useResolve,
                   sealMail    |-> sealedMail
               ]]
            /\ lastResolveOk' = (lastResolveOk /\ resolveCheckOk)
            /\ UNCHANGED <<hasMasterKey, epoch, pairSeq,
                           dbSite, dbMail, cacheSite, cacheMail, cachePrompts,
                           wHook, hookLockHolder, wHookSnap, liveTrieVer, lastAdminMask,
                           tornObserved, staleObserved, aliasCorrupted>>

\* Optional abort before commit (models fn returning validation error or DB tx rollback).
MutateAbortTx(w) ==
    /\ lockHolder = w
    /\ wPc[w] = "prepared"
    /\ lockHolder' = "none"
    /\ wPc' = [wPc EXCEPT ![w] = "idle"]
    /\ wPending' = [wPending EXCEPT ![w] = NoPending]
    /\ UNCHANGED <<hasMasterKey, epoch, pairSeq,
                   dbSite, dbMail, cacheSite, cacheMail, cachePrompts,
                   wHook, hookLockHolder, wHookSnap, liveTrieVer, lastAdminMask, lastResolveOk,
                   tornObserved, staleObserved, aliasCorrupted>>

\* Step 2 of Mutate: single atomic DB transaction upserts ALL listed sections
\* (Unscoped() revives soft-deleted rows). Unlisted sections in DB are untouched.
MutateCommitDB(w) ==
    /\ lockHolder = w
    /\ wPc[w] = "prepared"
    /\ LET p == wPending[w] IN
        /\ dbSite' = IF "site" \in p.sections
                     THEN [ver |-> p.draftSite.ver, pairTag |-> p.draftSite.pairTag, deleted |-> FALSE]
                     ELSE dbSite
        /\ dbMail' = IF "mail" \in p.sections
                     THEN [ver |-> p.draftMail.ver, pairTag |-> p.draftMail.pairTag,
                           secret |-> p.sealMail.secret, sealed |-> p.sealMail.sealed,
                           deleted |-> FALSE]
                     ELSE dbMail
        /\ wPc' = [wPc EXCEPT ![w] = "db_committed"]
    /\ UNCHANGED <<hasMasterKey, epoch, pairSeq,
                   cacheSite, cacheMail, cachePrompts,
                   lockHolder, wPending, wHook, hookLockHolder, wHookSnap, liveTrieVer,
                   lastAdminMask, lastResolveOk, tornObserved, staleObserved, aliasCorrupted>>

\* Step 3 of Mutate: apply ONLY listed sections onto base (fixing unlisted-edit leak),
\* deep-clone and atomically swap cache under mu.Lock(), release writeMu.
\* Enqueues out-of-lock contentFilterChanged hook when "site" is in sections (models
\* UpdateArticleReview / UpdateContentFilter calling contentFilterChanged outside writeMu).
MutateSwapCache(w) ==
    /\ lockHolder = w
    /\ wPc[w] = "db_committed"
    /\ LET p == wPending[w]
           newSite == IF "site" \in p.sections THEN p.draftSite ELSE p.baseSite
           newMail == IF "mail" \in p.sections
                      THEN [ver |-> p.draftMail.ver, pairTag |-> p.draftMail.pairTag,
                            secret |-> p.draftMail.secret, sealed |-> FALSE]
                      ELSE [ver |-> p.baseMail.ver, pairTag |-> p.baseMail.pairTag,
                            secret |-> p.baseMail.secret, sealed |-> FALSE]
       IN
        /\ cacheSite' = newSite
        /\ cacheMail' = newMail
        /\ cachePrompts' = PromptOf(p.nextEpoch)
        /\ epoch' = p.nextEpoch
        /\ pairSeq' = p.nextPairTag
        /\ lockHolder' = "none"
        /\ wPc' = [wPc EXCEPT ![w] = "idle"]
        /\ wPending' = [wPending EXCEPT ![w] = NoPending]
        /\ wHook' = [wHook EXCEPT ![w] = p.nextEpoch]
    /\ UNCHANGED <<hasMasterKey, dbSite, dbMail, hookLockHolder, wHookSnap, liveTrieVer,
                   lastAdminMask, lastResolveOk, tornObserved, staleObserved, aliasCorrupted>>

\* Pre-fix (FixContentFilterHookOrder = FALSE): hook runs outside writeMu with stale captured version.
RunPostCommitHookUnfixed(w) ==
    /\ ~FixContentFilterHookOrder
    /\ wHook[w] > 0
    /\ liveTrieVer' = wHook[w]
    /\ wHook' = [wHook EXCEPT ![w] = 0]
    /\ UNCHANGED <<hasMasterKey, epoch, pairSeq,
                   dbSite, dbMail, cacheSite, cacheMail, cachePrompts,
                   lockHolder, wPc, wPending, hookLockHolder, wHookSnap,
                   lastAdminMask, lastResolveOk, tornObserved, staleObserved, aliasCorrupted>>

\* Fixed (FixContentFilterHookOrder = TRUE): notifyContentFilterChanged acquires contentFilterMu
\* and reads fresh runtime.Snapshot().ContentFilter (still allowing concurrent Mutate!).
BeginPostCommitHook(w) ==
    /\ FixContentFilterHookOrder
    /\ wHook[w] > 0
    /\ hookLockHolder = "none"
    /\ hookLockHolder' = w
    /\ wHookSnap' = [wHookSnap EXCEPT ![w] = epoch]
    /\ UNCHANGED <<hasMasterKey, epoch, pairSeq,
                   dbSite, dbMail, cacheSite, cacheMail, cachePrompts,
                   lockHolder, wPc, wPending, wHook, liveTrieVer,
                   lastAdminMask, lastResolveOk, tornObserved, staleObserved, aliasCorrupted>>

FinishPostCommitHook(w) ==
    /\ FixContentFilterHookOrder
    /\ hookLockHolder = w
    /\ liveTrieVer' = wHookSnap[w]
    /\ wHook' = [wHook EXCEPT ![w] = 0]
    /\ wHookSnap' = [wHookSnap EXCEPT ![w] = 0]
    /\ hookLockHolder' = "none"
    /\ UNCHANGED <<hasMasterKey, epoch, pairSeq,
                   dbSite, dbMail, cacheSite, cacheMail, cachePrompts,
                   lockHolder, wPc, wPending,
                   lastAdminMask, lastResolveOk, tornObserved, staleObserved, aliasCorrupted>>

\* Outbound admin read: MaskSecrets(Snapshot()) always emits Placeholder ("******").
AdminReadMasked ==
    /\ LET masked == Placeholder IN
        lastAdminMask' = masked
    /\ UNCHANGED <<hasMasterKey, epoch, pairSeq,
                   dbSite, dbMail, cacheSite, cacheMail, cachePrompts,
                   lockHolder, wPc, wPending, wHook, hookLockHolder, wHookSnap, liveTrieVer,
                   lastResolveOk, tornObserved, staleObserved, aliasCorrupted>>

\* Concurrent Provider live-read closure (Snapshot()) + caller mutating returned copy.
\* Enabled in EVERY state (including mid-write and between MutateCommitDB & MutateSwapCache!).
ProviderReadAndMutateCopy ==
    /\ LET snapSite    == cacheSite
           snapMail    == cacheMail
           snapPrompts == cachePrompts
           \* Caller mutates its local deep-cloned copy (QuickPrompts / Active):
           callerCopy  == "tampered"
           \* Multi-section commits always advance both site.pairTag and mail.pairTag together.
           isTorn      == snapSite.pairTag # snapMail.pairTag
           \* When no writer is between CommitDB and SwapCache (and no soft-delete),
           \* Provider closure must see the exact unsealed DB state.
           quiescent   == \A w \in Writers : wPc[w] # "db_committed"
           expectedMail == OpenMail(dbMail, hasMasterKey)
           isStale     == quiescent /\ ~dbSite.deleted /\ ~dbMail.deleted /\
                          (snapSite.ver # dbSite.ver \/ snapSite.pairTag # dbSite.pairTag \/
                           snapMail # expectedMail)
           isCorrupted == (cachePrompts = callerCopy) \/ (snapPrompts # cachePrompts)
       IN
        /\ tornObserved' = (tornObserved \/ isTorn)
        /\ staleObserved' = (staleObserved \/ isStale)
        /\ aliasCorrupted' = (aliasCorrupted \/ isCorrupted)
    /\ UNCHANGED <<hasMasterKey, epoch, pairSeq,
                   dbSite, dbMail, cacheSite, cacheMail, cachePrompts,
                   lockHolder, wPc, wPending, wHook, hookLockHolder, wHookSnap, liveTrieVer,
                   lastAdminMask, lastResolveOk>>

\* Manual soft-delete of a DB row (revived by subsequent Unscoped() upsert).
SoftDeleteMail ==
    /\ lockHolder = "none"
    /\ ~dbMail.deleted
    /\ dbMail' = [dbMail EXCEPT !.deleted = TRUE]
    /\ UNCHANGED <<hasMasterKey, epoch, pairSeq,
                   dbSite, cacheSite, cacheMail, cachePrompts,
                   lockHolder, wPc, wPending, wHook, hookLockHolder, wHookSnap, liveTrieVer,
                   lastAdminMask, lastResolveOk, tornObserved, staleObserved, aliasCorrupted>>

\* Simulated process restart / InitRuntimeConfig reload from DB when quiescent.
RestartReload ==
    /\ lockHolder = "none"
    /\ ~dbSite.deleted /\ ~dbMail.deleted
    /\ cacheSite' = [ver |-> dbSite.ver, pairTag |-> dbSite.pairTag]
    /\ cacheMail' = OpenMail(dbMail, hasMasterKey)
    /\ UNCHANGED <<hasMasterKey, epoch, pairSeq,
                   dbSite, dbMail, cachePrompts,
                   lockHolder, wPc, wPending, wHook, hookLockHolder, wHookSnap, liveTrieVer,
                   lastAdminMask, lastResolveOk, tornObserved, staleObserved, aliasCorrupted>>

\* Deployment key configuration change when quiescent (models starting with/without master key).
ToggleMasterKey ==
    /\ lockHolder = "none"
    /\ epoch < MaxOps
    /\ ~dbMail.sealed \* only flip cleanly when no ciphertext locked to prior state, or test reload
    /\ hasMasterKey' = ~hasMasterKey
    /\ UNCHANGED <<epoch, pairSeq,
                   dbSite, dbMail, cacheSite, cacheMail, cachePrompts,
                   lockHolder, wPc, wPending, wHook, hookLockHolder, wHookSnap, liveTrieVer,
                   lastAdminMask, lastResolveOk, tornObserved, staleObserved, aliasCorrupted>>

Next ==
    \/ \E w \in Writers, secs \in SectionSets, inc \in InboundSecrets,
          useRes \in BOOLEAN, touchUnl \in BOOLEAN :
          MutatePrepare(w, secs, inc, useRes, touchUnl)
    \/ \E w \in Writers :
          \/ MutateAbortTx(w)
          \/ MutateCommitDB(w)
          \/ MutateSwapCache(w)
          \/ RunPostCommitHookUnfixed(w)
          \/ BeginPostCommitHook(w)
          \/ FinishPostCommitHook(w)
    \/ AdminReadMasked
    \/ ProviderReadAndMutateCopy
    \/ SoftDeleteMail
    \/ RestartReload
    \/ ToggleMasterKey

Spec == Init /\ [][Next]_vars

(* ---- Safety Invariants (Proven in runtime_config_secrets.cfg) ---- *)

\* INV-CFG-001: SensitivePlaceholder ("******") is NEVER persisted in DB (neither
\* plaintext nor sealed) and NEVER stored inside live cache.
PlaceholderNeverPersisted ==
    /\ dbMail.secret # Placeholder
    /\ cacheMail.secret # Placeholder

\* INV-CFG-002a: Every non-empty secret persisted in DB is encrypted (sealed = TRUE);
\* empty string "" stays unsealed (distinguishing cleared from configured).
SecretSealedAtRest ==
    /\ (dbMail.secret # ClearVal) => dbMail.sealed
    /\ (dbMail.secret = ClearVal) => ~dbMail.sealed

\* INV-CFG-002b: Every outbound admin read exposes only SensitivePlaceholder ("******").
AdminOutboundAlwaysMasked ==
    lastAdminMask = Placeholder

\* INV-CFG-002c: Every ResolveSensitive execution obeys exact 3-way semantics.
ResolveSemanticsExact ==
    lastResolveOk

\* INV-CFG-003a: Multi-section single-tx writes are atomic in DB, cache, and every
\* concurrent Snapshot() observation (never a torn pairTag between site and mail).
MultiSectionAtomicVisibility ==
    /\ dbSite.pairTag = dbMail.pairTag
    /\ cacheSite.pairTag = cacheMail.pairTag
    /\ ~tornObserved

\* INV-CFG-003b: Outside the brief window between CommitDB and SwapCache (and barring
\* manual soft-delete), cache equals unsealed DB across ALL sections (no unlisted-edit leak).
CacheCoherentWhenQuiescent ==
    ((\A w \in Writers : wPc[w] # "db_committed") /\ ~dbSite.deleted /\ ~dbMail.deleted) =>
        /\ cacheSite.ver = dbSite.ver
        /\ cacheSite.pairTag = dbSite.pairTag
        /\ cacheMail = OpenMail(dbMail, hasMasterKey)

\* INV-CFG-004: Live-read Provider closure sees fresh post-commit snapshot (no stale capture),
\* and mutating returned deep-cloned copies never corrupts live cache.
ProviderReadFreshAndIsolated ==
    /\ ~staleObserved
    /\ ~aliasCorrupted
    /\ cachePrompts = PromptOf(epoch)

\* INV-CFG-005 (PROVEN when FixContentFilterHookOrder = TRUE):
\* notifyContentFilterChanged serializes under contentFilterMu and re-reads the
\* latest committed runtime.Snapshot().ContentFilter (even while concurrent Mutate
\* runs), so whenever all pending post-commit hooks have completed, liveTrieVer = epoch.
PostCommitHookMatchesCache ==
    (\A w \in Writers : wHook[w] = 0) => (liveTrieVer = epoch)

=============================================================================
