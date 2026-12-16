---
id: "presets"
title: "Report presets"
scope: "The seo, geo, site-health, sea and full presets; the styled audit and PDF reports; scoring; one-prompt reports from Claude Code"
topic: "reference"
status: "current"
superseded_by: []
updated: 2026-12-16
depends_on: ["configuration.md", "install.md", "mcp.md", "web.md"]
sources: ["../internal/preset/preset.go", "../internal/report/audit.go", "../internal/report/audit.html.tmpl"]
---
# Report presets & audit reports

A **preset** is a ready-made audit. It picks the analyzers and opt-in checks for one kind of
report, and it decides how the styled **audit report** groups and scores the findings. Combine
a preset with the `audit` (HTML) or `pdf` output format and one command produces a finished
report you can hand to a client:

```sh
gocrawl crawl example.com --preset seo --format audit -o seo-audit.html
gocrawl crawl example.com --preset geo --format pdf   -o ai-search-readiness.pdf
gocrawl presets                      # list them (add --json for the full definitions)
```

Source: [`internal/preset/preset.go`](../internal/preset/preset.go) (the catalog),
[`internal/report/audit.go`](../internal/report/audit.go) (grouping and scoring) and
[`internal/report/audit.html.tmpl`](../internal/report/audit.html.tmpl) (the template).

## The presets

