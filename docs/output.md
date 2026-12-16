---
id: "output"
title: "Output / report"
scope: "The JSON, CSV, HTML, audit, and PDF report formats — `Report`, `Summary`, `Issue` — with examples."
topic: "reference"
status: "current"
superseded_by: []
updated: 2026-12-16
depends_on: ["mcp.md", "presets.md", "configuration.md", "analyzers.md", "storage.md"]
sources: ["../internal/report/report.go", "../internal/sitemapgen", "../internal/analyze/analyze.go", "../internal/crawler/types.go", "../internal/htmlarchive/htmlarchive.go"]
---
# Output / report reference

A crawl produces a single **report**, written as JSON (default), CSV, or HTML. The report is
the same object whether it's written to a file (`--out`), stdout, or returned by the
[MCP `crawl` tool](mcp.md#crawl). Source:
[`internal/report/report.go`](../internal/report/report.go).

Choose the destination and format with `--out`/`-o` and `--format`/`-f` (or the `output.path`
/ `output.format` config keys). With no `--out`, the report goes to stdout; a short
human-readable summary is always printed to **stderr** so it doesn't pollute piped output.

```sh
gocrawl crawl https://example.com --format json --out report.json
gocrawl crawl https://example.com --format csv  --out issues.csv
gocrawl crawl https://example.com --format html --out report.html
```

## Site map

Every crawl also produces a **site map** — the crawled site as a tree, annotated with the
issues found on each page. It's built from the same crawl result and issues that feed the
report (nothing is re-fetched). Source: [`internal/sitemapgen`](../internal/sitemapgen).

### In the HTML report (a tab)

The HTML report (`--format html`) carries the site map as a second tab next to **Issues &
summary** — no extra flags. It's drawn as a **node-link diagram** (an org-chart-style tree of
cards connected by lines), so the structure of the site is visible at a glance. It doubles as
an audit navigator:

- Each page is a **card** whose top border is colored by that page's health — green (clean),
  blue (info), amber (warning), or red (error); synthetic path nodes that were never crawled
  directly are neutral.
- A card shows the path segment (a link to the page), the HTTP status pill, and severity-count
  badges. **Clicking a card** pops up the full list of findings on that page (code, analyzer,
  message), sorted worst-first; **clicking the label** opens the page itself.
- Branches collapse and expand with the `−`/`+` toggle on each card (deep branches start
  collapsed to keep the chart compact); **Expand all** / **Collapse all** controls sit above
  it. A collapsed card shows a muted roll-up (`∑ N`) of how many issues hide beneath it.
