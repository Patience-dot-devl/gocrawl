// Package amp implements AMP page detection, required-markup checks, and amphtml link
// validation against the crawled page set.
package amp

import (
	"context"
	"strings"

	"github.com/Patience-dot-devl/gocrawl/internal/analyze"
	"github.com/Patience-dot-devl/gocrawl/internal/crawler"
	"github.com/PuerkitoBio/goquery"
)

// Analyzer detects AMP pages and validates AMP markup and amphtml links.
type Analyzer struct{}

// New returns a new AMP analyzer.
func New() *Analyzer { return &Analyzer{} }

func (Analyzer) Name() string { return "amp" }
func (Analyzer) Description() string {
	return "AMP page detection, required markup, and amphtml link validation"
}

const ampRuntimePrefix = "https://cdn.ampproject.org/v0.js"

// Analyzer streams: each page's AMP markup is read during the crawl, and Finish checks amphtml
// targets against the crawled pages.
var _ analyze.PageAnalyzer = Analyzer{}

// pageFacts is the AMP markup of one page.
type pageFacts struct {
	amp, canonical, runtime bool
	amphtml                 string // a non-AMP page's amphtml href, "" if none
}

// Analyze runs the analyzer without streaming; runner.Run streams it through AnalyzePage.
func (a Analyzer) Analyze(ctx context.Context, result *crawler.Result) []analyze.Issue {
	return analyze.RunPages(ctx, a, result)
}

// AnalyzePage reads the AMP markup of an HTML page served with 200. All findings come from
// Finish, so they stay in crawl order.
func (Analyzer) AnalyzePage(_ context.Context, p *crawler.Page) ([]analyze.Issue, any) {
	if !p.IsHTML() || p.StatusCode != 200 || p.Doc == nil {
		return nil, nil
	}
	doc := p.Doc
	if isAMP(doc) {
		return nil, pageFacts{
			amp:       true,
			canonical: doc.Find(`head link[rel="canonical"]`).Length() > 0,
			runtime:   hasAMPRuntime(doc),
		}
	}
	href, _ := doc.Find(`head link[rel="amphtml"]`).First().Attr("href")
	return nil, pageFacts{amphtml: strings.TrimSpace(href)}
}

// Finish reports AMP documents and checks every amphtml link against the crawled pages.
func (Analyzer) Finish(_ context.Context, result *crawler.Result, facts analyze.Facts) []analyze.Issue {
	var issues []analyze.Issue
	for _, p := range result.Pages {
		f, ok := facts[p].(pageFacts)
		if !ok {
			continue
		}
		url := p.FinalURL
		add := func(sev analyze.Severity, code, msg string, data map[string]any) {
			issues = append(issues, analyze.Issue{Analyzer: "amp", URL: url, Severity: sev, Code: code, Message: msg, Data: data})
		}

		if f.amp {
			add(analyze.Info, "amp-detected", "Page is an AMP document", nil)

			if !f.canonical {
				add(analyze.Warning, "amp-missing-canonical", "AMP page has no canonical link", nil)
			}

			if !f.runtime {
				add(analyze.Error, "amp-missing-runtime", "AMP page does not load the AMP runtime (v0.js)", nil)
			}
			continue
		}

		// Non-AMP page: validate any amphtml link.
		href := f.amphtml
		if href == "" {
			continue
		}
		target, resolved, found := result.ResolveHref(p, href)
		if found && (target.StatusCode >= 400 || result.LinkPointsToRedirect(resolved, target)) {
			add(analyze.Warning, "amp-broken-amphtml", "amphtml link points to a broken or redirecting target", map[string]any{"target": href})
		} else {
			add(analyze.Info, "amp-amphtml-linked", "Page links to an AMP version", map[string]any{"target": href})
		}
	}
	return issues
}

// isAMP reports whether the <html> element marks the document as AMP.
func isAMP(doc *goquery.Document) bool {
	html := doc.Find("html").First()
	if _, ok := html.Attr("amp"); ok {
		return true
	}
	_, ok := html.Attr("⚡")
	return ok
}

// hasAMPRuntime reports whether the page loads the AMP runtime script.
func hasAMPRuntime(doc *goquery.Document) bool {
	found := false
	doc.Find("script[src]").EachWithBreak(func(_ int, s *goquery.Selection) bool {
		if src, ok := s.Attr("src"); ok && strings.HasPrefix(strings.TrimSpace(src), ampRuntimePrefix) {
			found = true
			return false
		}
		return true
	})
	return found
}
