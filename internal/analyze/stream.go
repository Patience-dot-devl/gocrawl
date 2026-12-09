package analyze

import (
	"context"
	"fmt"
	"runtime/debug"
	"sync"

	"github.com/Patience-dot-devl/gocrawl/internal/crawler"
)

// PageAnalyzer is an Analyzer that works in two phases, so the crawl can analyze each page as
// it is fetched and drop its body and DOM straight after (see the design in
// docs/superpowers/specs/2026-11-26-disk-backed-crawl-data-design.md).
//
// AnalyzePage runs once per page while its Body, RawBody and Doc are in memory, during the
// crawl, concurrently with other pages. It sees only that page: the crawl is still running, so
// it must not look up other pages. It returns the page's issues and a small value of facts
// that Finish needs later (nil when Finish needs none), and must not keep a reference to the
// page.
//
// Finish runs once after the crawl. It sees every page's metadata and links, and the facts
// AnalyzePage returned for each, but no bodies or DOMs; this is where cross-page checks go.
//
// A PageAnalyzer still implements Analyze, normally as RunPages(ctx, a, result), so the two
// paths produce the same issues.
type PageAnalyzer interface {
	Analyzer
	AnalyzePage(ctx context.Context, p *crawler.Page) (issues []Issue, facts any)
	Finish(ctx context.Context, result *crawler.Result, facts Facts) []Issue
}

// Facts holds, for one analyzer, the facts value AnalyzePage returned for each page. Pages
// whose AnalyzePage returned nil facts are absent.
type Facts map[*crawler.Page]any

// RunPages runs a PageAnalyzer without streaming: AnalyzePage over every page in crawl order,
// then Finish. A PageAnalyzer's Analyze method delegates here.
func RunPages(ctx context.Context, a PageAnalyzer, result *crawler.Result) []Issue {
	var issues []Issue
	facts := Facts{}
	for _, p := range result.Pages {
		pi, f := a.AnalyzePage(ctx, p)
		issues = append(issues, pi...)
		if f != nil {
			facts[p] = f
		}
	}
	return append(issues, a.Finish(ctx, result, facts)...)
}

// Pipeline runs a crawl's analyzers, streaming the ones that are PageAnalyzers: OnPage is the
// crawl's per-page hook (crawler.Options.OnPage), and Finish runs the rest and assembles the
// report's issue list.
type Pipeline struct {
	analyzers []Analyzer
	streaming []PageAnalyzer // parallel to analyzers; nil where an analyzer does not stream

	mu    sync.Mutex
	pages map[*crawler.Page]*pageOutput
}

type pageOutput struct {
	issues [][]Issue // per analyzer index
	facts  []any
}

// NewPipeline returns a Pipeline over analyzers, in the order their issues are reported.
func NewPipeline(analyzers []Analyzer) *Pipeline {
	p := &Pipeline{analyzers: analyzers, streaming: make([]PageAnalyzer, len(analyzers)), pages: map[*crawler.Page]*pageOutput{}}
	for i, a := range analyzers {
		if pa, ok := a.(PageAnalyzer); ok {
			p.streaming[i] = pa
		}
	}
	return p
}

// Streams reports whether every analyzer is a PageAnalyzer. Only then does nothing read page
// bodies after the crawl, so the crawl may drop them (crawler.Options.DropBodies).
func (p *Pipeline) Streams() bool {
	for _, s := range p.streaming {
		if s == nil {
			return false
		}
	}
	return true
}

// OnPage runs every PageAnalyzer's per-page phase on page. It is the crawl's per-page hook and
// is safe for concurrent use. A panicking analyzer is recorded as an analyzer-panic issue for
// that page and does not stop the crawl.
func (p *Pipeline) OnPage(ctx context.Context, page *crawler.Page) {
	out := p.analyzePage(ctx, page)
	p.mu.Lock()
	p.pages[page] = out
	p.mu.Unlock()
}

func (p *Pipeline) analyzePage(ctx context.Context, page *crawler.Page) *pageOutput {
	out := &pageOutput{issues: make([][]Issue, len(p.analyzers)), facts: make([]any, len(p.analyzers))}
	for i, a := range p.streaming {
		if a != nil {
			out.issues[i], out.facts[i] = analyzeOnePage(ctx, a, page)
		}
	}
	return out
}

func analyzeOnePage(ctx context.Context, a PageAnalyzer, page *crawler.Page) (issues []Issue, facts any) {
	defer func() {
		if r := recover(); r != nil {
			issues, facts = []Issue{panicIssue(a.Name(), page.FinalURL, r)}, nil
		}
	}()
	return a.AnalyzePage(ctx, page)
}

// Finish runs after the crawl and returns every issue, in analyzer order. For a PageAnalyzer
// that is its per-page issues in crawl order (result.Pages), then its Finish issues; any other
// analyzer runs Analyze as it always has. A page OnPage never saw, for example because the
// crawl ran without the hook, is analyzed here instead, so the result is the same either way.
func (p *Pipeline) Finish(ctx context.Context, result *crawler.Result) []Issue {
	p.mu.Lock()
	pages := p.pages
	p.mu.Unlock()
	outs := make([]*pageOutput, len(result.Pages))
	for j, page := range result.Pages {
		out := pages[page]
		if out == nil {
			out = p.analyzePage(ctx, page)
		}
		outs[j] = out
	}

	var issues []Issue
	for i, a := range p.analyzers {
		s := p.streaming[i]
		if s == nil {
			issues = append(issues, runOne(ctx, a, result)...)
			continue
		}
		facts := Facts{}
		for j, page := range result.Pages {
			issues = append(issues, outs[j].issues[i]...)
			if f := outs[j].facts[i]; f != nil {
				facts[page] = f
			}
		}
		issues = append(issues, finishOne(ctx, s, result, facts)...)
	}
	return issues
}

func finishOne(ctx context.Context, a PageAnalyzer, result *crawler.Result, facts Facts) (issues []Issue) {
	defer func() {
		if r := recover(); r != nil {
			issues = []Issue{panicIssue(a.Name(), SiteBase(result), r)}
		}
	}()
	return a.Finish(ctx, result, facts)
}

func panicIssue(analyzer, url string, r any) Issue {
	return Issue{
		Analyzer: analyzer,
		URL:      url,
		Severity: Error,
		Code:     CodeAnalyzerPanic,
		Message:  fmt.Sprintf("Analyzer %s crashed and its findings are missing from this report: %v", analyzer, r),
		Data:     map[string]any{"panic": fmt.Sprint(r), "stack": string(debug.Stack())},
	}
}
