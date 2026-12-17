package repocheck

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"
)

// secretPatterns match likely credentials. A public repository must never carry one, and
// gocrawl's docs are also mirrored into other knowledge bases that refuse files matching them.
var secretPatterns = map[string]*regexp.Regexp{
	"private key":             regexp.MustCompile(`-----BEGIN (?:RSA |EC |OPENSSH |DSA |PGP )?PRIVATE KEY-----`),
	"AWS access key":          regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`),
	"GitHub token":            regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{36,}\b`),
	"Slack token":             regexp.MustCompile(`\bxox[abprs]-[A-Za-z0-9-]{10,}\b`),
	"Google API key":          regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}\b`),
	"Stripe key":              regexp.MustCompile(`\b[rs]k_live_[0-9A-Za-z]{20,}\b`),
	"OpenAI or Anthropic key": regexp.MustCompile(`\bsk-(?:ant-)?[A-Za-z0-9_-]{32,}\b`),
	"Shopify token":           regexp.MustCompile(`\bshp(?:at|ca|pa|ss|tka)_[0-9a-fA-F]{32}\b`),
	// No leading \b, so access_token, client_secret and DB_PASSWORD count too; the optional
	// quote before the separator covers JSON and YAML keys. The value is group 1.
	"assigned secret": regexp.MustCompile(`(?i)(?:password|passwd|secret|api[_-]?key|token)\b["']?\s*[:=]\s*['"]([^'"\s]{12,})['"]`),
}

// allowSecretMarker on a line exempts it, for a value that only looks like a credential.
const allowSecretMarker = "repocheck:allow-secret"

// fakeSecrets are test values that look like credentials but are not. A match that contains
// one is allowed anywhere, so a dated plan that quotes a test needs no marker added to it.
var fakeSecrets = []string{"very-secret-token", "s3cr3t-value", "s3cr3t-token-value", "s3cret-token"}

// TestNoSecrets scans every tracked text file for likely credentials. It needs git to list
// the tracked files and skips without it.
func TestNoSecrets(t *testing.T) {
	out, err := exec.Command("git", "-C", root, "ls-files", "-z").Output()
	if err != nil {
		t.Skipf("listing tracked files needs git: %v", err)
	}
	var found []string
	for _, rel := range strings.Split(string(out), "\x00") {
		if rel == "" {
			continue
		}
		src, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			continue // tracked but deleted in the working tree
		}
		if bytes.IndexByte(src, 0) >= 0 || !utf8.Valid(src) {
			continue // binary
		}
		for i, line := range strings.Split(string(src), "\n") {
			if strings.Contains(line, allowSecretMarker) {
				continue
			}
			for label, re := range secretPatterns {
				for _, m := range re.FindAllStringSubmatch(line, -1) {
					if !harmless(m) {
						found = append(found, fmt.Sprintf("%s:%d: possible %s", rel, i+1, label))
					}
				}
			}
		}
	}
	for _, f := range found {
		t.Errorf("%s (remove it, or mark a false positive with %q)", f, allowSecretMarker)
	}
}

// harmless reports whether a match is a known test value, or an assigned value that is a
// variable reference ("$STAGING_TOKEN") rather than a secret.
func harmless(match []string) bool {
	for _, f := range fakeSecrets {
		if strings.Contains(match[0], f) {
			return true
		}
	}
	return len(match) > 1 && strings.HasPrefix(match[1], "$")
}

// TestSecretPatterns keeps the patterns honest: each must catch a credential-shaped value
// and leave ordinary code and prose alone.
func TestSecretPatterns(t *testing.T) {
	hit := func(s string) bool {
		for _, re := range secretPatterns {
			if m := re.FindStringSubmatch(s); m != nil && !harmless(m) {
				return true
			}
		}
		return false
	}
	for _, s := range []string{
		"-----BEGIN OPENSSH " + "PRIVATE KEY-----",
		"AKIA" + strings.Repeat("A", 16),
		"ghp_" + strings.Repeat("a", 36),
		`api_key: "` + strings.Repeat("x", 16) + `"`,
		`access_token = "` + strings.Repeat("x", 16) + `"`,
		`"client_secret": "` + strings.Repeat("x", 16) + `"`,
		`DB_PASSWORD='` + strings.Repeat("x", 16) + `'`,
		"shpat_" + strings.Repeat("0", 32),
	} {
		if !hit(s) {
			t.Errorf("no pattern matches %q", s)
		}
	}
	for _, s := range []string{
		`token := r.Header.Get("Authorization")`,
		"The bearer token travels in the Authorization header.",
		`const token = "very-secret-token"`,
		`--bearer-token "$STAGING_TOKEN"`,
		`token: "$GOCRAWL_AUTH_TOKEN_VALUE"`,
	} {
		if hit(s) {
			t.Errorf("a pattern matches the harmless %q", s)
		}
	}
}
