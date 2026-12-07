package middleware_test

import (
	"fmt"
	"testing"

	"pgregory.net/rapid"

	"myblogx/internal/platform/http/middleware"
	"myblogx/internal/testkit/proptest"
)

// TestOriginAllowlistDerivedFromSiteConfigProperty verifies BUG-120:
// WebSocket/CORS Origin allowlist derives canonical scheme://host[:port] origins
// from BLOGX_WEB_SITE_URL and BLOGX_ADMIN_SITE_URL (stripping path/query),
// rejects unsafe/spoofed/wrong-scheme/path-bearing origins, and honors explicit
// BLOGX_CORS_ALLOWED_ORIGINS as a full replacement.
func TestOriginAllowlistDerivedFromSiteConfigProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		scheme := rapid.SampledFrom([]string{"https", "http"}).Draw(rt, "scheme")
		otherScheme := "http"
		if scheme == "http" {
			otherScheme = "https"
		}
		label := rapid.StringMatching(`[a-z][a-z0-9]{1,10}`).Draw(rt, "label")
		tld := rapid.SampledFrom([]string{"cn", "com", "org", "io"}).Draw(rt, "tld")
		host := label + "." + tld
		port := rapid.SampledFrom([]string{"", ":8443", ":8080"}).Draw(rt, "port")
		path := rapid.SampledFrom([]string{"", "/", "/admin", "/blog/v2"}).Draw(rt, "path")

		canonical := fmt.Sprintf("%s://%s%s", scheme, host, port)
		configured := canonical + path

		t.Setenv("BLOGX_CORS_ALLOWED_ORIGINS", "")
		t.Setenv("BLOGX_WEB_SITE_URL", configured)
		t.Setenv("BLOGX_ADMIN_SITE_URL", "")

		if !middleware.IsAllowedOrigin(canonical) {
			rt.Fatalf("derived origin %q from %q must be allowed", canonical, configured)
		}
		if path != "" && path != "/" && middleware.IsAllowedOrigin(configured) {
			rt.Fatalf("origin with path %q must be rejected", configured)
		}
		// Missing Origin header (non-browser / same-origin request) is explicitly allowed.
		if !middleware.IsAllowedOrigin("") {
			rt.Fatal("empty Origin header should be allowed for non-browser / same-origin requests")
		}
		for _, bad := range []string{
			"*",
			"null",
			"file://local",
			"javascript://alert(1)",
			fmt.Sprintf("%s://%s%s", otherScheme, host, port),
			fmt.Sprintf("%s://%s.evil.example%s", scheme, host, port),
			fmt.Sprintf("%s://evil.%s%s", scheme, host, port),
		} {
			if middleware.IsAllowedOrigin(bad) {
				rt.Fatalf("unsafe/spoofed origin %q allowed for site %q", bad, configured)
			}
		}

		// Explicit allowlist replaces site-derived origins entirely.
		explicit := "https://explicit-" + label + ".example.net"
		t.Setenv("BLOGX_CORS_ALLOWED_ORIGINS", explicit)
		if !middleware.IsAllowedOrigin(explicit) {
			rt.Fatalf("explicit origin %q must be allowed", explicit)
		}
		if canonical != explicit && middleware.IsAllowedOrigin(canonical) {
			rt.Fatalf("explicit allowlist must replace site-derived origin %q", canonical)
		}
	})
}
