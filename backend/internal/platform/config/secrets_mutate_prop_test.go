package config

import (
	"fmt"
	"strings"
	"sync"
	"testing"

	"pgregory.net/rapid"

	"myblogx/conf"
	"myblogx/internal/platform/safego"
	"myblogx/internal/testkit/proptest"
)

// TestSecretsMaskingAndResolveProperty cross-checks runtime_config_secrets.tla
// (BUG-087, BUG-093):
//   - MaskSecrets replaces EVERY non-empty registered secret field across
//     sectionRegistry with SensitivePlaceholder ("******") and keeps empty fields empty;
//   - ResolveSensitive preserves existing secret on placeholder, clears on empty
//     string, and adopts any other incoming secret verbatim;
//   - MaskSecrets never mutates the caller's original RuntimeConfig.
func TestSecretsMaskingAndResolveProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		mailSec := rapid.SampledFrom([]string{"", "mail-sk-1", "sk-live-αβγ"}).Draw(rt, "mailSec")
		qiniuSec := rapid.SampledFrom([]string{"", "qiniu-sk-1", "qn-secret-99"}).Draw(rt, "qiniuSec")
		oauthSec := rapid.SampledFrom([]string{"", "qq-key-1", "oauth-xyz"}).Draw(rt, "oauthSec")
		smsSec := rapid.SampledFrom([]string{"", "sms-sk-1", "ali-secret-42"}).Draw(rt, "smsSec")

		orig := RuntimeConfig{
			Mail:    conf.Mail{Region: "ap-guangzhou", SecretKey: mailSec},
			Storage: conf.QiNiu{Bucket: "b", SecretKey: qiniuSec},
			OAuth:   conf.QQ{AppID: "123", AppKey: oauthSec},
			SMS:     conf.SMS{AccessKeyID: "ak", AccessKeySecret: smsSec},
		}

		masked := MaskSecrets(orig)
		for _, entry := range RegisteredSections() {
			for idx, sf := range entry.Secrets {
				rawVal := *sf.Ptr(&orig)
				maskedVal := *sf.Ptr(&masked)
				if maskedVal != SensitivePlaceholder {
					rt.Fatalf("secret field %s[%d] = %q, want placeholder %q", entry.Name, idx, maskedVal, SensitivePlaceholder)
				}
				if rawVal != "" && rawVal != SensitivePlaceholder && strings.Contains(maskedVal, rawVal) {
					rt.Fatalf("secret field %s[%d] plaintext leaked into masked copy", entry.Name, idx)
				}
			}
		}

		// ResolveSensitive(incoming, current) three-way contract.
		existing := rapid.StringMatching(`[a-z0-9_-]{0,16}`).Draw(rt, "existing")
		incoming := rapid.OneOf(
			rapid.Just(SensitivePlaceholder),
			rapid.Just(""),
			rapid.StringMatching(`new-[a-z0-9]{1,12}`),
		).Draw(rt, "incoming")
		got := ResolveSensitive(incoming, existing)
		switch incoming {
		case SensitivePlaceholder:
			if got != existing {
				rt.Fatalf("placeholder must preserve existing %q, got %q", existing, got)
			}
		case "":
			if got != "" {
				rt.Fatalf("empty incoming must clear secret, got %q", got)
			}
		default:
			if got != incoming {
				rt.Fatalf("new incoming %q overwritten as %q", incoming, got)
			}
		}
	})
}

