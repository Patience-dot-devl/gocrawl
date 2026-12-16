---
id: "2026-12-16-custom-extraction-design"
title: "Custom extraction: user-defined CSS / regex rules with values in the report"
scope: "Design of the extract analyzer: rule format, report output, issue codes, limits"
topic: "spec"
status: "current"
superseded_by: []
updated: 2026-12-16
depends_on: []
sources: []
---
# Custom extraction

Status: approved (design). XPath deferred, report output as drafted.

The roadmap lists **Custom extraction** under "Planned — engine & data model": user-defined
XPath / CSS-selector / regex rules whose results appear in the report. This spec covers the
first version: CSS selectors and regular expressions, values in every report format, and two
assertions that turn a rule into a check. XPath is a follow-up (see the last section).

## Goals

- Pull arbitrary values out of every crawled page — a price, a SKU, an author, a GTM
  container ID, the number of product cards — and list them per URL in the report.
- Let a rule assert something about the site: "every product page has a price", "no page
  still links to the old checkout". A failed assertion is an ordinary issue, so `--fail-on`,
  `compare` and the audit report handle it like any other finding.
- Stay inside the analyzer seam: a new streaming analyzer, no crawl-engine changes.

## Non-goals (v1)

- XPath (needs a new dependency; see below).
- Rules in the MCP tools and the web API (see below).
- Extraction from non-HTML responses (JSON, JavaScript, CSS files).
- Transforming values (trimming prefixes, unit parsing). Use a regex capture group instead.

## Rule format

### YAML

A new top-level `extract` section holds up to 100 rules:

```yaml
extract:
  rules:
    - name: price                 # required; unique; letters, digits, '-', '_'
      type: css                   # css | regex
      expr: "[itemprop=price]"    # the selector or the RE2 pattern
      value: attr                 # what to take (see below); default text (css) / match (regex)
      attribute: content          # for value: attr
      limit: 1                    # values kept per page; default 10, at most 100
      urls: "/products/"          # optional RE2 matched against the page URL; default every page
      required: true              # emit extract-missing when the rule finds nothing
      severity: warning           # severity of the rule's assertion issues; default warning
    - name: old-checkout-links
      type: css
      expr: 'a[href*="/checkout-v1/"]'
      value: count
      forbidden: true             # emit extract-forbidden when the rule finds anything
    - name: gtm-id
      type: regex
      expr: "GTM-[A-Z0-9]{4,8}"
    - name: sku
      type: regex
      expr: '"sku":\s*"([^"]+)"'
      group: 1                    # capture group; default 1 when the pattern has a group, else 0
```

`value` per type:

| type | value | Produces |
| --- | --- | --- |
| css | `text` (default) | Each match's text, whitespace collapsed and trimmed |
| css | `html` | Each match's outer HTML |
| css | `attr` | Each match's `attribute` value; a match without the attribute is skipped |
| css | `count` | One value: the number of matches |
| regex | `match` (default) | Each match, or the capture `group` of each match |
| regex | `count` | One value: the number of matches |

`required` and `forbidden` are mutually exclusive. A `count` rule "finds something" when the
count is above zero.

Rules are compiled before the crawl starts. An invalid selector, pattern, duplicate name,
unknown `type` / `value` / `severity`, `value: attr` without `attribute`, a `group` the
pattern does not have, or more than 100 rules fails the run with an error that names the
rule; nothing is fetched.

### CLI

`--extract NAME=KIND:EXPR`, repeatable, appends a rule to those in the config file. `KIND` is
everything before the first `:`, so the expression may contain colons:

| KIND | Same as |
| --- | --- |
| `css` | `type: css, value: text` |
| `css@ATTR` | `type: css, value: attr, attribute: ATTR` |
| `css-html` | `type: css, value: html` |
| `css-count` | `type: css, value: count` |
| `regex` | `type: regex, value: match` |
| `regex-count` | `type: regex, value: count` |

```sh
gocrawl crawl https://example.com \
  --extract 'h1=css:h1' \
  --extract 'og-image=css@content:meta[property="og:image"]' \
  --extract 'gtm=regex:GTM-[A-Z0-9]+' \
  --extract-csv extraction.csv
```

Assertions, `limit`, `urls`, `group` and `severity` are YAML-only in v1; the flag keeps the
common case to one argument.

## Which HTML a rule reads

- **Pages:** HTML pages with a 2xx status. Error pages, redirects and non-HTML responses are
  skipped, so a `required` rule does not fire on a 404.
- **Raw mode (default):** CSS rules read the parsed document, regex rules the response body.
- **`--render headless`:** both read the rendered page (the DOM after JavaScript), which is
  what the rest of the crawl analyzes. A rule with `source: raw` reads the HTML as served
  before JavaScript instead (`crawler.Page.RawBody`), which is how you check that a value is
  in the server response; in raw mode `source: raw` changes nothing. `source` defaults to
  `rendered`.

The analyzer streams (`analyze.PageAnalyzer`): every rule runs in `AnalyzePage`, while the
page's body and DOM are still in memory, so it never keeps bodies alive after the crawl.
`Finish` has nothing to do.

## Limits

| Limit | Value | Over the limit |
| --- | --- | --- |
| Rules per crawl | 100 | The run fails before crawling |
| Values per rule per page | `limit`, default 10, at most 100 | Extra matches are dropped; the page's row is marked truncated |
| Value length | 1,000 characters | The value is cut and ends in `…`; the row is marked truncated |
| Regex matches per rule per page | 10,000 | A count rule reports `10000+` and marks the row truncated; a value rule stops scanning |

