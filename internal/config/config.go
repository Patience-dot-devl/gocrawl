// Package config defines gocrawl's layered configuration (defaults -> YAML file -> env ->
// flags) and maps it onto crawler.Options.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/spf13/viper"

	"github.com/Patience-dot-devl/gocrawl/internal/crawler"
)

// Config is the full gocrawl configuration.
type Config struct {
	Seed   string `mapstructure:"seed"`
	Render string `mapstructure:"render"`
	// Preset names a report preset (seo, geo, site-health, sea, full; see internal/preset).
	// It selects the analyzers and opt-in modes for that audit and shapes the audit report.
	// The preset package applies it; config only carries the name.
	Preset    string          `mapstructure:"preset"`
	Crawl     CrawlConfig     `mapstructure:"crawl"`
	Output    OutputConfig    `mapstructure:"output"`
	Analyzers AnalyzersConfig `mapstructure:"analyzers"`
	Extract   ExtractConfig   `mapstructure:"extract"`
	Store     StoreConfig     `mapstructure:"store"`
}

// ExtractConfig holds the custom extraction rules run by the `extract` analyzer
// (internal/analyze/extract). No rules means the analyzer does nothing.
type ExtractConfig struct {
	Rules []ExtractRule `mapstructure:"rules"`
}

// ExtractRule is one custom extraction rule as written in the config file or given with
// --extract. It is plain data: extract.Compile validates it and compiles the selector or
// pattern. See docs/configuration.md for what each field means.
type ExtractRule struct {
	Name      string `mapstructure:"name"`
	Type      string `mapstructure:"type"`
	Expr      string `mapstructure:"expr"`
	Value     string `mapstructure:"value"`
	Attribute string `mapstructure:"attribute"`
	Group     *int   `mapstructure:"group"`
	Limit     int    `mapstructure:"limit"`
	Source    string `mapstructure:"source"`
	URLs      string `mapstructure:"urls"`
	Required  bool   `mapstructure:"required"`
	Forbidden bool   `mapstructure:"forbidden"`
	Severity  string `mapstructure:"severity"`
}

// extractKinds maps the KIND of an --extract NAME=KIND:EXPR flag to a rule's type and value.
var extractKinds = map[string][2]string{
	"css":         {"css", "text"},
	"css-html":    {"css", "html"},
	"css-count":   {"css", "count"},
	"regex":       {"regex", "match"},
	"regex-count": {"regex", "count"},
}

// ParseExtractFlag parses the --extract shorthand NAME=KIND:EXPR into a rule. KIND is css,
// css@ATTR, css-html, css-count, regex or regex-count; it ends at the first colon, so EXPR may
// contain colons. The rule is not validated beyond its shape: extract.Compile does that.
func ParseExtractFlag(s string) (ExtractRule, error) {
	name, rest, ok := strings.Cut(s, "=")
	if !ok || strings.TrimSpace(name) == "" {
		return ExtractRule{}, fmt.Errorf("--extract %q: want NAME=KIND:EXPR, e.g. h1=css:h1", s)
	}
	kind, expr, ok := strings.Cut(rest, ":")
	if !ok || expr == "" {
		return ExtractRule{}, fmt.Errorf("--extract %q: want NAME=KIND:EXPR, e.g. h1=css:h1", s)
	}
	r := ExtractRule{Name: strings.TrimSpace(name), Expr: expr}
	if base, attr, isAttr := strings.Cut(kind, "@"); isAttr {
		if base != "css" || attr == "" {
			return ExtractRule{}, fmt.Errorf("--extract %q: an attribute is written css@ATTR", s)
		}
		r.Type, r.Value, r.Attribute = "css", "attr", attr
		return r, nil
	}
	tv, known := extractKinds[kind]
	if !known {
		return ExtractRule{}, fmt.Errorf("--extract %q: unknown kind %q (want css, css@ATTR, css-html, css-count, regex or regex-count)", s, kind)
	}
	r.Type, r.Value = tv[0], tv[1]
	return r, nil
}

