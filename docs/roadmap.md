---
id: "roadmap"
title: "Roadmap"
scope: "What's shipped (incl. the SEA and AI-search analyzers), what's in progress, and what's planned."
topic: "reference"
status: "current"
superseded_by: []
updated: 2026-12-16
depends_on: ["analyzers.md", "architecture.md", "output.md", "mcp.md", "configuration.md", "web.md", "redirect-check.md", "presets.md", "superpowers/specs/2026-12-16-custom-extraction-design.md", "storage.md", "superpowers/specs/2026-11-26-disk-backed-crawl-data-design.md", "superpowers/plans/2026-12-16-crawl-database-stage-2.md"]
sources: ["../internal/crawler", "../internal/store", "../internal/diff", "../internal/sitemapgen"]
---
# Feature roadmap

Where gocrawl is today and where it's headed. This is a direction document, not a dated
release plan — the project is an early, working vertical slice, so items are grouped by status
and theme rather than committed to timelines.

**Status legend:** ✅ shipped &nbsp;·&nbsp; 🚧 in progress / stubbed &nbsp;·&nbsp; 📋 planned

---

## ✅ Shipped (v1)

The current baseline. Everything here works today.

- **Concurrent crawl engine** — raw-HTML fetching with configurable depth, page cap,
  worker concurrency, and per-request timeout. ([`internal/crawler`](../internal/crawler))
- **Scope & politeness controls** — `robots.txt` compliance, rate limiting,
  include/exclude URL regexes, subdomain and external-link toggles, custom User-Agent.
- **Redirect capture** — full redirect chains recorded per page, with loop detection.
- **Twenty-six analyzers** — the SEO/technical set `seo`, `redirects`, `links`, `robots`,
  `sitemap`, `structured`, `perf`, the content & technical breadth set `images`, `urls`,
  `security`, `pagination`, `hreflang`, `amp`, `duplicates`, `content`, `botwall`, the
  CMS-specific `wordpress` and `shopify`, the SEA set `utm`, `tracking`, `datalayer`,
  `landing`, `consent`, the AI-search set `aeo`, `geo`, and `extract` (custom extraction).
  See the [Analyzer reference](analyzers.md).
- **Screaming Frog parity — tier 1** — image alt/dimension checks (`images`), URL hygiene
  (`urls`), security headers and insecure forms (`security`), `rel=next/prev` pagination
  (`pagination`), hreflang validity and reciprocity (`hreflang`), AMP markup (`amp`), exact
  duplicate content/titles/descriptions (`duplicates`), and thin-content detection
  (`content`) — plus extensions to existing analyzers: `X-Robots-Tag`/meta-refresh directives
  (`seo`), schema.org required-field validation (`structured`), and inbound link counts
  (`links`). All added on the analyzer seam with no engine changes.
- **Structured-data depth & Shopify** — `structured` reads JSON-LD through a shared
  schema.org graph parser (`schemaorg`), tiers fields by rich-result requirement
  (required / recommended / Google Merchant), rolls template-wide gaps up per site, and checks
  markup integrity (duplicate and conflicting types, dangling `@id`, URL/date/price formats,
  price-vs-page agreement). It also ranks the missing markup by fix
  (`structured-opportunity`): pages grouped by URL section, type, and gap, scored by type
  weight, page count, and internal links, with example pages. The `shopify` analyzer classifies store URLs by template and
  reports per-template schema gaps, theme/app schema conflicts, flattened variants, and
  Shopify crawl-hygiene issues.
