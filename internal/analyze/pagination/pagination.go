// Package pagination implements rel=next/prev pagination sequence detection and
// broken-target checks against the crawled page set.
package pagination

import (
	"context"
	"strings"

	"github.com/Patience-dot-devl/gocrawl/internal/analyze"
	"github.com/Patience-dot-devl/gocrawl/internal/crawler"
)

// Analyzer detects rel=next/prev pagination links and validates their targets.
type Analyzer struct{}

// New returns a new pagination analyzer.
func New() *Analyzer { return &Analyzer{} }

func (Analyzer) Name() string { return "pagination" }
func (Analyzer) Description() string {
	return "rel=next/prev pagination sequence detection and broken-target checks"
}

// Analyzer streams: each page's rel=next/prev links are read during the crawl, and Finish
// checks them against the crawled pages.
var _ analyze.PageAnalyzer = Analyzer{}

// pageFacts holds one page's rel=next and rel=prev hrefs.
type pageFacts struct{ next, prev string }

// Analyze runs the analyzer without streaming; runner.Run streams it through AnalyzePage.
func (a Analyzer) Analyze(ctx context.Context, result *crawler.Result) []analyze.Issue {
	return analyze.RunPages(ctx, a, result)
}

// AnalyzePage reads the rel=next/prev links of an HTML page served with 200.
func (Analyzer) AnalyzePage(_ context.Context, p *crawler.Page) ([]analyze.Issue, any) {
	if !p.IsHTML() || p.StatusCode != 200 || p.Doc == nil {
		return nil, nil
	}
	next, _ := p.Doc.Find(`head link[rel="next"]`).First().Attr("href")
	prev, _ := p.Doc.Find(`head link[rel="prev"]`).First().Attr("href")
	return nil, pageFacts{next: strings.TrimSpace(next), prev: strings.TrimSpace(prev)}
}

// Finish reports declared pagination and checks each next/prev target against the crawl.
func (Analyzer) Finish(_ context.Context, result *crawler.Result, facts analyze.Facts) []analyze.Issue {
	var issues []analyze.Issue
	for _, p := range result.Pages {
		f, ok := facts[p].(pageFacts)
		if !ok {
			continue
		}
		url := p.FinalURL
		nextHref, prevHref := f.next, f.prev

		if nextHref == "" && prevHref == "" {
			continue
		}

		data := map[string]any{}
		if nextHref != "" {
			data["next"] = nextHref
		}
		if prevHref != "" {
			data["prev"] = prevHref
		}
		issues = append(issues, analyze.Issue{
			Analyzer: "pagination", URL: url, Severity: analyze.Info,
			Code: "pagination-detected", Message: "Page declares rel=next/prev pagination links",
			Data: data,
		})

		for _, rel := range []struct {
			name string
			href string
		}{{"next", nextHref}, {"prev", prevHref}} {
			if rel.href == "" {
				continue
			}
			target, resolved, ok := result.ResolveHref(p, rel.href)
			if !ok {
				continue
			}
			if target.StatusCode >= 400 || result.LinkPointsToRedirect(resolved, target) {
				issues = append(issues, analyze.Issue{
					Analyzer: "pagination", URL: url, Severity: analyze.Warning,
					Code: "pagination-broken", Message: "Pagination link points to a broken or redirecting target",
					Data: map[string]any{"target": rel.href, "rel": rel.name, "status": target.StatusCode},
				})
			}
		}
	}
	return issues
}