The regex cap keeps a pattern that matches everywhere (`.`, `a*`) on a large body from
allocating millions of match slices per page. CSS counts are bounded by the DOM and are exact.
The body is already capped by `crawl.max_body_bytes`, and Go's RE2 engine runs in linear time,
so a user-supplied pattern cannot hang the crawl. A regex match whose capture group took no
part (an optional group) is no value: it neither uses up the limit nor counts as found. The
names `url` and `truncated` are reserved for the extraction CSV's fixed columns.

## Report output

Extracted values are data, not findings, so they get their own place in the report instead of
flooding the issue list. Only the assertions produce issues.

### JSON

A new top-level `extractions` field, omitted when no rules were configured:

```json
"extractions": {
  "rules": [
    {"name": "price", "type": "css", "expr": "[itemprop=price]", "value": "attr", "attribute": "content"},
    {"name": "gtm-id", "type": "regex", "expr": "GTM-[A-Z0-9]{4,8}", "value": "match"}
  ],
  "pages": [
    {"url": "https://example.com/products/tee", "values": {"price": ["19.95"], "gtm-id": ["GTM-ABC123"]}},
    {"url": "https://example.com/about", "values": {"gtm-id": ["GTM-ABC123"]}, "truncated": true}
  ]
}
```

`pages` lists, in crawl order, every page at least one rule ran on, including pages where
every rule found nothing (an empty `values` map), so a missing value is visible. A rule that
found nothing on a page has no key in `values`. Count rules give a one-element array holding
the count as a string, so every value has the same type.

The field is additive: readers of older reports ignore it, and `gocrawl render` of a report
without it draws no Extraction tab.

### CSV

`--format csv` stays one row per issue (its columns are a contract). The extracted values go
to a separate, wide CSV with `--extract-csv PATH` (YAML `output.extract_csv`): one row per
page, a `url` column, then one column per rule. A rule that kept several values on some page
gets numbered columns (`price 1`, `price 2`, …) up to the most values it kept on any page,
the layout spreadsheet users expect from other crawlers. Cells go through the same
formula-injection guard as the issue CSV. `gocrawl render --extract-csv PATH` writes the same
file from a saved JSON report or stored crawl.

### HTML

The HTML report gets an **Extraction** tab, next to "Site map", when the report has
extractions: the rules (name, type, expression) and a table with one row per page and one
column per rule, values separated by line breaks, truncated rows marked. The audit / PDF
report is unchanged in v1; assertion issues appear in it under a "Custom extraction"
section of the `full` preset.

## Issue codes

| Code | Severity | When |
| --- | --- | --- |
| `extract-missing` | the rule's `severity` (default warning) | A `required` rule found nothing on a page it applies to |
| `extract-forbidden` | the rule's `severity` (default warning) | A `forbidden` rule found something on a page it applies to |

Both carry `Data`: `rule` (the name) and, for `extract-forbidden`, `values` (what was found,
same limits as above). Since several rules can fail on one page, `rule` is also set as the
issue's `analyze.InstanceKey`, so `compare` keeps one finding per rule.

## How values reach the report

Analyzers only return issues, and the analyzer must not change the runner's shape. So
`AnalyzePage` returns the page's values as one carrier issue (code `extract-values`,
severity info, `Data` holding the values), and `runner.Run` moves those carriers out of the
issue list into `Report.Extractions` right after `Pipeline.Finish`, before the site-wide
rollup and before `report.Build`. That way the carriers never count in the summary, never
reach `--fail-on`, never roll up (identical values on many pages would otherwise collapse
into one site-wide issue), and never appear in `compare`. The split is a single function in
the `extract` package, so a later move to the per-crawl database (stage 2) replaces one call.

## Registration and configuration

- Package `internal/analyze/extract`, registered as `extract` in `runner.BuildRegistry`
  after the AI-search analyzers.
- `runner.RegistryOptions` gets `ExtractRules []extract.Rule` (compiled). The zero value has
  no rules, and an analyzer with no rules does nothing, so it is off unless rules are given.
- `config.Config` gets `Extract ExtractConfig` (`rules`), `config.OutputConfig` gets
  `ExtractCSV`. `config` holds the plain rule spec and the `--extract` shorthand parser;
  `extract.Compile` turns specs into rules and reports errors.
- With no rules, `runner.Run` takes `extract` out of the selection, so `rep.Analyzers` does
  not list it and the audit report does not score the empty section. The audit also checks
  that section only when the report has `extractions`, which covers older reports.
- The `full` preset gets a "Custom extraction" section with `extract`; its intro says the
  section is empty unless rules were configured. The other presets leave it out, but
  configuring rules is itself the request to run them: when rules exist, `runner.Run` adds
  `extract` to a selection that left it out, and only `analyzers.disabled` stops it (the
  report then notes that the rules did not run).

## MCP and web API

Not in v1. The MCP `crawl` / `audit` tools and the web API build their config through
`crawlrequest`, which has no rule field yet; a report they return carries `extractions` only
if a config file supplied rules. Accepting rules there means a schema change in two public
interfaces plus UI in `web/`, so it is a follow-up once the YAML format has settled.

## Follow-ups

- **XPath rules** (`type: xpath`). Needs an XPath engine; the common choice is
  `github.com/antchfx/htmlquery` (with `antchfx/xpath`), which can read the parsed
  `golang.org/x/net/html` nodes goquery already holds, so no second parse.
- Rules in the MCP tools, the web API and the web UI.
- Value assertions (`expect: <regex>` that every value must match).
- An extraction appendix in the audit / PDF report.
