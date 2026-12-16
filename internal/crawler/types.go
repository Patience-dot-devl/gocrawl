// Package crawler implements gocrawl's concurrent crawl engine. It fetches pages within
// a configurable scope, captures redirect chains and robots.txt data, and produces a
// Result that analyzers consume. The engine has no knowledge of specific SEO/SEA checks.
package crawler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"time"

	"github.com/PuerkitoBio/goquery"
	"github.com/temoto/robotstxt"
)

// Fetcher retrieves a single URL and returns a populated Page. Implementations include
// the raw HTTPFetcher and the (stubbed) headless renderer.
type Fetcher interface {
	Fetch(ctx context.Context, rawURL string) (*Page, error)
}

// HeadFetcher is a Fetcher that can also send HEAD requests: the final status and headers,
// without the body. HTTPFetcher and governed fetchers implement it.
type HeadFetcher interface {
	Fetcher
	Head(ctx context.Context, rawURL string) (*Page, error)
}

// Redirect is one hop in a redirect chain.
type Redirect struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Status int    `json:"status"`
}

// Link is an outbound link discovered on a page.
type Link struct {
	URL      string `json:"url"`                // absolute, normalized for dedup (trailing slash stripped)
	Resolved string `json:"resolved,omitempty"` // absolute, normalized but trailing slash preserved
	Anchor   string `json:"anchor"`             // visible text
	Rel      string `json:"rel"`
	Nofollow bool   `json:"nofollow"`
	External bool   `json:"external"` // points outside the seed host
}

// RenderResult holds headless-rendering output, including lab-mode Core Web Vitals.
// Implemented is true when chromedp produced real measurements; false when rendering
// fell back to a raw fetch (Note carries the reason). Metric times are milliseconds;
// CLS is the unitless layout-shift score. Zero means not collected.
//
// INP is a field-only metric and is not collected in lab mode. TBT (Total Blocking
// Time) is reported as a lab-mode proxy for responsiveness, matching Lighthouse.
type RenderResult struct {
	Implemented bool   `json:"implemented"`
	Note        string `json:"note,omitempty"`
	// RawFallback is set when the rendered DOM came back substantially thinner than the raw
	// HTML — a sign the page had not finished rendering when it was snapshotted. The analyzed
	// Body/Doc are then taken from the raw fetch (so structural checks like the H1 and meta
	// tags aren't false-negatives), while the Core Web Vitals below stay from the render but
	// should be treated as unreliable for this page. RenderedBytes/RawBytes record the sizes
	// that triggered it.
	RawFallback   bool    `json:"raw_fallback,omitempty"`
	RenderedBytes int     `json:"rendered_bytes,omitempty"`
	RawBytes      int     `json:"raw_bytes,omitempty"`
	LCP           float64 `json:"lcp_ms,omitempty"`
	FCP           float64 `json:"fcp_ms,omitempty"`
	CLS           float64 `json:"cls,omitempty"`
	TBT           float64 `json:"tbt_ms,omitempty"`
	TTFB          float64 `json:"ttfb_ms,omitempty"`

	// DataLayerPresent reports whether window.dataLayer was an array after the page rendered.
	DataLayerPresent bool `json:"data_layer_present,omitempty"`
	// DataLayer is the post-render snapshot of window.dataLayer, each element the raw JSON of
	// one entry (a GTM event push or a gtag() arguments object). It is deliberately not
	// serialized into reports: it can carry PII, so the datalayer analyzer emits sanitized
	// findings from it instead. Nil in raw mode or when the page has no dataLayer.
	DataLayer []json.RawMessage `json:"-"`
	// Requests holds outbound request URLs observed during render, bounded to avoid unbounded
	// growth. The datalayer analyzer uses it to confirm analytics/marketing tags actually
	// fired a network beacon. Not serialized.
	Requests []string `json:"-"`
	// Cookies is the browser's cookie jar after the page settled — every cookie actually
	// stored, first- and third-party, however it was set (Set-Cookie header, document.cookie,
	// or a third-party script). Response headers alone cannot see the last two, which is why
	// this is captured separately.
	//
	// gocrawl never interacts with a consent banner, so this jar is the site's *pre-consent*
	// state: the consent analyzer reads it to find tracking cookies dropped before a visitor
	// has agreed to anything. The jar belongs to the browser, not the tab, so it accumulates
	// across the pages of one crawl — treat it as a site-level observation rather than proof
	// that a particular page set a particular cookie. Nil in raw mode.
	Cookies []Cookie `json:"-"`
}

