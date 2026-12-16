# AGENTS.md

Guidance for AI coding agents working in this repository. `CLAUDE.md` imports this file, so
every agent reads the same rules. Human contributors: see [`CONTRIBUTING.md`](CONTRIBUTING.md).

## Before you finish

Run the checker and fix everything it reports:

```sh
make check
```

It runs what CI runs on the Go code: `gofmt`, `go mod verify`, `go vet`, `go build`,
`go test -race`, and golangci-lint. The tests include docs-drift checks (see
[Documentation](#documentation)), so a stale doc fails the check like a broken test does.

- Do not report a task as done while `make check` fails.
- Do not weaken a test or the lint config to make a failure go away. If you think a rule is
  wrong, say so to the person you are working with.
- Work on a branch and open a pull request. Never commit to or force-push `main`.
- Add a line under `## [Unreleased]` in `CHANGELOG.md` for every user-visible change.
- Never commit credentials, tokens, or crawl output of third-party sites that holds personal data.

## What gocrawl is

`gocrawl` is a free, open-source website crawler for **SEO** and **SEA** audits, written in
Go. It walks a website concurrently and runs a pipeline of pluggable **analyzers** over every
page — checking technical SEO, redirects, broken links, `robots.txt`, `sitemap.xml`
coverage, structured data, Core Web Vitals, AI-search readiness, and more — then writes a
JSON, CSV, or HTML report.

It ships as a single static binary (no runtime deps) and can also run as an MCP
(Model Context Protocol) server over stdio so agentic tools can drive crawls, or as a web
application (`gocrawl serve`) with a REST API and an embedded browser UI.

Module path: `github.com/Patience-dot-devl/gocrawl`. Requires Go 1.27+.

## The core design idea

**The crawl engine knows nothing about specific checks, and the checks never fetch the
crawl.** The two sides meet at a single interface, `analyze.Analyzer`. This seam is the whole
point of the project: new SEO/SEA/AI-search checks slot in as independent analyzers without
ever touching the engine.

Analyzers are **pure**: they read a `crawler.Result` and return `[]analyze.Issue`. They must
not fetch, mutate shared state, or print. (Exception: a few analyzers like `sitemap`, `geo`,
`wordpress`, and `shopify` are constructed with a `crawler.Fetcher` so they can pull a small
number of extra resources such as `sitemap.xml`, `llms.txt`, or `/products.json` — these still
emit Issues, never print. `runner.Run` hands them a fetcher wrapped by `Engine.Govern`, so those
extra fetches obey the crawl's rate limiter and robots.txt policy, `Crawl-delay` included.)

## Data flow

```
seed URL + config
  └─► config.Config ──► crawler.Options          (internal/config)
        └─► crawler.Engine.Crawl()               (internal/crawler)
              • concurrent fetch within scope, robots.txt (+ per-host Crawl-delay) + rate limiting,
                redirect capture, link extraction
              • per-page hook: streaming analyzers' AnalyzePage, then (if all stream) drop body + DOM
              └─► crawler.Result (pages, redirects, robots, URL index)
                    └─► analyze.Pipeline.Finish(result)  (internal/analyze + .../<name>)
                          • streaming analyzers' Finish; the others' Analyze; each emits []Issue
                          └─► report.Build(result, issues) ──► Report  (internal/report)
                                └─► JSON / CSV / HTML (file, stdout, MCP response, or web API response)
```

`runner.Run` (`internal/runner/runner.go`) is the **single orchestration point** used by the
CLI (`gocrawl crawl`), the MCP server, and the web API. It compiles config into
`crawler.Options`, builds the engine and analyzer registry, runs the crawl, runs the selected
analyzers, and hands everything to the report builder.

## Package map

| Package | Responsibility |
| --- | --- |
| `cmd/gocrawl` | CLI (Cobra): `crawl`, `presets` (list the report presets), `render` (re-emit a saved JSON report or stored crawl as HTML/CSV without recrawling), `history` / `compare` (list and diff stored crawls), `check-redirects`, `analyzers list`, `init`, `path`, `mcp`, `serve`, interactive mode. |
| `internal/config` | Layered config (defaults → YAML → env → flags) compiled into `crawler.Options`. |
| `internal/crawler` | Concurrent crawl engine, HTTP fetcher, robots.txt, URL normalization, scope rules, link extraction. Defines `Page`, `Link`, `Redirect`, `Result`, `Options`, `Fetcher`. |
| `internal/render` | Render-mode fetcher selection; headless rendering via chromedp (Core Web Vitals). |
| `internal/analyze` | The `Analyzer` interface, `Issue`/`Severity` types, `Registry`, and the `EachPage` helper. |
| `internal/analyze/schemaorg` | Shared JSON-LD parser: flattens a page's `ld+json` into an addressable node graph (`Node`, `Graph`, dotted paths, `@id` resolution). Not an analyzer — the same role `seaurl` plays for UTM parsing. |
| `internal/analyze/shopify` | Shopify detection, URL-template classification, per-template structured-data coverage, theme/app schema conflicts, variant modelling, and Shopify-specific crawl-hygiene checks. |
| `internal/analyze/<name>` | One package per analyzer (see below). |
| `internal/runner` | Wires engine + registry + report into `Run`; also `BuildRegistry` and `ListAnalyzers`. |
| `internal/sitemapgen` | Turns a finished crawl into a generated `sitemap.xml` and the site-map tree the HTML report draws. Pure transform, run by the runner as an optional side output. |
| `internal/store` | Persists crawl reports under `<root>/<host>/<timestamp>.json` and reads them back for `history`, `compare`, and `render`; a saved crawl's crawl database sits next to its report as `<timestamp>.db`. |
| `internal/crawldb` | The per-crawl SQLite database (stage 2 of the disk-backed crawl data design): schema, a batched single-goroutine writer, and readers. A leaf package with its own row types; `runner.WithCrawlDB` fills it from a crawl. |
| `internal/diff` | Compares two reports: new, resolved, and persisting issues plus summary and page-set deltas. Pure transform behind `compare`. |
| `internal/redirectcheck` | Verifies a redirect-rule CSV export against a live site and its `sitemap.xml`; backs `check-redirects` (see `docs/redirect-check.md`). |
| `internal/repocheck` | Test-only package: checks that docs, `AGENTS.md`, and the code agree (analyzer sections, package map, CLI commands, relative links, docs frontmatter and index). |
| `internal/jsonopts` | The `encoding/json/v2` decode options: strict v2 defaults for gocrawl's own data, and `Crawled` (v1-style leniency) for JSON taken from crawled pages. |
| `internal/htmlarchive` | Opt-in `--save-html`: saves each crawled HTML page (gzipped, with a JSONL index and a manifest) from the per-page hook, before the crawl drops it. |
| `internal/atomicfile` | Atomic file writes (temp file + rename) so a failed overwrite never corrupts a previous artifact. |
| `internal/report` | Builds the `Report` and serializes it (JSON, CSV, HTML, and the styled `audit` HTML / `pdf` report); issue explanations and the audit's grouping and scoring live here. |
| `internal/preset` | Report presets (`seo`, `geo`, `site-health`, `sea`, `full`): the analyzers and opt-in modes each audit runs, and the sections the audit report groups and scores findings in. `Resolve` applies a config's preset before explicit flags. |
| `internal/mcpserver` | Exposes `crawl`, `audit` (preset crawl → report files + compact summary), `list_presets` and `list_analyzers` over MCP. |
| `internal/crawlrequest` | Maps a user-facing crawl request onto `config.Config`; the mapping shared by the MCP `crawl` tool and the web API. |
| `internal/webserver` | REST API (start/poll/cancel/export crawls) plus the embedded web UI (built from `web/`, see `docs/web.md`). |

## The analyzer seam

Every check implements:

```go
type Analyzer interface {
    Name() string
    Description() string
    Analyze(ctx context.Context, result *crawler.Result) []Issue
}
```

The `Registry` holds analyzers in **registration order** (set in `runner.BuildRegistry`,
`internal/runner/runner.go`) and `Select(enabled, disabled)` decides which run for a given
crawl. For per-page checks, use `analyze.EachPage(result, fn)`.

### Streaming analyzers (`analyze.PageAnalyzer`)

A check that also implements the two-phase `analyze.PageAnalyzer` runs **during** the crawl:

```go
type PageAnalyzer interface {
    Analyzer
    AnalyzePage(ctx context.Context, p *crawler.Page) (issues []Issue, facts any)
    Finish(ctx context.Context, result *crawler.Result, facts Facts) []Issue
}
```

- `AnalyzePage` runs once per page, in the crawl worker that fetched it, while its `Body`,
  `RawBody` and `Doc` are in memory, concurrently with other pages. It sees only that page: it
  must not look up other pages, since the crawl is still running. It returns the page's issues
  and a small facts value for `Finish` (nil if none) and keeps no reference to the page.
- `Finish` runs once after the crawl with every page's metadata and links (`IsHTML()`, `Title`,
  status, redirects, `Links`) and the facts per page, but no bodies or DOMs. Cross-page checks
  go here.
- `Analyze` delegates to `analyze.RunPages(ctx, a, result)`, so both paths give the same issues.
  Add `var _ analyze.PageAnalyzer = Analyzer{}` to keep the build honest.

`runner.Run` builds an `analyze.Pipeline` from the selected analyzers and installs its `OnPage`
as the crawl's per-page hook. When **every** selected analyzer streams, the crawl drops each
page's body and DOM right after the hook (`crawler.Options.DropBodies`); one non-streaming
analyzer keeps them all. Issues come out in registry order, then crawl order, as before.
Every registered analyzer streams, so a crawl drops page bodies unless a plain `Analyzer` is
added. A cross-page check keeps what it needs per page as facts (word counts, content hashes,
hreflang clusters, `amphtml` and `next`/`prev` hrefs, canonical URLs, the resources a page
loads, consent, landing-page and CMS signals) and does its lookups in `Finish`. A check whose
per-page findings followed site-wide ones (`amp`, `pagination`, `landing`, `geo`, `shopify`,
`wordpress`) keeps them as facts and emits everything from `Finish` in crawl order; one that
added to a crawl-wide accumulator (`structured`) records its additions per page and replays
them in crawl order. Stage 2 moves this data into a per-crawl SQLite database
(`internal/crawldb`; design in `docs/superpowers/specs/`, streaming analysis and a crawl
database, and the step-by-step plan in `docs/superpowers/plans/`). Its first step writes the
database next to a saved crawl's report; analyzers never see it. `runner.TestRunStreamingMatchesBatchAnalysis` checks every streaming analyzer
gives the same issues streamed, with bodies dropped, as analyzed after the crawl (and
`TestStreamingMatchesBatchOnOneCrawl` byte for byte on one crawl); add a new one to
`streamingAnalyzers` there and make its fixture trip it.

`Issue` carries `Analyzer`, `URL`, `Severity` (`info` / `warning` / `error`), a stable
`Code` string, a human `Message`, and optional `Data`. Keep `Code` values stable — they are
part of the report contract and have explanations in `internal/report/explanations.go`.

Registered analyzers (in order): `seo`, `redirects` (pkg `httpx`), `links`, `robots` (pkg
`robotscheck`), `sitemap`, `structured`, `perf`, `images`, `urls`, `security`, `pagination`,
`hreflang`, `amp`, `duplicates`, `content`, `botwall` (CAPTCHA / bot-challenge detection),
the CMS-specific `wordpress` and `shopify`, the SEA analyzers `utm` / `tracking` / `datalayer` / `landing` /
`consent`, the AI-search analyzers `aeo` (Answer Engine Optimization) / `geo` (Generative
Engine Optimization), and `extract` (custom extraction: the user's own CSS / regex rules, idle
without rules). `seaurl` is a shared UTM-parsing helper and `schemaorg` a shared JSON-LD
parser, **not** analyzers.

`extract`'s values are report data, not findings: `AnalyzePage` returns them as one carrier
issue per page (`extract.CodeValues`), and `runner.Run` moves those into `Report.Extractions`
with `extract.Split` straight after `Pipeline.Finish`, before the site-wide rollup and the
summary. Only its `required` / `forbidden` assertions stay in the issue list.

`consent` leans on a property of the crawl rather than on markup alone: gocrawl never clicks a
consent banner, so every page it fetches is a pre-consent visit, and any tracking cookie or
beacon it observes was served without consent. Under `--render headless` it reads the
browser's real cookie jar (`Page.Render.Cookies`, captured via CDP) and the outbound requests
the render saw; in raw mode it degrades to `Set-Cookie` headers and says so in each finding's
`source` field.

Note: the analyzer's registered `Name()` can differ from its package name (e.g. package
`httpx` registers as `redirects`, package `robotscheck` registers as `robots`).

### Opt-in analyzer modes

`BuildRegistry(fetcher, opts)` takes a `runner.RegistryOptions`. Each field turns on checks
that are off by default, applied to the relevant analyzers via functional options; the zero
value leaves all of them off. When adding another opt-in mode, add a field here rather than
another positional bool. One field breaks the "off by default" rule: `IgnoreExternalTagging`
(`--ignore-external-tagging`) suppresses the `utm` analyzer's tagging-quality warnings for
external links and is on by default in config, so the struct's zero value is not the CLI
default.

- **`Specialized`** — deeper, more aggressive checks: `wordpress` security probes, the Shopify
  `/products.json` probe, `aeo` answer-lead, `geo` quotable-density. Surfaced as `--specialized`
  / `specialized` in MCP.
- **`SecurityAudit`** — the `security` analyzer's audit pass: TLS and certificate inspection,
  `Set-Cookie` attribute hygiene, and response-header policy. Unlike the WordPress probes it
  is passive (no extra fetches); it reads `crawler.Page.TLS`, captured by `HTTPFetcher` from
  the handshake and nil in headless render mode. Its findings are host-wide server
  configuration, so the audit aggregates them per host instead of emitting per page.
  Surfaced as `--security-audit` / `security_audit` in MCP.
- **`CheckExternal`** — the `links` analyzer's check of outbound links and the images, scripts
  and stylesheets pages load (`links.WithExternalCheck`). Unlike the other modes it sends
  requests to other sites: one `HEAD` per distinct URL through the governed fetcher, so the rate
  limiter, robots.txt and credential scoping apply. Surfaced as `--check-external` /
  `analyzers.check_external`; not yet in MCP or the web API.

## Adding an analyzer

1. Create a package under `internal/analyze/<yourcheck>/`.
2. Implement `analyze.PageAnalyzer` (above), so the check streams. Plain `Analyzer` still works,
   but keeps every page's body and DOM in memory until the crawl ends.
3. Register it in `runner.BuildRegistry`.
4. Add a unit test with an HTML fixture under `testdata/`.

No engine changes needed. This is exactly how the SEA and AI-search analyzers were added.

## Report presets and the Claude Code plugin

A preset (`internal/preset`) names the analyzers an audit runs and the sections its styled
report scores. When you add an analyzer, also add it to a section of the `full` preset (a test
fails until you do) and to any other preset it belongs in. Each preset may name an analyzer in
one section only. The `audit` / `pdf` formats, scoring and template are in `internal/report`
(`audit.go`, `audit.html.tmpl`); `docs/presets.md` documents the scoring weights, so keep them
in sync.

`.claude-plugin/marketplace.json` and `plugins/gocrawl/` make this repository a Claude Code
plugin marketplace: the plugin registers `gocrawl mcp` and ships the `site-report` skill, which
turns a one-line prompt into a finished report. The skill must only ever drive gocrawl (MCP
`audit` tool or CLI), installing gocrawl when it's missing, and never crawl or scrape a site by
other means. Validate changes with `claude plugin validate ./plugins/gocrawl` and
`claude plugin validate ./`.

## Build, test, lint

```sh
make build    # go build -o gocrawl ./cmd/gocrawl
make test     # go test ./...
make vet      # go vet ./...
make lint     # golangci-lint run (pinned to CI's version)
make check    # everything CI runs on Go code, in one command; run before finishing
make docs     # regenerate docs frontmatter links and the docs/README.md index
make dev      # gocrawl serve + Vite dev server with hot reload (frontend work, needs npm)
make docker   # build the container image from the Dockerfile
make run      # build + crawl https://example.com --depth 1
```

CI (`.github/workflows/ci.yml`) runs `go mod verify`, `go vet`, `go build`,
`go test -race`, and golangci-lint on every push/PR to `main`; `make check` runs the same
steps locally, plus a `gofmt` check. CI also lints and builds `web/` and builds the Docker
image, and runs the Go tests on Windows and macOS, which `make check` does not. The headless-browser
tests skip on a machine without a working Chromium, but the Linux CI job lifts Ubuntu's AppArmor
user-namespace restriction so Chrome's sandbox starts, and fails if they skip. golangci-lint enables `errcheck`, `govet`,
`ineffassign`, `staticcheck`, `unused`, `misspell` (errcheck is relaxed in `_test.go` files).

## Conventions

- Keep analyzers focused and side-effect free; emit `analyze.Issue` values rather than
  printing.
- Add tests for new behavior, with HTML fixtures under the analyzer's `testdata/`.
- Crawl scope (depth, page cap, include/exclude regex, subdomains, rate limiting, robots
  compliance, follow-external, follow-nofollow, max duration) is all configurable; the engine
  bounds the walk with a fixed-size worker pool pulling from a FIFO frontier queue (bounding
  goroutines by `Concurrency` regardless of frontier size, and giving a true breadth-first
  traversal) and a `golang.org/x/time/rate` limiter.
- Headless rendering (`--render headless`) uses chromedp and needs a Chromium browser
  installed; raw-HTML crawling is the default and needs nothing extra.

## Documentation

Full reference docs live in `docs/` (start at `docs/README.md`): configuration, analyzers
(with every issue code), output formats, MCP server, architecture, and roadmap. `README.md`
is the user-facing entry point. Update the relevant doc when you change behavior or add an
analyzer.

Tests enforce the parts of the docs that drift most:

- every issue code with an explanation in `internal/report/explanations.go` appears in
  `docs/analyzers.md` (`internal/report`);
- every registered analyzer has a `## \`<name>\`` section in `docs/analyzers.md` and is
  named in `README.md` and this file; every top-level `internal/` package is in the package
  map above; every CLI command is named in the `cmd/gocrawl` row; and every relative Markdown
  link resolves, including its `#fragment`, checked against the target's headings as GitHub
  slugs them (`internal/repocheck`);
- a document under `docs/` whose content changed since `origin/main` has a newer `updated`
  date, or keeps a date that is already today's (`TestDocsUpdatedBumped`; set
  `GOCRAWL_DOCS_BASE` to compare with another ref; it skips without git history, so CI's Linux
  job checks out the full history and sets `GOCRAWL_DOCS_REQUIRE_BASE` to fail instead);