// StoreConfig controls the on-disk crawl store used by `--save`, `gocrawl history`, and
// `gocrawl compare`.
type StoreConfig struct {
	// Dir is the store root; empty means store.DefaultRoot() (~/.gocrawl/crawls).
	Dir string `mapstructure:"dir"`
}

// CrawlConfig controls crawl scope and politeness.
type CrawlConfig struct {
	MaxDepth      int     `mapstructure:"max_depth"`
	MaxPages      int     `mapstructure:"max_pages"`
	Concurrency   int     `mapstructure:"concurrency"`
	RatePerSecond float64 `mapstructure:"rate_per_second"`
	UserAgent     string  `mapstructure:"user_agent"`
	// UserAgents is an optional pool of User-Agent strings rotated across requests; it
	// supersedes UserAgent when set. UserAgentRotation is off, round-robin, or random.
	UserAgents        []string `mapstructure:"user_agents"`
	UserAgentRotation string   `mapstructure:"user_agent_rotation"`
	// Proxy is a single proxy URL; Proxies is a pool to rotate across (Proxy, if set, is
	// prepended to the pool). ProxyRotation is off, round-robin, random, or sticky-host.
	Proxy         string   `mapstructure:"proxy"`
	Proxies       []string `mapstructure:"proxies"`
	ProxyRotation string   `mapstructure:"proxy_rotation"`
	// BasicAuth is "user:pass" sent as an HTTP Basic Authorization header on every request to
	// the crawled host — for sites gated by server-level Basic Auth, which is common on
	// staging/acceptance environments (e.g. a reverse-proxy realm challenge in front of the
	// whole site, independent of any app-level login).
	BasicAuth string `mapstructure:"basic_auth"`
	// Cookie is sent verbatim as the Cookie header on every request to the crawled host — for
	// app-level session gates (e.g. a Shopify storefront password page) where the operator
	// already has a valid session and supplies its cookie by hand, as opposed to BasicAuth's
	// server-level realm challenge.
	Cookie string `mapstructure:"cookie"`
	// Headers are extra request headers as "Name: value" strings, sent on every request to
	// the crawled host and scoped like BasicAuth and Cookie. HeaderFile names a file of such
	// lines, and HeaderProfile names one stored in HeaderProfileDir() — the form the MCP and
	// web APIs accept, so a caller can pick a header set without seeing (or being able to
	// point gocrawl at) arbitrary files. All three may be combined; for a name set more than
	// once, Headers beats HeaderFile, which beats HeaderProfile.
	Headers       []string `mapstructure:"headers"`
	HeaderFile    string   `mapstructure:"header_file"`
	HeaderProfile string   `mapstructure:"header_profile"`
	// BearerToken is sent as "Authorization: Bearer <token>" through the custom-headers path,
	// so it gets exactly the host restriction Headers get. It can't be combined with
	// BasicAuth or a custom Authorization header, which set the same header.
	BearerToken string        `mapstructure:"bearer_token"`
	Timeout     time.Duration `mapstructure:"timeout"`
	// MaxDuration bounds the crawl's active time, excluding time spent paused (0 = unlimited).
	// When it elapses, the crawl stops early and still produces a report from whatever was
	// fetched so far.
	MaxDuration     time.Duration `mapstructure:"max_duration"`
	MaxBodyBytes    int64         `mapstructure:"max_body_bytes"`
	RespectRobots   bool          `mapstructure:"respect_robots"`
	AllowSubdomains bool          `mapstructure:"allow_subdomains"`
	FollowExternal  bool          `mapstructure:"follow_external"`
	FollowNofollow  bool          `mapstructure:"follow_nofollow"`
	StripQuery      bool          `mapstructure:"strip_query"`
	Verbose         bool          `mapstructure:"verbose"`
	AdaptiveDelay   bool          `mapstructure:"adaptive_delay"`
	Include         []string      `mapstructure:"include"`
	Exclude         []string      `mapstructure:"exclude"`
	// URLs switches to list mode: crawl exactly these URLs and follow no links
	// (crawler.Options.URLs). FromSitemap does the same with the URLs in the seed's sitemap,
	// read by the runner's sitemap pre-pass; the two combine.
	URLs        []string `mapstructure:"urls"`
	FromSitemap bool     `mapstructure:"from_sitemap"`
}

