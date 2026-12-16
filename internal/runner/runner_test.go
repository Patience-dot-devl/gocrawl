package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/Patience-dot-devl/gocrawl/internal/analyze"
	"github.com/Patience-dot-devl/gocrawl/internal/analyze/extract"
	"github.com/Patience-dot-devl/gocrawl/internal/config"
	"github.com/Patience-dot-devl/gocrawl/internal/crawler"
	"github.com/Patience-dot-devl/gocrawl/internal/htmlarchive"
)

// reg builds the default registry. The fetcher is only used by analyzers at run time, not
// during selection, so a plain HTTP fetcher is fine here.
func reg() *analyze.Registry {
	return BuildRegistry(crawler.NewHTTPFetcher(crawler.DefaultOptions()), RegistryOptions{})
}

func nameSet(as []analyze.Analyzer) map[string]bool { return names(as) }

func TestPlanAnalyzersStripQueryOff(t *testing.T) {
	got, skipped := planAnalyzers(reg(), config.AnalyzersConfig{}, false)
	if skipped != nil {
		t.Errorf("expected no skips with strip_query off, got %v", skipped)
	}
	for _, n := range queryDependentAnalyzers {
		if !nameSet(got)[n] {
			t.Errorf("query-dependent analyzer %q should run when strip_query is off", n)
		}
	}
}

func TestPlanAnalyzersStripQuerySkipsQueryAnalyzers(t *testing.T) {
	got, skipped := planAnalyzers(reg(), config.AnalyzersConfig{}, true)

	active := nameSet(got)
	for _, n := range queryDependentAnalyzers {
		if active[n] {
			t.Errorf("analyzer %q should be skipped when strip_query is on", n)
		}
	}
	// Unrelated analyzers still run.
	if !active["seo"] {
		t.Error("seo should still run when strip_query is on")
	}

	sort.Strings(skipped)
	want := append([]string{}, queryDependentAnalyzers...)
	sort.Strings(want)
	if len(skipped) != len(want) {
		t.Fatalf("skipped = %v, want %v", skipped, want)
	}
	for i := range want {
		if skipped[i] != want[i] {
			t.Fatalf("skipped = %v, want %v", skipped, want)
		}
	}
}

func TestPlanAnalyzersStripQueryOnlyReportsActiveSkips(t *testing.T) {
	// Allow-list excludes the query-dependent analyzers, so strip_query skips nothing.
	cfg := config.AnalyzersConfig{Enabled: []string{"seo", "links"}}
	got, skipped := planAnalyzers(reg(), cfg, true)
	if skipped != nil {
		t.Errorf("expected no skips when query-dependent analyzers are not selected, got %v", skipped)
	}
	if active := nameSet(got); !active["seo"] || !active["links"] {
		t.Errorf("expected seo and links to run, got %v", active)
	}
}

func TestPlanAnalyzersStripQuerySkipsExplicitlyEnabled(t *testing.T) {
	// A query-dependent analyzer explicitly enabled is still skipped under strip_query.
	cfg := config.AnalyzersConfig{Enabled: []string{"seo", "utm"}}
	got, skipped := planAnalyzers(reg(), cfg, true)
	if nameSet(got)["utm"] {
		t.Error("utm should be skipped under strip_query even when explicitly enabled")
	}
	if len(skipped) != 1 || skipped[0] != "utm" {
		t.Errorf("expected skipped=[utm], got %v", skipped)
	}
}

func TestCoverageNote(t *testing.T) {
	// Page limit → message names --max-pages and warns about incomplete findings.
	n := coverageNote(crawler.Coverage{DiscoveredNotCrawled: 12, PageLimitReached: true, MaxPages: 100})
	for _, want := range []string{"partial coverage", "12 in-scope", "--max-pages 100", "broken links"} {
		if !strings.Contains(n, want) {
			t.Errorf("page-limit note missing %q: %s", want, n)
		}
	}
	// Depth limit → message names --depth.
	if d := coverageNote(crawler.Coverage{DiscoveredNotCrawled: 3, DepthLimitReached: true, MaxDepth: 2}); !strings.Contains(d, "--depth 2") {
		t.Errorf("depth-limit note missing --depth: %s", d)
	}
	// Interrupted (e.g. Ctrl-C) → distinct message, not the limit-reached wording.
	i := coverageNote(crawler.Coverage{Interrupted: true})
	if !strings.Contains(i, "interrupted") {
		t.Errorf("interrupted note missing \"interrupted\": %s", i)
	}
	if strings.Contains(i, "--max-pages") || strings.Contains(i, "--depth") {
		t.Errorf("interrupted note shouldn't mention a limit flag: %s", i)
	}
	// Duration limit (--max-duration) → distinct message, takes priority over the generic
	// Interrupted wording even though DurationLimitReached implies Interrupted.
	d := coverageNote(crawler.Coverage{Interrupted: true, DurationLimitReached: true})
	if !strings.Contains(d, "--max-duration") {
		t.Errorf("duration-limit note missing --max-duration: %s", d)
	}
	if strings.Contains(d, "Ctrl-C") {
		t.Errorf("duration-limit note shouldn't use the generic Ctrl-C wording: %s", d)
	}
}