// Cookie is one entry of the browser's cookie jar, captured during a headless render. It
// carries what a compliance check needs — identity, scope, and lifetime — and never the
// value, which is frequently a personal identifier and has no place in a report.
type Cookie struct {
	Name   string
	Domain string
	Path   string
	// Session is true for a cookie with no expiry, which the browser drops when it closes.
	Session bool
	// Expires is the cookie's expiry, zero for a session cookie.
	Expires  time.Time
	Secure   bool
	HTTPOnly bool
	SameSite string
}

// Page is the unit passed from the engine to analyzers.
type Page struct {
	RequestedURL string      `json:"requested_url"`
	FinalURL     string      `json:"final_url"`
	StatusCode   int         `json:"status_code"`
	Header       http.Header `json:"-"`
	// TLS records the handshake behind the final response: protocol version, cipher suite, and
	// the certificate chain the server presented. Nil for plain HTTP, and in headless render
	// mode, where the response never passes through Go's TLS stack.
	TLS         *TLSInfo          `json:"-"`
	ContentType string            `json:"content_type"`
	Body        []byte            `json:"-"`
	RawBody     []byte            `json:"-"` // pre-JS HTML captured during headless render; nil in raw mode
	Doc         *goquery.Document `json:"-"` // nil if not HTML or parse failed
	Redirects   []Redirect        `json:"redirects,omitempty"`
	Links       []Link            `json:"-"`
	Depth       int               `json:"depth"`
	Referrer    string            `json:"referrer,omitempty"`
	Duration    time.Duration     `json:"duration_ms"`
	FetchedAt   time.Time         `json:"fetched_at"`
	Err         string            `json:"error,omitempty"`
	Render      *RenderResult     `json:"render,omitempty"`
	// Truncated reports whether Body was cut short of the real response — either because it
	// hit the fetcher's body-size cap or because the connection failed partway through the
	// read. A truncated body may be missing elements (e.g. </head>, the closing tag of a
	// sitemap) that a downstream analyzer would otherwise expect to find, so treat findings
	// like "missing title" or "invalid sitemap" on a truncated page with that in mind.
	Truncated bool `json:"truncated,omitempty"`
	// HTML records that the body parsed as an HTML document, and Title is its <title>, both
	// set by the engine when the page is recorded. They outlive Doc, which the engine drops
	// right after the per-page hook when Options.DropBodies is set.
	HTML  bool   `json:"-"`
	Title string `json:"-"`
	// Seq is the page's position in Result.Pages, from 0, set by the engine when it records the
	// page: a stable identity for the page that does not depend on its pointer.
	Seq int `json:"-"`
}

// IsHTML reports whether the page body was parsed as an HTML document. It stays true after
// the body and DOM are dropped.
func (p *Page) IsHTML() bool { return p.HTML || p.Doc != nil }

// ReleaseBodies drops every page's Body, RawBody, and parsed Doc, freeing the memory they
// hold. Call this once analysis and report-building have both finished reading pages —
// nothing in this codebase reads a page's body or DOM afterward, and a large crawl of heavy
// pages can otherwise hold multiple GB of raw bytes and parsed DOM trees in memory for the
// rest of the process's life. That matters most for a long-lived caller handling many crawls
// in one process (e.g. the MCP server), where the memory would otherwise accumulate across
// calls until the next GC cycle catches up.
func (r *Result) ReleaseBodies() {
	for _, p := range r.Pages {
		if p == nil {
			continue
		}
		p.Body = nil
		p.RawBody = nil
		p.Doc = nil
	}
}

// RobotsData is the parsed robots.txt for a single host.
type RobotsData struct {
	Host     string   `json:"host"`
	Found    bool     `json:"found"`
	Status   int      `json:"status"`
	Sitemaps []string `json:"sitemaps,omitempty"`
	data     *robotstxt.RobotsData
}