// OutputConfig controls report output.
type OutputConfig struct {
	Format string `mapstructure:"format"`
	Path   string `mapstructure:"path"`
	// SitemapPath, when set, writes a standard sitemap.xml of the crawled pages to that path as
	// a side output (independent of Format). The crawled site is also always rendered as a "Site
	// map" tab in the HTML report.
	SitemapPath string `mapstructure:"sitemap_path"`
	// PerPageInfo keeps every info finding listed per page. Off by default: an info finding
	// that repeats identically across most of a host's pages is reported once for the host
	// (analyze.RollupSiteWide).
	PerPageInfo bool `mapstructure:"per_page_info"`
	// FailOn makes the crawl exit with an error, after writing the report, when it found an
	// issue of this severity or worse: "error", "warning" or "info". Empty never fails.
	FailOn string `mapstructure:"fail_on"`
	// SaveHTML, when set, saves every crawled HTML page to this directory as it is fetched
	// (internal/htmlarchive), so it can be read or analyzed later without recrawling. The
	// directory must not already hold another crawl's HTML.
	SaveHTML string `mapstructure:"save_html"`
	// ExtractCSV, when set, writes the custom extraction values (extract.rules) to this path as
	// a wide CSV: one row per page, one column per rule.
	ExtractCSV string `mapstructure:"extract_csv"`
}

// AnalyzersConfig selects which analyzers run.
type AnalyzersConfig struct {
	Enabled  []string `mapstructure:"enabled"`
	Disabled []string `mapstructure:"disabled"`
	// Specialized turns on opt-in checks that are off by default: the lower-confidence
	// AI-search heuristics (AEO direct-answer-lead, GEO quotable-density) and the WordPress
	// analyzer's active security-endpoint probes. They only fire when this is set.
	Specialized bool `mapstructure:"specialized"`
	// SecurityAudit turns on the `security` analyzer's opt-in audit pass: TLS protocol and
	// certificate inspection, Set-Cookie attribute hygiene, and the deeper response-header
	// policy checks. It is passive — it reads the crawl's own responses and opens no extra
	// connections — but its findings are infrastructure rather than SEO, so it stays off
	// unless asked for.
	SecurityAudit bool `mapstructure:"security_audit"`
	// IgnoreExternalTagging suppresses the utm analyzer's per-link tagging-quality warnings
	// (partial/empty/duplicate/casing) for links leaving the crawled domain, since the site
	// owner doesn't control tagging on links it doesn't own. On by default; the utm-summary
	// rollup and utm-internal-tagged are unaffected.
	IgnoreExternalTagging bool `mapstructure:"ignore_external_tagging"`
	// CheckExternal turns on the links analyzer's check of outbound links and of the images,
	// scripts and stylesheets pages load. Unlike the rest of the crawl it sends requests to
	// other sites (HEAD where possible, rate-limited, obeying their robots.txt), so it is off
	// unless asked for.
	CheckExternal bool `mapstructure:"check_external"`
}

// Default returns the built-in default configuration.
func Default() Config {
	o := crawler.DefaultOptions()
	return Config{
		Render: "raw",
		Crawl: CrawlConfig{
			MaxDepth:      o.MaxDepth,
			MaxPages:      o.MaxPages,
			Concurrency:   o.Concurrency,
			RatePerSecond: o.RatePerSecond,
			UserAgent:     o.UserAgent,
			Timeout:       o.Timeout,
			MaxDuration:   o.MaxDuration,
			MaxBodyBytes:  o.MaxBodyBytes,
			RespectRobots: o.RespectRobots,
			AdaptiveDelay: o.AdaptiveDelay,
		},
		Analyzers: AnalyzersConfig{
			IgnoreExternalTagging: true,
		},
		Output: OutputConfig{Format: "json"},
	}
}

