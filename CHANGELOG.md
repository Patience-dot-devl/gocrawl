# Changelog

All notable changes to `gocrawl` are documented here. The format is based on
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project adheres to
[Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- A saved crawl (`gocrawl crawl --save`, or **Save** in the web UI) also keeps a crawl
  database: a SQLite file next to the JSON report (`<store>/<host>/<timestamp>.db`) with one
  row per page (status, depth, timing, title, meta description, canonical, indexability, word
  count, content hash, inbound links), its redirects and links, the report's issues and the
  crawl's settings, without credentials. It is written while the crawl runs and can be opened
  with any SQLite client. The JSON report is unchanged and stays the format `history`,
  `compare` and `render` read. This is the first step of the crawl database (stage 2 of the
  disk-backed crawl data work); the stripped binary grows by about 4 MB (19.3 MB to 23.3 MB)
  for the pure-Go SQLite driver.
- Custom extraction: the new `extract` analyzer runs your own CSS-selector and regex rules
  (`extract.rules` in YAML, `--extract NAME=KIND:EXPR` on the CLI) on every 2xx HTML page. The
  values appear per URL in a new `extractions` field of the JSON report, an Extraction tab in
  the HTML report, and a wide CSV written with `--extract-csv` (also on `gocrawl render`). A
  rule marked `required` or `forbidden` reports `extract-missing` / `extract-forbidden` on
  pages where it finds nothing / something. XPath, and rules in the MCP server and web API,
  come later.

### Changed

- `shopify-flat-variant-product` is now one site-wide finding with `pages`, `examples`, the
  largest `variants` count and the sorted `sources`, counted once per canonical product.
  Shopify's own `| structured_data` filter makes it true of every product page, so it used to
  repeat once per product. `gocrawl compare` against an earlier report re-keys it once.
- `botwall-captcha-widget` is now one site-wide finding with `pages` and `examples`, instead of
  one per page for a sitewide newsletter or contact form.
- A stub `ItemList` (no `itemListElement`) is reported once for the site under
  `structured-missing-required`, instead of on every collection page.
- `structured-unresolved-id` resolves `@id` references across the whole crawl: an
  `Organization` declared on the homepage and referenced from other pages is no longer reported
  on each of them.
- Rewrote the explanations of `structured-missing-required`, `structured-missing-merchant`,
  `shopify-flat-variant-product`, `structured-none` and the four `structured-*-candidate` codes
  so each says what to change and, on Shopify, where.
- `docs/configuration.md` explains how to reach product pages on a large store with
  `--from-sitemap --include '/products/'` or a `/collections/all` seed, and the specialized
  checks' description and the example config now name the Shopify `/products.json` probe.
- The Claude Code plugin's version now follows the gocrawl release (`1.0.0-beta.4`), so Claude
  Code offers the update; it stayed pinned at `0.1.0` before. The release steps in
  `CONTRIBUTING.md` now include bumping it.
- The `site-report` skill no longer suggests the Docker `latest` tag, which doesn't exist while
  every release is a pre-release.
- Documentation brought up to date with the code: every config key has a `GOCRAWL_*`
  environment variable (the configuration guide said only some did); `--save` / `--store-dir`
  are in the options table; the `audit` and `pdf` formats, the MCP `audit` / `list_presets`
  tools and the beta.4 features are in the README, architecture guide and roadmap; the issue
  codes in the output and MCP examples are the real ones; the Docker examples use a version
  tag; and a dozen smaller corrections to the analyzer, MCP, web API and redirect-check
  references.

### Fixed

- `structured-video-candidate` no longer fires on decorative video (an autoplaying muted hero
  clip or a loop without controls, a background YouTube/Vimeo embed), and names the video by its
  source or poster instead of the word "video".
- `structured-article-candidate` no longer picks a product card wrapped in `<article>` (a
  shoppable blog post with a headline still counts), and a
  `<time>` in a sitewide announcement bar no longer counts as the article's date.
- `shopify-single-offer-range` was silent on Dawn and most modern themes, which emit no
  `ProductJson` script. It now also reads Dawn's variant-picker JSON and the ShopifyAnalytics
  product data Shopify adds to every storefront, and names the source in `price_source`.
- `shopify-schema-client-injected` no longer fires on `/pages/*` and policy pages; it checks
  product, collection and article pages, the ones SEO apps write schema for.
- `shopify-indexable-facet` now also flags a sorted or filtered collection canonicalised to a
  different collection or to a URL that keeps a facet parameter, and gives
  `canonical_should_be`.
- `shopify-schema-app-conflict` now sees SEO apps outside its built-in list when their JSON-LD
  sits in a Shopify app block. Such an app is named by its extension handle, one source per
  extension UUID, so one app's several extensions never conflict with each other.
- A reCAPTCHA protecting a sitewide newsletter form no longer reads as a bot wall
  (`botwall-challenge`) on short pages such as policy pages.

### Security

- Build with Go 1.27.5 and `golang.org/x/net` v0.64.0, which fix GO-2026-7037, -7038, -7039,
  -7049, -7051 and -7052 in `net/http`, HTTP/2, `mime/multipart` and `encoding/json`.

## [1.0.0-beta.4] - 2026-12-09

### Added

- Report presets: `--preset seo|geo|site-health|sea|full` (`preset` in YAML, `preset` on the MCP
  `crawl` tool and the web API) runs a ready-made audit. Each preset picks its analyzers and
  opt-in checks, such as the specialized AI-search checks for `geo` and the security audit for
  `site-health`. An explicit `--analyzers` or other flag still overrides the preset.
  `gocrawl presets` lists them. The JSON report records the `preset` and the `analyzers` that
  ran.
- Two styled report formats: `--format audit` writes a self-contained, print-ready HTML audit
  with an overall score and grade, an executive summary, top priorities, one scored section per
  area with fixes, and a methodology appendix. `--format pdf` prints the same report to PDF
  through headless Chrome/Chromium. Both work from `gocrawl render` too, and `render --preset`
  redraws a saved crawl as another preset's report. The web API's export accepts
  `format=audit|pdf`.
- MCP tools `audit` (run a preset and write the audit HTML/PDF/JSON under
  `~/.gocrawl/reports`, returning file paths and a compact score summary) and `list_presets`.
  `gocrawl mcp --reports-dir` moves the output directory.
- A Claude Code plugin in this repository (`/plugin install gocrawl --marketplace
  Patience-dot-devl/gocrawl`). It registers the gocrawl MCP server and adds a `site-report`
  skill that turns one prompt into a finished SEO, GEO, site-health or SEA report as an artifact
  or PDF. If gocrawl isn't installed, the skill installs it. It runs everything through gocrawl
  and never writes a crawler of its own.
- `gocrawl crawl --save-html DIR` (`output.save_html`) saves the HTML of every crawled page,
  gzipped with a JSONL index and a manifest, while the crawl runs, so it can be read or
  analyzed again later without recrawling. Cookie values in saved `Set-Cookie` headers are
  redacted. See [`docs/output.md`](docs/output.md#saved-html).

### Changed

- `docs/mcp.md` no longer claims the MCP `crawl` tool falls back to raw fetching for
  `render: "headless"`: it renders headlessly, needs a Chromium-class browser on the server's
  machine, and refuses Basic Auth, cookies and custom headers in that mode.

- Analyzers can now run while the crawl runs: each page is analyzed as soon as it is fetched,
  and when every selected analyzer works this way the page's HTML and parsed DOM are dropped
  right away instead of being held until the crawl ends. Every analyzer works this way now, so
  a default crawl uses far less memory: a 20,000-page crawl peaked at 630 MB instead of
  1,948 MB, and finished in 14.2 s instead of 15.7 s, with identical findings. Findings and
  their order are unchanged.

## [1.0.0-beta.3] - 2026-11-26

### Added

- `--check-external` (`analyzers.check_external`) checks outbound links and the images, scripts
  and stylesheets pages load, which the crawl never fetched: one `HEAD` per distinct URL (a
  `GET` if the server rejects `HEAD`), through the crawl's rate limiter and each host's
  robots.txt. Broken ones are reported once per URL with how many pages use them, as the new
  `link-external-broken` (warning) and `resource-broken` (error), plus a
  `link-external-summary`. 401, 403, 429 and 999 count as bot refusals, not broken links. Off by
  default, since it sends requests to other sites.
- Release configuration for a Homebrew cask and a Scoop manifest. Releases publish them once
  the tap and bucket repositories and the `TAP_GITHUB_TOKEN` secret exist (see
  CONTRIBUTING.md); until then they are skipped.
- List mode for `gocrawl crawl`: `--list FILE` (`crawl.urls`) crawls exactly the URLs in a file
  (or stdin with `-`) and `--from-sitemap` (`crawl.from_sitemap`) exactly the URLs in the
  site's sitemap, following no links from them, for example to audit a set of ad landing pages.
  Scope, robots.txt and `--max-pages` still apply, and a report note says how many listed URLs
  were skipped.
- `gocrawl crawl --fail-on error|warning|info` (`output.fail_on`) exits with a non-zero status,
  after writing the report, when it found an issue at or above that severity: a CI gate on a
  single crawl.

- `gocrawl serve` requires an auth token when it listens on a non-loopback address, which
  includes the container image. Pass one with `--auth-token` or `GOCRAWL_AUTH_TOKEN`, or the
  server generates one and prints a link carrying it. Browsers open that link once and get an
  `HttpOnly` session cookie; API clients send `Authorization: Bearer <token>`. `--no-auth` keeps
  the old open behaviour for servers behind an authenticating proxy. **Breaking for
  non-loopback API clients and container users:** requests without the token now get `401`.
- A crashing analyzer no longer loses the crawl: gocrawl keeps every other analyzer's findings
  and reports the crash as the new `analyzer-panic` error.
- Fuzz tests for link resolution, robots.txt handling, the JSON-LD parser and the redirect-rule
  CSV parser.
- CI runs the Go tests on Windows and macOS as well as Linux.

### Changed

- An `info` finding that is the same on at least 10 pages and at least half of a host's HTML
  pages is reported once for the host instead of on every page. The single finding names the
  host's root URL, says how many pages had it, and lists up to 10 examples under
  `data.site_wide`; it appears under **Site-wide issues** in the HTML site map. On a 20,000-page
  test site this took the report from 237,152 issues (129 MB) to 100,018 (64 MB). Warnings,
  errors and findings with per-page data (link counts, response times) are still listed per
  page. `--per-page-info` (`output.per_page_info`) restores the old output. `gocrawl compare`
  against a crawl saved before this change shows the per-page lines as resolved and the
  grouped ones as new.

### Fixed

- Releases from a pre-release tag (`v1.0.0-beta.3`) are marked as pre-releases on GitHub.
  1.0.0-beta.1 and 1.0.0-beta.2 were published as normal releases, so the Releases page showed a
  beta as "Latest".

- The crawl fetches a URL with its trailing slash as written, keeping the slash-stripped form
  only to tell `/a` and `/a/` apart as one page. It used to request the stripped form, so a
  slash-canonical site (WordPress) answered every page with a redirect: twice the requests and
  an `http-redirect` finding per page. On a 2,000-page test site, requests went from 4,006 to
  2,006 and `http-redirect` findings from 2,000 to 0. robots.txt is now checked against the
  path actually requested, so `Disallow: /private/` keeps the crawl from requesting
  `/private`, which it used to do.

- A link ending in several slashes (`/a//`) or carrying a space in its query string no longer
  gets an unstable index key, which could fetch and report the same page more than once; the
  space is sent as `%20`, as browsers do. A link with a malformed authority such as `//:0:` is
  ignored instead of queued for a fetch that could only fail.
- On Windows, a broken header-profiles folder (a file where the folder should be) made the web
  API answer `404` with the OS error, which quoted the folder's full path, and list no
  profiles. It now answers with the same fixed `500` message as on Linux and macOS.
- `make lint` and `make check` build golangci-lint with this repo's Go toolchain, so they no
  longer fail with "the Go language version used to build golangci-lint is lower than the
  targeted Go version" when the local Go is older.
- The roadmap lists what has shipped since it was last updated (web UI, container image,
  authenticated crawling, sitemap generation, redirect checks) and the plans from the November
  2026 review.

## [1.0.0-beta.2] - 2026-11-16

### Added

- `structured` ranks missing structured data by fix: the new `structured-opportunity` finding
  groups the pages that earn no rich result by URL section, schema.org type, and gap (no
  markup, or markup missing a required field), scores each group from the type, page count,
  and internal links, and names up to five example pages. The top 20 groups are reported.
- A container image: the new `Dockerfile` builds the web UI and a static binary on a distroless base, and each release publishes it for linux/amd64 and linux/arm64 to `ghcr.io/patience-dot-devl/gocrawl` (`make docker` builds it locally). It runs `gocrawl serve` on port 8080; see the Web UI guide for the volume and for publishing the port on loopback.
- `make dev` runs `gocrawl serve` and the Vite dev server together for frontend work with hot reload, and `make build` now warns when it embeds only the placeholder web UI.

### Changed

- With `respect_robots` on (the default), the crawl obeys each host's robots.txt `Crawl-delay`, capped at 60 seconds. Analyzer fetches through the governed fetcher (sitemap, `llms.txt`, the `--specialized` probes) obey it too.
- gocrawl now decodes JSON with `encoding/json/v2`. Web API request bodies are stricter: field
  names must match exactly (`url`, not `URL`), and a repeated key, invalid UTF-8, or data after
  the JSON value is refused with `400`. JSON taken from crawled pages (JSON-LD, dataLayer,
  Shopify and WordPress endpoints) is still read as leniently as before. Report output is
  unchanged, and a new golden test locks its bytes.

### Fixed

- `gocrawl --version` now reports the version you installed. A binary from `go install ...@<version>` printed a hard-coded `0.8.0` for every release since v0.8.0; it now reads the module version Go embeds in the binary. Release archives and the container image are unchanged (they already set the version at build time), and a local build without one reports its Git pseudo-version or `dev`.
- A sitemap candidate that cannot be fetched (network error, 5xx, or refused by robots.txt) is now reported as the new `sitemap-unreachable` warning instead of `sitemap-missing`, so a network blip no longer reports "no sitemap".
- A host with a long robots.txt `Crawl-delay` no longer holds every crawl worker: while one
  worker waits on that host, the others crawl other hosts' pages first. A page handed back by a
  pause after its wait no longer waits a second time.
- `structured-opportunity` no longer lists a canonical page as missing markup that it has: when
  the canonical page was crawled, a duplicate URL that points at it (a variant without the
  Product block, say) adds nothing to the ranking.
- The noindex check shared by `structured`, `shopify` and now `wordpress` matches the meta name
  in any case, so `<meta name="Robots" content="noindex">` counts.
- `POST /api/crawls/{id}/resume` refuses data after the JSON value with `400`, as the other
  web API endpoints and the docs already said.
- `make dev` runs in a POSIX shell, so it works with macOS's bash 3.2, which has no `wait -n`.
  `make build` also warns when the embedded web UI is older than `web/`.
- The release workflow publishes the container image only after the GitHub release succeeds,
  and CI builds the image for linux/arm64 as well as linux/amd64.

### Security

- Upgraded the Go toolchain (1.27.3 → 1.27.4) to clear a `govulncheck` finding in the
  standard library's `net/http`.

## [1.0.0-beta.1] - 2026-10-14

### Added

- Pause, Resume crawl and Stop crawl buttons in the web UI. When a crawl pauses itself because the site keeps rate limiting it, the UI explains why, shows the server's Retry-After, and offers to resume at half the current rate.
- Web UI: a Redirects view to upload a redirect-rule CSV, follow the check's progress, filter
  the results by verdict and scope, and export them as CSV.
- Web UI: a Compare view (both crawls' tapes, summary deltas, new, resolved and persisting
  issues, added and removed pages), plus compare checkboxes and **Import report…** on the
  Crawls list.
- Web UI: **Log in with browser…** in the New crawl form captures a real browser login (SSO, two-factor and CAPTCHAs work) and crawls with it, showing only cookie names, count and expiry, and excluding logout links by default.
- Web UI: a Settings view (theme, crawl defaults, header profiles, store folder), and the New crawl form gains a request timeout, nofollow following, query-string stripping, the 429/503 slow-down toggle, a bearer token and a header-profile dropdown, pre-filled from saved defaults with **Save as defaults**.
- Pause and resume crawls through the web API (`POST /api/crawls/{id}/pause`, `POST /api/crawls/{id}/resume` with an optional new `rate`, job status `paused`). Web crawls pause themselves after sustained 429/503 responses and report the server's `Retry-After`, and `max_duration` now counts only active time, so a paused crawl doesn't use up its budget.
- The web UI shows a running crawl live: the crawl tape, pages fetched against the sitemap, queue, elapsed time, request rate and the last pages fetched. The New crawl form previews the sitemap and offers to raise a page budget below it, finished reports open with the tape and sitemap coverage, and the Crawls list shows a small tape and sitemap coverage per crawl.
- Live crawl progress in the web API: `GET /api/crawls/{id}` returns a `progress` object (phase, pages against the site's sitemap, rate, recent 429/503s, and a per-page status tape sliced with `?tape_from=N`), and `POST /api/sitemap-preview` finds a site's sitemap before crawling. Every crawl now reads the sitemap once up front, reports `coverage.sitemap_total` / `sitemap_fetched`, saves the per-page tape in `coverage.tape` / `tape_off`, and adds a note when the page budget is below the sitemap total.
- Crawl requests (web API and MCP `crawl` tool) accept `strip_query`, `adaptive_delay`, `follow_nofollow`, `timeout` and `bearer_token`; the CLI gains `--bearer-token` (`crawl.bearer_token`), and the web API gains `GET`/`PUT /api/settings` (stored in `~/.gocrawl/gui.json`, never with secrets) and `/api/header-profiles` to manage header profiles.
- Web API: interactive browser login. `POST /api/login-sessions` opens a visible Chromium window in a throwaway profile, `…/capture` keeps the seed host's cookies (HttpOnly included) in memory for an hour, and `POST /api/crawls` accepts `login_session` to crawl with them.
- Web API: `GET /api/compare` diffs two crawls (crawl IDs, a host, or `latest`, as
  `gocrawl compare` takes them), and `POST /api/reports/import` saves an uploaded JSON report
  to the crawl store.
- Web API: redirect-rule checks run as background jobs under `/api/redirect-checks`: upload
  the CSV, poll progress, cancel, and export the result CSV. It is the same check as
  `gocrawl check-redirects`.
- Every document under `docs/` carries frontmatter (`id`, `title`, `scope`, `topic`,
  `status`, `superseded_by`, `updated`, `depends_on`, `sources`), following the scheme used in
  conductor-playground. The index in `docs/README.md` is generated from it by `make docs` and
  now lists the design specs, plans, and findings with their status. Tests fail when a
  document's frontmatter is invalid, its `depends_on` / `sources` no longer match its links,
  or the index is stale.
- `make check` runs everything CI runs on the Go code in one command. New tests in
  `internal/repocheck` and `internal/report` fail when the docs drift from the code: an
  undocumented issue code or analyzer, a missing package or CLI command in `AGENTS.md`, or a
  broken relative Markdown link.
- A pull request template with the contribution checklist.

### Changed

- `--max-duration` now counts only active crawl time, so paused time doesn't use up the budget. Previously it enforced a wall-clock limit via an outer context deadline; now only the `max_duration` flag sets `coverage.duration_limit_reached`.
- The web UI has a new look: dark by default (light and system themes are built in), a
  left navigation rail, bundled Atkinson Hyperlegible fonts, HTTP-status colors, and green,
  yellow, and red crawl controls. Cancel is now Stop crawl. `npm run lint` in `web/` also
  checks every color pair against WCAG 2.2 AA.
- In the web UI, the navigation entry and address for saved crawls changed from History
  (`#/history`) to Crawls (`#/crawls`); `#/history` still opens it. The navigation also lists
  Compare, Redirects, and Settings.
- Agent instructions moved from `CLAUDE.md` to `AGENTS.md`, so every coding agent reads the
  same file. `CLAUDE.md` now only imports it.

### Fixed

- Web API and MCP: a seed URL that can't be parsed is refused with a fixed message instead of echoing its password, a missing header profile reads `header profile "x" not found` instead of quoting its file path, the settings, header-profile and saved-crawl errors no longer name filesystem paths, and shutting the server down (`gocrawl serve`) now cancels running and paused crawls and redirect checks so their headless browsers close.
- `docs/analyzers.md` now lists the `http-body-truncated` and `sitemap-truncated` codes.
- Web UI and API: a failed or late Stop crawl no longer replaces the report, Stop crawl asks in an in-app dialog, `GET /api/crawls/{id}` and the export answer an unknown id with a fixed `crawl not found` (no store path), report counts are singular or plural with thousands separators, the coverage notice uses UI wording, and the crawl form's fields have names.
- Web UI accessibility and layout pass: the issue table draws 100 rows at a time (**Show 100 more**), so a crawl with thousands of issues stays responsive; Pause and Resume crawl keep keyboard focus; review checkboxes are 24px targets; each view sets the page title; a skip link, moved focus after a view change, field hints tied to their fields, and named form controls; the tape, legend and phase dots stay visible in Windows High Contrast; readable redirect result columns, a Crawls table that fits at 1200px, and clearer wording in the redirect, Settings, paused and coverage views.

## [0.10.0] - 2026-10-12

### Changed

- **Go 1.27 is now required to build from source.** `chromedp` v0.19 (from v0.16) and
  `cdproto` v0.157.6 need it. `chromedp` replaced its API with typed commands, generic
  actions, and event iterators, so the headless renderer was ported to it. Rendering output
  is unchanged.

### Security

- Upgraded `golang.org/x/net` (v0.59.0 → v0.61.0) and the Go toolchain (1.26.6 → 1.27.2),
  clearing `govulncheck` findings GO-2026-6612, GO-2026-6613, and GO-2026-6617.

## [0.9.0] - 2026-09-28

### Added

- **Custom request headers (`--header`, `--header-file`, `--header-profile`).** Sites that
  let a known crawler past their bot protection by agreed-upon headers (Shopify's crawler
  access signatures, header-based access tokens) had no way to be crawled, since gocrawl
  could only send a `Cookie` header and Basic Auth. Headers come from three sources, merged
  profile → file → inline with later sources winning by name: `--header "Name: value"`
  (repeatable), `--header-file <path>` (one `Name: value` per line, `#` comments), and
  `--header-profile <name>` (resolved to `~/.gocrawl/headers/<name>.headers`). Custom headers
  are treated as credentials: scoped and leak-guarded exactly like `--cookie` and
  `--basic-auth` (seed host plus subdomains only, no scheme downgrade, re-checked on every
  redirect hop and applied the same way to the robots.txt and analyzer fetchers) and rejected
  under `--render headless`. Headers the HTTP client manages (`Host`, `Content-Length`,
  `Accept-Encoding`, hop-by-hop headers) or that have their own option (`Cookie`,
  `User-Agent`) are refused, as is `Authorization` combined with `--basic-auth`; names and
  values are validated as HTTP field syntax, ruling out CR/LF injection. Exposed in the CLI,
  config/YAML/env, interactive menu, MCP, web API and the web UI's crawl form. The MCP `crawl`
  tool and web API accept inline `headers` and a `header_profile` name but not a file path,
  so a caller cannot make gocrawl read an arbitrary local file and send it to a host of their
  choosing.

### Fixed

- **`redirects` analyzer files findings under the served URL.** `http-client-error`,
  `http-server-error`, `http-body-truncated`, `http-slow-response`, and `http-mixed-content`
  on a page reached through a redirect were attributed to the requested URL; they now use the
  final URL like every other per-page analyzer. The redirect codes themselves still sit on
  the requested URL. Saved reports compared with `gocrawl compare` will show these findings
  as moved, once.
- **robots.txt fetched once per host.** Concurrent workers reaching a new host all fetched
  its robots.txt; the first now fetches and the rest wait for its result.

### Changed

- **Analyzer fetches obey the crawl's politeness rules.** The extra requests analyzers make
  after the crawl — `sitemap.xml`, `llms.txt`, and the `--specialized` WordPress and Shopify
  probes — now go through the crawl's rate limiter and, when `respect_robots` is on, its
  robots.txt policy (`crawler.Engine.Govern`). Previously they ran unthrottled and ignored
  `Disallow` rules the crawl itself honoured.
- **`gocrawl serve` hardening.** The web server binds `127.0.0.1:8080` instead of every
  interface, rejects requests whose `Host` header is not a loopback address (DNS rebinding),
  rejects cross-origin `POST`s (CSRF), requires `Content-Type: application/json` on
  `POST /api/crawls`, caps concurrent crawls at 4 (`429` beyond that), and sets header/idle
  timeouts on the listener. Binding a non-loopback `--addr` relaxes the `Host` check and
  prints a warning, since the API has no authentication.

### Security

- Upgraded `golang.org/x/net` (v0.33.0 → v0.59.0) and pinned the Go toolchain to 1.26.6,
  clearing 15 `govulncheck` findings reachable from the HTML fetch path. CI now runs
  `govulncheck`, and Dependabot tracks Go, npm, and GitHub Actions updates.

## [0.8.0] - 2026-09-17

### Added

- **`shopify` analyzer.** Detects Shopify storefronts and stays silent everywhere else.
  Detection is tiered: the `Shopify.theme` bootstrap object, the `shopify-features` script, or
  the `X-ShopId`/`X-Shopify-Stage` headers identify a store, while weak markers
  (`cdn.shopify.com`, `.myshopify.com`) alone never do, so sites embedding a Buy Button widget
  are not misread as stores. Once detected, every URL is classified into its platform-fixed
  template (home, product, collection, article, blog, page, policy, utility; Markets locale
  prefixes are understood) and checked:
  - `shopify-template-schema-gap` rolls up, per template, the schema.org types its pages are
    missing, with a page count and example URLs.
  - `shopify-schema-app-conflict` flags `Product` markup emitted by both the theme and an SEO
    app; `shopify-schema-client-injected` flags pages whose SEO app likely injects JSON-LD
    client-side, invisible in raw HTML.
  - `shopify-flat-variant-product` and `shopify-single-offer-range` flag product markup that
    flattens away variants or a price range.
  - `shopify-indexable-utility`, `shopify-indexable-facet` and
    `shopify-duplicate-product-path` cover the crawl-hygiene problems Shopify creates by
    default: indexable `/search`/`/cart`/`/account` pages, self-canonical sorted or filtered
    collections, and collection-nested product URLs without a canonical to `/products/<handle>`.
  - `shopify-products-json-exposed` (opt-in via `--specialized`) makes one request to
    `/products.json?limit=1` to check whether the full catalogue is served unauthenticated.
- **Deeper `structured` analyzer.** JSON-LD is now read through a new shared `schemaorg`
  parser that flattens `@graph`, nested objects and arrays into an addressable node graph with
  `@id` resolution. On top of it:
  - Fields are tiered by rich-result requirement, checked against Google's published
    requirements. Required gaps stay per page (`structured-missing-required`, now with a
    `path`); recommended and Google Merchant gaps roll up site-wide into one issue per type
    (`structured-missing-recommended`, `structured-missing-merchant`). `ProductGroup` has its
    own merchant tier, and merchant fields are accepted on variant offers.
  - New integrity checks: `structured-duplicate-type`, `structured-conflicting-value`,
    `structured-unresolved-id`, `structured-relative-url`, `structured-empty-url`,
    `structured-invalid-date`, `structured-malformed-price` and `structured-price-mismatch`
    (price comparison understands European decimal commas and stays silent when the page
    shows more than one price).
  - `structured-variant-incomplete` checks a `ProductGroup`'s inline `hasVariant` entries, and
    `structured-identifier-on-offer` reports `gtin`/`mpn` placed on the `Offer` instead of the
    `Product`.
  - Site-wide rollups count each page once per canonical URL, so a product reached through
    several collection paths is one page.

### Changed

- **Severities.** `structured-invalid-jsonld`, `structured-malformed-price` and
  `structured-price-mismatch` are now `error` (were `warning`); `structured-missing-merchant`
  is `warning`.
- **`structured-breadcrumb-candidate` is site-scoped.** It now aggregates into one issue with
  a page count instead of repeating per page, so `gocrawl compare` against a report saved
  with an earlier version re-keys it once.
- **`structured-product-candidate` is stricter.** A price must sit next to an actual
  cart/buy control (same `<form>` or a bounded ancestor), so a sitewide free-shipping banner
  plus a mini-cart button no longer fires it on every page of a store.
- **`structured-data` and `structured-none`** now account for nested types, and a bare
  top-level `Offer` is no longer required-field checked.
- `--specialized` help text names the Shopify probe alongside the WordPress probes.

### Fixed

- **`gocrawl compare` merged distinct findings.** Rollups that emit several issues for the
  same analyzer, code and URL (one per type or template) were paired as one; issues can now
  carry `data.instance`, and pairing is count-based.
- **Nondeterministic structured-data output.** JSON-LD node order and unresolved-`@id` issue
  order depended on Go map iteration, producing spurious diffs between crawls of an unchanged
  page.

## [0.7.0] - 2026-09-07

### Added

- **Three alt-text states in the `images` analyzer.** The analyzer previously only knew
  "has an `alt` attribute" vs "has none", so a page where every content image carries
  `alt=""` looked clean — the common CMS/theme failure mode. It now distinguishes
  **missing**, **empty** and **present**, and adds the checks that only make sense once alt
  values are compared to each other and to the filename: `img-empty-alt` (info, since
  `alt=""` is correct markup for decorative images — reported with an `images_total` ratio
  rather than flagged as a defect), `img-duplicate-alt` (warning), `img-alt-is-filename`
  (warning, e.g. `kantoor.jpg` with `alt="Kantoor"`) and `img-nondescriptive-filename`
  (info: pure digits, camera/export defaults, content hashes, stems of three characters or
  fewer). Every per-image finding now also carries a full `sources` list (deduplicated,
  capped at 100 per page) alongside the existing five-item `sample`, with image URLs
  resolved against the page URL and falling back to `data-src` / `data-original` / `srcset`
  so lazy-loading themes report the real image instead of a placeholder.
- **`--cookie` flag for app-level session-cookie auth.** Sites gated by a session cookie
  rather than server-level HTTP Basic Auth (a Shopify storefront password page being the
  common case) had no way to authenticate. `--cookie` sends a raw `Cookie` header, scoped
  and leak-guarded exactly like `--basic-auth` (seed host plus subdomains only, no scheme
  downgrade, rejected under `--render headless`). Exposed in the CLI, interactive menu,
  config, MCP, web API and the web UI's crawl form.
- **Ignore external-link UTM tagging by default.** The `utm` analyzer's tagging-quality
  warnings (partial/empty/duplicate/casing) no longer fire for outbound links to other
  domains, since the site owner doesn't control third-party tagging (e.g. a widget's own
  "powered by" badge link). Toggle with `--ignore-external-tagging=false` / `analyzers.
  ignore_external_tagging: false` / `ignore_external_tagging: false` (MCP/web API) to restore
  them.

### Changed

- **Web UI and HTML export unified.** The live SPA and the static HTML export had drifted
  into two visual languages and two feature sets. Both now share one token system (colors,
  type, shadows; dark mode added to the export), and the SPA gained the export's
  functionality: severity toggles, a codes multiselect, sortable/sticky tables, a per-issue
  review workflow with bulk actions and reviewed-JSON export, and a Site map tab driven by
  the report's existing site-map tree. Plus a sectioned crawl form, analyzer
  select-all/none, cancel confirmation, an elapsed-time/progress indicator, and
  history search/sort.

### Fixed

- **`gocrawl mcp` panicked on startup.** The MCP `crawl` tool returned the full
  `report.Report`, whose `SiteMap` embeds a self-referential `*sitemapgen.Node`
  (`Children []*Node`); the go-sdk schema reflector cannot express cyclic types and panicked
  in `AddTool` on every invocation. The tool now returns a flat `CrawlReport` (seed, summary,
  issues, notes, coverage). CLI and web JSON reports are unaffected and still include the
  full site map.

## [0.6.0] - 2026-07-29

### Added

- **Full crawl-option parity in the web UI.** The web form/API now expose everything the
  CLI/interactive menu support — `follow_external`, rate limiting, include/exclude regex,
  User-Agent/proxy pools, and Basic Auth — and the live report view matches the exported HTML
  report, with per-issue explanations, a coverage banner, and analyzer/status breakdowns
  backed by a new `GET /api/explanations` endpoint.

### Fixed

- **Basic Auth host leak.** Credentials configured for the seed host were being sent to
  third-party hosts via `FollowExternal`-followed links and via the sitemap analyzer fetching
  whatever URL a `robots.txt` `Sitemap:` directive names. An `authHostAllowed` guard is now
  threaded through every `HTTPFetcher` instance a crawl builds, independent of
  `FollowExternal`'s scope bypass. Also fixes an IPv6 seed Basic Auth drop caused by using a
  bracket-stripping hostname instead of the bracket-preserving host for the same check.

## [0.5.0] - 2026-07-27

### Added

- **Opt-in security audit (`--security-audit`).** Extends the `security` analyzer with a
  second, off-by-default pass covering the transport and cookie layers: TLS protocol/cipher
  strength, certificate expiry and chain validity, cookie hygiene (`Secure`, `HttpOnly`,
  `SameSite`, `__Host-`/`__Secure-` prefixes), and header policy (HSTS quality, framing
  protection, `Referrer-Policy`, version disclosure). Findings aggregate per host rather than
  per page, since everything it inspects is host-wide server configuration. Surfaced as
  `--security-audit` / `analyzers.security_audit` in YAML / `security_audit` in MCP and the
  web API.
- **Consent analyzer, on by default.** Reports both halves of a GDPR/ePrivacy review: whether
  consent is asked for correctly (CMP detection across ~20 vendors plus a generic IAB TCF
  fallback, Consent Mode v2 signal completeness, granted-by-default, declaration ordering) and
  whether it's respected (classifies cookies observed on gocrawl's pre-consent crawl by
  vendor/purpose, flagging measurement endpoints contacted before consent). Under `--render
  headless` it reads the real browser cookie jar via CDP; in raw mode it degrades to
  `Set-Cookie` headers and labels each finding's evidence with a `source` field.

## [0.4.0] - 2026-07-20

### Added

- **Web UI & REST API (`gocrawl serve`).** Runs gocrawl as a small web application: an
  embedded single-page app (start a crawl, watch it run, browse the report, review history)
  backed by a REST API (`internal/webserver`) that reuses the same `runner.Run` seam as the
  CLI and MCP server — start/poll/cancel a crawl, export a finished report as JSON/CSV/HTML,
  and list crawl history. See [docs/web.md](docs/web.md).
- **Prebuilt binary releases.** Tagged releases now publish cross-compiled binaries for
  linux/darwin/windows (amd64/arm64) via GoReleaser, with the web UI built in. See
  [docs/install.md](docs/install.md#download-a-prebuilt-binary-all-platforms).

### Changed

- The crawl-request-to-config mapping used by the MCP `crawl` tool moved into
  `internal/crawlrequest`, now shared with the new web API.

## [0.3.0] - 2026-06-30

### Added

- **Persistent crawl storage (`gocrawl crawl --save`).** Crawls can now be saved to an on-disk
  store (default `~/.gocrawl/crawls`, configurable via `store.dir`, `--store-dir`, or
  `GOCRAWL_STORE_DIR`). Each crawl is keyed by a sortable, readable `<host>/<timestamp>` ID.
  The store is a thin layer over the existing JSON report, so saved crawls are the same
  artifact `gocrawl render` already consumes.
- **List saved crawls (`gocrawl history [host]`).** Shows saved crawls newest-first as a table
  (or `--format json`), with page counts and issue counts by severity. Pass a host to scope to
  one site.
- **Compare two crawls (`gocrawl compare <base> <current>`).** Diffs an earlier crawl against a
  later one into **new** / **resolved** / **persisting** issues, plus page-set and summary
  deltas, as text or JSON. Each argument is a crawl reference: a report file path, a stored
  crawl ID, the word `latest`, or a bare host name (that site's newest crawl). `--fail-on-new`
  exits non-zero when the current crawl introduces any new issue, for use as a CI regression
  gate. See [docs/storage.md](docs/storage.md).

## [0.2.2] - 2026-06-30

### Added

- **Bulk review in the HTML report.** Each issue row has a **Select** checkbox, a **Select
  shown** master toggle ticks every currently-visible row, and toolbar buttons mark the
  selection as **Non-issue** / **Resolved** (or clear it) in one action. Bulk actions only
  ever touch issues that are *currently shown*, so you can filter to a code or analyzer (e.g.
  all `seo-meta-noindex` on a staging site) and dismiss the whole set at once without
  affecting filtered-out rows. Selection state is transient — only the review flags are saved.

### Fixed

- **`duplicate-title` / `duplicate-meta-description` / `duplicate-content` no longer fire on
  query-string or fragment variants of one page.** URLs that differ only by query parameters
  (e.g. `?solution=onboarding`) or a `#fragment` address the same page, so the duplicates
  analyzer now collapses them to a single page before comparing — a page is no longer reported
  as duplicating itself. Genuinely distinct paths are still flagged.
- **HTML report: the `data` / "what this means" disclosure toggles no longer show a stray
  full-width focus box.** The `<summary>` outline is now hugged to the text and only shown for
  keyboard focus.
- **`link-to-redirect` no longer fires on trailing-slash-only redirects.** The crawl index
  strips a trailing slash to deduplicate URLs, so it would fetch a link authored as `/page/`
  (the canonical form on WordPress and many other CMSes) as `/page` and follow the site's
  `301 → /page/`, then report the link as pointing at a redirect. Every internal link on a
  trailing-slash site was flagged. Links now carry their resolved address with the slash
  preserved, and the analyzer only flags a redirect that genuinely changes scheme, host, or
  path — so real redirects are still caught while the self-induced slash hop is not. The
  issue's `target` now shows the link as authored rather than the slash-stripped form.
- **HTML report links open in a new tab.** Clicking a page URL in the issues table or a node
  label in the site map now opens in a new foreground tab (`target="_blank"`) instead of
  navigating away from the report.

## [0.2.1] - 2026-06-30

### Added

- **`botwall` analyzer — CAPTCHA / bot-challenge detection.** Flags pages that served a
  reCAPTCHA, hCaptcha, Turnstile, or a Cloudflare / DataDome / AWS WAF / PerimeterX / Imperva
  challenge wall instead of the real content, so a silently-blocked crawl isn't mistaken for a
  successful audit. Emits `botwall-challenge` (warning) for walls and `botwall-captcha-widget`
  (info) for a CAPTCHA legitimately embedded on a real page. Scans the body, response headers,
  and (in headless mode) captured request URLs. (#31)
- **User-Agent in the interactive menu.** The bare `gocrawl` command now accepts
  `--user-agent` (e.g. `gocrawl --user-agent endeavour-bot`) to pre-fill the menu, and the
  menu has a User-Agent field — handy when a site allow-lists a specific UA to exempt the
  crawler from a CAPTCHA. `gocrawl crawl --user-agent` is unchanged. (#32)
- **"Keep this Mac awake" toggle in the interactive menu.** On macOS the menu (`gocrawl` with
  no arguments) now offers a keep-awake toggle that holds a `caffeinate -i` power assertion for
  the duration of the crawl, so a locked screen or idle-sleep timer doesn't pause a long crawl
  or drop in-flight connections. The toggle is hidden on platforms without `caffeinate`. For
  non-interactive runs, wrap the command: `caffeinate -i gocrawl crawl …`.
- **Crawl coverage signal** — the report now reports whether the crawl actually reached the
  whole site. When a depth or page limit leaves in-scope URLs un-fetched, a `coverage` object
  is emitted, a `notes` advisory names the limit, and the HTML report shows a prominent
  **"Partial coverage"** banner. This stops `0 broken links` from being misread as a clean
  site when the broken links simply weren't reached. (#29)

### Changed

- **Issue codes are now consistently prefixed with their analyzer name** so a report sorts and
  filters cleanly by analyzer (e.g. `missing-title` → `seo-missing-title`, `broken-link` →
  `link-broken`, `cls-poor` → `perf-cls-poor`, `no-robots` → `robots-missing`, `bot-challenge`
  → `botwall-challenge`). The `redirects` analyzer's HTTP-level codes use the `http-` prefix
  (e.g. `http-client-error`, `http-redirect-chain`). The already-consistent short prefixes
  `wp-`, `img-`, and `url-` are unchanged. **Breaking:** any tooling that matches on issue
  `code` strings (saved JSON reports, scripts, dashboards) must be updated to the new codes.
  See [docs/analyzers.md](docs/analyzers.md) for the full list.
- **The crawl is now bounded by total pages, not link depth, by default.** `--depth`/`max_depth`
  defaults to `0` (unlimited) and `--max-pages` (500) is the primary bound, so a default crawl
  walks the whole site up to the page budget instead of stopping shallow at depth 2.
  **Breaking:** `--depth 0` now means *unlimited* (it previously meant *seed only*). (#29)

### Fixed

- **Headless rendering no longer reports false `seo-missing-h1` / `seo-missing-*` /
  `content-thin` on slow pages.** When a page is snapshotted before it finishes rendering, the
  rendered DOM comes back far thinner than the raw HTML; the renderer now detects this and
  analyzes the raw HTML instead, and emits a `perf-render-incomplete` warning marking that
  page's Core Web Vitals as unreliable. (#30)

## [0.2.0] - 2026-06-30

### Added

- **`gocrawl render <report.json>`** — re-emit a saved JSON report as HTML (or CSV) **without
  recrawling**. The fast way to regenerate a report after a gocrawl upgrade, or to produce
  another format from a JSON you already have. Mirrors `crawl`'s output flags
  (`--out`/`-o`, `--format`/`-f` default `html`, `--sitemap`). (#27)
- **Visual site map** — the HTML report's Site map tab is now a node-link (org-chart-style)
  diagram: each page is a card colored by health, connected by elbow lines, with collapsible
  branches, Expand/Collapse-all controls, and a click-to-open issues popover per node. (#27)
- **Multi-select issue-code filter** in the HTML report toolbar — uncheck codes in the *Codes*
  dropdown to hide them (e.g. silence `meta-noindex` / `x-robots-noindex` noise when auditing a
  deliberately-noindexed staging site). Composes with the existing search, severity, and
  analyzer filters. (#26)

### Changed

- The JSON report now includes the site-map tree under `site_map`, so a JSON report is a
  complete artifact that `gocrawl render` can turn back into HTML (including the Site map tab)
  without recrawling. (#27)

## [0.1.0] - 2026-06-29

Initial public release: a concurrent website crawler for SEO/SEA audits with a pluggable
analyzer pipeline (technical SEO, redirects, broken links, `robots.txt`, `sitemap.xml`
coverage, structured data, Core Web Vitals, and AI-search readiness), JSON / CSV / HTML
reports, standalone `sitemap.xml` output, and an MCP server for agentic tooling.

[Unreleased]: https://github.com/Patience-dot-devl/gocrawl/compare/v1.0.0-beta.4...HEAD
[1.0.0-beta.4]: https://github.com/Patience-dot-devl/gocrawl/compare/v1.0.0-beta.3...v1.0.0-beta.4
[1.0.0-beta.3]: https://github.com/Patience-dot-devl/gocrawl/compare/v1.0.0-beta.2...v1.0.0-beta.3
[1.0.0-beta.2]: https://github.com/Patience-dot-devl/gocrawl/compare/v1.0.0-beta.1...v1.0.0-beta.2
[1.0.0-beta.1]: https://github.com/Patience-dot-devl/gocrawl/compare/v0.10.0...v1.0.0-beta.1
[0.10.0]: https://github.com/Patience-dot-devl/gocrawl/compare/v0.9.0...v0.10.0
[0.9.0]: https://github.com/Patience-dot-devl/gocrawl/compare/v0.8.0...v0.9.0
[0.8.0]: https://github.com/Patience-dot-devl/gocrawl/compare/v0.7.0...v0.8.0
[0.7.0]: https://github.com/Patience-dot-devl/gocrawl/compare/v0.6.0...v0.7.0
[0.6.0]: https://github.com/Patience-dot-devl/gocrawl/compare/v0.5.0...v0.6.0
[0.5.0]: https://github.com/Patience-dot-devl/gocrawl/compare/v0.4.0...v0.5.0
[0.4.0]: https://github.com/Patience-dot-devl/gocrawl/compare/v0.3.0...v0.4.0
[0.3.0]: https://github.com/Patience-dot-devl/gocrawl/compare/v0.2.2...v0.3.0
[0.2.2]: https://github.com/Patience-dot-devl/gocrawl/compare/v0.2.1...v0.2.2
[0.2.1]: https://github.com/Patience-dot-devl/gocrawl/compare/v0.2.0...v0.2.1
[0.2.0]: https://github.com/Patience-dot-devl/gocrawl/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/Patience-dot-devl/gocrawl/releases/tag/v0.1.0
