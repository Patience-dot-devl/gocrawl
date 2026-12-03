// Package robotscheck reports on robots.txt: presence, declared sitemaps, and crawled
// URLs that violate disallow rules.
package robotscheck

import (
	"context"
	"net/url"

	"github.com/Patience-dot-devl/gocrawl/internal/analyze"
	"github.com/Patience-dot-devl/gocrawl/internal/crawler"
)

// Analyzer inspects the robots.txt collected during the crawl.
type Analyzer struct{}

// New returns a robots.txt analyzer.
func New() *Analyzer { return &Analyzer{} }

func (Analyzer) Name() string { return "robots" }
func (Analyzer) Description() string {
	return "robots.txt presence, declared sitemaps, and disallow-rule violations"
}

// Analyzer streams with nothing to do per page: it reads robots.txt data and page URLs, never page bodies, so all of its work is in
// Finish and the crawl may drop page bodies.
var _ analyze.PageAnalyzer = Analyzer{}

// Analyze runs the analyzer without streaming; runner.Run streams it.
func (a Analyzer) Analyze(ctx context.Context, result *crawler.Result) []analyze.Issue {
	return analyze.RunPages(ctx, a, result)
}

// AnalyzePage implements analyze.PageAnalyzer; there is no per-page work.
func (Analyzer) AnalyzePage(context.Context, *crawler.Page) ([]analyze.Issue, any) {
	return nil, nil
}

// Finish runs every check, after the crawl.
func (a Analyzer) Finish(_ context.Context, result *crawler.Result, _ analyze.Facts) []analyze.Issue {
	var issues []analyze.Issue
	// result.Opts.UserAgent alone would test against an identity the crawler never actually
	// sends once UserAgents rotation supersedes it; NewUAPool(...).Default() is the UA really
	// used (the first configured rotation entry, or the single UserAgent).
	ua := crawler.NewUAPool(result.Opts).Default()

	for host, data := range result.Robots {
		base := "host " + host
		if !data.Found {
			issues = append(issues, analyze.Issue{
				Analyzer: "robots", URL: base, Severity: analyze.Info,
				Code: "robots-missing", Message: "No robots.txt found", Data: map[string]any{"status": data.Status},
			})
			continue
		}
		if len(data.Sitemaps) == 0 {
			issues = append(issues, analyze.Issue{
				Analyzer: "robots", URL: base, Severity: analyze.Info,
				Code: "robots-no-sitemap-declared", Message: "robots.txt declares no Sitemap",
			})
		} else {
			issues = append(issues, analyze.Issue{
				Analyzer: "robots", URL: base, Severity: analyze.Info,
				Code: "robots-sitemaps-declared", Message: "robots.txt declares sitemaps",
				Data: map[string]any{"sitemaps": data.Sitemaps},
			})
		}
	}

	// Flag crawled URLs that robots.txt disallows (only possible when --respect-robots was off).
	for _, p := range result.Pages {
		ref := p.FinalURL
		if ref == "" {
			ref = p.RequestedURL
		}
		u, err := url.Parse(ref)
		if err != nil {
			continue
		}
		data, ok := result.Robots[u.Host]
		if !ok || !data.Found {
			continue
		}
		path := u.Path
		if path == "" {
			path = "/"
		}
		if u.RawQuery != "" {
			path += "?" + u.RawQuery
		}
		if !data.TestAgent(path, ua) {
			issues = append(issues, analyze.Issue{
				Analyzer: "robots", URL: ref, Severity: analyze.Warning,
				Code: "robots-crawled-disallowed", Message: "Crawled a URL disallowed by robots.txt",
			})
		}
	}

	return issues
}