// Load reads configuration from the optional YAML file at path (empty = none), overlaid on
// defaults, then GOCRAWL_* environment variables.
func Load(path string) (Config, error) {
	v := viper.New()
	setDefaults(v)
	v.SetEnvPrefix("GOCRAWL")
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()

	if path != "" {
		v.SetConfigFile(path)
		if err := v.ReadInConfig(); err != nil {
			return Config{}, fmt.Errorf("reading config %q: %w", path, err)
		}
	}

	var cfg Config
	if err := v.Unmarshal(&cfg); err != nil {
		return Config{}, fmt.Errorf("parsing config: %w", err)
	}
	return cfg, nil
}

// setDefaults registers every Config field's zero/default value with viper. This is required
// for more than seeding the YAML-less default: viper's AutomaticEnv only resolves a GOCRAWL_*
// env var for a key that already appears in v.AllKeys(), and SetDefault is what adds a key
// there. A field left unregistered here has its environment variable silently ignored by
// Unmarshal, even though AutomaticEnv is enabled — every field must be listed.
func setDefaults(v *viper.Viper) {
	d := Default()
	v.SetDefault("seed", d.Seed)
	v.SetDefault("render", d.Render)
	v.SetDefault("preset", d.Preset)
	v.SetDefault("output.format", d.Output.Format)
	v.SetDefault("output.path", d.Output.Path)
	v.SetDefault("output.sitemap_path", d.Output.SitemapPath)
	v.SetDefault("output.per_page_info", d.Output.PerPageInfo)
	v.SetDefault("output.fail_on", d.Output.FailOn)
	v.SetDefault("output.save_html", d.Output.SaveHTML)
	v.SetDefault("output.extract_csv", d.Output.ExtractCSV)
	v.SetDefault("crawl.urls", d.Crawl.URLs)
	v.SetDefault("crawl.from_sitemap", d.Crawl.FromSitemap)
	v.SetDefault("crawl.max_depth", d.Crawl.MaxDepth)
	v.SetDefault("crawl.max_pages", d.Crawl.MaxPages)
	v.SetDefault("crawl.concurrency", d.Crawl.Concurrency)
	v.SetDefault("crawl.rate_per_second", d.Crawl.RatePerSecond)
	v.SetDefault("crawl.user_agent", d.Crawl.UserAgent)
	v.SetDefault("crawl.user_agents", d.Crawl.UserAgents)
	v.SetDefault("crawl.user_agent_rotation", d.Crawl.UserAgentRotation)
	v.SetDefault("crawl.proxy", d.Crawl.Proxy)
	v.SetDefault("crawl.proxies", d.Crawl.Proxies)
	v.SetDefault("crawl.proxy_rotation", d.Crawl.ProxyRotation)
	v.SetDefault("crawl.basic_auth", d.Crawl.BasicAuth)
	v.SetDefault("crawl.cookie", d.Crawl.Cookie)
	v.SetDefault("crawl.headers", d.Crawl.Headers)
	v.SetDefault("crawl.header_file", d.Crawl.HeaderFile)
	v.SetDefault("crawl.header_profile", d.Crawl.HeaderProfile)
	v.SetDefault("crawl.bearer_token", d.Crawl.BearerToken)
	v.SetDefault("crawl.timeout", d.Crawl.Timeout)
	v.SetDefault("crawl.max_duration", d.Crawl.MaxDuration)
	v.SetDefault("crawl.max_body_bytes", d.Crawl.MaxBodyBytes)
	v.SetDefault("crawl.respect_robots", d.Crawl.RespectRobots)
	v.SetDefault("crawl.allow_subdomains", d.Crawl.AllowSubdomains)
	v.SetDefault("crawl.follow_external", d.Crawl.FollowExternal)
	v.SetDefault("crawl.follow_nofollow", d.Crawl.FollowNofollow)
	v.SetDefault("crawl.strip_query", d.Crawl.StripQuery)
	v.SetDefault("crawl.verbose", d.Crawl.Verbose)
	v.SetDefault("crawl.adaptive_delay", d.Crawl.AdaptiveDelay)
	v.SetDefault("crawl.include", d.Crawl.Include)
	v.SetDefault("crawl.exclude", d.Crawl.Exclude)
	v.SetDefault("analyzers.enabled", d.Analyzers.Enabled)
	v.SetDefault("analyzers.disabled", d.Analyzers.Disabled)
	v.SetDefault("analyzers.specialized", d.Analyzers.Specialized)
	v.SetDefault("analyzers.check_external", d.Analyzers.CheckExternal)
	v.SetDefault("analyzers.security_audit", d.Analyzers.SecurityAudit)
	v.SetDefault("analyzers.ignore_external_tagging", d.Analyzers.IgnoreExternalTagging)
	v.SetDefault("store.dir", d.Store.Dir)
	// extract.rules is deliberately not registered: a list of rule objects has no sensible
	// GOCRAWL_* environment form, and registering it would only make such a variable fail to
	// decode. Rules come from the config file and --extract.
}

