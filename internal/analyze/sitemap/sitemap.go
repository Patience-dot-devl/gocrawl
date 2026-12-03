// Package sitemap discovers and parses sitemap.xml (including sitemap indexes) and
// cross-checks declared URLs against what was actually crawled.
package sitemap

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/xml"
	"io"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/Patience-dot-devl/gocrawl/internal/analyze"
	"github.com/Patience-dot-devl/gocrawl/internal/crawler"
)

// Analyzer fetches and validates sitemaps. It uses a Fetcher to retrieve sitemap files,
// unless it was handed a pre-fetched set through WithURLs.
type Analyzer struct {
	fetcher crawler.Fetcher
	pre     *prefetched
	// preUnreachable belongs to pre (WithUnreachable); it is ignored without WithURLs.
	preUnreachable []FetchFailure
}

// prefetched is a sitemap set discovered before the crawl (runner.Run's pre-pass).
type prefetched struct {
	urls                               map[string]bool
	parsed                             int
	invalidDeclared, truncatedDeclared []string
}

// FetchFailure is a sitemap candidate the fetcher could not retrieve: a transport error, a
// fetch the crawl's own rules refused (robots.txt), or a 5xx answer. Unlike a 404 it says
// nothing about whether a sitemap exists at that URL.
type FetchFailure struct {
	URL    string
	Reason string
}

// Option configures an Analyzer.
type Option func(*Analyzer)

// WithURLs hands the analyzer a sitemap set someone already discovered (the values Discover
// returns), so it cross-checks coverage without fetching the sitemap a second time.
func WithURLs(urls map[string]bool, parsed int, invalidDeclared, truncatedDeclared []string) Option {
	return func(a *Analyzer) {
		a.pre = &prefetched{urls: urls, parsed: parsed, invalidDeclared: invalidDeclared, truncatedDeclared: truncatedDeclared}
	}
}

// WithUnreachable hands the analyzer the candidates a pre-fetch could not retrieve
// (Discovery.Unreachable). It only takes effect together with WithURLs.
func WithUnreachable(failures []FetchFailure) Option {
	return func(a *Analyzer) { a.preUnreachable = failures }
}

// New returns a sitemap analyzer that fetches sitemaps with the given fetcher.
func New(fetcher crawler.Fetcher, opts ...Option) *Analyzer {
	a := &Analyzer{fetcher: fetcher}
	for _, o := range opts {
		o(a)
	}
	return a
}

func (Analyzer) Name() string { return "sitemap" }
func (Analyzer) Description() string {
	return "sitemap.xml discovery/parsing (incl. index) and crawl-coverage cross-check"
}

type urlset struct {
	XMLName xml.Name `xml:"urlset"`
	URLs    []struct {
		Loc string `xml:"loc"`
	} `xml:"url"`
}

type sitemapindex struct {
	XMLName  xml.Name `xml:"sitemapindex"`
	Sitemaps []struct {
		Loc string `xml:"loc"`
	} `xml:"sitemap"`
}

// Fetch retrieves and parses the sitemap(s) reachable from candidates (URL -> declared, where
// declared is true for sitemaps named in robots.txt or a parent index, false for a
// conventional path merely guessed at). It follows sitemap indexes up to two levels deep.
// parsed counts candidates that successfully parsed as an urlset or index (0 means nothing
// usable was found at any candidate); invalidDeclared lists declared candidates whose response
// parsed as neither (a guessed path that fails to parse is almost always a soft-404 and isn't
// reported); truncatedDeclared lists declared candidates whose body was cut short by the
// fetcher's size cap before it could be parsed, so they aren't misreported as invalid.
func Fetch(ctx context.Context, fetcher crawler.Fetcher, candidates map[string]bool) (urls map[string]bool, parsed int, invalidDeclared, truncatedDeclared []string) {
	r := fetchAll(ctx, fetcher, candidates)
	return r.urls, r.parsed, r.invalidDeclared, r.truncatedDeclared
}