- no tracked text file holds something that looks like a credential (`TestNoSecrets`). Mark
  a false positive with `repocheck:allow-secret` on its line.

`docs/superpowers/` holds dated design specs and plans. They are a historical record: do not
rewrite them to match today's code, and the link check skips them.

### Docs frontmatter

Every document under `docs/` (except the `docs/README.md` index) starts with frontmatter, in
the scheme the conductor-playground repository uses, minus its client-specific keys:

```yaml
---
id: "analyzers"                  # unique, permanent; reference docs use the file stem
title: "Analyzers"               # the link text in the index
scope: "What each analyzer checks, with every issue code"   # the index's "What's in it"
topic: "reference"               # reference | spec | plan | findings (must match the folder)
status: "current"                # current | superseded | archived
superseded_by: []                # set exactly when status is superseded
updated: 2026-10-12              # YYYY-MM-DD; bump it when you change the content (a test checks)
depends_on: ["output.md"]        # generated: links to other docs/ documents
sources: ["../internal/runner/runner.go"]   # generated: links to anything else in the repo
---
```

- `depends_on` and `sources` are derived from the links in the body; don't edit them by
  hand. `make docs` rewrites them and regenerates the index in `docs/README.md` (between the
  `index:start` / `index:end` markers). The tests fail when either is stale.
- Values are a small YAML subset (strings, dates, flow `[a, b]` or `- item` block lists), so
  Obsidian's Properties panel can edit them.
- A new reference doc also needs its `id` in `referenceOrder` in
  `internal/repocheck/docs_test.go`, which sets the index's reading order.
- Implemented specs and plans are `archived`. A spec still waiting to be built, or findings
  with open items, stay `current`.