// Validate checks for obviously invalid settings.
func (c Config) Validate() error {
	switch c.Render {
	case "", "raw", "headless":
	default:
		return fmt.Errorf("invalid render mode %q (want raw or headless)", c.Render)
	}
	switch c.Output.Format {
	case "", "json", "csv", "html", "audit", "pdf":
	default:
		return fmt.Errorf("invalid output format %q (want json, csv, html, audit, or pdf)", c.Output.Format)
	}
	switch c.Output.FailOn {
	case "", "error", "warning", "info":
	default:
		return fmt.Errorf("invalid fail_on %q (want error, warning, or info)", c.Output.FailOn)
	}
	return nil
}

// ToOptions compiles the crawl config into crawler.Options, compiling include/exclude
// regexes.
func (c Config) ToOptions() (crawler.Options, error) {
	o := crawler.DefaultOptions()
	o.MaxDepth = c.Crawl.MaxDepth
	o.MaxPages = c.Crawl.MaxPages
	o.Concurrency = c.Crawl.Concurrency
	o.RatePerSecond = c.Crawl.RatePerSecond
	if c.Crawl.UserAgent != "" {
		o.UserAgent = c.Crawl.UserAgent
	}
	if c.Crawl.Timeout > 0 {
		o.Timeout = c.Crawl.Timeout
	}
	o.MaxDuration = c.Crawl.MaxDuration
	if c.Crawl.MaxBodyBytes > 0 {
		o.MaxBodyBytes = c.Crawl.MaxBodyBytes
	}
	o.RespectRobots = c.Crawl.RespectRobots
	o.AllowSubdomains = c.Crawl.AllowSubdomains
	o.FollowExternal = c.Crawl.FollowExternal
	o.FollowNofollow = c.Crawl.FollowNofollow
	o.URLs = c.Crawl.URLs
	o.StripQuery = c.Crawl.StripQuery
	o.Verbose = c.Crawl.Verbose
	o.AdaptiveDelay = c.Crawl.AdaptiveDelay

	if len(c.Crawl.UserAgents) > 0 {
		o.UserAgents = c.Crawl.UserAgents
	}
	uaRot, err := crawler.ParseRotation(c.Crawl.UserAgentRotation)
	if err != nil {
		return o, fmt.Errorf("user_agent_rotation: %w", err)
	}
	o.UserAgentRotation = uaRot

	proxies := c.Crawl.Proxies
	if strings.TrimSpace(c.Crawl.Proxy) != "" {
		proxies = append([]string{c.Crawl.Proxy}, proxies...)
	}
	parsedProxies, err := parseProxies(proxies)
	if err != nil {
		return o, err
	}
	o.Proxies = parsedProxies
	proxyRot, err := crawler.ParseRotation(c.Crawl.ProxyRotation)
	if err != nil {
		return o, fmt.Errorf("proxy_rotation: %w", err)
	}
	o.ProxyRotation = proxyRot

	if strings.TrimSpace(c.Crawl.BasicAuth) != "" {
		user, pass, err := parseBasicAuth(c.Crawl.BasicAuth)
		if err != nil {
			return o, fmt.Errorf("basic_auth: %w", err)
		}
		o.BasicAuthUser = user
		o.BasicAuthPass = pass
	}
	o.Cookie = c.Crawl.Cookie
	headers, err := c.Crawl.loadHeaders()
	if err != nil {
		return o, err
	}
	if headers.Get("Authorization") != "" && o.BasicAuthUser != "" {
		return o, fmt.Errorf("a custom Authorization header can't be combined with basic_auth, which sets the same header")
	}
	headers, err = c.Crawl.withBearerToken(headers, o.BasicAuthUser != "")
	if err != nil {
		return o, err
	}
	o.Headers = headers

	inc, err := compile(c.Crawl.Include)
	if err != nil {
		return o, fmt.Errorf("include: %w", err)
	}
	exc, err := compile(c.Crawl.Exclude)
	if err != nil {
		return o, fmt.Errorf("exclude: %w", err)
	}
	o.Include = inc
	o.Exclude = exc
	return o, nil
}

