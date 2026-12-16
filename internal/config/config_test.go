package config

import (
	"os"
	"testing"
	"time"

	"github.com/Patience-dot-devl/gocrawl/internal/crawler"
)

func TestToOptionsMapsMaxDuration(t *testing.T) {
	c := Default()
	c.Crawl.MaxDuration = 90 * time.Minute
	o, err := c.ToOptions()
	if err != nil {
		t.Fatalf("ToOptions: %v", err)
	}
	if o.MaxDuration != 90*time.Minute {
		t.Errorf("MaxDuration = %v, want 90m", o.MaxDuration)
	}
}

func TestToOptionsParsesProxiesAndPrependsSingle(t *testing.T) {
	c := Default()
	c.Crawl.Proxy = "proxy0:3128"
	c.Crawl.Proxies = []string{"http://proxy1:8080", "socks5://proxy2:1080"}
	c.Crawl.ProxyRotation = "sticky-host"

	o, err := c.ToOptions()
	if err != nil {
		t.Fatalf("ToOptions: %v", err)
	}
	if len(o.Proxies) != 3 {
		t.Fatalf("got %d proxies, want 3", len(o.Proxies))
	}
	// The single Proxy is prepended and the bare host:port gains the http scheme.
	if o.Proxies[0].Scheme != "http" || o.Proxies[0].Host != "proxy0:3128" {
		t.Errorf("proxies[0] = %v, want http://proxy0:3128", o.Proxies[0])
	}
	if o.Proxies[2].Scheme != "socks5" {
		t.Errorf("proxies[2] scheme = %q, want socks5", o.Proxies[2].Scheme)
	}
	if o.ProxyRotation != crawler.RotateStickyHost {
		t.Errorf("ProxyRotation = %v, want sticky-host", o.ProxyRotation)
	}
}

func TestToOptionsRejectsBadProxyScheme(t *testing.T) {
	c := Default()
	c.Crawl.Proxies = []string{"ftp://nope:21"}
	if _, err := c.ToOptions(); err == nil {
		t.Fatal("expected an error for unsupported proxy scheme, got nil")
	}
}

func TestToOptionsRejectsBadRotation(t *testing.T) {
	c := Default()
	c.Crawl.ProxyRotation = "warp-speed"
	if _, err := c.ToOptions(); err == nil {
		t.Fatal("expected an error for unknown proxy rotation, got nil")
	}
}

func TestToOptionsUserAgentsSupersede(t *testing.T) {
	c := Default()
	c.Crawl.UserAgents = []string{"alpha", "beta"}
	c.Crawl.UserAgentRotation = "random"
	o, err := c.ToOptions()
	if err != nil {
		t.Fatalf("ToOptions: %v", err)
	}
	if len(o.UserAgents) != 2 {
		t.Fatalf("got %d user agents, want 2", len(o.UserAgents))
	}
	if o.UserAgentRotation != crawler.RotateRandom {
		t.Errorf("UserAgentRotation = %v, want random", o.UserAgentRotation)
	}
}

func TestToOptionsParsesBasicAuth(t *testing.T) {
	c := Default()
	c.Crawl.BasicAuth = "alice:s3cret"
	o, err := c.ToOptions()
	if err != nil {
		t.Fatalf("ToOptions: %v", err)
	}
	if o.BasicAuthUser != "alice" || o.BasicAuthPass != "s3cret" {
		t.Errorf("BasicAuthUser/Pass = %q/%q, want alice/s3cret", o.BasicAuthUser, o.BasicAuthPass)
	}
}

func TestToOptionsRejectsBasicAuthWithoutColon(t *testing.T) {
	c := Default()
	c.Crawl.BasicAuth = "alice-no-colon"
	if _, err := c.ToOptions(); err == nil {
		t.Fatal("expected an error for basic_auth missing a colon, got nil")
	}
}

func TestToOptionsPassesCookie(t *testing.T) {
	c := Default()
	c.Crawl.Cookie = "storefront_digest=abc123"
	o, err := c.ToOptions()
	if err != nil {
		t.Fatalf("ToOptions: %v", err)
	}
	if o.Cookie != "storefront_digest=abc123" {
		t.Errorf("Cookie = %q, want storefront_digest=abc123", o.Cookie)
	}
}