// fetchResult is Fetch's outcome plus the top-level candidates that parsed (sources).
type fetchResult struct {
	urls                                        map[string]bool
	parsed                                      int
	invalidDeclared, truncatedDeclared, sources []string
	// unreachable lists candidates that could not be fetched. A guessed path is kept only when
	// nothing parsed: once a sitemap was found, a failed guess at another path is noise.
	unreachable []FetchFailure
}

// fetchFailure reports why a fetch says nothing about whether a sitemap exists, or "" when
// the response is a real answer (2xx, 3xx, 4xx).
func fetchFailure(page *crawler.Page, err error) string {
	switch {
	case err != nil:
		return err.Error()
	case page == nil:
		return "no response"
	case page.StatusCode == 0:
		if page.Err != "" {
			return page.Err
		}
		return "no response"
	case page.StatusCode >= 500:
		return "HTTP " + strconv.Itoa(page.StatusCode)
	}
	return ""
}

func fetchAll(ctx context.Context, fetcher crawler.Fetcher, candidates map[string]bool) fetchResult {
	r := fetchResult{urls: map[string]bool{}}
	visited := map[string]bool{}
	var failedGuesses []FetchFailure

	var fetchOne func(smURL string, depth int, declared bool)
	fetchOne = func(smURL string, depth int, declared bool) {
		if depth > 2 || visited[smURL] {
			return
		}
		visited[smURL] = true

		page, ferr := fetcher.Fetch(ctx, smURL)
		if reason := fetchFailure(page, ferr); reason != "" {
			f := FetchFailure{URL: smURL, Reason: reason}
			if declared {
				r.unreachable = append(r.unreachable, f)
			} else {
				failedGuesses = append(failedGuesses, f)
			}
			return
		}
		// fetchFailure has already returned for a nil page or a fetch error.
		if page.StatusCode != 200 || len(page.Body) == 0 {
			return
		}
		if page.Truncated {
			if declared {
				r.truncatedDeclared = append(r.truncatedDeclared, smURL)
			}
			return
		}
		body, gzErr := maybeGunzip(smURL, page)
		if gzErr != nil {
			if declared {
				r.invalidDeclared = append(r.invalidDeclared, smURL)
			}
			return
		}

		var idx sitemapindex
		if xml.Unmarshal(body, &idx) == nil && len(idx.Sitemaps) > 0 {
			r.parsed++
			if depth == 0 {
				r.sources = append(r.sources, smURL)
			}
			for _, s := range idx.Sitemaps {
				if loc := strings.TrimSpace(s.Loc); loc != "" {
					// Children referenced by an index are declared by it.
					fetchOne(loc, depth+1, true)
				}
			}
			return
		}
		var us urlset
		if xml.Unmarshal(body, &us) == nil {
			r.parsed++
			if depth == 0 {
				r.sources = append(r.sources, smURL)
			}
			for _, u := range us.URLs {
				if loc := strings.TrimSpace(u.Loc); loc != "" {
					r.urls[normalize(loc)] = true
				}
			}
			return
		}
		// The response did not parse as a sitemap. Only flag it when the sitemap was
		// explicitly declared (robots.txt or an index); a guessed conventional path that
		// returns HTML is a soft-404, not a broken sitemap, so reporting it is noise.
		if declared {
			r.invalidDeclared = append(r.invalidDeclared, smURL)
		}
	}

	for c, declared := range candidates {
		fetchOne(c, 0, declared)
	}
	if r.parsed == 0 {
		r.unreachable = append(r.unreachable, failedGuesses...)
	}
	sort.Slice(r.unreachable, func(i, j int) bool { return r.unreachable[i].URL < r.unreachable[j].URL })
	return r
}

