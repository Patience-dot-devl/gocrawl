package analyze

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/Patience-dot-devl/gocrawl/internal/crawler"
)

// counter streams: one issue per page, its title length as facts, and in Finish one issue
// totalling the facts. It records which pages it saw per phase.
type counter struct {
	name string
	mu   sync.Mutex
	seen []string
}

func (c *counter) Name() string        { return c.name }
func (c *counter) Description() string { return "test" }
func (c *counter) Analyze(ctx context.Context, r *crawler.Result) []Issue {
	return RunPages(ctx, c, r)
}
func (c *counter) AnalyzePage(_ context.Context, p *crawler.Page) ([]Issue, any) {
	c.mu.Lock()
	c.seen = append(c.seen, p.FinalURL)
	c.mu.Unlock()
	title := p.Doc.Find("title").Text() // only valid during the per-page phase
	return []Issue{{Analyzer: c.name, URL: p.FinalURL, Code: "page"}}, len(title)
}
func (c *counter) Finish(_ context.Context, r *crawler.Result, facts Facts) []Issue {
	total := 0
	for _, p := range r.Pages {
		total += facts[p].(int) // facts only: in the streaming test the DOMs are gone by now
	}
	return []Issue{{Analyzer: c.name, Code: "total", Data: map[string]any{"total": total}}}
}

// legacy is a plain Analyzer.
type legacy struct{}

func (legacy) Name() string        { return "legacy" }
func (legacy) Description() string { return "test" }
func (legacy) Analyze(context.Context, *crawler.Result) []Issue {
	return []Issue{{Analyzer: "legacy", Code: "whole-crawl"}}
}

func pages(t *testing.T, n int) *crawler.Result {
	t.Helper()
	r := &crawler.Result{Seed: "https://example.com/"}
	for i := range n {
		p := page(t, fmt.Sprintf("https://example.com/p%d", i), fmt.Sprintf("<html><head><title>%s</title></head></html>", strings.Repeat("x", i+1)))
		r.Pages = append(r.Pages, p)
	}
	return r
}

func codes(issues []Issue) string {
	var out []string
	for _, is := range issues {
		out = append(out, is.Analyzer+":"+is.Code+":"+is.URL)
	}
	return strings.Join(out, " ")
}

func TestPipelineMatchesRunAndKeepsOrder(t *testing.T) {
	analyzers := []Analyzer{&counter{name: "a"}, legacy{}, &counter{name: "b"}}
	result := pages(t, 3)
	want := codes(Run(context.Background(), analyzers, result))

	p := NewPipeline(analyzers)
	if p.Streams() {
		t.Error("Streams() = true with a non-streaming analyzer in the list")
	}
	// The crawl calls OnPage in fetch order, which may differ from result.Pages; then drops
	// bodies. Finish must still report in result.Pages order and not need the DOM.
	for _, i := range []int{2, 0, 1} {
		p.OnPage(context.Background(), result.Pages[i])
	}
	result.ReleaseBodies()
	got := p.Finish(context.Background(), result)
	if codes(got) != want {
		t.Errorf("pipeline issues\n got  %s\n want %s", codes(got), want)
	}
	for _, is := range got {
		if is.Code == "total" && is.Data["total"] != 1+2+3 {
			t.Errorf("%s total = %v, want 6 (facts lost?)", is.Analyzer, is.Data["total"])
		}
	}
}

func TestPipelineAnalyzesPagesTheHookMissed(t *testing.T) {
	c := &counter{name: "a"}
	result := pages(t, 2)
	p := NewPipeline([]Analyzer{c})
	if !p.Streams() {
		t.Error("Streams() = false with only streaming analyzers")
	}
	p.OnPage(context.Background(), result.Pages[0])
	got := p.Finish(context.Background(), result) // page 1 never went through OnPage
	if n := strings.Count(codes(got), ":page:"); n != 2 {
		t.Errorf("per-page issues = %d, want 2: %s", n, codes(got))
	}
	if len(c.seen) != 2 {
		t.Errorf("AnalyzePage ran on %v, want each page once", c.seen)
	}
}

type pagePanic struct{ counter }

func (p *pagePanic) AnalyzePage(_ context.Context, pg *crawler.Page) ([]Issue, any) {
	if strings.HasSuffix(pg.FinalURL, "/p1") {
		panic("boom on p1")
	}
	return nil, 0
}

func (p *pagePanic) Finish(context.Context, *crawler.Result, Facts) []Issue { return nil }

func TestPipelineRecoversFromPerPagePanic(t *testing.T) {
	a := &pagePanic{counter{name: "flaky"}}
	result := pages(t, 3)
	p := NewPipeline([]Analyzer{a})
	for _, pg := range result.Pages {
		p.OnPage(context.Background(), pg) // must not panic out of the crawl worker
	}
	got := p.Finish(context.Background(), result)
	var panics []Issue
	for _, is := range got {
		if is.Code == CodeAnalyzerPanic {
			panics = append(panics, is)
		}
	}
	if len(panics) != 1 || panics[0].URL != "https://example.com/p1" || panics[0].Analyzer != "flaky" {
		t.Fatalf("panic issues = %+v, want one for flaky on /p1", panics)
	}
}