// TestRunDoesNotLeakBasicAuthToSitemapHost is an end-to-end guard for a real credential leak:
// the sitemap analyzer fetches whatever URL robots.txt's Sitemap: directive names — routinely
// a different host (a CDN, a separate subdomain) — via a fetcher Run builds fresh for the
// analyzer registry (runner.go, "Sitemap analyzer fetches with a raw fetcher"). That fetcher
// must not carry the seed's Basic Auth to that host. Unlike the FollowExternal leak this
// guards against no config flag beyond basic_auth; a sitemap hosted off the seed's own host is
// an entirely ordinary site, not an edge case.
func TestRunDoesNotLeakBasicAuthToSitemapHost(t *testing.T) {
	var sitemapAuth, seedAuth string

	sitemapHost := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sitemapAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/xml")
		fmt.Fprint(w, `<?xml version="1.0" encoding="UTF-8"?><urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9"></urlset>`)
	}))
	defer sitemapHost.Close()

	// "localhost" rather than "127.0.0.1" so it's a genuinely different host string from the
	// seed's (sameSite strips ports before comparing, so two httptest servers on 127.0.0.1 at
	// different ports would otherwise be treated as the same site).
	sitemapURL := strings.Replace(sitemapHost.URL, "127.0.0.1", "localhost", 1) + "/sitemap.xml"

	seed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/robots.txt":
			seedAuth = r.Header.Get("Authorization")
			fmt.Fprintf(w, "User-agent: *\nAllow: /\nSitemap: %s\n", sitemapURL)
		default:
			fmt.Fprint(w, "<html><head><title>Home</title></head><body>hello</body></html>")
		}
	}))
	defer seed.Close()

	cfg := config.Default()
	cfg.Crawl.BasicAuth = "alice:s3cret"
	cfg.Crawl.MaxDepth = 0
	cfg.Crawl.MaxPages = 5

	if _, err := Run(context.Background(), cfg, seed.URL); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if seedAuth == "" {
		t.Error("expected the seed host's robots.txt fetch to carry Basic Auth")
	}
	if sitemapAuth != "" {
		t.Errorf("Authorization = %q, want empty (credentials leaked to the sitemap's host)", sitemapAuth)
	}
}

// TestRunScopesCustomHeadersForAnalyzerFetches: the analyzer registry's fetcher must send the
// custom headers to the seed host (a Shopify store's sitemap sits behind the same bot
// protection as its pages) but not to a sitemap hosted elsewhere.
func TestRunScopesCustomHeadersForAnalyzerFetches(t *testing.T) {
	var mu sync.Mutex
	var offHostSig string
	seedSigs := map[string]string{}

	sitemapHost := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		offHostSig = r.Header.Get("Signature")
		mu.Unlock()
		w.Header().Set("Content-Type", "application/xml")
		fmt.Fprint(w, `<?xml version="1.0" encoding="UTF-8"?><urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9"></urlset>`)
	}))
	defer sitemapHost.Close()
	offHostSitemap := strings.Replace(sitemapHost.URL, "127.0.0.1", "localhost", 1) + "/sitemap.xml"

	var seedURL string
	seed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seedSigs[r.URL.Path] = r.Header.Get("Signature")
		mu.Unlock()
		switch r.URL.Path {
		case "/robots.txt":
			fmt.Fprintf(w, "User-agent: *\nAllow: /\nSitemap: %s/sitemap.xml\nSitemap: %s\n", seedURL, offHostSitemap)
		case "/sitemap.xml":
			w.Header().Set("Content-Type", "application/xml")
			fmt.Fprint(w, `<?xml version="1.0" encoding="UTF-8"?><urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9"></urlset>`)
		default:
			fmt.Fprint(w, "<html><head><title>Home</title></head><body>hello</body></html>")
		}
	}))
	defer seed.Close()
	seedURL = seed.URL

	cfg := config.Default()
	cfg.Crawl.Headers = []string{"Signature: sig1=:abc:"}
	cfg.Crawl.MaxPages = 5

	if _, err := Run(context.Background(), cfg, seed.URL); err != nil {
		t.Fatalf("Run: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	for _, path := range []string{"/", "/robots.txt", "/sitemap.xml"} {
		if got := seedSigs[path]; got != "sig1=:abc:" {
			t.Errorf("seed %s Signature = %q, want sig1=:abc:", path, got)
		}
	}
	if offHostSig != "" {
		t.Errorf("off-host sitemap Signature = %q, want empty (header leaked to another host)", offHostSig)
	}
}