| Preset | Report title | Sections (analyzers) | Also turns on |
| --- | --- | --- | --- |
| `seo` | SEO audit | Crawlability & indexing (`robots`, `sitemap`, `pagination`, `botwall`) · On-page SEO (`seo`, `content`, `duplicates`, `images`) · Links, redirects & URLs (`links`, `redirects`, `urls`) · Structured data (`structured`) · International & alternate versions (`hreflang`, `amp`) · Performance (`perf`) | — |
| `geo` | AI search readiness (GEO & AEO) | AI crawler access (`robots`, `botwall`, `sitemap`) · Generative engine optimization (`geo`) · Answer engine optimization (`aeo`) · Entities & structured data (`structured`) · Content foundations (`seo`, `content`) | [specialized checks](configuration.md#specialized-checks); best with `--render headless` |
| `site-health` | Site health check | Availability & links (`links`, `redirects`) · Crawlability (`robots`, `sitemap`, `botwall`) · Security (`security`) · Performance (`perf`) · Technical hygiene (`seo`, `urls`, `duplicates`, `images`) | [security audit](configuration.md#security-audit) |
| `sea` | Paid search & tracking audit | Tracking & measurement (`tracking`, `datalayer`) · Campaign tagging (`utm`) · Landing pages (`landing`, `perf`) · Privacy & consent (`consent`) | — |
| `full` | Full site audit | Every analyzer, in fifteen sections (the last, Custom extraction, is empty unless the crawl ran [extraction rules](configuration.md#custom-extraction)) | specialized checks and security audit |

`geo` and `full` turn on the specialized checks. In `geo` that means the AEO answer-lead and GEO
quotable-density heuristics. Only `full` also runs the `wordpress` and `shopify` analyzers, so
only `full` sends the WordPress analyzer's **active** security probes and the Shopify
`/products.json` probe. Use `full` on sites you are allowed to probe.

The `geo` preset recommends `--render headless` but doesn't apply it: headless rendering needs a
local Chrome or Chromium, and a preset must never make a crawl fail where raw mode would work.
Without it, `geo` still runs; only the checks that compare raw and rendered HTML go quiet. The
report says so in its appendix.

## How a preset combines with other settings

A preset fills in only what you left at its default, and every flag overrides it:

1. Load the config: built-in defaults, then the YAML file, then `GOCRAWL_*` variables.
2. Apply the preset (`--preset` or `preset:` in YAML). It sets `analyzers.enabled` to the
   preset's analyzers **unless `analyzers.enabled` is already set**, and turns on
   `specialized` / `security_audit` when the preset needs them.
3. Apply the command-line flags. `--analyzers seo,links`, `--specialized=false` and the rest
   still win.

The preset's name is saved in the report (`"preset"` in the JSON), together with the list of
analyzers that ran (`"analyzers"`), so `gocrawl render` can redraw the same audit later without
recrawling.

## The audit report (`--format audit`)

A single self-contained HTML file: inline CSS, no scripts, no external fonts or images. It opens
offline, publishes as-is as a Claude artifact, follows the reader's light or dark mode on screen,
and prints on A4 in light mode with one section per page. In order:

1. **Cover** — report title, site, date, pages crawled, the overall score ring and grade,
   error / warning / observation counts, and a scorecard bar per section.
2. **Executive summary** — the preset's introduction, plain-language highlights (strongest and
   weakest area, totals, partial-coverage warning), and the **top priorities**: up to eight
   errors and warnings, ordered by severity and then by pages affected, each with its impact and
   fix.
3. **One page per section** — its score and grade, then every error and warning type with why it
   matters, how to fix it, a sample finding and up to five affected pages. Informational findings
   are listed at the end as *observations*, and they are not scored.
4. **About this audit** — site, date, preset, the analyzers that ran, how the score works, and
   the crawl's notes (partial coverage, throttling, skipped checks).

Findings are rolled up **per issue code**: forty pages with no meta description are one row
that says "40 pages", not forty rows. The full per-URL list stays in the JSON, CSV and `html`
reports. When a report is drawn with a preset other than the one it was crawled with
(`gocrawl render --preset`), findings from analyzers outside that preset are left out, and the
appendix says how many. A section whose analyzers didn't run shows **Not checked** rather than a
perfect score.

## The PDF report (`--format pdf`)

The same audit, printed to PDF by headless Chromium. It's A4 with the page's own margins and
backgrounds, a footer with the report title, site and page number, and tagged PDF output with a
document outline. It needs the same Chrome / Chromium / Edge as
[`--render headless`](install.md#headless-rendering-optional). Without one, gocrawl fails with a
message that points you to `--format audit`, which prints to PDF from any browser. Printing takes
about a second; the crawl itself is unaffected.

## Scoring

Each section starts at **100**:

- it loses up to **60** points for the share of crawled pages its errors and warnings touch.
  A page with an error counts fully; a page with only warnings counts 0.35;
- it loses up to **40** points for breadth: 8 per distinct error type, 3 per distinct warning
  type;
- informational findings never cost points.

The **overall score** is the average of the sections that were checked. Grades: **A** ≥ 90,
**B** ≥ 80, **C** ≥ 65, **D** ≥ 50, otherwise **F**. The weights live in
[`internal/report/audit.go`](../internal/report/audit.go); the report's appendix states the same
rule so a reader can check it.

`render` and `crawl` print the scores to stderr when they write an `audit` or `pdf` report:

```text
SEO audit: score 86/100 (grade B), 6 errors, 238 warnings
  Crawlability & indexing               96  A
  On-page SEO                           61  D
  ...
```

## Re-rendering

Crawl once to JSON, then draw any report from it without recrawling:

```sh
gocrawl crawl example.com --preset seo -f json -o example.json
gocrawl render example.json -f audit -o example-seo.html
gocrawl render example.json -f pdf   -o example-seo.pdf
gocrawl render example.json -f audit --preset site-health -o example-health.html
```

The last line draws the same crawl as a site-health report. Sections whose analyzers the `seo`
crawl didn't run (security here) show *Not checked*. For a complete report in several presets,
crawl with `--preset full` and render each preset from that one JSON file.

## Over MCP

The [MCP server](mcp.md) exposes presets in three ways: the `crawl` tool takes a `preset`
field, `list_presets` lists them, and the `audit` tool runs a preset and writes the audit HTML,
the PDF and the JSON under `~/.gocrawl/reports/<host>/`. `audit` returns the file paths and a
compact score summary, not every issue. The web API's export endpoint also serves
`format=audit` and `format=pdf` (see the [Web UI guide](web.md)).

## One-prompt reports from Claude Code

This repository is also a Claude Code plugin marketplace. The `gocrawl` plugin bundles the
`site-report` skill and registers the gocrawl MCP server:

```text
/plugin install gocrawl --marketplace Patience-dot-devl/gocrawl
```

On older Claude Code versions, use two steps:
`/plugin marketplace add Patience-dot-devl/gocrawl`, then `/plugin install gocrawl@gocrawl`.

Then a single prompt such as *"GEO report for example.com as a PDF"* or *"site health check of
example.com as an artifact"* is enough. The skill
([`plugins/gocrawl/skills/site-report/SKILL.md`](../plugins/gocrawl/skills/site-report/SKILL.md)):

1. maps the request to a preset and an output (artifact, PDF or both);
2. uses the gocrawl MCP `audit` tool when it's available, and the `gocrawl` CLI otherwise;
3. installs gocrawl if it's missing — building from a checkout, `go install`, Homebrew / Scoop
   (once they're published), a release binary, or Docker, in that order — and checks the
   install with `gocrawl presets`;
4. crawls once, renders the audit HTML and/or PDF, publishes the HTML as an artifact or hands
   over the PDF, and sums up the score and top priorities in a few lines.

The skill never writes a crawler or scraper of its own and never fills in findings itself:
every number in the report comes from gocrawl. If gocrawl can't be installed or the crawl fails,
it stops and says why. The plugin needs the `gocrawl` binary on `PATH` for its MCP server (see
[Install & run](install.md)). Until the binary is installed, the skill falls back to installing
it and using the CLI.