// TestLoadPicksUpEnvVarsForEveryField guards against a real gap: viper's AutomaticEnv only
// resolves a GOCRAWL_* env var for a key already registered via SetDefault (it doesn't add
// unbound keys to AllKeys()), so any Config field missing from setDefaults had its env var
// silently ignored — e.g. GOCRAWL_CRAWL_BASIC_AUTH would run the crawl unauthenticated with no
// error. This checks a representative field of each previously-unregistered kind: a string,
// a bool, and a string slice (which also exercises viper's comma-split decode hook).
func TestLoadPicksUpEnvVarsForEveryField(t *testing.T) {
	t.Setenv("GOCRAWL_CRAWL_BASIC_AUTH", "alice:s3cret")
	t.Setenv("GOCRAWL_CRAWL_ALLOW_SUBDOMAINS", "true")
	t.Setenv("GOCRAWL_CRAWL_INCLUDE", "/blog,/docs")
	t.Setenv("GOCRAWL_ANALYZERS_SPECIALIZED", "true")
	t.Setenv("GOCRAWL_ANALYZERS_IGNORE_EXTERNAL_TAGGING", "false")
	t.Setenv("GOCRAWL_OUTPUT_PATH", "/tmp/report.json")
	t.Setenv("GOCRAWL_CRAWL_MAX_DURATION", "90m")

	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Crawl.MaxDuration != 90*time.Minute {
		t.Errorf("Crawl.MaxDuration = %v, want 90m", cfg.Crawl.MaxDuration)
	}
	if cfg.Crawl.BasicAuth != "alice:s3cret" {
		t.Errorf("Crawl.BasicAuth = %q, want alice:s3cret", cfg.Crawl.BasicAuth)
	}
	if !cfg.Crawl.AllowSubdomains {
		t.Error("Crawl.AllowSubdomains = false, want true")
	}
	if want := []string{"/blog", "/docs"}; !equalSlices(cfg.Crawl.Include, want) {
		t.Errorf("Crawl.Include = %v, want %v", cfg.Crawl.Include, want)
	}
	if !cfg.Analyzers.Specialized {
		t.Error("Analyzers.Specialized = false, want true")
	}
	if cfg.Analyzers.IgnoreExternalTagging {
		t.Error("Analyzers.IgnoreExternalTagging = true, want false (env override)")
	}
	if cfg.Output.Path != "/tmp/report.json" {
		t.Errorf("Output.Path = %q, want /tmp/report.json", cfg.Output.Path)
	}
}

func TestDefaultIgnoresExternalUTMTagging(t *testing.T) {
	if !Default().Analyzers.IgnoreExternalTagging {
		t.Error("Default().Analyzers.IgnoreExternalTagging = false, want true")
	}
}

func equalSlices(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestLoadReadsBearerTokenFromEnv(t *testing.T) {
	t.Setenv("GOCRAWL_CRAWL_BEARER_TOKEN", "env-token")
	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Crawl.BearerToken != "env-token" {
		t.Errorf("Crawl.BearerToken = %q, want env-token", cfg.Crawl.BearerToken)
	}
}

func TestParseExtractFlag(t *testing.T) {
	cases := map[string]ExtractRule{
		"h1=css:h1": {Name: "h1", Type: "css", Value: "text", Expr: "h1"},
		`og=css@content:meta[property="og:image"]`: {Name: "og", Type: "css", Value: "attr", Attribute: "content", Expr: `meta[property="og:image"]`},
		"cards=css-count:li.card":                  {Name: "cards", Type: "css", Value: "count", Expr: "li.card"},
		"box=css-html:div.box":                     {Name: "box", Type: "css", Value: "html", Expr: "div.box"},
		"gtm=regex:GTM-[A-Z0-9]+":                  {Name: "gtm", Type: "regex", Value: "match", Expr: "GTM-[A-Z0-9]+"},
		"urls=regex:https?://[^\"]+":               {Name: "urls", Type: "regex", Value: "match", Expr: "https?://[^\"]+"},
		"n=regex-count:<script":                    {Name: "n", Type: "regex", Value: "count", Expr: "<script"},
	}
	for in, want := range cases {
		got, err := ParseExtractFlag(in)
		if err != nil {
			t.Errorf("ParseExtractFlag(%q): %v", in, err)
			continue
		}
		if got.Name != want.Name || got.Type != want.Type || got.Value != want.Value || got.Attribute != want.Attribute || got.Expr != want.Expr {
			t.Errorf("ParseExtractFlag(%q) = %+v, want %+v", in, got, want)
		}
	}
	for _, bad := range []string{"h1", "=css:h1", "h1=css", "h1=css:", "h1=xpath://h1", "a=regex@x:y", "a=css@:a"} {
		if _, err := ParseExtractFlag(bad); err == nil {
			t.Errorf("ParseExtractFlag(%q) accepted", bad)
		}
	}
}

func TestLoadExtractRules(t *testing.T) {
	path := t.TempDir() + "/gocrawl.yaml"
	yaml := `extract:
  rules:
    - name: sku
      type: regex
      expr: '"sku":\s*"([^"]+)"'
      group: 0
      limit: 1
      urls: "/products/"
      required: true
      severity: error
output:
  extract_csv: "out.csv"
`
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(cfg.Extract.Rules) != 1 {
		t.Fatalf("rules = %+v", cfg.Extract.Rules)
	}
	r := cfg.Extract.Rules[0]
	if r.Name != "sku" || r.Expr != `"sku":\s*"([^"]+)"` || r.Group == nil || *r.Group != 0 || r.Limit != 1 || r.URLs != "/products/" || !r.Required || r.Severity != "error" {
		t.Errorf("rule = %+v", r)
	}
	if cfg.Output.ExtractCSV != "out.csv" {
		t.Errorf("ExtractCSV = %q", cfg.Output.ExtractCSV)
	}
}
