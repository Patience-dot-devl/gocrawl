---
id: "mcp"
title: "MCP server"
scope: "Running gocrawl as an MCP server, registering it with clients, and the `crawl` / `audit` / `list_presets` / `list_analyzers` tool schemas."
topic: "reference"
status: "current"
superseded_by: []
updated: 2026-12-16
depends_on: ["presets.md", "analyzers.md", "configuration.md", "output.md", "install.md"]
sources: ["../internal/mcpserver/server.go", "../cmd/gocrawl/mcp.go", "../internal/mcpserver/audit.go", "../internal/config/config.go"]
---
# MCP server guide

gocrawl can run as a [Model Context Protocol](https://modelcontextprotocol.io) server over
stdio, so agentic tools such as Conductor or Claude Code can drive crawls directly and reason
over the results. Source: [`internal/mcpserver/server.go`](../internal/mcpserver/server.go),
wired up in [`cmd/gocrawl/mcp.go`](../cmd/gocrawl/mcp.go).

## Starting the server

```sh
gocrawl mcp
```

This starts a Model Context Protocol server on **stdin/stdout** (the
`mcp.StdioTransport`). It speaks the protocol — it is not meant to be used interactively in a
terminal; an MCP client launches and talks to it.

## Registering with a client

**Claude Code (CLI):**

```sh
claude mcp add gocrawl -- gocrawl mcp
```

**Conductor / Claude Code config block** (`mcpServers`):

```json
{
  "mcpServers": {
    "gocrawl": { "command": "gocrawl", "args": ["mcp"] }
  }
}
```

The `command` must be on the client's `PATH` (e.g. installed via
`go install github.com/Patience-dot-devl/gocrawl/cmd/gocrawl@latest`), or use an absolute path
to the built binary.