// TestRunAnalyzerProbesRespectRobots: the fetcher Run hands to the analyzer registry drives
// every extra request an analyzer makes (sitemap.xml, llms.txt, the --specialized WordPress
// and Shopify probes). Those must obey the same robots.txt policy as the crawl, or a site
// that disallows /wp-json/ still gets probed there.
func TestRunAnalyzerProbesRespectRobots(t *testing.T) {
	var probed []string
	var mu sync.Mutex
	seed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/robots.txt":
			fmt.Fprint(w, "User-agent: *\nDisallow: /sitemap.xml\nDisallow: /llms.txt\n")
		case "/sitemap.xml", "/llms.txt":
			mu.Lock()
			probed = append(probed, r.URL.Path)
			mu.Unlock()
			http.NotFound(w, r)
		default:
			fmt.Fprint(w, "<html><head><title>Home</title></head><body>hello</body></html>")
		}
	}))
	defer seed.Close()

	cfg := config.Default()
	cfg.Crawl.MaxDepth = 0
	cfg.Crawl.MaxPages = 5
	cfg.Crawl.RespectRobots = true

	if _, err := Run(context.Background(), cfg, seed.URL); err != nil {
		t.Fatalf("Run: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(probed) != 0 {
		t.Fatalf("analyzers fetched robots-disallowed paths %v", probed)
	}
}

// TestRunRollsUpSiteWideInfo crawls a 12-page site whose template lacks a viewport meta tag.
// By default the finding is reported once for the host; with output.per_page_info it is
// listed on every page.
func TestRunRollsUpSiteWideInfo(t *testing.T) {
	const pages = 12
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<html><head><title>Page %s of the test site</title></head><body><h1>Hi</h1>`, r.URL.Path)
		for i := range pages - 1 {
			fmt.Fprintf(w, `<a href="/p%d">p</a>`, i)
		}
		fmt.Fprint(w, `</body></html>`)
	}))
	defer site.Close()

	count := func(perPage bool) (viewport int, rolled bool) {
		t.Helper()
		cfg := config.Default()
		cfg.Crawl.MaxDepth = 0
		cfg.Crawl.MaxPages = pages
		cfg.Analyzers.Enabled = []string{"seo"}
		cfg.Output.PerPageInfo = perPage
		rep, err := Run(context.Background(), cfg, site.URL)
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		for _, is := range rep.Issues {
			if is.Code == "seo-missing-viewport" {
				viewport++
				rolled = rolled || analyze.IsSiteWide(is)
			}
		}
		return viewport, rolled
	}

	if n, rolled := count(false); n != 1 || !rolled {
		t.Errorf("default: %d seo-missing-viewport issues (rolled up: %v), want 1 rolled-up issue", n, rolled)
	}
	if n, rolled := count(true); n != pages || rolled {
		t.Errorf("per_page_info: %d seo-missing-viewport issues (rolled up: %v), want %d per-page issues", n, rolled, pages)
	}
}

// listSite serves /a and /b (both in its sitemap) linking to /c and /d (not in it), and
// records every page path fetched.
func listSite(t *testing.T, withSitemap bool) (*httptest.Server, func() []string) {
	t.Helper()
	var (
		mu    sync.Mutex
		paths []string
		base  string
	)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/robots.txt":
			http.NotFound(w, r)
		case "/sitemap.xml":
			if !withSitemap {
				http.NotFound(w, r)
				return
			}
			fmt.Fprintf(w, `<?xml version="1.0"?><urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9"><url><loc>%s/a</loc></url><url><loc>%s/b</loc></url></urlset>`, base, base)
		default:
			if strings.HasSuffix(r.URL.Path, ".xml") { // sitemap discovery probes other paths
				http.NotFound(w, r)
				return
			}
			mu.Lock()
			paths = append(paths, r.URL.Path)
			mu.Unlock()
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, `<html><head><title>List mode test page</title></head><body><a href="/c">c</a><a href="/d">d</a></body></html>`)
		}
	}))
	base = site.URL
	t.Cleanup(site.Close)
	return site, func() []string {
		mu.Lock()
		defer mu.Unlock()
		out := append([]string(nil), paths...)
		sort.Strings(out)
		return out
	}
}