// parseProxies validates and parses proxy URL strings into *url.URL. A bare host:port is
// assumed to be an http proxy. Supported schemes: http, https, socks5 (the schemes Go's
// http.Transport routes through). Credentials in the URL (user:pass@host) are preserved.
func parseProxies(raw []string) ([]*url.URL, error) {
	var out []*url.URL
	for _, p := range raw {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if !strings.Contains(p, "://") {
			p = "http://" + p
		}
		u, err := url.Parse(p)
		if err != nil {
			// url.Error quotes the whole URL, credentials included; keep only the cause.
			var urlErr *url.Error
			if errors.As(err, &urlErr) {
				err = urlErr.Err
			}
			return nil, fmt.Errorf("invalid proxy URL (the credentials are not shown): %w", err)
		}
		switch u.Scheme {
		case "http", "https", "socks5":
		default:
			return nil, fmt.Errorf("unsupported proxy scheme %q in %q (want http, https, or socks5)", u.Scheme, u.Redacted())
		}
		if u.Host == "" {
			return nil, fmt.Errorf("proxy %q has no host", u.Redacted())
		}
		out = append(out, u)
	}
	return out, nil
}

// parseBasicAuth splits "user:pass" into its components. A missing colon is rejected rather
// than guessed at, since an empty password silently sent as the whole username is a confusing
// way to fail auth.
func parseBasicAuth(raw string) (user, pass string, err error) {
	user, pass, ok := strings.Cut(raw, ":")
	if !ok {
		return "", "", errors.New(`want "user:pass" (the value is not shown)`)
	}
	return user, pass, nil
}

// loadHeaders merges the header profile, header file, and inline headers, in that order, into
// one validated http.Header (nil when none are configured).
func (c CrawlConfig) loadHeaders() (http.Header, error) {
	var merged http.Header
	add := func(lines []string, from string) error {
		h, err := crawler.ParseHeaderLines(lines)
		if err != nil {
			return fmt.Errorf("%s: %w", from, err)
		}
		for name, values := range h {
			if merged == nil {
				merged = http.Header{}
			}
			merged[name] = values
		}
		return nil
	}
	if name := strings.TrimSpace(c.HeaderProfile); name != "" {
		path, err := HeaderProfilePath(name)
		if err != nil {
			return nil, fmt.Errorf("header_profile: %w", err)
		}
		profile, err := readHeaderFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			// Not the OS error: it quotes the profile's path, and this reaches MCP and web responses.
			return nil, fmt.Errorf("header profile %q not found", name)
		}
		if err != nil {
			return nil, fmt.Errorf("header profile %q could not be read (check its file permissions)", name)
		}
		if err := add(profile, fmt.Sprintf("header_profile %q", name)); err != nil {
			return nil, err
		}
	}
	if path := strings.TrimSpace(c.HeaderFile); path != "" {
		file, err := readHeaderFile(path)
		if err != nil {
			return nil, fmt.Errorf("header_file: %w", err)
		}
		if err := add(file, "header_file"); err != nil {
			return nil, err
		}
	}
	if err := add(c.Headers, "headers"); err != nil {
		return nil, err
	}
	return merged, nil
}

