// Package structured extracts and reports on JSON-LD structured data (schema.org): which
// types a page declares, whether they carry the fields their rich results require, whether
// the markup contradicts itself or the page it sits on, and which pages look like they are
// missing markup they should have.
package structured

import (
	"context"

	"github.com/Patience-dot-devl/gocrawl/internal/analyze"
	"github.com/Patience-dot-devl/gocrawl/internal/analyze/schemaorg"
	"github.com/Patience-dot-devl/gocrawl/internal/crawler"
)

// Analyzer extracts JSON-LD blocks and reports on the structured data they carry.
type Analyzer struct{}

// New returns a structured-data analyzer.
func New() *Analyzer { return &Analyzer{} }

func (Analyzer) Name() string { return "structured" }
func (Analyzer) Description() string {
	return "JSON-LD structured data: schema.org type reporting, rich-result field eligibility, markup integrity, and missing-markup candidates"
}

var _ analyze.PageAnalyzer = Analyzer{}

func (a Analyzer) Analyze(ctx context.Context, result *crawler.Result) []analyze.Issue {
	return analyze.RunPages(ctx, a, result)
}

// AnalyzePage reports the page's own findings and returns, as facts, a *pageRecord of what the
// page adds to the site-wide rollups and the opportunity ranking, with its canonical URL.
func (a Analyzer) AnalyzePage(_ context.Context, p *crawler.Page) ([]analyze.Issue, any) {
	if p.Doc == nil {
		return nil, nil
	}
	rec := &pageRecord{canonical: analyze.CanonicalURL(p)}
	if !p.IsHTML() || p.StatusCode != 200 {
		return nil, rec // the opportunity ranking still pools its inbound links by canonical
	}
	rec.checked = true
	return a.analyzePage(p, rec), rec
}

// Finish replays every page's record in crawl order and reports the rollups, the @id
// references declared on no crawled page, and the ranked opportunities.
func (a Analyzer) Finish(_ context.Context, result *crawler.Result, facts analyze.Facts) []analyze.Issue {
	roll := newRollup()
	opp := newOpportunities()
	for _, p := range result.Pages {
		if rec, ok := facts[p].(*pageRecord); ok {
			rec.roll.replay(roll)
			rec.opp.replay(opp)
		}
	}
	issues := roll.issues(analyze.SiteBase(result))
	issues = append(issues, unresolvedSiteWide(result, facts)...)
	return append(issues, opp.issues(result, facts)...)
}

func (a Analyzer) analyzePage(p *crawler.Page, rec *pageRecord) []analyze.Issue {
	g, parseErrs := schemaorg.Parse(p.Doc)
	roll, opp := &rec.roll, &rec.opp
	rec.ids = declaredIDs(g)

	var issues []analyze.Issue
	for _, e := range parseErrs {
		// error, not warning: the block is discarded whole. There is no judgement call
		// here — it either parses or it does not — so this carries no false-positive risk.
		issues = append(issues, analyze.Issue{
			Analyzer: "structured", URL: p.FinalURL, Severity: analyze.Error,
			Code: "structured-invalid-jsonld", Message: "JSON-LD block is not valid JSON",
			Data: map[string]any{"error": e.Err},
		})
	}
	issues = append(issues, requiredIssues(p, g, roll, opp)...)
	issues = append(issues, integrityIssues(p, g, rec)...)
	issues = append(issues, candidateIssues(p, g, roll, opp)...)

	// A page with no parsed nodes and no failed blocks has no JSON-LD at all. Checking the
	// node count rather than the script count means a page whose only block is empty or
	// broken is reported through the more specific code, not as "none".
	if len(g.Nodes) == 0 && len(parseErrs) == 0 {
		return append(issues, analyze.Issue{
			Analyzer: "structured", URL: p.FinalURL, Severity: analyze.Info,
			Code: "structured-none", Message: "Page has no JSON-LD structured data",
		})
	}
	if types := g.Types(); len(types) > 0 {
		issues = append(issues, analyze.Issue{
			Analyzer: "structured", URL: p.FinalURL, Severity: analyze.Info,
			Code: "structured-data", Message: "JSON-LD structured data found",
			Data: map[string]any{"types": types},
		})
	}
	return issues
}
