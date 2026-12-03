// Package links implements link analysis: broken internal links, links to redirects,
// nofollow and external link reporting, and empty anchor detection.
package links

import (
	"context"
	"sort"

	"github.com/Patience-dot-devl/gocrawl/internal/analyze"
	"github.com/Patience-dot-devl/gocrawl/internal/crawler"
)

// Analyzer inspects outbound links against the crawled page set and, with WithExternalCheck,
// checks the outbound links and page resources the crawl did not fetch.
type Analyzer struct {
	check crawler.Fetcher
}

// New returns a links analyzer.
func New(opts ...Option) *Analyzer {
	a := &Analyzer{}
	for _, o := range opts {
		o(a)
	}
	return a
}

func (Analyzer) Name() string { return "links" }
func (Analyzer) Description() string {
	return "Broken internal links, links to redirects, nofollow/external counts, empty anchors, inbound link counts"
}

// maxAnchorSample caps how many distinct inbound anchor texts are reported per page.
const maxAnchorSample = 10

var _ analyze.PageAnalyzer = Analyzer{}

func (a Analyzer) Analyze(ctx context.Context, result *crawler.Result) []analyze.Issue {
	return analyze.RunPages(ctx, a, result)
}

// AnalyzePage reports nothing on its own: every links finding compares a page's links with
// the rest of the crawl. With the external check on, it keeps the resources the page loads
// (images, scripts, stylesheets), which only its DOM lists, as facts for Finish.
func (a Analyzer) AnalyzePage(_ context.Context, p *crawler.Page) ([]analyze.Issue, any) {
	if a.check == nil || !p.IsHTML() || p.Doc == nil {
		return nil, nil
	}
	if res := pageResources(p); len(res) > 0 {
		return nil, res
	}
	return nil, nil
}

// Finish checks every page's links against the crawl, counts inbound links, and runs the
// external check.
func (a Analyzer) Finish(ctx context.Context, result *crawler.Result, facts analyze.Facts) []analyze.Issue {
	inbound := analyze.Inbound(result)
	var issues []analyze.Issue
	for _, p := range result.Pages {
		if len(p.Links) == 0 {
			continue
		}
		var external, nofollow, empty int
		for _, link := range p.Links {
			if link.External {
				external++
			}
			if link.Nofollow {
				nofollow++
			}
			if link.Anchor == "" {
				empty++
			}
			// Cross-reference internal links against the crawl to find broken targets.
			if !link.External {
				if target, ok := result.Page(link.URL); ok {
					// Report the authored target with its trailing slash preserved; fall back to
					// the dedup form for links recorded before Resolved was populated.
					authored := link.Resolved
					if authored == "" {
						authored = link.URL
					}
					switch {
					case target.StatusCode >= 400:
						issues = append(issues, analyze.Issue{
							Analyzer: "links", URL: p.FinalURL, Severity: analyze.Error,
							Code: "link-broken", Message: "Internal link points to an error page",
							Data: map[string]any{"target": authored, "status": target.StatusCode, "anchor": link.Anchor},
						})
					case result.LinkPointsToRedirect(authored, target):
						issues = append(issues, analyze.Issue{
							Analyzer: "links", URL: p.FinalURL, Severity: analyze.Warning,
							Code: "link-to-redirect", Message: "Internal link points to a redirecting URL",
							Data: map[string]any{"target": authored, "final": target.FinalURL},
						})
					}
				}
			}
		}
		if empty > 0 {
			issues = append(issues, analyze.Issue{
				Analyzer: "links", URL: p.FinalURL, Severity: analyze.Info,
				Code: "link-empty-anchor", Message: "Links with empty anchor text",
				Data: map[string]any{"count": empty},
			})
		}
		issues = append(issues, analyze.Issue{
			Analyzer: "links", URL: p.FinalURL, Severity: analyze.Info,
			Code: "link-summary", Message: "Link counts",
			Data: map[string]any{"total": len(p.Links), "external": external, "nofollow": nofollow},
		})
	}

	// Inbound internal link counts and anchor text, aggregated across the crawl.
	for _, p := range result.Pages {
		if !p.IsHTML() || p.StatusCode != 200 {
			continue
		}
		info := inbound[p]
		count, anchors := 0, []string{}
		if info != nil {
			count = info.Count
			anchors = sampleAnchors(info.Anchors)
		}
		issues = append(issues, analyze.Issue{
			Analyzer: "links", URL: p.FinalURL, Severity: analyze.Info,
			Code: "link-inbound", Message: "Internal inbound link count",
			Data: map[string]any{"count": count, "anchors": anchors},
		})
	}
	if a.check != nil {
		issues = append(issues, a.checkExternal(ctx, result, facts)...)
	}
	return issues
}

// sampleAnchors returns up to maxAnchorSample distinct anchor texts in sorted order.
func sampleAnchors(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for a := range set {
		out = append(out, a)
	}
	sort.Strings(out)
	if len(out) > maxAnchorSample {
		out = out[:maxAnchorSample]
	}
	return out
}