- **Headless rendering (chromedp)** — `--render headless` (or `render: headless` in YAML)
  renders pages in a real Chromium tab via [chromedp][chromedp], capturing the post-JS DOM
  for downstream analyzers. It also captures the raw pre-JS HTML alongside the rendered DOM so
  the [`geo`](analyzers.md#geo--generative-engine-optimization-ai-search) analyzer can flag
  JavaScript-dependent content that non-executing AI crawlers miss. Requires a Chromium-class
  browser on PATH; falls back to a raw HTTP fetch per page on rendering error so a single
  broken page doesn't stall the crawl.
- **Lab-mode Core Web Vitals** — the [`perf`](analyzers.md#perf--core-web-vitals) analyzer
  reports real LCP, FCP, CLS, TBT, and TTFB from the headless renderer against Google's
  thresholds. INP is field-only and not directly measurable in synthetic crawls; gocrawl
  follows the Lighthouse convention and reports TBT as a lab-mode responsiveness proxy.

[chromedp]: https://github.com/chromedp/chromedp
- **SEA analyzers** — UTM-parameter auditing (`utm`), tracking-pixel / GTM / GA4 / Meta-Pixel
  detection (`tracking`), and landing-page relevance (`landing`). Each was added as a new
  analyzer with **no changes to the crawl engine** — the worked example for the
  analyzer architecture (see [Architecture](architecture.md#adding-an-analyzer)).
- **JSON, CSV & HTML reports** — JSON (default) and CSV for tooling, plus a self-contained
  HTML page (inline CSS and a small inline script, no external assets) for sharing as an
  artifact. See the
  [Output reference](output.md).
- **MCP server** — drive crawls from agentic tools via the `crawl`, `audit`, `list_presets`
  and `list_analyzers` tools. See the [MCP guide](mcp.md).
- **Layered configuration** — defaults → YAML → env → flags, with `gocrawl init` to
  scaffold a config. See the [Configuration reference](configuration.md).
- **Persistent crawl storage** — `gocrawl crawl --save` writes a crawl to an on-disk store
  (`~/.gocrawl/crawls` by default), addressable by a `<host>/<timestamp>` ID. `gocrawl
  history` lists saved crawls. ([`internal/store`](../internal/store))
- **Crawl comparison** — `gocrawl compare <base> <current>` diffs two crawls (by stored ID,
  `latest`, a bare host, or a report file path) into new / resolved / persisting issues plus
  page and summary deltas, as text or JSON. `--fail-on-new` makes it a CI gate.
  ([`internal/diff`](../internal/diff))
- **Web UI & REST API** — `gocrawl serve` runs crawls from a browser: live progress, pause
  and resume, saved crawls, compare, redirect checks, settings and header profiles. On a
  non-loopback address it requires an auth token. See the [Web UI guide](web.md).
- **Container image** — each release publishes `ghcr.io/patience-dot-devl/gocrawl` for
  linux/amd64 and linux/arm64, running the web UI. See [Running in Docker](web.md#running-in-docker).
- **Authenticated crawling** — HTTP Basic Auth, session cookies, bearer tokens, custom request
  headers and saved header profiles, scoped to the seed host; in the web UI, **Log in with
  browser…** captures a real login (SSO, two-factor, CAPTCHAs) and crawls with its cookies. See
  the [Configuration reference](configuration.md).
- **XML sitemap generation** — `gocrawl crawl --sitemap <path>` writes a `sitemap.xml` of the
  crawled, indexable pages, and the HTML report draws the site-map tree.
  ([`internal/sitemapgen`](../internal/sitemapgen))
- **Redirect-rule checks** — `gocrawl check-redirects` verifies a redirect-rule CSV export
  against the live site and its `sitemap.xml`. See [Redirect check](redirect-check.md).
- **Re-rendering saved crawls** — `gocrawl render` turns a saved JSON report or stored crawl
  into HTML, CSV, JSON, or the audit / PDF report (as any preset, with `--preset`) without
  recrawling.
- **Report presets and audit reports** — `--preset seo|geo|site-health|sea|full` runs a
  ready-made audit, and `--format audit|pdf` writes a scored, print-ready report. See
  [Report presets](presets.md).
- **Saved HTML** — `gocrawl crawl --save-html DIR` keeps every crawled page's HTML, gzipped
  with an index, for analysis without recrawling. See [Saved HTML](output.md#saved-html).
- **Claude Code plugin** — this repository is a plugin marketplace: the `gocrawl` plugin
  registers the MCP server and a `site-report` skill that turns one prompt into a finished
  report. See [Report presets](presets.md).
- **Custom extraction** — user-defined CSS-selector and regex rules (`extract.rules`,
  `--extract`) whose values the report lists per URL (JSON `extractions`, the HTML report's
  Extraction tab, `--extract-csv`), with optional `required` / `forbidden` assertions that
  emit issues. See [Custom extraction](configuration.md#custom-extraction). XPath rules and
  rules in the MCP server and web API are still planned (below).

## 🚧 In progress / stubbed

No tracked items at the moment.

## ✅ Shipped — hardening & correctness (July 2026 code review)

A full codebase review (July 2026) of the crawl engine, all analyzers, and the CLI /
config / report / MCP surface produced 28 verified findings, since fixed across four PRs
([#43], [#44], [#45], [#47]):

- **Security & credential handling** — seed-URL credentials (`https://user:pass@host`) are
  now stripped at intake and routed into the Basic Auth path instead of leaking into
  reports, the store, and resolved URLs; CSV report cells are guarded against formula
  injection; redirect targets are re-checked against crawl scope and robots.txt (SSRF
  surface as an MCP server); the crawl store rejects hostile hosts/IDs that could escape
  its root.
- **Crawl-engine correctness** — robots.txt 5xx/network errors now disallow (RFC 9309)
  instead of allowing everything; `<base href>` is honored when resolving links; Basic Auth
  survives same-host http→https upgrades; truncated bodies are surfaced
  (`Page.Truncated` → `http-body-truncated`); redirect destinations are marked visited (no
  more double-fetch/double-report); `Retry-After` is capped at 5 minutes; non-UTF-8 pages
  are charset-decoded before parsing; a data race in the headless renderer was fixed.
- **Analyzer correctness** — title/description lengths count runes, not bytes; real
  redirect loops now reach `http-redirect-loop`; the missing `datalayer-*` and `wp-*`
  explanations were added plus a contract test asserting every emitted code is explained;
  hreflang tags are validated with `golang.org/x/text/language` (no more `es-419` /
  `zh-Hant` false positives); `amp`/`pagination` resolve relative hrefs and ignore
  trailing-slash redirects via the shared `Result.ResolveHref`; mixed-content checks filter
  `<link>` rels and cover `iframe`/`video`/`source` et al.; gzip and truncated sitemaps are
  handled.
- **CLI & robustness** — SIGINT produces a partial report instead of losing the crawl;
  `--max-duration` bounds active crawl time the same way; all config keys resolve from env
  vars; file outputs are atomic (`internal/atomicfile`); the `gocrawl init` template was
  refreshed; `gocrawl render` accepts store IDs; a frontier worker pool bounds goroutines
  and gives true BFS; page bodies/DOMs are released after reporting to bound memory.

[#43]: https://github.com/Patience-dot-devl/gocrawl/pull/43
[#44]: https://github.com/Patience-dot-devl/gocrawl/pull/44
[#45]: https://github.com/Patience-dot-devl/gocrawl/pull/45
[#47]: https://github.com/Patience-dot-devl/gocrawl/pull/47

Follow-ups from the review, done later:

- ✅ **Per-host politeness / `Crawl-delay`** — with `respect_robots` on, the crawl and every
  governed fetch wait out each host's robots.txt `Crawl-delay` (capped at 60 seconds), on
  top of the global rate limit.
- ✅ **Distinguish sitemap fetch failures from a missing sitemap** — a transport error, a
  5xx, or a robots.txt refusal on a sitemap candidate is now `sitemap-unreachable`, and
  `sitemap-missing` no longer fires when a candidate could not be fetched.

## 📋 Planned — engine & data model

Checks and capabilities that need post-crawl graph passes or richer crawl data before an
analyzer can consume them.

- **Internal Link Score** — PageRank-style score computed over the crawled link graph
  (post-crawl graph pass feeding a new analyzer).
- **Orphan pages** — URLs known from sitemaps (and, later, GA/GSC) but never reached by the
  crawl. Partially served today by the [`sitemap`](analyzers.md) coverage check.
- **Near-duplicate / semantic similarity** — cluster semantically similar or off-topic pages
  via embeddings. A chance to lean on the LLM tooling already in the stack rather than copy
  [Screaming Frog][sf]'s implementation.
- **Custom extraction, part 2** — XPath rules (`type: xpath`, likely through
  `antchfx/htmlquery`, which reads the DOM goquery already parsed), rules in the MCP tools,
  the web API and web UI, value assertions (`expect: <regex>`), and an extraction appendix in
  the audit / PDF report. CSS and regex rules shipped (above); design in
  [the custom extraction spec](superpowers/specs/2026-12-16-custom-extraction-design.md).
- **Custom source search** — match arbitrary patterns against raw and rendered HTML.
- **Accessibility & mobile usability** — axe/WCAG checks and Lighthouse mobile-usability
  signals under headless rendering.

## 📋 Planned — platform

Broader capabilities beyond individual checks.

- **Scheduling & auto-export** — recurring crawls with automatic report export. Builds on the
  now-shipped crawl store and comparison.
- **API integrations** — Google Search Console (incl. URL Inspection), PageSpeed Insights /
  CrUX, and backlink data (Ahrefs/Majestic/Moz). Subsumes the earlier "export integrations"
  item.
  Search Console impressions are the planned replacement for the internal-link importance
  proxy in the `structured-opportunity` ranking.
- **Browser login outside the web UI** — the CLI and MCP server take cookies, tokens and
  headers but have no equivalent of the web UI's **Log in with browser…**.

## 📋 Planned — from the November 2026 review

A review of the code and a 20,000-page load test (about 100 KB of memory per page, held until
the report is written; 240,011 issues, of which 5 were warnings) pointed at report usability
and scale.

- ✅ **Site-wide findings reported once** — an `info` finding repeated identically across
  most of a host's pages is reported once for the host, with a page count and examples
  ([Site-wide findings](output.md#site-wide-findings)). On the 20,000-page test site the report
  went from 237,152 issues (129 MB) to 100,018 (64 MB). Most of the remainder is per-page
  measurements (link counts, response time) that belong in the per-URL table below.
- **Per-URL data table** — one row per URL (indexability, canonical, title and description
  length, word count, inlinks, depth, response time) in the JSON, CSV and web UI. The
  analyzers compute most of this already.
- **Agent-sized MCP tools** — the `crawl` tool returns every issue in one blocking call, more
  than an agent's context holds on a real site. The `audit` tool already returns only a compact
  score summary and writes the full report to files. Add start/status tools and paged queries over
  stored crawls (issues by code or URL, page detail, compare).
- **Disk-backed crawl data and resumable crawls** — keep pages and the frontier on disk
  (for example SQLite) and stream them through the analyzers, lifting the memory ceiling and
  making it possible to checkpoint and continue large crawls. The per-URL table and the MCP
  queries can share the same store. Stage 1 is done: every analyzer works on each page as it is
  fetched, and the crawl drops the page's HTML right after, so a 20,000-page default crawl
  peaks at 630 MB instead of 1,948 MB. Stage 2, the per-crawl SQLite database, is under way:
  a saved crawl now keeps its database next to its report
  ([Storage](storage.md#the-crawl-database)); next, crawl data is read from it instead of
  memory (see the [design](superpowers/specs/2026-11-26-disk-backed-crawl-data-design.md) and
  the [stage 2 plan](superpowers/plans/2026-12-16-crawl-database-stage-2.md)).
- ✅ **List mode and a single-crawl CI gate** — `--list FILE` and `--from-sitemap` audit a set
  of URLs without following links, and `--fail-on SEVERITY` fails a `gocrawl crawl` on a chosen
  severity. See [List mode](configuration.md#list-mode).
- ✅ **External links and page resources** — `--check-external` checks outbound links and the
  images, scripts and stylesheets pages load: one `HEAD` per distinct URL, governed by the
  crawl's rate limit and robots.txt. See [the analyzer reference](analyzers.md#outbound-links-and-page-resources-opt-in).
- ✅ **Fetch the URL as written** — the crawl requests a URL with its trailing slash as written
  and keeps the slash-stripped form only as the dedup key. On a 2,000-page slash-canonical test
  site this halved the requests (4,006 to 2,006) and removed 2,000 `http-redirect` findings.

[sf]: https://www.screamingfrog.co.uk/seo-spider/

---

> Want to help, or have a check in mind? The analyzer interface is the extension point — see
> [CONTRIBUTING.md](../CONTRIBUTING.md). The README carries a short summary of this roadmap.
