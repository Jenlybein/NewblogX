package secretbox

import (
	"bytes"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"myblogx/internal/testkit/proptest"
)

// TestSecretBoxSealOpenAndFailClosedProperty verifies BUG-087:
//   - AES-256-GCM Seal/Open round-trips arbitrary non-empty UTF-8 secrets losslessly;
//   - Sealed values always pass IsSealed, never contain raw plaintext (len >= 8),
//     and double-Seal is idempotent (safe for re-entrant migrations);
//   - Empty plaintext stays empty;
//   - Opening with a different 32-byte key or a tampered ciphertext fails loudly;
//   - A nil *Box (missing master key) refuses to seal any non-empty secret
//     (never falling back to plaintext) and refuses to open sealed values,
//     while keeping legacy unsealed plaintext readable.
func TestSecretBoxSealOpenAndFailClosedProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		key1 := rapid.SliceOfN(rapid.Byte(), keySize, keySize).Draw(rt, "key1")
		key2 := rapid.SliceOfN(rapid.Byte(), keySize, keySize).Draw(rt, "key2")
		box1, err := New(key1)
		if err != nil {
			rt.Fatalf("New(key1) failed: %v", err)
		}
		box2, err := New(key2)
		if err != nil {
			rt.Fatalf("New(key2) failed: %v", err)
		}

		secret := rapid.StringN(0, 128, -1).Draw(rt, "secret")
		if strings.HasPrefix(secret, "enc:v1:") {
			secret = "raw-" + secret
		}

		sealed, err := box1.Seal(secret)
		if err != nil {
			rt.Fatalf("Seal failed: %v", err)
		}
		if secret == "" {
			if sealed != "" || IsSealed(sealed) {
				rt.Fatalf("empty secret must stay empty, got %q", sealed)
			}
			return
		}

		if !IsSealed(sealed) {
			rt.Fatalf("sealed output missing prefix: %q", sealed)
		}
		if len(secret) >= 8 && strings.Contains(sealed, secret) {
			rt.Fatalf("SECURITY: sealed ciphertext leaked plaintext %q", secret)
		}

		// Idempotency on already-sealed value.
		again, err := box1.Seal(sealed)
		if err != nil || again != sealed {
			rt.Fatalf("double-Seal not idempotent: first=%q again=%q err=%v", sealed, again, err)
		}

		// Round-trip open.
		opened, err := box1.Open(sealed)
		if err != nil || opened != secret {
			rt.Fatalf("Open round-trip mismatch: got=%q want=%q err=%v", opened, secret, err)
		}

		// Different key must fail decryption loudly.
		if !bytes.Equal(key1, key2) {
			if _, err := box2.Open(sealed); err == nil {
				rt.Fatal("wrong key unexpectedly opened sealed secret")
			}
		}

		// Tampered ciphertext tail must fail GCM authentication.
		tampered := []byte(sealed)
		last := len(tampered) - 1
		if tampered[last] == 'A' {
			tampered[last] = 'B'
		} else {
			tampered[last] = 'A'
		}
		if _, err := box1.Open(string(tampered)); err == nil {
			rt.Fatalf("tampered ciphertext passed GCM Open: %q", string(tampered))
		}

		// Nil *Box fails closed on Seal and on Open of sealed values.
		var nilBox *Box
		if _, err := nilBox.Seal(secret); err == nil {
			rt.Fatalf("nil Box must refuse sealing non-empty secret (no plaintext fallback)")
		}
		if _, err := nilBox.Open(sealed); err == nil {
			rt.Fatalf("nil Box must refuse opening sealed secret")
		}
		if legacy, err := nilBox.Open(secret); err != nil || legacy != secret {
			rt.Fatalf("nil Box must still read legacy plaintext: got=%q err=%v", legacy, err)
		}
	})
}