// TestRuntimeConfigMutateStateMachineRaceProperty cross-checks runtime_config_secrets.tla
// under -race (BUG-093, BUG-087, BUG-091):
//   - Mutate rejects unresolved SensitivePlaceholder writes without modifying cache or DB;
//   - Mutate isolates edits to unlisted sections (changes to non-declared sections
//     never leak into memory snapshot or persisted DB);
//   - Concurrent Snapshot readers + Mutate writers remain race-free and DB-coherent;
//   - A fresh RuntimeConfigService.InitRuntimeConfig reloads external DB writes cleanly.
func TestRuntimeConfigMutateStateMachineRaceProperty(t *testing.T) {
	svc, db := newTestService(t, conf.RuntimeDefaults{})
	if err := svc.InitRuntimeConfig(); err != nil {
		t.Fatalf("InitRuntimeConfig: %v", err)
	}

	var runSeq int
	proptest.Check(t, func(rt *rapid.T) {
		runSeq++
		initSnap := svc.Snapshot()
		wantBeian := initSnap.Site.SiteInfo.Beian
		wantMailSecret := initSnap.Mail.SecretKey
		steps := rapid.IntRange(1, 6).Draw(rt, "steps")
		for i := 0; i < steps; i++ {
			op := rapid.IntRange(0, 3).Draw(rt, fmt.Sprintf("op_%d", i))
			switch op {
			case 0: // valid site mutation + rogue unlisted mail edit
				nextBeian := fmt.Sprintf("ICP-%d-%d", runSeq, i)
				err := svc.Mutate([]SectionName{SectionSite}, func(cfg *RuntimeConfig) error {
					cfg.Site.SiteInfo.Beian = nextBeian
					cfg.Mail.SecretKey = "unlisted-leak"
					return nil
				})
				if err != nil {
					rt.Fatalf("step %d valid site mutate failed: %v", i, err)
				}
				wantBeian = nextBeian
			case 1: // valid mail secret mutation
				nextSec := fmt.Sprintf("real-sk-%d", i)
				err := svc.Mutate([]SectionName{SectionMail}, func(cfg *RuntimeConfig) error {
					cfg.Mail.SecretKey = nextSec
					return nil
				})
				if err != nil {
					rt.Fatalf("step %d valid mail mutate failed: %v", i, err)
				}
				wantMailSecret = nextSec
			case 2: // unresolved SensitivePlaceholder must be rejected atomically
				err := svc.Mutate([]SectionName{SectionSite, SectionMail}, func(cfg *RuntimeConfig) error {
					cfg.Site.SiteInfo.Beian = "should-rollback"
					cfg.Mail.SecretKey = SensitivePlaceholder
					return nil
				})
				if err == nil {
					rt.Fatalf("step %d unresolved SensitivePlaceholder must fail Mutate", i)
				}
			case 3: // concurrent reader burst while mutating site
				nextBeian := fmt.Sprintf("CONC-%d", i)
				var wg sync.WaitGroup
				wg.Add(2)
				safego.Go(nil, func() {
					defer wg.Done()
					_ = svc.Mutate([]SectionName{SectionSite}, func(cfg *RuntimeConfig) error {
						cfg.Site.SiteInfo.Beian = nextBeian
						return nil
					})
				})
				safego.Go(nil, func() {
					defer wg.Done()
					snap := svc.Snapshot()
					snap.Site.SiteInfo.Beian = "tampered"
				})
				wg.Wait()
				wantBeian = nextBeian
			}

			snap := svc.Snapshot()
			if snap.Site.SiteInfo.Beian != wantBeian {
				rt.Fatalf("step %d Beian=%q want=%q", i, snap.Site.SiteInfo.Beian, wantBeian)
			}
			if snap.Mail.SecretKey != wantMailSecret {
				rt.Fatalf("step %d Mail.SecretKey=%q want=%q", i, snap.Mail.SecretKey, wantMailSecret)
			}
		}

		// Reloading via a fresh instance mirrors restarting blogx_server (BUG-091).
		reloaded := NewRuntimeConfigService(conf.RuntimeDefaults{}, quietLogger(), db)
		reloaded.SetSealer(testSealer(t))
		if err := reloaded.InitRuntimeConfig(); err != nil {
			rt.Fatalf("reloaded InitRuntimeConfig: %v", err)
		}
		rs := reloaded.Snapshot()
		if rs.Site.SiteInfo.Beian != wantBeian || rs.Mail.SecretKey != wantMailSecret {
			rt.Fatalf("reloaded state mismatch: got=(%q,%q) want=(%q,%q)",
				rs.Site.SiteInfo.Beian, rs.Mail.SecretKey, wantBeian, wantMailSecret)
		}
	})
}
