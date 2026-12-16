// Package preset defines named report presets: ready-made audits (SEO, GEO, site health, SEA,
// full) that pick which analyzers run, turn on the opt-in modes the audit needs, and say how
// the styled audit report groups and scores the findings.
//
// A preset is a starting point, not a lock: Apply fills in only what the caller left at its
// default, so an explicit --analyzers list or --specialized=false still wins.
package preset

import (
	"fmt"
	"sort"
	"strings"

	"github.com/Patience-dot-devl/gocrawl/internal/config"
)

// Preset is a named audit: the analyzers it runs and the sections its report is organized in.
type Preset struct {
	// Name is the identifier passed to --preset.
	Name string `json:"name"`
	// Title heads the audit report ("SEO audit").
	Title string `json:"title"`
	// Description is one line for `gocrawl presets` and the MCP schema.
	Description string `json:"description"`
	// Intro opens the report's executive summary: what this audit looks at and why.
	Intro string `json:"intro"`
	// Specialized and SecurityAudit turn on the matching opt-in analyzer modes.
	Specialized   bool `json:"specialized,omitempty"`
	SecurityAudit bool `json:"security_audit,omitempty"`
	// RenderHint names a render mode that gives this audit fuller results ("headless"). It is
	// advice shown in the report and `gocrawl presets`, never applied: headless mode needs a
	// local Chromium, and a preset must not make a crawl fail where raw mode would work.
	RenderHint string `json:"render_hint,omitempty"`
	// Sections group the report's findings, in order. The analyzers a preset runs are exactly
	// the analyzers its sections name.
	Sections []Section `json:"sections"`
}

// Section is one scored chapter of the audit report.
type Section struct {
	ID        string   `json:"id"`
	Title     string   `json:"title"`
	Intro     string   `json:"intro"`
	Analyzers []string `json:"analyzers"`
}

// Analyzers returns the analyzer names the preset runs, in section order, without repeats.
func (p Preset) Analyzers() []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range p.Sections {
		for _, a := range s.Analyzers {
			if !seen[a] {
				seen[a] = true
				out = append(out, a)
			}
		}
	}
	return out
}

// Apply turns cfg into this preset's crawl: it records the preset's name, selects its
// analyzers unless analyzers.enabled is already set, and turns on its opt-in modes. Call it
// after loading the config file and before applying command-line flags, so flags still
// override the preset.
func (p Preset) Apply(cfg *config.Config) {
	cfg.Preset = p.Name
	if len(cfg.Analyzers.Enabled) == 0 {
		cfg.Analyzers.Enabled = p.Analyzers()
	}
	if p.Specialized {
		cfg.Analyzers.Specialized = true
	}
	if p.SecurityAudit {
		cfg.Analyzers.SecurityAudit = true
	}
}

// Lookup returns the preset with the given name (case-insensitive).
func Lookup(name string) (Preset, error) {
	key := strings.ToLower(strings.TrimSpace(name))
	for _, p := range all {
		if p.Name == key {
			return p, nil
		}
	}
	return Preset{}, fmt.Errorf("unknown preset %q (want one of: %s)", name, strings.Join(Names(), ", "))
}

// Default is the preset the audit report falls back to when a report names none: the full
// audit, whose sections cover every analyzer.
func Default() Preset {
	p, _ := Lookup("full")
	return p
}

// All returns every preset, in display order.
func All() []Preset {
	return append([]Preset(nil), all...)
}

// Names returns the preset names, sorted.
func Names() []string {
	out := make([]string, 0, len(all))
	for _, p := range all {
		out = append(out, p.Name)
	}
	sort.Strings(out)
	return out
}