func TestRunListModeCrawlsOnlyListedURLs(t *testing.T) {
	site, fetched := listSite(t, false)
	cfg := config.Default()
	cfg.Analyzers.Enabled = []string{"seo"}
	cfg.Crawl.URLs = []string{site.URL + "/a", "https://other.example/x"}

	rep, err := Run(context.Background(), cfg, site.URL+"/a")
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := fetched(); len(got) != 1 || got[0] != "/a" {
		t.Errorf("fetched %v, want only /a (its links not followed, the other host skipped)", got)
	}
	if !strings.Contains(strings.Join(rep.Notes, "\n"), "1 of 2 listed URLs were not crawled") {
		t.Errorf("notes %q do not report the skipped URL", rep.Notes)
	}
}

func TestRunFromSitemapCrawlsSitemapURLs(t *testing.T) {
	site, fetched := listSite(t, true)
	cfg := config.Default()
	cfg.Analyzers.Enabled = []string{"seo"}
	cfg.Crawl.FromSitemap = true

	rep, err := Run(context.Background(), cfg, site.URL)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := fetched(); strings.Join(got, ",") != "/a,/b" {
		t.Errorf("fetched %v, want /a and /b from the sitemap, and not the seed or /c and /d", got)
	}
	if !strings.Contains(strings.Join(rep.Notes, "\n"), "crawled the 2 listed URLs") {
		t.Errorf("notes = %q", rep.Notes)
	}

	nositemap, _ := listSite(t, false)
	if _, err := Run(context.Background(), cfg, nositemap.URL); err == nil || !strings.Contains(err.Error(), "from_sitemap") {
		t.Errorf("from_sitemap without a sitemap: err = %v, want a from_sitemap error", err)
	}
}

