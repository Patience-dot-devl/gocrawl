// Package mcpserver exposes gocrawl over the Model Context Protocol so agentic tools such
// as Conductor or Claude Code can drive crawls directly. It registers four tools: "crawl"
// (run a crawl + analysis and return a structured report), "audit" (run a preset and write
// the styled audit report to files), "list_presets", and "list_analyzers".
package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Patience-dot-devl/gocrawl/internal/analyze"
	"github.com/Patience-dot-devl/gocrawl/internal/config"
	"github.com/Patience-dot-devl/gocrawl/internal/crawler"
	"github.com/Patience-dot-devl/gocrawl/internal/crawlrequest"
	"github.com/Patience-dot-devl/gocrawl/internal/preset"
	"github.com/Patience-dot-devl/gocrawl/internal/report"
	"github.com/Patience-dot-devl/gocrawl/internal/runner"
)

// CrawlInput is the MCP "crawl" tool input. Optional fields override the defaults. It is an
// alias for crawlrequest.Params, the mapping shared with the web API.
type CrawlInput = crawlrequest.Params

// CrawlReport mirrors report.Report for the MCP "crawl" tool, minus SiteMap. SiteMap's
// *sitemapgen.Node is self-referential (Children []*Node), and the go-sdk schema reflector
// panics on cyclic types when building the tool's output schema. Agents reason over the flat
// Issues list, not the tree, so it's dropped here; the CLI/web JSON report still includes it.
type CrawlReport struct {
	Seed         string            `json:"seed"`
	StartedAt    string            `json:"started_at"`
	FinishedAt   string            `json:"finished_at"`
	PagesCrawled int               `json:"pages_crawled"`
	Preset       string            `json:"preset,omitempty"`
	Analyzers    []string          `json:"analyzers,omitempty"`
	Summary      report.Summary    `json:"summary"`
	Issues       []analyze.Issue   `json:"issues"`
	Notes        []string          `json:"notes,omitempty"`
	Coverage     *crawler.Coverage `json:"coverage,omitempty"`
}

// CrawlOutput is the MCP "crawl" tool output.
type CrawlOutput struct {
	Report CrawlReport `json:"report"`
}

// ListAnalyzersInput is the (empty) input for the "list_analyzers" tool.
type ListAnalyzersInput struct{}

// ListAnalyzersOutput lists the available analyzers.
type ListAnalyzersOutput struct {
	Analyzers []runner.AnalyzerInfo `json:"analyzers"`
}

// ListPresetsInput is the (empty) input for the "list_presets" tool.
type ListPresetsInput struct{}

// ListPresetsOutput lists the report presets.
type ListPresetsOutput struct {
	Presets []preset.Preset `json:"presets"`
}

// Option configures the server.
type Option func(*settings)

type settings struct {
	reportsDir string
}

// WithReportsDir sets where the "audit" tool writes its report files (default
// config.ReportsDir(), ~/.gocrawl/reports).
func WithReportsDir(dir string) Option {
	return func(s *settings) { s.reportsDir = dir }
}

// New builds the gocrawl MCP server.
func New(version string, opts ...Option) *mcp.Server {
	st := settings{reportsDir: config.ReportsDir()}
	for _, o := range opts {
		o(&st)
	}
	s := mcp.NewServer(&mcp.Implementation{Name: "gocrawl", Version: version}, nil)

	mcp.AddTool(s, &mcp.Tool{
		Name:        "crawl",
		Description: "Crawl a website and run the SEO/SEA analyzer pipeline, returning a structured report of issues (technical SEO, redirects, broken links, robots.txt, sitemap coverage, structured data, performance). Pass preset to run one of the ready-made audits. For a finished, styled report a person can read (HTML or PDF), use the audit tool instead.",
	}, handleCrawl)

	mcp.AddTool(s, &mcp.Tool{
		Name: "audit",
		Description: "Crawl a website with a report preset (seo, geo, site-health, sea, full) and write a finished, pre-styled audit report: " +
			"a self-contained HTML page (shareable as an artifact) and/or a print-ready PDF, plus the raw JSON. Returns the file paths and a compact " +
			"summary (overall score and grade, per-section scores, top priorities) rather than every issue. Use this for 'make me an SEO report' requests; " +
			"do not crawl the site any other way.",
	}, st.handleAudit)

	mcp.AddTool(s, &mcp.Tool{
		Name:        "list_presets",
		Description: "List the report presets the audit tool and the crawl tool's preset field accept, with the analyzers and report sections of each.",
	}, handleListPresets)

	mcp.AddTool(s, &mcp.Tool{
		Name:        "list_analyzers",
		Description: "List the available gocrawl analyzers and their descriptions.",
	}, handleListAnalyzers)

	return s
}

func handleCrawl(ctx context.Context, _ *mcp.CallToolRequest, in CrawlInput) (*mcp.CallToolResult, CrawlOutput, error) {
	cfg, seed, err := in.ToConfig()
	if err != nil {
		return nil, CrawlOutput{}, err
	}
	rep, err := runner.Run(ctx, cfg, seed)
	if err != nil {
		return nil, CrawlOutput{}, err
	}
	// The crawl tape is for the web UI; at one character per page (two strings) it would add up
	// to ~200 KB of noise per 100k pages to an agent's context, so MCP responses drop it.
	var cov *crawler.Coverage
	if rep.Coverage != nil {
		c := *rep.Coverage
		c.Tape, c.TapeOff = "", ""
		cov = &c
	}
	return nil, CrawlOutput{Report: CrawlReport{
		Seed:         rep.Seed,
		StartedAt:    rep.StartedAt,
		FinishedAt:   rep.FinishedAt,
		PagesCrawled: rep.PagesCrawled,
		Preset:       rep.Preset,
		Analyzers:    rep.Analyzers,
		Summary:      rep.Summary,
		Issues:       rep.Issues,
		Notes:        rep.Notes,
		Coverage:     cov,
	}}, nil
}

func handleListPresets(_ context.Context, _ *mcp.CallToolRequest, _ ListPresetsInput) (*mcp.CallToolResult, ListPresetsOutput, error) {
	return nil, ListPresetsOutput{Presets: preset.All()}, nil
}

func handleListAnalyzers(_ context.Context, _ *mcp.CallToolRequest, _ ListAnalyzersInput) (*mcp.CallToolResult, ListAnalyzersOutput, error) {
	return nil, ListAnalyzersOutput{Analyzers: runner.ListAnalyzers()}, nil
}