// Sections reused across presets. Each names the analyzers it scores; a preset may reuse a
// section as is or define a narrower one.
var (
	secCrawlability = Section{
		ID:        "crawlability",
		Title:     "Crawlability & indexing",
		Intro:     "Whether search engines can reach, read and index the site: robots.txt, the XML sitemap, pagination, and anything that blocks crawlers.",
		Analyzers: []string{"robots", "sitemap", "pagination", "botwall"},
	}
	secOnPage = Section{
		ID:        "on-page",
		Title:     "On-page SEO",
		Intro:     "The signals each page sends about itself: titles, meta descriptions, headings, canonicals, indexing directives, content depth, duplication and image markup.",
		Analyzers: []string{"seo", "content", "duplicates", "images"},
	}
	secLinks = Section{
		ID:        "links",
		Title:     "Links, redirects & URLs",
		Intro:     "Broken links, redirect chains and loops, and URL hygiene — the plumbing that decides whether link equity and visitors arrive where they should.",
		Analyzers: []string{"links", "redirects", "urls"},
	}
	secStructured = Section{
		ID:        "structured-data",
		Title:     "Structured data",
		Intro:     "Schema.org markup: whether it is valid, complete enough for rich results, and consistent with the visible page.",
		Analyzers: []string{"structured"},
	}
	secInternational = Section{
		ID:        "international",
		Title:     "International & alternate versions",
		Intro:     "hreflang annotations and AMP alternates: whether each language, region and format version points to the right counterpart.",
		Analyzers: []string{"hreflang", "amp"},
	}
	secPerformance = Section{
		ID:        "performance",
		Title:     "Performance",
		Intro:     "Response times and, with headless rendering, lab Core Web Vitals (LCP, CLS, TBT) against Google's thresholds.",
		Analyzers: []string{"perf"},
	}
	secSecurity = Section{
		ID:        "security",
		Title:     "Security",
		Intro:     "HTTPS, mixed content, security headers and insecure forms, plus — in this audit — TLS, certificate and cookie hygiene.",
		Analyzers: []string{"security"},
	}
	secPlatform = Section{
		ID:        "platform",
		Title:     "Platform (WordPress & Shopify)",
		Intro:     "Checks specific to the CMS the site runs on. Empty when the site is on neither platform.",
		Analyzers: []string{"wordpress", "shopify"},
	}
	secTracking = Section{
		ID:        "tracking",
		Title:     "Tracking & measurement",
		Intro:     "Which analytics and ad tags load on each page, and whether the data layer is in place for them.",
		Analyzers: []string{"tracking", "datalayer"},
	}
	secCampaigns = Section{
		ID:        "campaigns",
		Title:     "Campaign tagging",
		Intro:     "UTM parameters on links: consistent, complete tagging so campaign traffic is attributed correctly.",
		Analyzers: []string{"utm"},
	}
	secLanding = Section{
		ID:        "landing",
		Title:     "Landing pages",
		Intro:     "Whether campaign landing pages match the intent of the ads that point at them, and load fast enough to keep the click.",
		Analyzers: []string{"landing", "perf"},
	}
	secConsent = Section{
		ID:        "consent",
		Title:     "Privacy & consent",
		Intro:     "The consent platform, Google Consent Mode v2, and anything that tracks a visitor before they agree. gocrawl never clicks a banner, so every page here is a pre-consent visit.",
		Analyzers: []string{"consent"},
	}
	secAIAccess = Section{
		ID:        "ai-access",
		Title:     "AI crawler access",
		Intro:     "Whether AI crawlers and answer engines may and can read the site: robots.txt rules for AI user agents, bot walls, and the sitemap they discover pages from.",
		Analyzers: []string{"robots", "botwall", "sitemap"},
	}
	secGEO = Section{
		ID:        "geo",
		Title:     "Generative engine optimization",
		Intro:     "How citable the site is for generative search: llms.txt, content that only appears with JavaScript, authorship and freshness signals, and quotable passages.",
		Analyzers: []string{"geo"},
	}
	secAEO = Section{
		ID:        "aeo",
		Title:     "Answer engine optimization",
		Intro:     "Whether pages answer questions the way answer engines lift them: question-led headings, concise direct answers, and FAQ / HowTo markup.",
		Analyzers: []string{"aeo"},
	}
	secEntities = Section{
		ID:        "entities",
		Title:     "Entities & structured data",
		Intro:     "Schema.org markup that tells AI systems who is behind the content and what it is about.",
		Analyzers: []string{"structured"},
	}
	secContentBase = Section{
		ID:        "content",
		Title:     "Content foundations",
		Intro:     "The on-page basics generative engines still rely on: titles, descriptions, headings and enough substantive text to quote.",
		Analyzers: []string{"seo", "content"},
	}
	secHealthAvailability = Section{
		ID:        "availability",
		Title:     "Availability & links",
		Intro:     "Pages that fail to load, broken internal links, and redirect chains or loops visitors and crawlers run into.",
		Analyzers: []string{"links", "redirects"},
	}
	secHealthCrawl = Section{
		ID:        "crawlability",
		Title:     "Crawlability",
		Intro:     "robots.txt, the XML sitemap and bot walls: whether crawlers can find and fetch every page that matters.",
		Analyzers: []string{"robots", "sitemap", "botwall"},
	}
	secExtract = Section{
		ID:        "extraction",
		Title:     "Custom extraction",
		Intro:     "Your own extraction rules: pages where a required value is missing or a forbidden one turns up. Empty unless the crawl ran extraction rules; the extracted values themselves are in the HTML report and --extract-csv.",
		Analyzers: []string{"extract"},
	}
	secHealthHygiene = Section{
		ID:        "hygiene",
		Title:     "Technical hygiene",
		Intro:     "Indexing directives, canonicals, URL structure, duplicate pages and image markup.",
		Analyzers: []string{"seo", "urls", "duplicates", "images"},
	}
)

