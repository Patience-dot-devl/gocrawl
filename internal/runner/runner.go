// Package runner wires the crawl engine, analyzer registry, and report builder into a
// single entry point used by both the CLI and the MCP server.
package runner

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"sort"
	"strings"

	"github.com/Patience-dot-devl/gocrawl/internal/analyze"
	"github.com/Patience-dot-devl/gocrawl/internal/analyze/aeo"
	"github.com/Patience-dot-devl/gocrawl/internal/analyze/amp"
	"github.com/Patience-dot-devl/gocrawl/internal/analyze/botwall"
	"github.com/Patience-dot-devl/gocrawl/internal/analyze/consent"
	"github.com/Patience-dot-devl/gocrawl/internal/analyze/content"
	"github.com/Patience-dot-devl/gocrawl/internal/analyze/datalayer"
	"github.com/Patience-dot-devl/gocrawl/internal/analyze/duplicates"
	"github.com/Patience-dot-devl/gocrawl/internal/analyze/extract"
	"github.com/Patience-dot-devl/gocrawl/internal/analyze/geo"
	"github.com/Patience-dot-devl/gocrawl/internal/analyze/hreflang"
	"github.com/Patience-dot-devl/gocrawl/internal/analyze/httpx"
	"github.com/Patience-dot-devl/gocrawl/internal/analyze/images"
	"github.com/Patience-dot-devl/gocrawl/internal/analyze/landing"
	"github.com/Patience-dot-devl/gocrawl/internal/analyze/links"
	"github.com/Patience-dot-devl/gocrawl/internal/analyze/pagination"
	"github.com/Patience-dot-devl/gocrawl/internal/analyze/perf"
	"github.com/Patience-dot-devl/gocrawl/internal/analyze/robotscheck"
	"github.com/Patience-dot-devl/gocrawl/internal/analyze/security"
	"github.com/Patience-dot-devl/gocrawl/internal/analyze/seo"
	"github.com/Patience-dot-devl/gocrawl/internal/analyze/shopify"
	"github.com/Patience-dot-devl/gocrawl/internal/analyze/sitemap"
	"github.com/Patience-dot-devl/gocrawl/internal/analyze/structured"
	"github.com/Patience-dot-devl/gocrawl/internal/analyze/tracking"
	"github.com/Patience-dot-devl/gocrawl/internal/analyze/urls"
	"github.com/Patience-dot-devl/gocrawl/internal/analyze/utm"
	"github.com/Patience-dot-devl/gocrawl/internal/analyze/wordpress"
	"github.com/Patience-dot-devl/gocrawl/internal/config"
	"github.com/Patience-dot-devl/gocrawl/internal/crawldb"
	"github.com/Patience-dot-devl/gocrawl/internal/crawler"
	"github.com/Patience-dot-devl/gocrawl/internal/htmlarchive"
	"github.com/Patience-dot-devl/gocrawl/internal/render"
	"github.com/Patience-dot-devl/gocrawl/internal/report"
	"github.com/Patience-dot-devl/gocrawl/internal/sitemapgen"
)

// queryDependentAnalyzers read URL query parameters, so they produce nothing useful when
// crawl.strip_query drops the query string. Run skips them (with a note) in that mode.
var queryDependentAnalyzers = []string{"utm", "landing", "wordpress"}

// RegistryOptions turns on the analyzer modes that are off by default. Each corresponds to a
// config flag under `analyzers`; they are grouped here so adding one doesn't grow
// BuildRegistry's parameter list into a row of anonymous booleans.
type RegistryOptions struct {
	// Specialized enables the lower-confidence AI-search heuristics (AEO direct-answer-lead,
	// GEO quotable-density), the WordPress analyzer's active endpoint probes, and the Shopify
	// analyzer's /products.json probe.
	Specialized bool
	// SecurityAudit enables the security analyzer's TLS, certificate, and cookie audit.
	SecurityAudit bool
	// IgnoreExternalTagging suppresses the utm analyzer's tagging-quality warnings for
	// links leaving the crawled domain. Unlike the other fields it is on by default in
	// config (analyzers.ignore_external_tagging); the struct's zero value turns it off.
	IgnoreExternalTagging bool
	// CheckExternal turns on the links analyzer's check of outbound links and page resources
	// (images, scripts, stylesheets), requested through the governed fetcher.
	CheckExternal bool
	// ExtractRules are the compiled custom extraction rules (config extract.rules and
	// --extract). None leaves the extract analyzer registered but idle.
	ExtractRules []extract.Rule
	// SitemapOptions configure the sitemap analyzer. runner.Run passes sitemap.WithURLs here
	// so the analyzer reuses the pre-pass's sitemap instead of fetching it again.
	SitemapOptions []sitemap.Option
}