// withBearerToken adds BearerToken, when set, to headers as "Authorization: Bearer <token>".
// A pasted "Bearer " prefix is dropped rather than doubled. The token never appears in an
// error: these errors reach the CLI, MCP tool results and web API responses.
func (c CrawlConfig) withBearerToken(headers http.Header, hasBasicAuth bool) (http.Header, error) {
	token := strings.TrimSpace(c.BearerToken)
	if token == "" {
		return headers, nil
	}
	if hasBasicAuth {
		return nil, errors.New("bearer_token can't be combined with basic_auth: both set the Authorization header")
	}
	if headers.Get("Authorization") != "" {
		return nil, errors.New("bearer_token can't be combined with a custom Authorization header (from headers, header_file or header_profile)")
	}
	if strings.EqualFold(token, "bearer") {
		token = ""
	} else if strings.HasPrefix(strings.ToLower(token), "bearer ") {
		token = strings.TrimSpace(token[len("bearer "):])
	}
	if token == "" {
		return nil, errors.New("bearer_token is empty after removing the \"Bearer \" prefix")
	}
	parsed, err := crawler.ParseHeaderLines([]string{"Authorization: Bearer " + token})
	if err != nil {
		return nil, errors.New("bearer_token contains characters not allowed in an HTTP header")
	}
	if headers == nil {
		headers = http.Header{}
	}
	headers.Set("Authorization", parsed.Get("Authorization"))
	return headers, nil
}

// headerProfileName restricts profile names to a plain file-name stem, so a profile can only
// ever resolve to a file directly inside HeaderProfileDir — never "../../.ssh/config" or an
// absolute path.
var headerProfileName = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9._-]*$`)

// HeaderProfileDir is where named header profiles live: ~/.gocrawl/headers, alongside the
// crawl store's ~/.gocrawl/crawls.
func HeaderProfileDir() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return filepath.Join(".gocrawl", "headers")
	}
	return filepath.Join(home, ".gocrawl", "headers")
}

// HeaderProfilePath resolves a header profile name to <HeaderProfileDir>/<name>.headers.
func HeaderProfilePath(name string) (string, error) {
	if !headerProfileName.MatchString(name) {
		return "", fmt.Errorf("%w: name %q (letters, digits, '.', '_' and '-' only, not starting with '.')", ErrInvalidHeaderProfile, name)
	}
	return filepath.Join(HeaderProfileDir(), name+".headers"), nil
}

// readHeaderFile returns the lines of a header file ("Name: value" per line; blank lines and
// '#' comments are skipped by crawler.ParseHeaderLines).
func readHeaderFile(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n"), nil
}

func compile(patterns []string) ([]*regexp.Regexp, error) {
	var out []*regexp.Regexp
	for _, p := range patterns {
		if strings.TrimSpace(p) == "" {
			continue
		}
		re, err := regexp.Compile(p)
		if err != nil {
			return nil, fmt.Errorf("invalid pattern %q: %w", p, err)
		}
		out = append(out, re)
	}
	return out, nil
}

// ReportsDir is where the MCP "audit" tool writes report files: ~/.gocrawl/reports, alongside
// the crawl store and header profiles.
func ReportsDir() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return filepath.Join(".gocrawl", "reports")
	}
	return filepath.Join(home, ".gocrawl", "reports")
}