// Discovery is everything DiscoverAll learned about a site's sitemap.
type Discovery struct {
	URLs                               map[string]bool // every <loc>, normalized; never nil
	Parsed                             int
	InvalidDeclared, TruncatedDeclared []string
	// Sources are the top-level candidates that parsed as an urlset or index, sorted.
	Sources []string
	// Unreachable are candidates that could not be fetched (transport error, robots.txt
	// refusal, 5xx), sorted by URL. A guessed conventional path appears only when nothing
	// parsed.
	Unreachable []FetchFailure
	// ViaRobots is true when at least one source was declared in robots.txt.
	ViaRobots bool
}

// Discover finds the sitemap for seed: the Sitemap: lines of every robots.txt in robots, then
// the conventional /sitemap.xml and /sitemap_index.xml on the seed's host, following indexes.
// The analyzer uses it when it has no pre-fetched set; runner.Run's pre-pass uses DiscoverAll.
func Discover(ctx context.Context, fetcher crawler.Fetcher, seed string, robots map[string]*crawler.RobotsData) (urls map[string]bool, parsed int, invalidDeclared, truncatedDeclared []string) {
	d := DiscoverAll(ctx, fetcher, seed, robots)
	return d.URLs, d.Parsed, d.InvalidDeclared, d.TruncatedDeclared
}

// DiscoverAll is Discover plus where the sitemap came from.
func DiscoverAll(ctx context.Context, fetcher crawler.Fetcher, seed string, robots map[string]*crawler.RobotsData) Discovery {
	su, err := url.Parse(seed)
	if err != nil || su.Host == "" {
		return Discovery{URLs: map[string]bool{}}
	}
	// Candidate sitemap URLs: those declared in robots.txt (declared==true) plus common
	// conventional paths we merely guess at (declared==false). The distinction matters for
	// error reporting: a declared sitemap that won't parse is a real misconfiguration worth
	// flagging, but a guessed path that returns non-XML is almost always a soft-404 (the
	// server answers 200 with an HTML page for any unknown path), so we stay silent about it.
	candidates := map[string]bool{}
	for _, data := range robots {
		if data == nil {
			continue
		}
		for _, sm := range data.Sitemaps {
			candidates[sm] = true
		}
	}
	base := su.Scheme + "://" + su.Host
	for _, path := range []string{"/sitemap.xml", "/sitemap_index.xml"} {
		if _, ok := candidates[base+path]; !ok {
			candidates[base+path] = false
		}
	}

	r := fetchAll(ctx, fetcher, candidates)
	sort.Strings(r.sources)
	d := Discovery{
		URLs:              r.urls,
		Parsed:            r.parsed,
		InvalidDeclared:   r.invalidDeclared,
		TruncatedDeclared: r.truncatedDeclared,
		Sources:           r.sources,
		Unreachable:       r.unreachable,
	}
	for _, s := range d.Sources {
		if candidates[s] {
			d.ViaRobots = true
		}
	}
	return d
}

// maybeGunzip decompresses page.Body when smURL or the response's Content-Type indicates a
// gzip-compressed sitemap (e.g. sitemap.xml.gz), otherwise it returns the body unchanged.
func maybeGunzip(smURL string, page *crawler.Page) ([]byte, error) {
	isGzip := strings.HasSuffix(strings.ToLower(smURL), ".gz") ||
		strings.Contains(strings.ToLower(page.ContentType), "gzip")
	if !isGzip {
		return page.Body, nil
	}
	r, err := gzip.NewReader(bytes.NewReader(page.Body))
	if err != nil {
		return nil, err
	}
	defer func() { _ = r.Close() }()
	return io.ReadAll(r)
}

var _ analyze.PageAnalyzer = Analyzer{}

func (a Analyzer) Analyze(ctx context.Context, result *crawler.Result) []analyze.Issue {
	return analyze.RunPages(ctx, a, result)
}

