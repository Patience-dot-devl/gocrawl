package runner

import (
	"encoding/json"
	"time"

	"github.com/Patience-dot-devl/gocrawl/internal/analyze"
	"github.com/Patience-dot-devl/gocrawl/internal/config"
	"github.com/Patience-dot-devl/gocrawl/internal/crawldb"
	"github.com/Patience-dot-devl/gocrawl/internal/crawler"
	"github.com/Patience-dot-devl/gocrawl/internal/report"
)

// WithCrawlDB makes Run write the crawl into db while it runs: one row per page, with its
// redirects and links, from the per-page hook (before the crawl drops the page's DOM), and at
// the end the inbound link counts, the report's issues and the crawl's settings and coverage.
// version is the gocrawl version recorded in the file.
//
// The caller creates db and closes it after Run returns; Run never closes it. A failed write
// never fails Run or changes its report: db.Close returns the error.
func WithCrawlDB(db *crawldb.DB, version string) RunOption {
	return func(s *runSettings) {
		s.crawlDB = db
		s.version = version
	}
}

// crawlOptions is what the crawl table records about how a crawl was configured. It lists
// scope and politeness settings one by one, so credentials (Basic Auth, the cookie, extra
// headers, proxy URLs) can never reach the file.
type crawlOptions struct {
	MaxDepth        int      `json:"max_depth"`
	MaxPages        int      `json:"max_pages"`
	MaxDuration     string   `json:"max_duration,omitempty"`
	Concurrency     int      `json:"concurrency"`
	RatePerSecond   float64  `json:"rate_per_second"`
	UserAgent       string   `json:"user_agent"`
	Render          string   `json:"render"`
	RespectRobots   bool     `json:"respect_robots"`
	AllowSubdomains bool     `json:"allow_subdomains"`
	FollowExternal  bool     `json:"follow_external"`
	FollowNofollow  bool     `json:"follow_nofollow"`
	StripQuery      bool     `json:"strip_query"`
	Include         []string `json:"include,omitempty"`
	Exclude         []string `json:"exclude,omitempty"`
	ListedURLs      int      `json:"listed_urls,omitempty"`
	Specialized     bool     `json:"specialized"`
	SecurityAudit   bool     `json:"security_audit"`
	CheckExternal   bool     `json:"check_external"`
}

func crawlOptionsJSON(cfg config.Config, opts crawler.Options) json.RawMessage {
	o := crawlOptions{
		MaxDepth:        opts.MaxDepth,
		MaxPages:        opts.MaxPages,
		Concurrency:     opts.Concurrency,
		RatePerSecond:   opts.RatePerSecond,
		UserAgent:       opts.UserAgent,
		Render:          cfg.Render,
		RespectRobots:   opts.RespectRobots,
		AllowSubdomains: opts.AllowSubdomains,
		FollowExternal:  opts.FollowExternal,
		FollowNofollow:  opts.FollowNofollow,
		StripQuery:      opts.StripQuery,
		ListedURLs:      len(opts.URLs),
		Specialized:     cfg.Analyzers.Specialized,
		SecurityAudit:   cfg.Analyzers.SecurityAudit,
		CheckExternal:   cfg.Analyzers.CheckExternal,
	}
	if opts.MaxDuration > 0 {
		o.MaxDuration = opts.MaxDuration.String()
	}
	for _, re := range opts.Include {
		o.Include = append(o.Include, re.String())
	}
	for _, re := range opts.Exclude {
		o.Exclude = append(o.Exclude, re.String())
	}
	b, _ := json.Marshal(o) // a struct of plain fields always marshals
	return b
}

// pageRow is the database row for p. It reads the page's DOM, so the per-page hook calls it
// before the crawl drops it.
func pageRow(p *crawler.Page) crawldb.Page {
	row := crawldb.Page{
		Seq:          p.Seq,
		RequestedURL: p.RequestedURL,
		FinalURL:     p.FinalURL,
		Status:       p.StatusCode,
		Depth:        p.Depth,
		Referrer:     p.Referrer,
		ContentType:  p.ContentType,
		ResponseTime: p.Duration,
		FetchedAt:    p.FetchedAt,
		Error:        p.Err,
		Truncated:    p.Truncated,
		HTML:         p.IsHTML(),
	}
	if row.HTML {
		text := analyze.BodyText(p)
		row.Title = p.Title
		row.MetaDescription = analyze.MetaDescription(p)
		row.Canonical = analyze.DeclaredCanonical(p)
		row.Indexable = analyze.Indexable(p)
		row.WordCount = analyze.WordCount(text)
		row.ContentHash = analyze.ContentHash(text)
	}
	for _, r := range p.Redirects {
		row.Redirects = append(row.Redirects, crawldb.Redirect{From: r.From, To: r.To, Status: r.Status})
	}
	for _, l := range p.Links {
		row.Links = append(row.Links, crawldb.Link{
			URL: l.URL, Resolved: l.Resolved, Anchor: l.Anchor, Rel: l.Rel, Nofollow: l.Nofollow, External: l.External,
		})
	}
	return row
}

// startCrawlRow is the crawl row written before the crawl begins. The engine sets the real
// start time inside Crawl; finishCrawlRow records it.
func startCrawlRow(cfg config.Config, opts crawler.Options, seed, version string, analyzers []analyze.Analyzer) crawldb.Crawl {
	c := crawldb.Crawl{
		Gocrawl:   version,
		Seed:      seed,
		Preset:    cfg.Preset,
		StartedAt: time.Now(),
		Options:   crawlOptionsJSON(cfg, opts),
	}
	for _, a := range analyzers {
		c.Analyzers = append(c.Analyzers, a.Name())
	}
	return c
}

// finishCrawlRow completes start with what the finished crawl and its report know.
func finishCrawlRow(start crawldb.Crawl, result *crawler.Result, rep *report.Report) crawldb.Crawl {
	c := start
	c.Seed = result.Seed
	c.StartedAt = result.StartedAt
	c.FinishedAt = result.Finished
	c.Coverage, _ = json.Marshal(result.Coverage) // plain fields: always marshals
	c.Notes = rep.Notes
	return c
}

// inlinkCounts is analyze.Inbound's tally keyed by page Seq.
func inlinkCounts(result *crawler.Result) map[int]int {
	counts := map[int]int{}
	for p, in := range analyze.Inbound(result) {
		counts[p.Seq] = in.Count
	}
	return counts
}

// issueRows turns the report's issues into rows in report order, each linked to the crawled
// page its URL names, if any.
func issueRows(result *crawler.Result, issues []analyze.Issue) []crawldb.Issue {
	rows := make([]crawldb.Issue, len(issues))
	for i, is := range issues {
		row := crawldb.Issue{
			Seq: i, Analyzer: is.Analyzer, Code: is.Code, Severity: string(is.Severity), URL: is.URL, Message: is.Message,
		}
		if p, ok := result.Page(is.URL); ok {
			seq := p.Seq
			row.PageSeq = &seq
		}
		if len(is.Data) > 0 {
			// The report encodes Data with encoding/json; so does this, so the row holds the
			// same JSON the report does. A value that cannot be encoded fails the report too.
			row.Data, _ = json.Marshal(is.Data)
		}
		rows[i] = row
	}
	return rows
}