// BuildRegistry constructs the default analyzer registry. The fetcher is used by analyzers
// that retrieve additional resources (e.g. the sitemap analyzer). opts turns on the opt-in
// analyzer modes; the zero value leaves every one of them off.
func BuildRegistry(fetcher crawler.Fetcher, opts RegistryOptions) *analyze.Registry {
	specialized := opts.Specialized
	r := analyze.NewRegistry()
	r.Register(seo.New())
	r.Register(httpx.New())
	var linkOpts []links.Option
	if opts.CheckExternal {
		linkOpts = append(linkOpts, links.WithExternalCheck(fetcher))
	}
	r.Register(links.New(linkOpts...))
	r.Register(robotscheck.New())
	r.Register(sitemap.New(fetcher, opts.SitemapOptions...))
	r.Register(structured.New())
	r.Register(perf.New())
	// Content & technical SEO breadth checks (Screaming Frog parity, tier 1).
	r.Register(images.New())
	r.Register(urls.New())
	r.Register(security.New(security.WithAudit(opts.SecurityAudit)))
	r.Register(pagination.New())
	r.Register(hreflang.New())
	r.Register(amp.New())
	r.Register(duplicates.New())
	r.Register(content.New())
	r.Register(botwall.New())
	// CMS-specific checks. WordPress security probes are active (extra fetches), so they ride
	// the same specialized flag as the opt-in AI-search heuristics.
	r.Register(wordpress.New(fetcher, wordpress.WithSecurityProbes(specialized)))
	r.Register(shopify.New(fetcher, shopify.WithProbes(specialized)))
	// SEA (Search Engine Advertising) analyzers.
	r.Register(utm.New(utm.WithIgnoreExternalTagging(opts.IgnoreExternalTagging)))
	r.Register(tracking.New())
	r.Register(datalayer.New())
	r.Register(landing.New())
	// Consent: CMP detection, Consent Mode v2 configuration, and what the site tracks before
	// a visitor has agreed to anything. Passive — it reads the crawl's own responses, and the
	// crawl never answers a consent banner, which is what makes it a pre-consent observation.
	r.Register(consent.New())
	// AI-search analyzers: Answer Engine and Generative Engine Optimization.
	r.Register(aeo.New(aeo.WithAnswerLead(specialized)))
	r.Register(geo.New(fetcher, geo.WithQuotableDensity(specialized)))
	// Custom extraction: the user's own CSS / regex rules. Idle without rules.
	r.Register(extract.New(opts.ExtractRules))
	return r
}

// AnalyzerInfo describes one registered analyzer.
type AnalyzerInfo struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// ListAnalyzers returns metadata for every registered analyzer.
func ListAnalyzers() []AnalyzerInfo {
	reg := BuildRegistry(crawler.NewHTTPFetcher(crawler.DefaultOptions()), RegistryOptions{IgnoreExternalTagging: true})
	var out []AnalyzerInfo
	for _, a := range reg.All() {
		out = append(out, AnalyzerInfo{Name: a.Name(), Description: a.Description()})
	}
	return out
}

// newFetcher returns the page fetcher for the configured render mode. Headless mode
// may fail if no Chromium binary is available.
func newFetcher(cfg config.Config, opts crawler.Options) (crawler.Fetcher, error) {
	if cfg.Render == "headless" {
		return render.NewHeadlessFetcher(opts)
	}
	return crawler.NewHTTPFetcher(opts), nil
}

