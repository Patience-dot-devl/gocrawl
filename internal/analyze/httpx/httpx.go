// Package httpx implements HTTP-level checks: status codes, redirect chains and loops,
// slow responses, and mixed content.
package httpx

import (
	"context"
	"strings"
	"time"

	"github.com/Patience-dot-devl/gocrawl/internal/analyze"
	"github.com/Patience-dot-devl/gocrawl/internal/crawler"
	"github.com/PuerkitoBio/goquery"
)

// Analyzer checks HTTP responses and redirects.
type Analyzer struct {
	// SlowThreshold is the response duration above which a page is flagged.
	SlowThreshold time.Duration
}

// New returns an HTTP analyzer with a 2s slow-response threshold.
func New() *Analyzer { return &Analyzer{SlowThreshold: 2 * time.Second} }

func (Analyzer) Name() string { return "redirects" }
func (Analyzer) Description() string {
	return "HTTP status codes, redirect chains/loops, slow responses, mixed content"
}

// Analyzer streams: runner.Run analyzes each page as it is fetched.
var _ analyze.PageAnalyzer = Analyzer{}

// Analyze runs the analyzer without streaming; runner.Run streams it through AnalyzePage.
func (a Analyzer) Analyze(ctx context.Context, result *crawler.Result) []analyze.Issue {
	return analyze.RunPages(ctx, a, result)
}

// AnalyzePage implements analyze.PageAnalyzer: every check here looks at one page on its own.
func (a Analyzer) AnalyzePage(_ context.Context, p *crawler.Page) ([]analyze.Issue, any) {
	return a.analyzePage(p), nil
}

// Finish implements analyze.PageAnalyzer. There are no cross-page checks.
func (Analyzer) Finish(context.Context, *crawler.Result, analyze.Facts) []analyze.Issue {
	return nil
}

func (a Analyzer) analyzePage(p *crawler.Page) []analyze.Issue {
	// Redirect findings describe the hop, so they sit on the URL that was requested. Every
	// other finding describes the response that was actually served, so it sits on the final
	// URL, like every other per-page analyzer — otherwise a 404 or mixed-content warning
	// reached through a redirect would be filed under a page that no longer exists.
	pageURL := p.FinalURL
	if pageURL == "" {
		pageURL = p.RequestedURL
	}
	var issues []analyze.Issue
	addAt := func(url string, sev analyze.Severity, code, msg string, data map[string]any) {
		issues = append(issues, analyze.Issue{Analyzer: "redirects", URL: url, Severity: sev, Code: code, Message: msg, Data: data})
	}
	add := func(sev analyze.Severity, code, msg string, data map[string]any) {
		addAt(pageURL, sev, code, msg, data)
	}
	addRedirect := func(sev analyze.Severity, code, msg string, data map[string]any) {
		addAt(p.RequestedURL, sev, code, msg, data)
	}

	// found_on records the page this URL was first discovered on, so a broken/unreachable
	// URL points back to where it was linked rather than just naming the URL that failed.
	found := func(data map[string]any) map[string]any {
		if p.Referrer != "" {
			if data == nil {
				data = map[string]any{}
			}
			data["found_on"] = p.Referrer
		}
		return data
	}

	// Redirect chain and loops. Checked before the p.Err early return below: a genuine
	// cycle exhausts the fetcher's hop budget and surfaces as page.Err == "too many
	// redirects", so this is the only way http-redirect-loop is ever reachable for a real
	// loop — the fetcher has no cycle detection of its own, it just runs out of hops.
	loop := false
	if n := len(p.Redirects); n > 0 {
		seen := map[string]bool{normalize(p.RequestedURL): true}
		for _, r := range p.Redirects {
			t := normalize(r.To)
			if seen[t] {
				loop = true
				break
			}
			seen[t] = true
		}
		switch {
		case loop:
			addRedirect(analyze.Error, "http-redirect-loop", "Redirect loop detected", map[string]any{"chain": chain(p)})
		case n > 1:
			addRedirect(analyze.Warning, "http-redirect-chain", "Multiple redirects before final URL", map[string]any{"hops": n, "chain": chain(p)})
		default:
			addRedirect(analyze.Info, "http-redirect", "Page redirects", map[string]any{"to": p.FinalURL, "status": p.Redirects[0].Status})
		}
	}

	if p.Err != "" {
		if !loop {
			add(analyze.Error, "http-fetch-error", "Failed to fetch page: "+p.Err, found(nil))
		}
		return issues
	}

	switch {
	case p.StatusCode >= 500:
		add(analyze.Error, "http-server-error", "Server error response", found(map[string]any{"status": p.StatusCode}))
	case p.StatusCode >= 400:
		add(analyze.Error, "http-client-error", "Client error response", found(map[string]any{"status": p.StatusCode}))
	}

	if p.Truncated {
		add(analyze.Warning, "http-body-truncated", "Page body was truncated before it could be fully read (hit the fetch size limit, or the connection failed partway through)", nil)
	}

	// Slow response.
	if a.SlowThreshold > 0 && p.Duration > a.SlowThreshold {
		add(analyze.Warning, "http-slow-response", "Response slower than threshold", map[string]any{"duration_ms": p.Duration.Milliseconds()})
	}

	// Mixed content: HTTPS page referencing HTTP subresources.
	if strings.HasPrefix(p.FinalURL, "https://") && p.IsHTML() {
		if insecure := insecureSubresources(p.Doc); len(insecure) > 0 {
			add(analyze.Warning, "http-mixed-content", "HTTPS page loads insecure (http://) resources", map[string]any{"count": len(insecure), "examples": insecure})
		}
	}

	return issues
}