// AnalyzePage does nothing: the sitemap checks need only the crawled URLs and their status,
// which Finish reads after the crawl.
func (Analyzer) AnalyzePage(context.Context, *crawler.Page) ([]analyze.Issue, any) {
	return nil, nil
}

// Finish fetches the sitemaps (unless the runner already did) and compares them with the crawl.
func (a Analyzer) Finish(ctx context.Context, result *crawler.Result, _ analyze.Facts) []analyze.Issue {
	seed, err := url.Parse(result.Seed)
	if err != nil {
		return nil
	}
	base := seed.Scheme + "://" + seed.Host
	var issues []analyze.Issue

	var (
		sitemapURLs                        map[string]bool
		parsed                             int
		invalidDeclared, truncatedDeclared []string
		unreachable                        []FetchFailure
	)
	if a.pre != nil {
		sitemapURLs, parsed = a.pre.urls, a.pre.parsed
		invalidDeclared, truncatedDeclared = a.pre.invalidDeclared, a.pre.truncatedDeclared
		unreachable = a.preUnreachable
	} else {
		d := DiscoverAll(ctx, a.fetcher, result.Seed, result.Robots)
		sitemapURLs, parsed = d.URLs, d.Parsed
		invalidDeclared, truncatedDeclared, unreachable = d.InvalidDeclared, d.TruncatedDeclared, d.Unreachable
	}
	for _, f := range unreachable {
		issues = append(issues, analyze.Issue{
			Analyzer: "sitemap", URL: f.URL, Severity: analyze.Warning,
			Code:    "sitemap-unreachable",
			Message: "Sitemap could not be fetched, so it is unknown whether a sitemap exists here",
			Data:    map[string]any{"reason": f.Reason},
		})
	}
	for _, u := range invalidDeclared {
		issues = append(issues, analyze.Issue{
			Analyzer: "sitemap", URL: u, Severity: analyze.Warning,
			Code: "sitemap-invalid", Message: "Could not parse sitemap as urlset or index",
		})
	}
	for _, u := range truncatedDeclared {
		issues = append(issues, analyze.Issue{
			Analyzer: "sitemap", URL: u, Severity: analyze.Warning,
			Code: "sitemap-truncated", Message: "Sitemap exceeds the crawler's fetch size limit and was cut off before it could be parsed",
		})
	}

	if parsed == 0 {
		// A fetch failure is not evidence of absence: a network blip or a 5xx on every
		// candidate must not read as "this site has no sitemap".
		if len(truncatedDeclared) == 0 && len(unreachable) == 0 {
			issues = append(issues, analyze.Issue{
				Analyzer: "sitemap", URL: base, Severity: analyze.Warning,
				Code: "sitemap-missing", Message: "No sitemap found at robots.txt or conventional locations",
			})
		}
		return issues
	}

	// Cross-check coverage.
	crawled := map[string]bool{}
	for _, p := range result.Pages {
		if p.StatusCode == 200 {
			crawled[normalize(p.FinalURL)] = true
		}
	}

	var notInSitemap, notCrawled int
	for u := range crawled {
		if !sitemapURLs[u] {
			notInSitemap++
		}
	}
	for u := range sitemapURLs {
		if !crawled[u] {
			notCrawled++
		}
	}

	issues = append(issues, analyze.Issue{
		Analyzer: "sitemap", URL: base, Severity: analyze.Info,
		Code: "sitemap-coverage", Message: "Sitemap vs. crawl coverage",
		Data: map[string]any{
			"sitemap_urls":           len(sitemapURLs),
			"crawled_pages":          len(crawled),
			"crawled_not_in_sitemap": notInSitemap,
			"in_sitemap_not_crawled": notCrawled,
		},
	})
	return issues
}

func normalize(u string) string {
	u = strings.TrimSpace(u)
	if i := strings.Index(u, "#"); i >= 0 {
		u = u[:i]
	}
	if len(u) > 1 {
		u = strings.TrimRight(u, "/")
	}
	return u
}