**Claude Code plugin.** `/plugin install gocrawl --marketplace Patience-dot-devl/gocrawl`
registers this server and also adds the `site-report` skill, which produces a styled report
from a one-line prompt (see [Report presets](presets.md#one-prompt-reports-from-claude-code)).

`gocrawl mcp --reports-dir <dir>` sets where the `audit` tool writes its files (default
`~/.gocrawl/reports`).

## Tools

The server exposes four tools: `crawl`, `audit`, `list_presets` and `list_analyzers`.

### `crawl`

Crawl a website, run the analyzer pipeline, and return a structured report.

**Input** ([`CrawlInput`](../internal/mcpserver/server.go)) — only `url` is required; omitted
fields fall back to the built-in defaults:

| Field | Type | Default | Description |
| --- | --- | --- | --- |
| `url` | string | *(required)* | Seed URL (e.g. `https://example.com`). A bare host gets `https://` prepended. |
| `preset` | string | *(none)* | [Report preset](presets.md): `seo`, `geo`, `site-health`, `sea`, or `full`. Selects that audit's analyzers and opt-in checks; `analyzers`, `specialized` and `security_audit`, when given, override it. |
| `depth` | int | `0` | Maximum link hops from the seed (`0` = unlimited; the crawl is bounded by `max_pages`). |
| `max_pages` | int | `500` | Hard cap on pages crawled — the primary bound on crawl size. |
| `concurrency` | int | `4` | Parallel fetch workers. |
| `rate` | float | `0` | Max requests per second (`0` = unlimited). |
| `max_duration` | string | *(unlimited)* | Budget for active crawl time as a Go duration string, e.g. `90m`; on expiry the crawl stops early and still returns a partial report. |
| `render` | string | `raw` | `raw` (HTTP fetch) or `headless` (chromedp — renders JS and captures Core Web Vitals; needs a Chromium-class browser on PATH). |
| `analyzers` | string[] | *(all)* | Subset of analyzer names to run; empty runs all. |
| `specialized` | bool | `false` | Enable the opt-in specialized checks: AEO answer-lead, GEO quotable-density, WordPress security probes, Shopify `/products.json` probe. |
| `security_audit` | bool | `false` | Enable the opt-in [security audit](analyzers.md#security-audit-opt-in): TLS/certificate, cookie, and response-header checks. |
| `ignore_external_tagging` | bool | `true` | Suppress the `utm` analyzer's tagging-quality warnings for links leaving the domain. |
| `respect_robots` | bool | `true` | Obey `robots.txt`, including each host's `Crawl-delay` (capped at 60 seconds). |
| `subdomains` | bool | `false` | Follow links to subdomains of the seed host. |
| `follow_external` | bool | `false` | Follow links that leave the seed host entirely. |
| `include` | string[] | *(none)* | Only crawl URLs matching at least one regex. |
| `exclude` | string[] | *(none)* | Skip URLs matching any regex. |
| `follow_nofollow` | bool | `false` | Also follow links marked `rel="nofollow"`. |
| `strip_query` | bool | `false` | Ignore query strings (treat `?a=1` and `?a=2` as one URL); skips the query-dependent `utm` / `tracking` analysis. |
| `adaptive_delay` | bool | `true` | Slow the crawl automatically on HTTP 429/503, honoring `Retry-After`. |
| `timeout` | string | `15s` | Per-request timeout as a Go duration string. |
| `user_agent` | string | *(built-in)* | `User-Agent` header sent on every request. |
| `user_agents` | string[] | *(none)* | Pool of `User-Agent` strings to rotate across; supersedes `user_agent`. |
| `user_agent_rotation` | string | `round-robin` | `off`, `round-robin`, or `random`. |
| `proxy` | string | *(none)* | Proxy URL (`http(s)://` or `socks5://`; supports `user:pass@host`). |
| `proxies` | string[] | *(none)* | Pool of proxy URLs to rotate across. |
| `proxy_rotation` | string | `round-robin` | `off`, `round-robin`, `random`, or `sticky-host`. |
| `basic_auth` | string | *(none)* | HTTP Basic Auth credentials as `user:pass`, for sites gated by server-level Basic Auth (see [Configuration](configuration.md#http-basic-auth)). |
| `cookie` | string | *(none)* | Raw `Cookie` header sent on every request, for sites gated by an app-level session cookie rather than server-level Basic Auth, e.g. a Shopify storefront password page (see [Configuration](configuration.md#cookie-gated-sites-eg-a-shopify-storefront-password)). |
| `bearer_token` | string | *(none)* | Sent as `Authorization: Bearer <token>`, only to the seed host (plus subdomains when `subdomains` is on); raw render mode only. Can't be combined with `basic_auth` or a custom `Authorization` header (see [Bearer tokens](configuration.md#bearer-tokens)). The MCP server doesn't read `GOCRAWL_*` environment variables, so this value travels in the agent's tool arguments; prefer a `header_profile` containing an `Authorization: Bearer …` line. |
| `headers` | string[] | *(none)* | Extra request headers as `"Name: value"`, sent only to the seed host (plus subdomains when `subdomains` is on); raw render mode only. For secrets prefer `header_profile`. |
| `header_profile` | string | *(none)* | Name of a header file at `~/.gocrawl/headers/<name>.headers` on the server's machine, e.g. a Shopify crawler access signature. The agent passes only the name, so the secret never enters its context. A file path is deliberately not accepted (see [Custom request headers](configuration.md#custom-request-headers-eg-shopify-crawler-access-signatures)). |

**Output** ([`CrawlOutput`](../internal/mcpserver/server.go)): `{ "report": <Report> }`, where
`<Report>` is the crawl report documented in the [Output reference](output.md), without its
`site_map` tree and `extractions` table: `seed`, `started_at`, `finished_at`, `pages_crawled`, `preset`, `analyzers`,
`summary`, `issues`, `notes` and `coverage`.

Example call arguments:

```json
{ "url": "https://example.com", "depth": 2, "analyzers": ["seo", "links"] }
```

Trimmed example response:

```json
{
  "report": {
    "seed": "https://example.com",
    "started_at": "2026-06-09T10:00:00Z",
    "finished_at": "2026-06-09T10:00:07Z",
    "pages_crawled": 12,
    "summary": {
      "by_severity": { "error": 1, "warning": 3, "info": 20 },
      "by_analyzer": { "seo": 8, "links": 16 },
      "pages_by_status": { "200": 11, "404": 1 }
    },
    "issues": [
      {
        "analyzer": "seo",
        "url": "https://example.com/about",
        "severity": "warning",
        "code": "seo-missing-h1",
        "message": "Page has no <h1>"
      }
    ]
  }
}
```

The response's `coverage` omits `tape` and `tape_off` (the per-page crawl tape, one character
per page, which only the web UI uses); the other [coverage fields](output.md#coverage) are
included.

### `audit`

Crawl with a [report preset](presets.md) and write the finished, styled report to files, for
"make me an SEO report" requests. It returns file paths and a compact summary, not the full
issue list, so a large crawl doesn't flood the agent's context.

**Input** ([`AuditInput`](../internal/mcpserver/audit.go)): every `crawl` field above, with
`preset` **required**, plus:

| Field | Type | Default | Description |
| --- | --- | --- | --- |
| `formats` | string[] | `["audit", "json"]` | Files to write: `audit` (styled self-contained HTML), `pdf` (the same report as a PDF; needs Chrome or Chromium where the server runs), `json` (the raw report, re-renderable with `gocrawl render`). |

**Output** ([`AuditOutput`](../internal/mcpserver/audit.go)):

```json
{
  "files": {
    "audit": "/home/you/.gocrawl/reports/example.com/20261203T090000Z-seo.html",
    "json": "/home/you/.gocrawl/reports/example.com/20261203T090000Z-seo.json"
  },
  "summary": {
    "title": "SEO audit", "preset": "seo", "host": "example.com", "pages_crawled": 40,
    "score": 86, "grade": "B", "errors": 6, "warnings": 238, "info": 186, "issue_types": 11,
    "highlights": ["gocrawl crawled 40 pages of example.com on 3 December 2026.", "..."],
    "priorities": [
      { "code": "http-fetch-error", "analyzer": "redirects", "severity": "error",
        "headline": "The page could not be fetched at all.", "pages": 6, "section": "links" }
    ],
    "sections": [
      { "id": "on-page", "title": "On-page SEO", "score": 61, "grade": "D", "checked": true,
        "errors": 0, "warnings": 97, "info": 120 }
    ],
    "partial_coverage": true
  },
  "warnings": []
}
```

Files go to `<reports-dir>/<host>/<UTC timestamp>-<preset>.<ext>`; the file names are
generated, so a caller can't make the server write anywhere else. If the PDF can't be printed
(no browser), the other files are still written and `warnings` says why.

### `list_presets`

Lists the report presets with their title, description, opt-in modes and sections (each with
its analyzers). Takes no input.

### `list_analyzers`

Lists the available analyzers and their descriptions. Takes no input.

**Output** ([`ListAnalyzersOutput`](../internal/mcpserver/server.go)):

```json
{
  "analyzers": [
    { "name": "seo", "description": "On-page technical SEO: title, meta, canonical, headings, lang, viewport, charset, social tags" },
    { "name": "redirects", "description": "HTTP status codes, redirect chains/loops, slow responses, mixed content" }
  ]
}
```

See the [Analyzer reference](analyzers.md) for the full list and every issue code.

## Notes

- The MCP `crawl` tool builds its configuration from [`config.Default()`](../internal/config/config.go)
  and applies only the fields you pass — it does **not** read a YAML config file or
  `GOCRAWL_*` environment variables. Pass options as tool arguments.
- `render: "headless"` renders each page in a headless browser and captures lab Core Web
  Vitals, as `--render headless` does on the CLI. The browser runs on the MCP server's
  machine, so that machine needs a Chromium-class browser (Chrome, Chromium, or Edge) installed
  (see [Headless rendering](install.md#headless-rendering-optional)); without one the crawl
  fails with a tool error instead of falling back to raw fetching.
- Headless mode refuses credentials: a crawl that combines `render: "headless"` with
  `basic_auth` (or `user:pass@` in the URL), `cookie`, `headers`, `header_profile`, or
  `bearer_token` fails with a tool error. Chromium can't scope them to the target host, so
  they would go to every third-party resource the page loads. Use raw mode for gated sites.