- Findings that don't belong to a single crawled page (e.g. the `robots` analyzer's per-host
  checks, and [findings reported once for a host](#site-wide-findings)) are listed in a
  **Site-wide issues** section at the bottom.

### As a standalone `sitemap.xml`

To also emit a standard, machine-readable [sitemaps.org](https://www.sitemaps.org/protocol.html)
`sitemap.xml` (a `urlset` you can host or submit to search engines), pass `--sitemap`
(config key `output.sitemap_path`). This is independent of `--format`, so you can produce it
alongside any report:

```sh
gocrawl crawl https://example.com --depth 3 --out report.html --format html --sitemap sitemap.xml
```

Both the tab and `sitemap.xml` include only successful (HTTP 200) HTML pages on the seed host
(or its subdomains); redirects, errors, assets, and off-site pages are excluded, matching what
belongs in a sitemap. URLs use the canonical (post-redirect) location, and `<lastmod>` is
taken from each page's `Last-Modified` response header when present (crawl time is never used
as a fallback, since it reflects when the page was fetched, not when its content changed). A
note is added to the report when `sitemap.xml` is written.

## JSON schema

The top-level [`Report`](../internal/report/report.go):

| Field | Type | Description |
| --- | --- | --- |
| `seed` | string | The (normalized) seed URL the crawl started from. |
| `started_at` | string | Crawl start time, RFC 3339 (e.g. `2026-06-09T10:00:00Z`). |
| `finished_at` | string | Crawl finish time, RFC 3339. |
| `pages_crawled` | int | Number of pages fetched. |
| `preset` | string | The [report preset](presets.md) the crawl ran under. Omitted when none. |
| `analyzers` | array | The analyzers that ran, in run order. Omitted when empty (older reports predate it). |
| `summary` | object | Aggregated counts — see [Summary](#summary). |
| `issues` | array | Every [Issue](#issue) emitted by the analyzers. |
| `notes` | array | Advisories about the run itself (e.g. analyzers skipped because `strip_query` is on, or [partial coverage](#coverage)), not page findings. Omitted when empty. |
| `coverage` | object | Whether the crawl reached every in-scope URL it found — see [Coverage](#coverage). Omitted only when re-rendering an older report that predates the field. |
| `extractions` | object | The values your [custom extraction rules](configuration.md#custom-extraction) pulled out of each page — see [Extracted values](#extracted-values). Omitted when the crawl ran no rules. |
| `site_map` | object | The crawled site as a tree (the same structure the HTML Site map tab draws), with issues attached to each page node. Serialized so a JSON report is a complete artifact that [`gocrawl render`](#re-rendering-a-saved-report) can turn back into HTML without recrawling. Omitted when empty. |

### Summary

[`Summary`](../internal/report/report.go) aggregates the run:

| Field | Type | Description |
| --- | --- | --- |
| `by_severity` | object | Issue counts keyed by severity (`error`, `warning`, `info`). |
| `by_analyzer` | object | Issue counts keyed by analyzer name. |
| `pages_by_status` | object | Page counts keyed by HTTP status code (as a string, e.g. `"200"`). |

### Issue

Each entry in `issues` is an [`Issue`](../internal/analyze/analyze.go):

| Field | Type | Description |
| --- | --- | --- |
| `analyzer` | string | Name of the analyzer that produced it (`seo`, `links`, …). |
| `url` | string | The URL the finding applies to. For the `robots` analyzer's per-host findings this is `host <hostname>`; for crawl-wide notices it may be the seed. |
| `severity` | string | `error`, `warning`, or `info`. |
| `code` | string | Stable machine-readable code (e.g. `seo-missing-title`). See the [Analyzer reference](analyzers.md). |
| `message` | string | Human-readable description. |
| `data` | object | Optional analyzer-specific details; omitted when empty. |

When an analyzer emits several findings with the same `analyzer`, `code` and `url` — the
`structured` rollups (one per schema.org type) and `shopify-template-schema-gap` (one per
template and missing type) — each carries `data.instance`, a string that tells them apart.
[`gocrawl compare`](storage.md#what-it-reports) uses it as part of a finding's identity.

### Site-wide findings

A crawl would otherwise repeat a template- or server-wide condition (no CSP header, no Open
Graph tags, no tracking tags) on every page, burying the findings that need work: on a
20,000-page test site, 237,152 of 237,157 issues were such `info` lines. So an `info` finding
that is the **same statement** (same `analyzer`, `code`, `message` and `data`) on at least
**10 pages** and at least **half** of a host's HTML pages is reported **once for the host**:

- `url` is the host's root URL, for example `https://example.com/`;
- `message` ends with how many pages it was found on, for example `(on 17141 of 20000 pages)`;
- `data` keeps the original data and adds `site_wide`: `pages` (how many pages had it), `of`
  (the host's HTML pages) and `examples` (up to 10 of those pages' URLs, sorted).

Warnings and errors are never grouped: each one is something to fix on that page. Findings
whose `data` differs per page (link counts, response times, word counts) are different
statements and stay per page too. On that test site, grouping took the report from 237,152 issues
and 129 MB to 100,018 issues and 64 MB, all of the remainder per-page measurements.

`output.per_page_info: true` (`--per-page-info`) turns grouping off and lists every finding on
its page, as before. A crawl stored before grouping existed, compared with one after it, shows
the per-page lines as resolved and the grouped one as new; so does a finding crossing the
half-the-pages threshold between two crawls. See [Configuration](configuration.md).

### Coverage

`coverage` reports whether the crawl actually fetched every in-scope URL it discovered, so
that **"0 broken links" can't be mistaken for "no broken links"** when the crawl simply didn't
reach them. Broken-link detection only flags a dead link whose target the crawler fetched, so
coverage is the context you need to trust that result.

| Field | Type | Description |
| --- | --- | --- |
| `complete` | bool | `true` when no in-scope, robots-allowed URL was left un-fetched because of a limit or an interruption. |
| `discovered_not_crawled` | int | Count of distinct in-scope URLs discovered but never fetched. Omitted when 0. |
| `page_limit_reached` | bool | The `--max-pages` budget cut the crawl short. Omitted when false. |
| `depth_limit_reached` | bool | The `--depth` limit cut the crawl short. Omitted when false. |
| `interrupted` | bool | The crawl was stopped early by context cancellation (e.g. Ctrl-C or `--max-duration`) rather than a configured limit. Omitted when false. |
| `duration_limit_reached` | bool | The `--max-duration` budget of active crawl time elapsed (time a web crawl spent paused doesn't count). Implies `interrupted`. Omitted when false. |
| `max_pages` / `max_depth` | int | The limits in effect (`0` = unlimited). |
| `sitemap_total` | int | In-scope URLs the site's sitemap lists, read once before the crawl. Omitted when no sitemap was found. |
| `sitemap_fetched` | int | How many of those sitemap URLs this crawl fetched. Omitted when 0. |
| `tape` | string | The crawl tape: one character per page in fetch order, `2`, `3`, `4`, `5` for the status class (a redirected page counts as its first hop, so it reads `3`) or `x` for a failed fetch. The web UI draws it; it is the same tape the live view showed. |
| `tape_off` | string | Same length as `tape`: `1` where a sitemap was found and the page is not in its in-scope part, `0` otherwise. Empty (omitted) when no sitemap was found. |

A first Ctrl-C during `gocrawl crawl` cancels the crawl gracefully and still writes whatever
was fetched so far as a report with `interrupted: true`, rather than losing everything; a
second Ctrl-C falls through to the OS default (immediate termination) if the crawl is slow to
unwind. `--max-duration` (e.g. `--max-duration 90m`) stops the crawl the same way once its
budget of active crawl time elapses, reported as `duration_limit_reached: true`.

When `complete` is false, a `notes` entry spells out what happened (which limit was hit, or
that the crawl was interrupted) and how to get full coverage, and the **HTML report shows a
prominent banner** at the top of the page. By default the crawl is bounded by `--max-pages`
(500) with unlimited depth, so it walks the whole site up to that
budget rather than stopping at a shallow depth — re-crawl with a higher `--max-pages` (or `0`)
when you see the partial-coverage banner.

When the page budget is below `sitemap_total`, `notes` says so, for example: "The page
budget (500) is below the sitemap total (1,240); this crawl covered at most 40% of the sitemap."

### Example JSON report

```json
{
  "seed": "https://example.com",
  "started_at": "2026-06-09T10:00:00Z",
  "finished_at": "2026-06-09T10:00:07Z",
  "pages_crawled": 12,
  "summary": {
    "by_severity": { "error": 1, "warning": 3, "info": 20 },
    "by_analyzer": { "seo": 8, "redirects": 2, "links": 16 },
    "pages_by_status": { "200": 11, "404": 1 }
  },
  "issues": [
    {
      "analyzer": "redirects",
      "url": "https://example.com/old",
      "severity": "info",
      "code": "http-redirect",
      "message": "Page redirects",
      "data": { "to": "https://example.com/new", "status": 301 }
    },
    {
      "analyzer": "seo",
      "url": "https://example.com/about",
      "severity": "warning",
      "code": "seo-long-title",
      "message": "Title may be truncated in SERPs",
      "data": { "length": 73, "title": "About our company — …" }
    }
  ],
  "coverage": { "complete": true, "max_pages": 500 }
}
```

## CSV schema

The CSV form ([`CSVReporter`](../internal/report/report.go)) writes **one row per issue**,
with a header row. Columns, in order:

| Column | Notes |
| --- | --- |
| `analyzer` | Analyzer name. |
| `severity` | `error` / `warning` / `info`. |
| `code` | Issue code. |
| `url` | Target URL. |
| `message` | Human-readable description. |
| `data` | The issue's `data` map, JSON-encoded into a single cell (empty if none). |

The summary block is **not** included in CSV output — only the issue rows. Use JSON if you
need the aggregated counts. A cell that starts with `=`, `+`, `-` or `@` gets a leading `'`,
so a spreadsheet app reads crawled text as text, not as a formula.

```csv
analyzer,severity,code,url,message,data
redirects,info,http-redirect,https://example.com/old,Page redirects,"{""status"":301,""to"":""https://example.com/new""}"
seo,warning,seo-long-title,https://example.com/about,Title may be truncated in SERPs,"{""length"":73,""title"":""About our company — …""}"
```

## HTML report

The HTML form ([`HTMLReporter`](../internal/report/report.go)) renders the same `Report`
struct as a **self-contained HTML page** — inline CSS and a small inline script for the
interactive toolbar, with no external assets or network calls. That makes it easy to share
as an artifact, attach to a ticket, or host as a static file.

The page has three blocks:

- **Header** — seed URL, start/finish timestamps, pages crawled.
- **Summary cards** — issue counts by severity, by analyzer, and pages by HTTP status (the
  same fields as the JSON [`summary`](#summary)).
- **Issues table** — one row per issue with a severity badge, analyzer, code, clickable URL,
  and message. When an issue has a `data` map, a `<details>` toggle reveals it as
  pretty-printed JSON. A toolbar above the table lets you full-text search, toggle
  severities, filter by analyzer, and **multi-select issue codes** — uncheck codes in the
  *Codes* dropdown to hide them (e.g. hide `seo-meta-noindex` / `seo-x-robots-noindex` noise when
  auditing a staging site that is deliberately noindexed). You can also mark rows
  resolved / non-issue, add comments, and **Save to file** to bake that review state back
  into a shareable copy. To triage in bulk, tick rows with **Select** (or **Select shown** to
  tick every currently-visible row) and use the toolbar's **→ Non-issue** / **→ Resolved** /
  **Clear** buttons — bulk actions only ever apply to issues that are *currently shown*, so
  filter first (e.g. to one code) and dismiss the whole set in one click. Clickable URLs open
  in a new tab.

Untrusted strings from crawled pages (URLs, titles, analyzer messages) are escaped through
Go's `html/template`, so HTML in a crawled page can't break the report layout. Open the file
directly in any browser:

```sh
gocrawl crawl https://example.com --format html --out report.html
open report.html
```

## Audit and PDF reports

`--format audit` writes a styled, print-ready audit report: a cover with an overall score and
grade, an executive summary with the top priorities, one scored page per area, and a
methodology appendix. Findings are rolled up per issue code. `--format pdf` prints the same
report to PDF through headless Chromium. Both are shaped by the crawl's
[report preset](presets.md), which is recorded in the JSON report's `preset` field, next to
`analyzers` (the analyzers that ran). The [Report presets](presets.md) guide covers the layout,
the scoring and re-rendering.

```sh
gocrawl crawl https://example.com --preset seo --format audit --out seo-audit.html
gocrawl render report.json --format pdf --preset site-health --out health.pdf
```

## Re-rendering a saved report

`gocrawl render <ref>` reads a JSON report you saved earlier and writes it out in another
format — **without recrawling**. This is the fast way to regenerate an HTML report after
upgrading gocrawl (e.g. to pick up template improvements), or to produce CSV/HTML from a JSON
you already have. `<ref>` accepts anything `gocrawl compare` does: a path to a JSON report, a
stored crawl ID (`host/timestamp` from `gocrawl history`), the word `latest`, or a bare host
name (that site's newest saved crawl):

```sh
gocrawl crawl  https://example.com --format json --out report.json   # crawl once
gocrawl render report.json --out report.html                         # re-render any time, no recrawl
gocrawl render report.json --format csv --out issues.csv             # or to CSV
gocrawl render report.json --out report.html --sitemap sitemap.xml   # also (re)emit sitemap.xml

gocrawl crawl https://example.com --save                             # or save straight to the store
gocrawl render latest --out report.html                              # and render by ID/"latest"/host
```

Flags mirror `crawl`'s output flags: `--out`/`-o` (default stdout), `--format`/`-f` (default
`html`; also `json`, `csv`, `audit`, `pdf`), `--sitemap`, and `--extract-csv` (the
[extracted values](#extracted-values) as CSV); `--preset`/`-p` draws an `audit` or
`pdf` report with another [preset](presets.md); `--store-dir` selects a non-default store when
resolving a crawl ID.
Because the JSON report carries the [`site_map`](#json-schema) tree, the HTML **Site map** tab
is reproduced too. Only the page bodies aren't stored (see below), so re-rendering can't run
new analyzers — for that, recrawl.

## Extracted values

When the crawl runs [custom extraction rules](configuration.md#custom-extraction), the values
they found are report data, not findings, so they are kept apart from `issues`. Only a rule's
`required` / `forbidden` assertion produces issues (`extract-missing`, `extract-forbidden`; see
the [`extract` analyzer](analyzers.md#extract--custom-extraction-rules)).

In JSON, the top-level `extractions` object holds `rules` (each rule's `name`, `type`, `expr`,
`value`, and `attribute`, `group`, `source`, `urls`, `required`, `forbidden` when set) and
`pages`: one entry per page at least one rule ran on, in crawl order, including pages where
every rule found nothing. `values` maps a rule name to the values it kept on that page; a rule
that found nothing has no key. Count rules give a one-element array holding the count as a
string, or `10000+` when a regex count reached its cap. `truncated` is `true` when a value was
cut at 1,000 characters, matches beyond the rule's `limit` were dropped, or a regex count was
capped.

```json
"extractions": {
  "rules": [
    {"name": "price", "type": "css", "expr": "[itemprop=price]", "value": "attr", "attribute": "content"},
    {"name": "gtm", "type": "regex", "expr": "GTM-[A-Z0-9]{4,8}", "value": "match"}
  ],
  "pages": [
    {"url": "https://example.com/products/tee", "values": {"price": ["19.95"], "gtm": ["GTM-ABC123"]}},
    {"url": "https://example.com/about", "values": {"gtm": ["GTM-ABC123"]}}
  ]
}
```

The HTML report draws them in an **Extraction** tab: the rules, then a table with one row per
page and one column per rule. `--extract-csv PATH` (`output.extract_csv`) writes the same table
as a CSV: a `url` column, one column per rule — numbered (`price 1`, `price 2`, …) for a rule
that kept several values on some page — and a `truncated` column. Cells starting with `=`,
`+`, `-` or `@` get a leading `'`, as in the issue CSV. `--format csv` itself stays one row per
issue. The audit and PDF reports do not show the values.

## What is (and isn't) in the report

The report contains the **issues** analyzers produced, not the raw crawled page bodies. Each
crawled [`Page`](../internal/crawler/types.go) holds the response body, parsed HTML document,
and headers while analyzers run, but those fields are intentionally **not serialized** — only
findings reach the report. `runner.Run` (used by `gocrawl crawl` and the MCP server) also
releases them from memory (`Result.ReleaseBodies`) once the report is built, so a large crawl
doesn't hold every page's body and parsed DOM for the rest of the process's life — this
matters most for the MCP server, which stays running across many crawls. A caller driving
`crawler.Engine.Crawl` directly still gets the full `Result` with bodies intact.

To keep the HTML, save it alongside the report (below).

## Saved HTML

`gocrawl crawl --save-html DIR` (`output.save_html`) also saves the HTML of every crawled
page to `DIR` as the crawl runs, before the crawl drops it, so it can be read or analyzed
again later without recrawling. It is CLI-only (not in the MCP server or web API) and off by
default. The directory is created if needed and must not already hold another crawl's HTML.

| Path | What it holds |
| --- | --- |
| `index.jsonl` | One JSON object per saved page, in fetch order, appended as the crawl runs (so a killed crawl still leaves a readable index): `file`, `raw_file`, `requested_url`, `final_url`, `status_code`, `content_type`, `header`, `fetched_at`, `bytes` (uncompressed size), `truncated` (the body size limit cut it short). |
| `pages/N.html.gz` | The page's HTML as the analyzers saw it: rendered, under `--render headless`. |
| `pages/N.raw.html.gz` | Under `--render headless` only: the HTML as served, before JavaScript ran. |
| `manifest.json` | The seed, render mode, start and finish times, page count, and `error` if saving stopped early (for example, a full disk); written when the crawl ends. |

Only HTML pages are saved. Cookie values in `Set-Cookie` headers are replaced with `redacted`
(names and attributes are kept), since they are often session identifiers. The rest of the
page is saved as served, so treat an archive of someone else's site as you would the site's
content: it may hold personal data. The report's notes say how many pages were saved, and
where. The format is read by [`internal/htmlarchive`](../internal/htmlarchive/htmlarchive.go)
(`ReadEntries`, `ReadHTML`).

## See also

- [Analyzer reference](analyzers.md) — every `code`, its severity, and the `data` it attaches.
- [Configuration reference](configuration.md) — output format and destination options.