// TestAgent reports whether the given path is allowed for userAgent. Per RFC 9309, a 4xx
// robots.txt response means no rules apply (allow all); an unreachable robots.txt (network
// error or 5xx) means we can't know the site's intent, so crawling is disallowed until it's
// reachable. A 200 response we simply couldn't parse degrades to allow-all.
func (r *RobotsData) TestAgent(path, userAgent string) bool {
	if r == nil {
		return true
	}
	if r.data != nil {
		return r.data.TestAgent(path, userAgent)
	}
	if r.Status == 0 || r.Status >= 500 {
		return false
	}
	return true
}

// CrawlDelay returns the robots.txt Crawl-delay for the group that applies to userAgent, or 0
// when robots.txt has none (or was not found or not parsed).
func (r *RobotsData) CrawlDelay(userAgent string) time.Duration {
	if r == nil || r.data == nil {
		return 0
	}
	g := r.data.FindGroup(userAgent)
	if g == nil {
		return 0
	}
	return g.CrawlDelay
}

// Result is the complete output of a crawl, consumed by analyzers.
type Result struct {
	Seed      string                 `json:"seed"`
	Pages     []*Page                `json:"pages"`
	Robots    map[string]*RobotsData `json:"robots,omitempty"`
	StartedAt time.Time              `json:"started_at"`
	Finished  time.Time              `json:"finished_at"`
	Opts      Options                `json:"-"`

	// ThrottleEvents counts how many times adaptive delay reduced the crawl rate after HTTP
	// 429/503 responses. FinalRate is the requests-per-second in effect when the crawl ended;
	// it is meaningful only when ThrottleEvents > 0.
	ThrottleEvents int     `json:"throttle_events,omitempty"`
	FinalRate      float64 `json:"final_rate,omitempty"`

	// Coverage reports whether the crawl visited every in-scope URL it discovered, or stopped
	// at a configured limit. When not Complete, findings that depend on fetching a page —
	// broken links above all — may be incomplete.
	Coverage Coverage `json:"coverage"`

	index map[string]*Page // normalized URL -> page
}

// Coverage summarizes how much of the in-scope site the crawl actually fetched. It exists so
// the report can warn that "0 broken links" might mean "the broken ones weren't reached"
// rather than "the site is clean".
type Coverage struct {
	// Complete is true when no in-scope, robots-allowed URL was left un-fetched because of a
	// depth or page-count limit.
	Complete bool `json:"complete"`
	// DiscoveredNotCrawled is the number of distinct in-scope URLs that were discovered but
	// never fetched because a limit was reached.
	DiscoveredNotCrawled int `json:"discovered_not_crawled,omitempty"`
	// PageLimitReached / DepthLimitReached record which configured limit cut the crawl short.
	PageLimitReached  bool `json:"page_limit_reached,omitempty"`
	DepthLimitReached bool `json:"depth_limit_reached,omitempty"`
	// Interrupted is true when the crawl's context was canceled before it finished on its own
	// (e.g. an operator's Ctrl-C) rather than a configured limit being reached. The site may
	// be far less covered than DiscoveredNotCrawled reflects, since much of it may never have
	// been discovered at all.
	Interrupted bool `json:"interrupted,omitempty"`
	// DurationLimitReached is true when the crawl stopped because it used up its --max-duration
	// budget of active time (time spent paused doesn't count) rather than being interrupted
	// externally. Also implies Interrupted, since the same context-cancellation path stops the
	// crawl either way.
	DurationLimitReached bool `json:"duration_limit_reached,omitempty"`
	// MaxPages / MaxDepth echo the limits in effect (0 = unlimited), for the report message.
	MaxPages int `json:"max_pages,omitempty"`
	MaxDepth int `json:"max_depth,omitempty"`
	// SitemapTotal is the number of in-scope URLs the site's sitemap lists, found by
	// runner.Run's pre-pass; SitemapFetched is how many of them this crawl fetched. Both are 0,
	// and omitted, when no sitemap was found. Set by runner.Run, not by Engine.Crawl.
	SitemapTotal   int `json:"sitemap_total,omitempty"`
	SitemapFetched int `json:"sitemap_fetched,omitempty"`
	// Tape is the crawl tape: one character per recorded page in recording order, '2'..'5' for
	// the status class or 'x' for a failed fetch (see TapeChar; a redirected page reports its
	// first hop). TapeOff has the same length when a sitemap was found: '1' where the page is
	// not in its in-scope part, else '0'; without a sitemap it is empty. Set by runner.Run from
	// the same progress events the live web tape is built from. Omitted when empty.
	Tape    string `json:"tape,omitempty"`
	TapeOff string `json:"tape_off,omitempty"`
}