// TestRunFetchesSeedAsGiven: on a slash-canonical site (/x redirects to /x/), a seed given with
// its trailing slash is fetched with it, so the crawl's first page does not redirect.
func TestRunFetchesSeedAsGiven(t *testing.T) {
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" || strings.HasSuffix(r.URL.Path, ".xml") {
			http.NotFound(w, r)
			return
		}
		if !strings.HasSuffix(r.URL.Path, "/") {
			http.Redirect(w, r, r.URL.Path+"/", http.StatusMovedPermanently)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<html><head><title>Slash-canonical test page</title></head><body>hi</body></html>`)
	}))
	defer site.Close()

	cfg := config.Default()
	cfg.Analyzers.Enabled = []string{"redirects"}
	rep, err := Run(context.Background(), cfg, site.URL+"/blog/")
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	for _, is := range rep.Issues {
		if strings.HasPrefix(is.Code, "http-redirect") {
			t.Errorf("seed given with its trailing slash redirected: %s %s %v", is.Code, is.URL, is.Data)
		}
	}
}

// TestRunCheckExternal crawls a one-page site that links to, and loads resources from, a
// second ("external") server, with the external check on. Broken outbound links and resources
// are reported once per URL; bot refusals, HEAD-unfriendly servers and robots.txt are handled.
func TestRunCheckExternal(t *testing.T) {
	var (
		mu      sync.Mutex
		methods = map[string][]string{}
	)
	ext := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		methods[r.URL.Path] = append(methods[r.URL.Path], r.Method)
		mu.Unlock()
		switch r.URL.Path {
		case "/robots.txt":
			fmt.Fprint(w, "User-agent: *\nDisallow: /private\n")
		case "/ok", "/style.css":
			w.WriteHeader(http.StatusOK)
		case "/blocked":
			w.WriteHeader(http.StatusForbidden)
		case "/nohead":
			if r.Method == http.MethodHead {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ext.Close()
	extURL := otherHost(ext.URL)

	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/robots.txt", "/sitemap.xml", "/sitemap_index.xml", "/missing.png":
			http.NotFound(w, r)
		case "/", "/about":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprintf(w, `<html><head><title>External check test page</title>
<link rel="stylesheet" href="%[1]s/style.css"><script src="/app.js"></script></head><body>
<a href="%[1]s/ok">ok</a> <a href="%[1]s/gone">gone</a> <a href="%[1]s/blocked">blocked</a>
<a href="%[1]s/nohead">nohead</a> <a href="%[1]s/private/x">private</a> <a href="/about">about</a>
<img src="%[1]s/missing.png" alt="x"></body></html>`, extURL)
		default:
			http.NotFound(w, r)
		}
	}))
	defer site.Close()

	cfg := config.Default()
	cfg.Analyzers.Enabled = []string{"links"}
	cfg.Analyzers.CheckExternal = true
	rep, err := Run(context.Background(), cfg, site.URL)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	got := map[string]map[string]any{}
	var summary map[string]any
	for _, is := range rep.Issues {
		switch is.Code {
		case "link-external-broken", "resource-broken":
			got[is.Code+" "+fmt.Sprint(is.Data["target"])] = is.Data
		case "link-external-summary":
			summary = is.Data
		}
	}
	want := []string{
		"link-external-broken " + extURL + "/gone",
		"resource-broken " + extURL + "/missing.png",
		"resource-broken " + site.URL + "/app.js",
	}
	if len(got) != len(want) {
		t.Fatalf("broken findings = %v, want %v", got, want)
	}
	for _, k := range want {
		d, ok := got[k]
		if !ok {
			t.Errorf("missing %s; got %v", k, got)
			continue
		}
		if d["pages"] != 2 {
			t.Errorf("%s: pages = %v, want 2 (both pages use it, reported once)", k, d["pages"])
		}
	}
	if summary == nil {
		t.Fatal("no link-external-summary")
	}
	// checked: ok, gone, blocked, nohead, style.css, missing.png, app.js; private is robots-skipped.
	for k, v := range map[string]int{"checked": 7, "broken": 3, "blocked": 1, "robots_skipped": 1, "over_limit": 0} {
		if summary[k] != v {
			t.Errorf("summary %s = %v, want %d (summary %v)", k, summary[k], v, summary)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if m := methods["/ok"]; len(m) != 1 || m[0] != http.MethodHead {
		t.Errorf("/ok was requested with %v, want one HEAD", m)
	}
	if m := methods["/nohead"]; len(m) != 2 || m[1] != http.MethodGet {
		t.Errorf("/nohead was requested with %v, want HEAD then GET", m)
	}
	if len(methods["/private/x"]) != 0 {
		t.Error("/private/x was requested despite the external host's robots.txt")
	}
}

// TestRunCheckExternalOffByDefault: without the option no outbound request is made.
func TestRunCheckExternalOffByDefault(t *testing.T) {
	var hits atomic.Int32
	ext := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer ext.Close()
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprintf(w, `<html><body><a href="%s/x">x</a></body></html>`, otherHost(ext.URL))
	}))
	defer site.Close()
	cfg := config.Default()
	cfg.Analyzers.Enabled = []string{"links"}
	if _, err := Run(context.Background(), cfg, site.URL); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 0 {
		t.Errorf("the external server got %d requests with check_external off", hits.Load())
	}
}

// otherHost rewrites an httptest URL (http://127.0.0.1:port) to reach the same server as
// http://localhost:port. The crawl's same-site rule ignores the port, so two test servers on
// 127.0.0.1 would count as one site; under another host name one becomes external.
func otherHost(u string) string {
	return strings.Replace(u, "127.0.0.1", "localhost", 1)
}

// streamingAnalyzers are the analyzers that implement analyze.PageAnalyzer.
var streamingAnalyzers = []string{"seo", "redirects", "images", "urls", "tracking", "utm", "aeo", "botwall",
	"robots", "perf", "content", "duplicates", "amp", "pagination", "hreflang",
	"links", "security", "landing", "datalayer", "consent", "sitemap", "geo",
	"structured", "shopify", "wordpress", "extract"}

// equivalenceRegistry turns on the opt-in passes whose findings come from facts recorded
// during the crawl: the security audit (a meta referrer policy) and the external check (the
// resources a page loads).
func equivalenceRegistry(t *testing.T, cfg config.Config) RegistryOptions {
	t.Helper()
	rules, err := extract.Compile(cfg.Extract.Rules)
	if err != nil {
		t.Fatal(err)
	}
	return RegistryOptions{SecurityAudit: true, CheckExternal: true, IgnoreExternalTagging: cfg.Analyzers.IgnoreExternalTagging, ExtractRules: rules}
}

// equivalenceExtractRules trip both extract findings on equivalenceSite: /a has no h1, and
// /products/tee-red carries a canonical link.
var equivalenceExtractRules = []config.ExtractRule{
	{Name: "h1", Type: "css", Expr: "h1", Required: true},
	{Name: "price", Type: "regex", Expr: `\$(\d+\.\d+)`},
	{Name: "canonical", Type: "css", Expr: "link[rel=canonical]", Value: "attr", Attribute: "href", Forbidden: true},
}

// equivalenceSite serves pages that trip each streaming analyzer: missing titles, images
// without alt text, a broken image, a redirect, UTM-tagged links to a landing page, a GTM
// snippet with a late consent default, a long URL, an article without an author, and a bot
// challenge page.
func equivalenceSite(t *testing.T) *httptest.Server {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Strict-Transport-Security", "max-age=60")
		switch r.URL.Path {
		case "/robots.txt", "/sitemap.xml", "/sitemap_index.xml", "/missing.png":
			http.NotFound(w, r)
		case "/":
			fmt.Fprint(w, `<html><head><title>Home of the equivalence test site</title>
<link rel="amphtml" href="/amp"><link rel="next" href="/page2">
<link rel="alternate" hreflang="en" href="/"><link rel="alternate" hreflang="de" href="/de">
<meta name="referrer" content="strict-origin"><meta name="generator" content="WordPress 6.4.2">
<script>Shopify.theme = {"name":"Dawn","id":123};</script>
<script>(function(w,d,s,l,i){var u='https://www.googletagmanager.com/gtm.js?id='+i})(window,document,'script','dataLayer','GTM-ABC123');</script>
<script>gtag('consent', 'default', {'ad_storage': 'granted'});</script></head>
<body><h1>Home</h1><img src="/logo.png"><img src="/missing.png" alt="gone">
<a href="/a">a</a> <a href="/old">old</a> <a href="/challenge">c</a>
<a href="/amp">amp</a> <a href="/page2">2</a> <a href="/de">de</a> <a href="/d1">d1</a> <a href="/d2">d2</a>
<a href="/products/tee">tee</a> <a href="/products/tee-red">red</a> <a href="/blog?p=12">post</a>
<a href="/a?utm_source=news&utm_medium=email&utm_campaign=crawler+audit">tagged</a>
<a href="/a-very-long-url-path-segment-that-goes-on/and-on/and_has_Underscores_And_CAPS?x=1&y=2&z=3">long</a>
</body></html>`)
		case "/a":
			fmt.Fprint(w, `<html><head></head><body><p>No title here.</p><img src="/x.jpg" alt=""></body></html>`)
		case "/old":
			http.Redirect(w, r, "/b", http.StatusMovedPermanently)
		case "/b":
			fmt.Fprint(w, `<html><head><title>`+strings.Repeat("A very long page title ", 6)+`</title></head><body><h1>B</h1><h1>Second H1</h1>
<article><h2>How does the crawler work?</h2><p>It fetches pages.</p><h2>What does it check?</h2><p>SEO.</p><h2>Why use it?</h2><p>Audits.</p></article></body></html>`)
		case "/amp":
			fmt.Fprint(w, `<html amp><head><title>AMP version of home</title></head><body>amp</body></html>`)
		case "/products/tee":
			fmt.Fprint(w, `<html><head><title>Tee in the equivalence test shop</title>
<script type="application/ld+json">{"@context":"https://schema.org","@type":"Product","name":"Tee"}</script></head>
<body><h1>Tee</h1><form><span>$10.00</span><button>Add to cart</button></form></body></html>`)
		case "/products/tee-red":
			fmt.Fprint(w, `<html><head><title>Red tee in the equivalence test shop</title><link rel="canonical" href="/products/tee"></head>
<body><h1>Red tee</h1><form><span>$10.00</span><button>Add to cart</button></form></body></html>`)
		case "/de":
			fmt.Fprint(w, `<html><head><title>Deutsche Startseite der Testseite</title><link rel="alternate" hreflang="de" href="/de"></head><body><h1>De</h1></body></html>`)
		case "/d1", "/d2":
			fmt.Fprint(w, `<html><head><title>Duplicate page of the test site</title></head><body><h1>Same</h1><p>Identical body text on two pages.</p></body></html>`)
		case "/challenge":
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprint(w, `<html><head><title>Just a moment...</title></head><body>Checking your browser before accessing. cf-chl-bypass</body></html>`)
		default:
			fmt.Fprint(w, `<html><head><title>Leaf page of the test site</title></head><body><h1>Leaf</h1></body></html>`)
		}
	}))
	t.Cleanup(ts.Close)
	return ts
}

// TestRunStreamingMatchesBatchAnalysis crawls the same site twice with the streaming analyzers
// selected: once through Run, which analyzes each page during the crawl and drops its body and
// DOM, and once as a plain crawl analyzed afterwards with analyze.Run over pages that still
// have them. The issues must be identical, so no streaming analyzer depends on a DOM after its
// per-page pass.
func TestRunStreamingMatchesBatchAnalysis(t *testing.T) {
	site := equivalenceSite(t)
	cfg := config.Default()
	cfg.Crawl.Concurrency = 1 // a fixed crawl order, so both runs list pages identically
	cfg.Analyzers.Enabled = streamingAnalyzers
	cfg.Analyzers.SecurityAudit = true
	cfg.Analyzers.CheckExternal = true
	cfg.Output.PerPageInfo = true
	cfg.Extract.Rules = equivalenceExtractRules

	rep, err := Run(context.Background(), cfg, site.URL)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	opts, err := cfg.ToOptions()
	if err != nil {
		t.Fatal(err)
	}
	result, err := crawler.New(opts, crawler.NewHTTPFetcher(opts)).Crawl(context.Background(), site.URL)
	if err != nil {
		t.Fatal(err)
	}
	reg := BuildRegistry(crawler.NewHTTPFetcher(opts), equivalenceRegistry(t, cfg))
	analyzers, _ := planAnalyzers(reg, cfg.Analyzers, cfg.Crawl.StripQuery)
	if !analyze.NewPipeline(analyzers).Streams() {
		t.Fatalf("not every analyzer in %v streams", streamingAnalyzers)
	}
	batch := analyze.Run(context.Background(), analyzers, result)
	// Run moves the extract analyzer's values out of the issues into rep.Extractions.
	batchIssues, batchValues := extract.Split(batch)
	if rep.Extractions == nil || !reflect.DeepEqual(rep.Extractions.Pages, batchValues) {
		t.Errorf("streamed extraction values differ from batch analysis\n got  %+v\n want %+v", rep.Extractions, batchValues)
	}

	// The two crawls measure response times separately, so perf's response-time findings can
	// differ between them; TestStreamingMatchesBatchOnOneCrawl compares those exactly.
	got, _ := json.Marshal(withoutTimings(rep.Issues))
	want, _ := json.Marshal(withoutTimings(batchIssues))
	if string(got) != string(want) {
		t.Errorf("streaming issues differ from batch analysis\n got  %s\n want %s", got, want)
	}
	reported := map[string]bool{}
	for _, is := range batch {
		reported[is.Analyzer] = true
	}
	for _, name := range streamingAnalyzers {
		if !reported[name] {
			t.Errorf("the fixture trips no %s finding, so this test proves nothing for it", name)
		}
	}
	// Findings that exist only if facts recorded during the crawl reached Finish.
	codes := map[string]bool{}
	for _, is := range batch {
		codes[is.Code] = true
	}
	for _, code := range []string{"extract-missing", "extract-forbidden", "resource-broken", "landing-missing-title", "consent-mode-after-tags", "geo-missing-author", "security-hsts-no-subdomains",
		"structured-opportunity", "structured-missing-recommended", "shopify-detected", "shopify-template-schema-gap", "wp-detected", "wp-ugly-permalink"} {
		if !codes[code] {
			t.Errorf("the fixture trips no %s finding", code)
		}
	}
	if codes["security-missing-referrer-policy"] {
		t.Error("security-missing-referrer-policy reported, but the home page sets a meta referrer policy")
	}
}

// withoutTimings drops the findings that depend on measured response times, which differ
// between two crawls of the same site: perf-response-time carries the time, and is only
// emitted when it is above zero, which a coarse clock (Windows) often does not measure for a
// local test server.
func withoutTimings(issues []analyze.Issue) []analyze.Issue {
	out := make([]analyze.Issue, 0, len(issues))
	for _, is := range issues {
		if is.Code == "perf-response-time" {
			continue
		}
		out = append(out, is)
	}
	return out
}

// TestStreamingMatchesBatchOnOneCrawl analyzes one crawl result both ways: batch, with bodies,
// and streamed, page by page through the pipeline with every body and DOM dropped before
// Finish, as runner.Run does. Without a second crawl, even measured timings must match.
func TestStreamingMatchesBatchOnOneCrawl(t *testing.T) {
	site := equivalenceSite(t)
	cfg := config.Default()
	cfg.Crawl.Concurrency = 1
	cfg.Analyzers.Enabled = streamingAnalyzers
	cfg.Extract.Rules = equivalenceExtractRules
	opts, err := cfg.ToOptions()
	if err != nil {
		t.Fatal(err)
	}
	result, err := crawler.New(opts, crawler.NewHTTPFetcher(opts)).Crawl(context.Background(), site.URL)
	if err != nil {
		t.Fatal(err)
	}
	reg := BuildRegistry(crawler.NewHTTPFetcher(opts), equivalenceRegistry(t, cfg))
	analyzers, _ := planAnalyzers(reg, cfg.Analyzers, cfg.Crawl.StripQuery)

	batch := analyze.Run(context.Background(), analyzers, result)
	pipeline := analyze.NewPipeline(analyzers)
	for _, p := range result.Pages {
		pipeline.OnPage(context.Background(), p)
	}
	result.ReleaseBodies()
	streamed := pipeline.Finish(context.Background(), result)

	got, _ := json.Marshal(streamed)
	want, _ := json.Marshal(batch)
	if string(got) != string(want) {
		t.Errorf("streamed issues differ from batch analysis of the same crawl\n got  %s\n want %s", got, want)
	}
}

// TestRunSavesHTML crawls a small site with --save-html, running every analyzer, so the crawl
// drops each page's body right after the per-page hook. The archive must still hold every HTML
// page in full, and a second crawl into the same directory must be refused.
func TestRunSavesHTML(t *testing.T) {
	pages := map[string]string{
		"/":  `<html><head><title>Home</title></head><body><a href="/a">a</a> <a href="/b">b</a></body></html>`,
		"/a": `<html><head><title>Page A</title></head><body><a href="/">home</a></body></html>`,
		"/b": `<html><head><title>Page B</title></head><body><a href="/">home</a></body></html>`,
	}
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := pages[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, body)
	}))
	defer site.Close()

	dir := filepath.Join(t.TempDir(), "html")
	cfg := config.Default()
	cfg.Output.SaveHTML = dir
	rep, err := Run(context.Background(), cfg, site.URL+"/")
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !slices.Contains(rep.Notes, fmt.Sprintf("HTML of 3 pages saved to %s", dir)) {
		t.Errorf("notes = %q, want the archive note", rep.Notes)
	}
	entries, err := htmlarchive.ReadEntries(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != len(pages) {
		t.Fatalf("archive holds %d pages, want %d: %+v", len(entries), len(pages), entries)
	}
	for _, e := range entries {
		body, err := htmlarchive.ReadHTML(dir, e.File)
		if err != nil {
			t.Fatal(err)
		}
		path := strings.TrimPrefix(e.FinalURL, site.URL)
		if want := pages[path]; string(body) != want {
			t.Errorf("%s: archived %q, want %q", path, body, want)
		}
	}

	if _, err := Run(context.Background(), cfg, site.URL+"/"); err == nil || !strings.Contains(err.Error(), "already holds") {
		t.Errorf("second crawl into the same directory: err = %v, want a refusal", err)
	}
}