func chain(p *crawler.Page) []string {
	out := []string{p.RequestedURL}
	for _, r := range p.Redirects {
		out = append(out, r.To)
	}
	return out
}

// linkRelsThatLoad are the <link> relation types that actually cause the browser to fetch and
// use a subresource, as opposed to metadata/navigation hints (alternate, canonical, amphtml,
// dns-prefetch, prev/next, ...) that never load anything and so can't be a mixed-content risk.
var linkRelsThatLoad = map[string]bool{
	"stylesheet":       true,
	"icon":             true,
	"shortcut icon":    true,
	"apple-touch-icon": true,
	"manifest":         true,
	"preload":          true,
	"modulepreload":    true,
}

// insecureSubresources returns up to 5 http:// URLs the page actually loads as a subresource.
func insecureSubresources(doc *goquery.Document) []string {
	var out []string
	add := func(v string) bool {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(v)), "http://") {
			out = append(out, v)
		}
		return len(out) < 5
	}
	attr := func(name string) func(int, *goquery.Selection) bool {
		return func(_ int, s *goquery.Selection) bool {
			v, ok := s.Attr(name)
			if !ok {
				return true
			}
			return add(v)
		}
	}

	doc.Find(`img[src], script[src], iframe[src], video[src], audio[src], source[src], embed[src], input[type="image"][src]`).
		EachWithBreak(attr("src"))
	if len(out) >= 5 {
		return out
	}
	doc.Find("object[data]").EachWithBreak(attr("data"))
	if len(out) >= 5 {
		return out
	}
	doc.Find("link[href]").EachWithBreak(func(_ int, s *goquery.Selection) bool {
		rel, _ := s.Attr("rel")
		if !linkRelsThatLoad[strings.ToLower(strings.TrimSpace(rel))] {
			return true
		}
		return attr("href")(0, s)
	})
	return out
}

// normalize prepares a URL for loop detection. It deliberately preserves the
// trailing slash: "/foo" and "/foo/" are distinct URLs, and a 301 from one to
// the other (e.g. WordPress canonical redirects) is a benign single hop, not a
// loop. A real loop is the same URL reappearing in the chain (A → B → A).
func normalize(u string) string { return strings.TrimSpace(u) }