// Page looks up a crawled page by URL (matched against requested and final URLs after
// normalization). The second return value reports whether it was found.
func (r *Result) Page(rawURL string) (*Page, bool) {
	if r.index == nil {
		return nil, false
	}
	p, ok := r.index[normalizeURL(rawURL, r.Opts.StripQuery)]
	return p, ok
}

// ResolveHref resolves href relative to from's own URL (mirroring how the crawl engine
// resolves an <a href> against a page's base — including an in-document <base href>, if any —
// via extractLinks) and looks up the resulting page in the crawl result. It exists for
// analyzers that read a raw href straight from the DOM (e.g. <link rel="amphtml"|"next"|"prev">)
// rather than from the engine's own extracted Links, so a relative href is resolved the same
// way an anchor link would be instead of failing the lookup outright. resolved is the
// slash-preserving absolute form, suitable for LinkPointsToRedirect. ok is false for an
// unusable href (empty, fragment-only, non-http(s) after resolution) or one with no match in
// the crawl.
func (r *Result) ResolveHref(from *Page, href string) (target *Page, resolved string, ok bool) {
	if r.index == nil || from == nil {
		return nil, "", false
	}
	base, err := url.Parse(from.FinalURL)
	if err != nil {
		return nil, "", false
	}
	key, resolvedURL, ok := resolveURL(base, href, r.Opts.StripQuery)
	if !ok {
		return nil, "", false
	}
	p, found := r.index[key]
	return p, resolvedURL, found
}

// Reindex rebuilds the URL lookup index from r.Pages and sets each page's Seq to its position.
// The engine does both incrementally during a crawl, so production code never needs this; it
// lets callers that construct a Result by hand (notably tests) make Page lookups resolve.
func (r *Result) Reindex() {
	r.index = make(map[string]*Page, len(r.Pages)*2)
	for i, p := range r.Pages {
		if p == nil {
			continue
		}
		p.Seq = i
		r.index[normalizeURL(p.RequestedURL, r.Opts.StripQuery)] = p
		if p.FinalURL != "" {
			r.index[normalizeURL(p.FinalURL, r.Opts.StripQuery)] = p
		}
	}
}