// Run performs a full crawl + analysis for the given config and seed, returning a Report.
// The seed argument overrides cfg.Seed when non-empty. runOpts add optional behavior
// (progress reporting, pause control) for callers that need it; the CLI passes none.
func Run(ctx context.Context, cfg config.Config, seed string, runOpts ...RunOption) (*report.Report, error) {
	settings := newRunSettings(runOpts)
	if seed == "" {
		seed = cfg.Seed
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	opts, err := cfg.ToOptions()
	if err != nil {
		return nil, err
	}
	extractRules, err := extract.Compile(cfg.Extract.Rules)
	if err != nil {
		return nil, err
	}
	opts.PauseOnThrottle = settings.pauseOnThrottle
	// Always on: besides feeding WithProgress, the reporter records the crawl tape saved in
	// Coverage.Tape, so a saved report's tape matches the one the web UI showed live.
	progress := newProgressReporter(settings.progress)
	opts.OnProgress = progress.onEngine

	fetcher, err := newFetcher(cfg, opts)
	if err != nil {
		return nil, err
	}
	if c, ok := fetcher.(io.Closer); ok {
		defer func() { _ = c.Close() }()
	}
	engine := crawler.New(opts, fetcher)
	// Fix the crawl's host scope now rather than inside Crawl: the sitemap pre-pass needs
	// InScope, and its robots.txt fetch must already know the seed host so credentials reach
	// that host (and only that host).
	// Crawl fetches the seed as given, trailing slash kept; SetSeed returns the dedup form,
	// which only fixes the scope and keys the seed.
	givenSeed := seed
	seed, err = engine.SetSeed(seed)
	if err != nil {
		return nil, err
	}

	// --save-html: open the archive before anything is fetched, so a directory that already
	// holds another crawl's HTML fails the run at once. Pages are saved from the per-page hook
	// below, before the crawl drops their HTML.
	var archive *htmlarchive.Writer
	if cfg.Output.SaveHTML != "" {
		if archive, err = htmlarchive.Create(cfg.Output.SaveHTML, givenSeed, cfg.Render); err != nil {
			return nil, err
		}
		// Close on every return; the happy path closes it first, below, to report on it.
		defer func() {
			if archive != nil {
				_, _ = archive.Close()
			}
		}()
	}

	// Analyzers that fetch extra resources (sitemap.xml, llms.txt, the --specialized probes)
	// use a raw fetcher regardless of render mode. It's built fresh here rather than reusing
	// engine's fetcher, so — unlike that fetcher and the robots fetcher inside crawler.New —
	// it isn't restricted to the seed's own host by default. The sitemap analyzer fetches
	// whatever URL robots.txt's Sitemap: directive names, which is routinely a different host
	// (a CDN, a separate subdomain) with no FollowExternal needed to reach it, so Basic Auth,
	// the Cookie header, and custom headers must be restricted here explicitly. engine.Govern
	// then puts those fetches under the crawl's rate limiter and robots.txt policy, so a probe
	// can't hit a path the crawl was told to leave alone, or run unthrottled.
	analyzerFetcher := crawler.NewHTTPFetcher(opts)
	if seedURL, perr := url.Parse(seed); perr == nil {
		analyzerFetcher.RestrictCredentialsToHost(seedURL.Host, opts.AllowSubdomains)
	}
	governed := engine.Govern(analyzerFetcher)

	// Sitemap pre-pass: read the sitemap once, before the crawl, so progress can be measured
	// against it. The sitemap analyzer reuses the same set below. A missing or unreachable
	// sitemap is an empty set, never an error.
	progress.setPhase(PhaseSitemap)
	sm := discoverSitemap(ctx, engine, governed, seed)
	progress.setSitemap(sm, engine.Normalize)

	// List mode: crawl.urls and/or every in-scope URL the sitemap lists, and follow nothing.
	list := listURLs(cfg.Crawl.URLs, cfg.Crawl.FromSitemap, sm)
	if cfg.Crawl.FromSitemap && len(sm.inScope) == 0 {
		return nil, fmt.Errorf("from_sitemap: no sitemap with in-scope URLs found for %s", seed)
	}
	engine.SetURLs(list)

	// The analyzers are chosen before the crawl so the ones that stream (analyze.PageAnalyzer)
	// can analyze each page as it is fetched. When all of them stream, nothing reads a page's
	// body or DOM after its per-page pass, so the crawl drops them right there.
	reg := BuildRegistry(governed, RegistryOptions{
		Specialized:           cfg.Analyzers.Specialized,
		SecurityAudit:         cfg.Analyzers.SecurityAudit,
		CheckExternal:         cfg.Analyzers.CheckExternal,
		IgnoreExternalTagging: cfg.Analyzers.IgnoreExternalTagging,
		ExtractRules:          extractRules,
		SitemapOptions: []sitemap.Option{
			sitemap.WithURLs(sm.all.URLs, sm.all.Parsed, sm.all.InvalidDeclared, sm.all.TruncatedDeclared),
			sitemap.WithUnreachable(sm.all.Unreachable),
		},
	})
	analyzers, skipped := planAnalyzers(reg, cfg.Analyzers, cfg.Crawl.StripQuery)
	analyzers = withExtract(reg, analyzers, cfg.Analyzers, len(extractRules) > 0)
	pipeline := analyze.NewPipeline(analyzers)
	db := settings.crawlDB
	var dbCrawl crawldb.Crawl
	if db != nil {
		dbCrawl = startCrawlRow(cfg, opts, seed, settings.version, analyzers)
		db.Start(dbCrawl)
	}
	hook := pipeline.OnPage
	if archive != nil || db != nil {
		hook = func(ctx context.Context, p *crawler.Page) {
			pipeline.OnPage(ctx, p)
			if archive != nil {
				archive.Save(p)
			}
			if db != nil {
				db.AddPage(pageRow(p))
			}
		}
	}
	engine.SetPageHook(hook, pipeline.Streams())
	// attach before announcing the crawling phase, so a pause queued during the pre-pass is
	// already in the engine's state when the phase event goes out.
	settings.control.attach(engine)
	progress.setPhase(PhaseCrawling)

	result, err := engine.Crawl(ctx, givenSeed)
	settings.control.detach()
	if err != nil {
		return nil, err
	}
	progress.setPhase(PhaseAnalyzing)
	if sm.found() {
		result.Coverage.SitemapTotal = len(sm.inScope)
		result.Coverage.SitemapFetched = sm.fetchedCount(result.Pages, engine.Normalize)
	}
	result.Coverage.Tape, result.Coverage.TapeOff = progress.tapes()

	issues := pipeline.Finish(ctx, result)
	// Extracted values are report data, not findings: take them out before the rollup (equal
	// values on many pages would collapse into one site-wide issue) and before the summary.
	issues, extracted := extract.Split(issues)
	if !cfg.Output.PerPageInfo {
		issues = analyze.RollupSiteWide(result, issues)
	}

	rep := report.Build(result, issues)
	rep.Preset = cfg.Preset
	for _, a := range analyzers {
		rep.Analyzers = append(rep.Analyzers, a.Name())
	}
	if len(extractRules) > 0 {
		if names(analyzers)[extract.Name] {
			rep.Extractions = extract.NewTable(extractRules, extracted)
		} else {
			rep.Notes = append(rep.Notes, fmt.Sprintf("%d extraction rule(s) were configured, but the extract analyzer is disabled, so none ran", len(extractRules)))
		}
	}
	// Every analyzer has read what it needs from each page's body/DOM (analyze.Run, above),
	// and report.Build just finished the one remaining reader (the site-map tree's per-page
	// title, extracted from Doc). Nothing touches them after this point, so release them now
	// rather than holding a large crawl's raw bytes and parsed DOM trees in memory for the
	// rest of the process's life.
	result.ReleaseBodies()
	if len(list) > 0 {
		rep.Notes = append(rep.Notes, listNote(list, result, engine.Normalize))
	}
	if len(skipped) > 0 {
		rep.Notes = append(rep.Notes, fmt.Sprintf("strip_query is on, so query-dependent analyzers were skipped: %s", strings.Join(skipped, ", ")))
	}
	if cfg.Analyzers.SecurityAudit && cfg.Render == "headless" {
		rep.Notes = append(rep.Notes, "security audit: TLS and certificate checks read the handshake "+
			"behind each response, which headless rendering does not expose — those checks were skipped. "+
			"Cookie and header checks still ran. Re-run with --render raw for the transport-layer findings.")
	}
	if result.ThrottleEvents > 0 {
		rep.Notes = append(rep.Notes, fmt.Sprintf("server returned HTTP 429/503: adaptive delay slowed the crawl %d time(s), down to %.3g req/s (disable with --adaptive-delay=false)", result.ThrottleEvents, result.FinalRate))
	}
	if !result.Coverage.Complete {
		rep.Notes = append(rep.Notes, coverageNote(result.Coverage))
	}
	if note := budgetNote(opts.MaxPages, result.Coverage.SitemapTotal); note != "" {
		rep.Notes = append(rep.Notes, note)
	}
	if archive != nil {
		saved, aerr := archive.Close()
		dir := archive.Dir()
		archive = nil
		if aerr != nil {
			rep.Notes = append(rep.Notes, fmt.Sprintf("saving HTML stopped early: %v; the %d pages saved before it are in %s", aerr, saved, dir))
		} else {
			rep.Notes = append(rep.Notes, fmt.Sprintf("HTML of %d pages saved to %s", saved, dir))
		}
	}

	// A failed side output must not cost the report the whole crawl produced, so it is a note.
	switch {
	case cfg.Output.ExtractCSV == "":
	case rep.Extractions == nil:
		rep.Notes = append(rep.Notes, fmt.Sprintf("extract_csv is set, but no extraction rules ran, so %s was not written", cfg.Output.ExtractCSV))
	default:
		if err := report.WriteExtractionCSVFile(cfg.Output.ExtractCSV, rep.Extractions); err != nil {
			rep.Notes = append(rep.Notes, fmt.Sprintf("writing the extraction CSV failed: %v", err))
		} else {
			rep.Notes = append(rep.Notes, fmt.Sprintf("extracted values written to %s (%d pages)", cfg.Output.ExtractCSV, len(rep.Extractions.Pages)))
		}
	}

	// The crawled site is rendered as a tab in the HTML report (report.Build attaches it). When
	// --sitemap is set, also write it out as a standalone, machine-readable sitemap.xml.
	if cfg.Output.SitemapPath != "" && rep.SiteMap != nil {
		if err := sitemapgen.WriteXMLFile(cfg.Output.SitemapPath, *rep.SiteMap); err != nil {
			return nil, fmt.Errorf("writing sitemap.xml: %w", err)
		}
		rep.Notes = append(rep.Notes, fmt.Sprintf("sitemap.xml written to %s (%d URLs)", cfg.Output.SitemapPath, len(rep.SiteMap.Entries)))
	}
	if db != nil {
		db.Finish(finishCrawlRow(dbCrawl, result, rep), inlinkCounts(result), issueRows(result, rep.Issues))
	}
	return rep, nil
}

// coverageNote turns an incomplete-coverage result into an actionable advisory, naming the
// limit that cut the crawl short and how to lift it. This is the signal that keeps "0 broken
// links" from being misread as "no broken links" when the crawl simply didn't reach them.
func coverageNote(c crawler.Coverage) string {
	if c.DurationLimitReached {
		return "partial coverage: the crawl was stopped after reaching its --max-duration time " +
			"budget. Findings reflect only what was fetched within that window, and many in-scope " +
			"pages may not have been discovered at all — raise --max-duration (or set 0 for " +
			"unlimited) and re-run for full coverage."
	}
	if c.Interrupted {
		return "partial coverage: the crawl was interrupted before it finished (e.g. Ctrl-C). " +
			"Findings reflect only what was fetched before the interruption, and many in-scope " +
			"pages may not have been discovered at all — re-run to completion for full coverage."
	}
	var reasons []string
	if c.PageLimitReached {
		reasons = append(reasons, fmt.Sprintf("the page limit (--max-pages %d) was reached — raise it or set 0 for unlimited", c.MaxPages))
	}
	if c.DepthLimitReached {
		reasons = append(reasons, fmt.Sprintf("the depth limit (--depth %d) was reached — raise it or set 0 for unlimited", c.MaxDepth))
	}
	why := ""
	if len(reasons) > 0 {
		why = " because " + strings.Join(reasons, ", and ")
	}
	return fmt.Sprintf("partial coverage: %d in-scope URL(s) were discovered but not crawled%s. "+
		"Page-level findings (broken links especially) may be incomplete — re-crawl with a higher limit for full coverage.",
		c.DiscoveredNotCrawled, why)
}

// planAnalyzers selects the analyzers to run for the given config, and returns the names of any
// query-dependent analyzers skipped because strip_query is on. strip_query drops query strings
// while crawling, so analyzers that read query parameters (UTM tags on links, WordPress
// ?p=/?attachment_id=/?s= URLs) would only produce misleading empty results; they are skipped
// rather than run.
func planAnalyzers(reg *analyze.Registry, ac config.AnalyzersConfig, stripQuery bool) ([]analyze.Analyzer, []string) {
	if !stripQuery {
		return reg.Select(ac.Enabled, ac.Disabled), nil
	}
	active := names(reg.Select(ac.Enabled, ac.Disabled))
	var skipped []string
	for _, name := range queryDependentAnalyzers {
		if active[name] {
			skipped = append(skipped, name)
		}
	}
	disabled := append(append([]string{}, ac.Disabled...), queryDependentAnalyzers...)
	return reg.Select(ac.Enabled, disabled), skipped
}

// withExtract fits the extract analyzer to the rules. Without rules it is taken out of the
// selection, so it is not listed in rep.Analyzers as having checked anything (the audit report
// would otherwise score an empty "Custom extraction" section). With rules it is added when a
// preset or analyzers.enabled left it out: configuring rules is the request to run them, and
// only analyzers.disabled turns them off. The extract analyzer is registered last, so
// appending it keeps registry order.
func withExtract(reg *analyze.Registry, selected []analyze.Analyzer, ac config.AnalyzersConfig, haveRules bool) []analyze.Analyzer {
	if !haveRules {
		out := selected[:0:0]
		for _, a := range selected {
			if a.Name() != extract.Name {
				out = append(out, a)
			}
		}
		return out
	}
	if names(selected)[extract.Name] {
		return selected
	}
	for _, d := range ac.Disabled {
		if d == extract.Name {
			return selected
		}
	}
	for _, a := range reg.All() {
		if a.Name() == extract.Name {
			return append(selected, a)
		}
	}
	return selected
}

// names returns the set of analyzer names in the given slice.
func names(as []analyze.Analyzer) map[string]bool {
	out := make(map[string]bool, len(as))
	for _, a := range as {
		out[a.Name()] = true
	}
	return out
}

// listURLs is the list-mode URL list: the configured URLs, then (with fromSitemap) every
// in-scope URL in the sitemap, in sorted order so the crawl order is stable. It is nil when
// neither is set, which leaves the crawl in its normal link-following mode.
func listURLs(configured []string, fromSitemap bool, sm sitemapSet) []string {
	list := append([]string(nil), configured...)
	if fromSitemap {
		fromSM := make([]string, 0, len(sm.inScope))
		for u := range sm.inScope {
			fromSM = append(fromSM, u)
		}
		sort.Strings(fromSM)
		list = append(list, fromSM...)
	}
	return list
}

// listNote says how many listed URLs were crawled and, if some were not, why that happens.
func listNote(list []string, result *crawler.Result, normalize func(string) string) string {
	unique := map[string]bool{}
	missing := 0
	for _, u := range list {
		k := normalize(u)
		if unique[k] {
			continue
		}
		unique[k] = true
		if _, ok := result.Page(k); !ok {
			missing++
		}
	}
	note := fmt.Sprintf("list mode: crawled the %d listed URLs without following links", len(unique))
	if missing > 0 {
		note = fmt.Sprintf("list mode: %d of %d listed URLs were not crawled: outside the crawl scope (another host; see --external), "+
			"disallowed by robots.txt, excluded by include/exclude, or over --max-pages", missing, len(unique))
	}
	return note
}