// all is the preset catalog, in display order.
var all = []Preset{
	{
		Name:        "seo",
		Title:       "SEO audit",
		Description: "Technical and on-page SEO: indexing, on-page signals, links and redirects, structured data, international, performance",
		Intro:       "This audit checks how well search engines can crawl, understand and rank the site: whether pages can be indexed, what each page says about itself, how links and redirects hold together, and whether structured data qualifies pages for rich results.",
		Sections:    []Section{secCrawlability, secOnPage, secLinks, secStructured, secInternational, secPerformance},
	},
	{
		Name:        "geo",
		Title:       "AI search readiness (GEO & AEO)",
		Description: "Generative and answer engine optimization: AI crawler access, citable content, answer-ready pages, entities",
		Intro:       "This audit checks how ready the site is to be read, understood and cited by AI search — ChatGPT, Perplexity, Gemini, Google AI Overviews and the like: whether AI crawlers can reach the content, whether it is there without JavaScript, and whether it is shaped the way answer engines quote.",
		Specialized: true,
		RenderHint:  "headless",
		Sections:    []Section{secAIAccess, secGEO, secAEO, secEntities, secContentBase},
	},
	{
		Name:          "site-health",
		Title:         "Site health check",
		Description:   "Technical health: availability, broken links, redirects, crawlability, security (with the TLS/cookie audit), performance, hygiene",
		Intro:         "This health check looks for what is broken or at risk on the site: pages that fail, links that lead nowhere, redirect detours, crawl blockers, security gaps and slow responses.",
		SecurityAudit: true,
		Sections:      []Section{secHealthAvailability, secHealthCrawl, secSecurity, secPerformance, secHealthHygiene},
	},
	{
		Name:        "sea",
		Title:       "Paid search & tracking audit",
		Description: "SEA readiness: tracking and data layer, UTM tagging, landing pages, privacy and consent",
		Intro:       "This audit checks whether the site is ready to receive paid traffic: that analytics and ad tags fire, campaign links are tagged consistently, landing pages fit their ads and load quickly, and tracking respects consent.",
		Sections:    []Section{secTracking, secCampaigns, secLanding, secConsent},
	},
	{
		Name:          "full",
		Title:         "Full site audit",
		Description:   "Every analyzer, with the specialized checks and the security audit on: SEO, health, security, SEA, consent and AI search",
		Intro:         "This audit runs every check gocrawl has: technical and on-page SEO, links and redirects, structured data, security, performance, paid-search tracking, consent, and AI search readiness.",
		Specialized:   true,
		SecurityAudit: true,
		Sections: []Section{
			secCrawlability, secOnPage, secLinks, secStructured, secInternational, secPerformance,
			secSecurity, secPlatform, secTracking, secCampaigns,
			{ID: "landing", Title: secLanding.Title, Intro: secLanding.Intro, Analyzers: []string{"landing"}},
			secConsent, secGEO, secAEO, secExtract,
		},
	},
}

// Resolve applies the preset cfg.Preset names, if any. It is the one call every entry point
// (CLI, MCP, web API) makes after building its config and before applying explicit options.
func Resolve(cfg *config.Config) error {
	if strings.TrimSpace(cfg.Preset) == "" {
		cfg.Preset = ""
		return nil
	}
	p, err := Lookup(cfg.Preset)
	if err != nil {
		return err
	}
	p.Apply(cfg)
	return nil
}