// Options controls crawl scope and politeness.
type Options struct {
	MaxDepth      int
	MaxPages      int
	Concurrency   int
	RatePerSecond float64
	UserAgent     string
	// UserAgents is an optional pool of User-Agent strings to rotate across. When non-empty it
	// supersedes UserAgent; UserAgentRotation picks one per request.
	UserAgents        []string
	UserAgentRotation RotationStrategy
	// Proxies is an optional pool of proxy URLs (http, https, or socks5) to route requests
	// through. When non-empty, ProxyRotation picks one per request. Empty leaves Go's default
	// proxy behavior (honoring HTTP_PROXY/HTTPS_PROXY/NO_PROXY) in place.
	Proxies       []*url.URL
	ProxyRotation RotationStrategy
	// BasicAuthUser and BasicAuthPass, when BasicAuthUser is non-empty, are sent as an HTTP
	// Basic Authorization header on every request. This targets server-level Basic Auth (the
	// realm challenge common on staging/acceptance environments), sent preemptively rather
	// than in response to a 401 challenge.
	BasicAuthUser string
	BasicAuthPass string
	// Cookie, when non-empty, is sent verbatim as the Cookie header on every request to the
	// crawled host — for app-level session gates (e.g. a Shopify storefront password page,
	// or any site whose access check lives in a cookie rather than a Basic Auth realm) where
	// the operator already has a valid session and supplies its cookie by hand. Scoped and
	// leak-guarded identically to BasicAuthUser/Pass (see HTTPFetcher.authHostAllowed).
	Cookie string
	// Headers are extra request headers sent on every request to the crawled host — e.g. an
	// access token, or the Signature / Signature-Input / Signature-Agent triple of a Shopify
	// crawler access key. Treated as credentials: scoped and leak-guarded identically to
	// BasicAuthUser/Pass and Cookie. Build it with ParseHeaderLines, which refuses names the
	// HTTP client manages itself.
	Headers         http.Header
	Include         []*regexp.Regexp
	Exclude         []*regexp.Regexp
	RespectRobots   bool
	AllowSubdomains bool
	FollowExternal  bool
	FollowNofollow  bool
	// URLs, when non-empty, switches the crawl to list mode: it fetches exactly these URLs, all
	// at depth 0, and follows no links from them. The seed passed to Crawl still fixes the host
	// scope and the credential host, and every URL still passes the scope, robots.txt and
	// MaxPages checks a discovered link would. Links are still extracted from each page, so
	// link analyzers see them; they are just not queued.
	URLs []string
	// OnPage, when set, is called once for every recorded page, from the crawl worker that
	// fetched it, while its Body, RawBody and Doc are still in memory. Calls for different
	// pages run concurrently. runner.Run uses it to run per-page analysis during the crawl.
	OnPage func(ctx context.Context, p *Page)
	// DropBodies drops each page's Body, RawBody and Doc right after OnPage, so a crawl holds
	// only page metadata and links. Set it only when nothing reads bodies after the crawl.
	DropBodies bool
	// StripQuery drops the query string when normalizing URLs, so URLs that differ only by
	// their query collapse to one and are crawled once.
	StripQuery   bool
	Timeout      time.Duration
	MaxBodyBytes int64
	MaxRedirects int
	// Verbose logs each fetch and every rate-limit change to stderr while crawling.
	Verbose bool
	// AdaptiveDelay automatically slows the crawl (halving requests-per-second, honoring any
	// Retry-After header) when the server responds with HTTP 429 or 503.
	AdaptiveDelay bool
	// MaxDuration bounds the crawl's active time: wall-clock time minus time spent paused.
	// Zero means unlimited. When it elapses, the crawl stops early and still returns
	// everything fetched so far as a partial result (see Coverage.DurationLimitReached), the
	// same way a canceled context (e.g. an operator's Ctrl-C) does.
	MaxDuration time.Duration
	// PauseOnThrottle makes the engine pause itself when the server keeps rate limiting it:
	// ten or more 429/503 responses within a minute pause the crawl (Progress.PauseReason
	// "rate_limited", with the latest Retry-After). With adaptive delay on, adaptive delay must
	// also have lowered the rate at least twice; with it off there are no backoffs to wait for,
	// so the responses alone trigger the pause. Only useful when someone can call Resume: the
	// web UI turns it on, the CLI and MCP leave it off.
	PauseOnThrottle bool
	// OnProgress, when non-nil, is called with a snapshot of the crawl's progress after each
	// page is recorded and on every pause and resume (Engine.Pause, Engine.Resume). Calls are
	// serialized and arrive in recording order: Fetched rises by exactly one per page event,
	// and a pause or resume event repeats the last page's Fetched with fresh Paused, Rate and
	// Throttled fields. Page events run on a worker goroutine, pause and resume events on the
	// goroutine that called Pause or Resume (or the crawl's own, when it ends while paused),
	// in both cases while the engine holds internal locks: it must return quickly and must
	// never call back into the Engine, Pause and Resume included.
	OnProgress func(Progress)
}

// DefaultOptions returns conservative, polite defaults. By default the crawl is bounded by
// the total page budget (MaxPages), not by link depth (MaxDepth = 0 = unlimited): a shallow
// depth cap silently hides whole sections of a site — and the broken links in them — whereas
// a page budget walks the site breadth-first and stops at a predictable, reported size.
func DefaultOptions() Options {
	return Options{
		MaxDepth:      0,
		MaxPages:      500,
		Concurrency:   4,
		RatePerSecond: 0,
		UserAgent:     "gocrawl/0.1 (+https://github.com/Patience-dot-devl/gocrawl)",
		RespectRobots: true,
		Timeout:       15 * time.Second,
		MaxBodyBytes:  5 << 20,
		MaxRedirects:  10,
		AdaptiveDelay: true,
	}
}
