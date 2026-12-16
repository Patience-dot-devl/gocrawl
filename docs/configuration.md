---
id: "configuration"
title: "Configuration"
scope: "Every option, flag, env var, and default; config layering; analyzer selection; annotated example config."
topic: "reference"
status: "current"
superseded_by: []
updated: 2026-12-16
depends_on: ["output.md", "presets.md", "storage.md", "analyzers.md", "web.md", "mcp.md"]
sources: ["../internal/config/config.go", "../internal/crawler/types.go", "../internal/analyze/analyze.go", "../configs/example.yaml"]
---
# Configuration reference

gocrawl reads its settings from four layers. Later layers override earlier ones:

1. **Built-in defaults** — see [`config.Default()`](../internal/config/config.go) and
   [`crawler.DefaultOptions()`](../internal/crawler/types.go).
2. **YAML config file** — passed with `--config <path>` (`-c`). Generate a starting file
   with `gocrawl init`.
3. **Environment variables** — `GOCRAWL_*` (see [Environment variables](#environment-variables)).
4. **Command-line flags** — e.g. `--depth`, `--max-pages`.

So a value set in YAML overrides the default, an env var overrides YAML, and a CLI flag
overrides everything.

> The positional seed URL argument to `gocrawl crawl <url>` overrides the `seed:` field in
> the config file.

## Options

Every option, its YAML key, the CLI flag that sets it (if any), type, and the **effective
default** (the value used when you set nothing).

| YAML key | CLI flag | Type | Default | Description |
| --- | --- | --- | --- | --- |
| `seed` | *(positional arg)* | string | — | Seed URL to start from. The `crawl <url>` argument overrides it. |
| `render` | `--render` | string | `raw` | `raw` (HTTP fetch) or `headless` (chromedp — renders JS and captures Core Web Vitals; requires a Chromium-class browser on PATH). |
| `crawl.max_depth` | `--depth` / `-d` | int | `0` | Link hops from the seed (`0` = unlimited). By default the crawl is bounded by `max_pages`, not depth, so it walks the whole site rather than stopping shallow. |
| `crawl.max_pages` | `--max-pages` | int | `500` | Hard cap on pages crawled (`0` = unlimited) — the primary bound on crawl size. When it (or a depth limit) leaves in-scope URLs un-fetched, the report flags **partial coverage** (see [Output](output.md#coverage)). |
| `crawl.concurrency` | `--concurrency` | int | `4` | Parallel fetch workers (`<=0` is treated as 1). |
| `crawl.rate_per_second` | `--rate` | float | `0` | Max requests/second across the crawl (`0` = unlimited). |
| `crawl.adaptive_delay` | `--adaptive-delay` | bool | `true` | Automatically slow the crawl when the server responds with HTTP 429/503: the requests-per-second rate is halved on each trigger (down to one request every 10s), and any `Retry-After` header is honored. See below. |
| `crawl.verbose` | `--verbose` / `-v` | bool | `false` | Log each fetch (URL, status, duration) and every rate-limit change to stderr while crawling. |
| `crawl.user_agent` | `--user-agent` | string | `gocrawl/0.1 (+https://github.com/Patience-dot-devl/gocrawl)` | `User-Agent` header sent on every request. Useful when a site allow-lists a specific UA to exempt the crawler from a CAPTCHA. The bare `gocrawl` command also accepts `--user-agent` to pre-fill the interactive menu, and the menu has a User-Agent field. |
| `crawl.user_agents` | `--user-agents` | list of string | *(none)* | Pool of `User-Agent` strings to rotate across; supersedes `user_agent` when set. See [Rotating proxies and User-Agents](#rotating-proxies-and-user-agents). |
| `crawl.user_agent_rotation` | `--user-agent-rotation` | string | `round-robin` | How a multi-entry `user_agents` pool is picked: `off`, `round-robin`, or `random`. |
| `crawl.proxy` | `--proxy` | string | *(none)* | Route requests through this proxy URL (`http(s)://` or `socks5://`; supports `user:pass@host`). Prepended to `proxies` when both are set. |
| `crawl.proxies` | `--proxies` | list of string | *(none)* | Pool of proxy URLs to rotate across. See [Rotating proxies and User-Agents](#rotating-proxies-and-user-agents). |
| `crawl.proxy_rotation` | `--proxy-rotation` | string | `round-robin` | How a multi-entry proxy pool is picked: `off`, `round-robin`, `random`, or `sticky-host`. |
| `crawl.basic_auth` | `--basic-auth` | string | *(none)* | HTTP Basic Auth credentials as `user:pass`, for sites gated by server-level Basic Auth (common on staging/acceptance environments). See [HTTP Basic Auth](#http-basic-auth). The interactive menu has separate username/password fields for this. |
| `crawl.cookie` | `--cookie` | string | *(none)* | Raw `Cookie` header, for sites gated by an app-level session cookie. See [Cookie-gated sites](#cookie-gated-sites-eg-a-shopify-storefront-password). |
| `crawl.headers` | `--header` (repeatable) | list of string | *(none)* | Extra request headers as `"Name: value"`, sent only to the crawled host. See [Custom request headers](#custom-request-headers-eg-shopify-crawler-access-signatures). |
| `crawl.header_file` | `--header-file` | string | *(none)* | Path to a file of `Name: value` lines, merged into `headers`. |
| `crawl.header_profile` | `--header-profile` | string | *(none)* | Name of a header file stored at `~/.gocrawl/headers/<name>.headers`, merged into `headers`. The only header source the MCP server and web API accept besides inline `headers`. |
| `crawl.bearer_token` | `--bearer-token` | string | *(none)* | Token sent as `Authorization: Bearer <token>`, scoped like `basic_auth`. Can't be combined with `basic_auth` or a custom `Authorization` header. See [Bearer tokens](#bearer-tokens). |
| `crawl.timeout` | — | duration | `15s` | Per-request timeout (e.g. `"10s"`, `"500ms"`). |
| `crawl.max_duration` | `--max-duration` | duration | `0` (unlimited) | Budget for the crawl's active time (e.g. `"90m"`); time spent paused in the web UI doesn't count. On expiry the crawl stops early and still writes a report from whatever was fetched, flagged as **partial coverage** (see [Output](output.md#coverage)) — the same mechanism a Ctrl-C interruption uses. |
| `crawl.max_body_bytes` | — | int | `5242880` (5 MiB) | Cap on a single response body. |
| `crawl.respect_robots` | `--respect-robots` | bool | `true` | Obey `robots.txt` while crawling: skip disallowed URLs and wait out each host's `Crawl-delay` (capped at 60 seconds, on top of `rate_per_second`). |
| `crawl.allow_subdomains` | `--subdomains` | bool | `false` | Follow links to subdomains of the seed host. |
| `crawl.follow_external` | `--external` | bool | `false` | Crawl links that leave the seed host. |
| `crawl.follow_nofollow` | — | bool | `false` | Follow links marked `rel="nofollow"`. |
| `crawl.urls` | `--list FILE` | list | *(empty)* | List mode: crawl exactly these URLs and follow no links. `--list` reads them from a file. See [List mode](#list-mode). |
| `crawl.from_sitemap` | `--from-sitemap` | bool | `false` | List mode with the URLs in the seed's sitemap. See [List mode](#list-mode). |
| `crawl.strip_query` | `--strip-query` | bool | `false` | Ignore query strings (treat `?a=1` and `?a=2` as one URL). Skips the query-dependent analyzers — see below. |
| `crawl.include` | `--include` | list of regex | *(none)* | Only crawl URLs matching at least one pattern. |
| `crawl.exclude` | `--exclude` | list of regex | *(none)* | Skip URLs matching any pattern. |
| `preset` | `--preset` / `-p` | string | *(empty)* | Report preset: `seo`, `geo`, `site-health`, `sea`, or `full`. Picks the analyzers (unless `analyzers.enabled` is set) and opt-in checks for that audit, and shapes the `audit` / `pdf` report. See [Report presets](presets.md). |
| `output.format` | `--format` / `-f` | string | `json` | `json`, `csv`, `html`, `audit` (styled audit report), or `pdf` (the audit as a PDF; needs Chrome/Chromium). See [Report presets](presets.md). |
| `output.path` | `--out` / `-o` | string | *(empty = stdout)* | File to write the report to. |
| `output.save_html` | `--save-html` | string | *(none)* | Also save every crawled HTML page, gzipped with an index, to this directory for later analysis without recrawling. See [Saved HTML](output.md#saved-html). |
| `output.sitemap_path` | `--sitemap` | string | *(none)* | Also write a standard `sitemap.xml` of crawled pages here. The HTML report always includes a [Site map tab](output.md#site-map). |
| — | `--save` | bool | `false` | Also save the report, and a SQLite crawl database beside it, to the crawl store, for `gocrawl history`, `compare` and `render`. See [Storage & comparison](storage.md). |
| `store.dir` | `--store-dir` | string | *(empty = `~/.gocrawl/crawls`)* | Where `--save` writes crawls and where `history` / `compare` / `render` read them. See [Crawl store](#crawl-store). |
| `output.extract_csv` | `--extract-csv` | string | *(none)* | Also write the custom extraction values to this CSV: one row per page, one column per rule. See [Custom extraction](#custom-extraction). |
| `output.fail_on` | `--fail-on` | string | *(empty)* | Exit with a non-zero status, after writing the report, if any issue is at or above this severity: `error`, `warning`, or `info`. See [Failing a CI build](#failing-a-ci-build). |
| `output.per_page_info` | `--per-page-info` | bool | `false` | List every `info` finding on its page. By default an `info` finding that repeats identically across most of a host's pages is reported once for the host; see [Site-wide findings](output.md#site-wide-findings). |
| `analyzers.enabled` | `--analyzers` | list | *(empty)* | Allow-list of analyzers (see below). |
| `analyzers.disabled` | — | list | *(empty)* | Deny-list of analyzers (see below). |
| `analyzers.specialized` | `--specialized` | bool | `false` | Enable the opt-in specialized checks: AI-search heuristics, WordPress security probes, and the Shopify `/products.json` probe (see below). |
| `analyzers.security_audit` | `--security-audit` | bool | `false` | Enable the opt-in security audit: TLS/certificate, cookie, and response-header checks (see below). |
| `analyzers.check_external` | `--check-external` | bool | `false` | Check outbound links and the images, scripts and stylesheets pages load. Sends requests to other sites. See [Outbound links and page resources](analyzers.md#outbound-links-and-page-resources-opt-in). |
| `analyzers.ignore_external_tagging` | `--ignore-external-tagging` | bool | `true` | Suppress the `utm` analyzer's tagging-quality warnings for links leaving the domain (see below). |
| `extract.rules` | `--extract NAME=KIND:EXPR` (repeatable) | list of rules | *(none)* | Custom extraction rules: CSS selectors and regular expressions whose values the report lists per URL. See [Custom extraction](#custom-extraction). No environment variable. |

### A note on flag defaults

The `--depth`, `--max-pages`, and `--concurrency` flags show `0` as their flag default, but
a flag is only applied when you actually pass it. If you omit the flag, the value comes from
the config file or the built-in defaults in the table above (depth `0` = unlimited, max-pages
`500`, concurrency `4`). Passing `--max-pages 0` or `--depth 0` explicitly means *unlimited*.

### include / exclude patterns

`include` and `exclude` are [Go regular expressions](https://pkg.go.dev/regexp/syntax)
matched against the full URL string. `exclude` is evaluated first; if `include` is non-empty,
a URL must match at least one include pattern to be crawled.

> **The seed is filtered too, and URLs are normalized before matching.** Two things trip
> people up here, and both fail the same silent way — the seed is rejected, so the crawl
> finishes with **zero pages**, no error, and no note explaining why:
>
> 1. `include` is applied to every URL the crawl considers, *including the seed*. So
>    `--include '/blog'` on a seed of `https://example.com/` rejects the seed itself.
> 2. Matching happens against the **normalized** URL, which has any trailing slash stripped
>    from a non-root path. So `--include '/blog/'` never matches a seed of
>    `https://example.com/blog/` — that URL is normalized to `.../blog` first. (Only the
>    matching uses that form: the page is fetched as written, trailing slash kept, and
>    robots.txt is checked against the path actually requested.)
>
> Write include patterns without a trailing slash, and either seed inside the included
> section or alternate the seed in explicitly:
>
> ```sh
> gocrawl crawl https://example.com/blog/ --include '/blog'                     # ✅ crawls /blog + /blog/*
> gocrawl crawl https://example.com --include '/blog|^https://example\.com/?$'  # ✅ root seed + /blog/*
> gocrawl crawl https://example.com --include '/blog'                           # ❌ 0 pages: seed rejected
> gocrawl crawl https://example.com/blog/ --include '/blog/'                    # ❌ 0 pages: trailing slash
> ```

#### Reaching product pages on a large store

A crawl is breadth-first, so a small `--max-pages` spends its whole budget near the seed. On a
large Shopify store the homepage links to thousands of collection, filter and content URLs at
depth 1, and a crawl of a few dozen pages never reaches `/products/`: two test runs totalling
55 pages fetched no product page at all. The product checks of the `shopify` and `structured`
analyzers then have nothing to look at. Point the crawl at the products:

```sh
# The products the store's sitemap lists (list mode: the seed itself is not crawled)
gocrawl crawl https://shop.example --from-sitemap --include '/products/' --max-pages 100

# Or walk the catalogue: seed the all-products collection and stay inside it
gocrawl crawl https://shop.example/collections/all --include '/collections/all|/products/' --max-pages 100
```

In the second form the seed matches `/collections/all`, so it is not rejected, and its
`?page=N` pages match too. Products are also reached as `/collections/all/products/<handle>`;
with a canonical to `/products/<handle>`, the site-wide counts count each product once.

The example config excludes common asset types:

```yaml
crawl:
  exclude:
    - "\\.(?:png|jpe?g|gif|svg|webp|ico|css|js|pdf|zip)(?:\\?|$)"
```

### Rotating proxies and User-Agents

For large audits — or sites that throttle or block a single client IP / `User-Agent` — gocrawl
can spread requests across a pool of proxies and/or `User-Agent` strings. This is meant for
crawling sites you own or are authorized to audit; it does not change robots.txt or rate-limit
behavior (see the note at the end).

**User-Agents.** Set a pool with `user_agents` (or `--user-agents`). When non-empty it
supersedes the single `user_agent`, and `user_agent_rotation` decides how one is chosen per
request:

- `off` — always use the first entry.
- `round-robin` (default) — cycle through the list in order.
- `random` — pick a uniformly random entry per request.

```sh
gocrawl crawl https://example.com \
  --user-agents "Mozilla/5.0 (Windows NT 10.0; Win64; x64) ...,Mozilla/5.0 (Macintosh; ...)" \
  --user-agent-rotation random
```

A common audit use is **cloaking detection** — crawl once with a Googlebot `User-Agent` and
once with a browser one, then diff the reports to spot UA-conditional serving.

**Proxies.** Set a single proxy with `proxy` / `--proxy`, or a pool with `proxies` /
`--proxies` (the single `proxy`, if also set, is prepended to the pool). Each entry is an
`http://`, `https://`, or `socks5://` URL; a bare `host:port` is treated as `http://`.
Credentials may be embedded as `user:pass@host` (raw mode only). `proxy_rotation` selects one
per request:

- `off` — always use the first proxy.
- `round-robin` (default) — cycle through the pool in order.
- `random` — pick a uniformly random proxy per request.
- `sticky-host` — map each target host to a fixed proxy (by hash), so every request to one host
  leaves from the same IP. Useful to avoid a server seeing one session arrive from several IPs.

```sh
gocrawl crawl https://example.com \
  --proxies "http://user:pass@gw1.proxy.net:8080,socks5://gw2.proxy.net:1080" \
  --proxy-rotation sticky-host
```

When no proxy is configured, gocrawl honors the standard `HTTP_PROXY` / `HTTPS_PROXY` /
`NO_PROXY` environment variables (Go's default behavior).

**Headless mode caveats.** Under `--render headless`, `User-Agent` rotation still applies
per page (via a CDP override), but Chromium accepts only one proxy per browser process, so
headless mode uses the **first** proxy in the pool and proxy credentials are not sent. Run raw
mode (the default) for full per-request proxy rotation.

**This is not an evasion switch.** Rotation is independent of `respect_robots` and the rate
limiter / adaptive delay, which remain per-crawl and stay in force. The intended use is keeping
authorized audits from tripping WAF false-positives and testing UA/IP-conditional serving — not
bypassing access controls.

### HTTP Basic Auth

Some sites — most often staging/acceptance environments — sit behind a reverse-proxy realm
challenge that gates the entire host with HTTP Basic Auth, independent of any app-level login.
Set `basic_auth` (or `--basic-auth`) to `user:pass` to send credentials on every request to that
host:

```sh
gocrawl crawl https://staging.example.com --basic-auth "svc-crawler:s3cret"
```

**Scoping.** The `Authorization` header is sent only to the **seed host** — plus its
subdomains when `allow_subdomains` / `--subdomains` is set — and never over a scheme
downgrade from `https` to plain `http` (an `http` → `https` upgrade is fine, since that's not
a downgrade). Any request outside that scope is made without credentials, so they can't leak
to another domain or travel in cleartext. Concretely:

- Both checks are re-evaluated on **every redirect hop**, not just the first request, so a
  redirect to a host outside the credential scope is followed without the header.
- With `--subdomains`, a redirect from the seed host to a *sibling* subdomain of it (say
  `example.com` → `www.example.com`) **does** carry the header, because that subdomain is
  inside the credential scope.
- Credential scope is deliberately *narrower* than crawl scope: `--external` widens what
  gocrawl will crawl, but never what it will authenticate to. A crawl with `--external
  --basic-auth` does not send the seed's credentials to the third-party hosts it follows.
- The analyzers that fetch a few extra resources (`sitemap`, `geo`, `wordpress`, `shopify`) use the same
  credential scope. So a `Sitemap:` directive in `robots.txt` pointing at another host — a CDN
  or a separate subdomain without `--subdomains` — is fetched **anonymously**, and on a site
  whose Basic Auth realm also covers that host the sitemap will come back `401` and be
  reported as unreachable. Crawl the host that serves the sitemap directly, or add
  `--subdomains` if it's a subdomain of the seed.

**Not supported with `--render headless`.** Chromium's extra-headers mechanism has no per-host
equivalent: it would attach the `Authorization` header to every request the page makes,
including third-party subresources (fonts, analytics, ads) on other hosts. `--basic-auth` with
`--render headless` is rejected with an error; use raw mode (the default) for auth-gated sites.

### Cookie-gated sites (e.g. a Shopify storefront password)

Some sites gate access at the application layer with a session cookie rather than a server-level
Basic Auth realm — the most common case is a Shopify store's storefront password page, which sets
a signed session cookie (`_shopify_essential`) once you enter the password in a browser. gocrawl
has no login-form automation, but if you already have a valid session in your browser you can
hand that cookie to the crawler instead. Set `cookie` (or `--cookie`) to the raw `Cookie` header
value:

```sh
gocrawl crawl https://your-store.myshopify.com --cookie "_shopify_essential=:AZ_...:"
```

To get the value: open the site in a browser past the password page, then in DevTools →
Application (Chrome) / Storage (Firefox) → Cookies, copy the value of the session cookie set for
that host (for Shopify, `_shopify_essential`; the exact name can vary by site/platform).

**Scoping.** Identical to `--basic-auth` above: the `Cookie` header is sent only to the seed
host (plus subdomains under `--subdomains`), never survives a scheme downgrade, is re-checked on
every redirect hop, and is restricted the same way for the `sitemap`/`geo`/`wordpress`/`shopify`
analyzers' extra fetches. Not supported with `--render headless`, for the same per-host-scoping
reason as `--basic-auth`.

### Custom request headers (e.g. Shopify crawler access signatures)

Some sites let a specific crawler past their bot protection when it sends agreed-upon headers.
The main case is Shopify's **crawler access signatures**: a store owner creates one in the
Shopify admin under *Online Store → Preferences → Crawler access*, and Shopify hands back three
headers — `Signature`, `Signature-Input`, and `Signature-Agent` — that a crawler sends on every
request to get past the storefront's bot protection and its rate limiting. Each signature is
valid for one domain and expires after at most three months. Any other header-based access
token works the same way.

There are three ways to supply headers, and they can be combined:

```sh
# Inline, repeatable. Fine for a quick test; the value lands in shell history and `ps`.
gocrawl crawl https://example.com --header "X-Access-Token: abc123"

# From a file: one "Name: value" per line, '#' comments and blank lines allowed.
gocrawl crawl https://uk.example-store.com --header-file ~/secrets/uk.headers

# From a named profile: ~/.gocrawl/headers/<name>.headers, same format.
gocrawl crawl https://uk.example-store.com --header-profile uk
```

A header file for a Shopify signature looks like this (values abbreviated):

```text
# UK store — created 2026-09-28, expires 2026-12-27
Signature: sig1=:jR3...Zw==:
Signature-Input: sig1=("@authority" "signature-agent");created=...;expires=...;keyid="...";alg="ed25519";tag="web-bot-auth"
Signature-Agent: https://shopify.com
```

Keep it readable only by you (`chmod 600`), and outside any repository.

**Profiles are how agents and the web UI use secrets.** The MCP `crawl` tool and the web API
accept `headers` (inline values) and `header_profile` (a name), but deliberately **not** a file
path: a path would let any caller make gocrawl read an arbitrary local file and send its
`key: value` lines to a host of the caller's choosing. A profile name can only resolve to a file
directly inside `~/.gocrawl/headers/`, and passing the name keeps the signature itself out of
the agent's conversation and logs. One profile per domain (`uk`, `de`, …) matches how Shopify
issues signatures.

The web UI's Settings view lists, creates, edits and deletes profiles; it validates each one with
the same parser a crawl uses and writes the file with mode `0600`. The same operations are
available as the `/api/header-profiles` routes of
the [web API](web.md#api). Error messages about a profile never contain a header value.

**Precedence.** Sources merge as profile, then file, then inline `--header`; for a header name
set more than once the later source wins, so an inline `--header` can override a single value
from a file. From the environment, use `GOCRAWL_CRAWL_HEADER_FILE` or
`GOCRAWL_CRAWL_HEADER_PROFILE` — `GOCRAWL_CRAWL_HEADERS` goes through the environment's
comma-separated list decoding, which splits values like `Signature-Input` apart.

**Refused names.** `Host`, `Content-Length`, `Transfer-Encoding`, `Accept-Encoding`, and the
hop-by-hop headers (`Connection`, `Keep-Alive`, `Upgrade`, …) are managed by the HTTP client, and
`Cookie` and `User-Agent` have their own options (`--cookie`, `--user-agent`), so all of these
are rejected with an error pointing at the fix. A custom `Authorization` header is allowed, but
not together with `--basic-auth`, which sets the same header. Names and values are validated as
HTTP field syntax, so a value containing a line break is rejected rather than smuggling in
another header.

**Scoping.** Custom headers are treated as credentials, exactly like `--basic-auth` and
`--cookie`: sent only to the seed host (plus subdomains under `--subdomains`), never over an
https → http downgrade, re-checked on every redirect hop, and sent on the same terms for
`robots.txt` and the `sitemap`/`geo`/`wordpress`/`shopify` analyzers' extra fetches. Not
supported with `--render headless`, for the same per-host-scoping reason.

With a valid Shopify signature the crawl should no longer need the slow, single-worker settings
otherwise used to stay under Shopify's rate limits. Keep `adaptive_delay` on regardless, and if
the store still answers with 429s, check the signature: Shopify treats a rate-limited signed
crawler as one whose signature isn't valid (expired, or created for a different domain).

### Bearer tokens

Staging sites and APIs behind an OAuth-style gateway often expect
`Authorization: Bearer <token>`. Pass the token with `--bearer-token`, `crawl.bearer_token`, or
`GOCRAWL_CRAWL_BEARER_TOKEN` (the environment keeps it out of shell history and `ps`):

```sh
GOCRAWL_CRAWL_BEARER_TOKEN="$STAGING_TOKEN" gocrawl crawl https://staging.example.com
```

The token travels the custom-headers path, so it gets exactly the same scoping: only the seed
host (plus subdomains under `--subdomains`), never over an https → http downgrade, re-checked on
every redirect hop, and not supported with `--render headless`. A pasted `Bearer ` prefix is
accepted. Combining it with `--basic-auth` or a custom `Authorization` header (inline, from a
header file, or from a profile) is an error, because all of them set the same header; the error
never repeats the token. The MCP `crawl` tool and the web API take it as `bearer_token`; the web
UI never saves it.

### List mode

List mode crawls a fixed set of URLs and follows no links from them. Use it to audit a set of ad
landing pages, or exactly the pages a sitemap declares:

```sh
gocrawl crawl --list landing-pages.txt -f html -o landing.html
gocrawl crawl https://example.com --from-sitemap
cat urls.txt | gocrawl crawl --list -
```

- `--list FILE` (`crawl.urls` in YAML) takes one URL per line; blank lines and lines starting
  with `#` are skipped, and a URL without a scheme gets `https://`. `-` reads stdin.
- `--from-sitemap` (`crawl.from_sitemap`) crawls every in-scope URL the seed's sitemap lists
  (found through robots.txt or the usual paths). It fails when there is no sitemap with
  in-scope URLs. It combines with `--list`.
- The seed fixes the crawl's scope and the host credentials go to, as in a normal crawl. With
  `--list` it defaults to the first listed URL. Listed URLs on another host are skipped unless
  `--external` is set; robots.txt, `include`/`exclude` and `--max-pages` apply as usual.
  `--depth` has no effect.
- Each page's links are still read, so the analyzers check them; they are just not crawled.
- A report note says how many listed URLs were crawled, and how many were skipped and why.

### Failing a CI build

`--fail-on SEVERITY` (`output.fail_on`) makes `gocrawl crawl` exit with a non-zero status
when the report holds an issue at or above that severity (`error` > `warning` > `info`). The
report is written first, so the build still has it:

```sh
gocrawl crawl https://staging.example.com --fail-on error -f html -o report.html
```

To fail only on issues a change *introduced*, compare against a baseline crawl instead: see
[`gocrawl compare --fail-on-new`](storage.md#ci-gate----fail-on-new).

## Selecting analyzers

Which analyzers run is decided by `analyzers.enabled` / `analyzers.disabled` (see
[`Registry.Select`](../internal/analyze/analyze.go)):

- If **`enabled` is non-empty**, only those analyzers run (any unknown names are ignored).
- Otherwise **all** analyzers run **except** any listed in `disabled`.

The `--analyzers` CLI flag sets `enabled`. Analyzer names: `seo`, `redirects`, `links`,
`robots`, `sitemap`, `structured`, `perf`, `images`, `urls`, `security`, `pagination`,
`hreflang`, `amp`, `duplicates`, `content`, `botwall`, the CMS-specific `wordpress` and
`shopify`, the SEA analyzers `utm`, `tracking`, `datalayer`, `landing`, `consent`, the
AI-search analyzers `aeo`, `geo`, and `extract` (custom extraction). See the
[Analyzer reference](analyzers.md).

`extract` is the one exception to the allow-list: when extraction rules are configured it runs
even if a preset or `enabled` leaves it out, since configuring rules is the request to run
them. Only `disabled: ["extract"]` stops it.

```sh
# Only SEO, links, and redirects
gocrawl crawl https://example.com --analyzers seo,links,redirects
```

```yaml
analyzers:
  disabled: ["perf"]   # run everything except perf
```

### strip_query and query-dependent analyzers

`crawl.strip_query` drops the query string while crawling, so URLs that differ only by their
query collapse to one. Because of that, analyzers that read query parameters — `utm` (UTM tags
on outbound links), `landing` (campaign `utm_*` params identify landing pages), and `wordpress`
(the `?p=`, `?attachment_id=`, `?s=` URL checks) — would have nothing to inspect. When
`strip_query` is on they are **automatically skipped** rather than run with empty input, and the
report records a `notes` entry (printed as a `note:` line on the CLI) listing what was skipped.
This is independent of the `enabled`/`disabled` lists: a query-dependent analyzer is skipped even
if you explicitly enable it alongside `strip_query`.

### Adaptive crawl delay (HTTP 429/503)

`crawl.adaptive_delay` (on by default) makes the crawl back off automatically when a server
signals it is overloaded. On any HTTP **429 Too Many Requests** or **503 Service Unavailable**
response, the engine halves its effective requests-per-second and applies that new rate to all
subsequent fetches. Repeated triggers keep halving the rate down to a floor of one request every
10 seconds. If the crawl was running unrestricted (`rate_per_second: 0`), the first trigger drops
it to 1 req/s before halving from there.

A burst of 429s arriving close together (e.g. several concurrent workers) backs the crawl off
once rather than collapsing straight to the floor — adjustments within 2 seconds of the last one
are ignored. When the response carries a `Retry-After` header (delay-seconds or HTTP-date), the
crawl never goes faster than it asks, even below the heuristic floor.

Turn it off with `--adaptive-delay=false` if you want a fixed rate regardless of server
responses. Pair it with `--verbose` to see each rate change logged as it happens.

### Specialized checks

`analyzers.specialized` (or the `--specialized` flag) is independent of the allow/deny lists.
It turns on opt-in checks that are off by default: two lower-confidence AI-search heuristics
(`aeo-no-answer-lead` and `geo-low-quotable-density`) and the `wordpress` analyzer's active
security-endpoint probes (`wp-xmlrpc-enabled`, `wp-user-enumeration-rest`,
`wp-user-enumeration-author`, `wp-directory-listing`, `wp-readme-exposed`), plus the `shopify`
analyzer's `/products.json` catalogue-exposure probe (`shopify-products-json-exposed`). The affected
analyzers always run their other checks; this toggle only adds these. See the
[Specialized AI-search checks](analyzers.md#specialized-ai-search-checks) note for details.

```sh
gocrawl crawl https://example.com --specialized
```

### Security audit

`analyzers.security_audit` (or the `--security-audit` flag) is likewise independent of the
allow/deny lists. It adds a second pass to the `security` analyzer covering transport and
cookie configuration: TLS protocol version and cipher suite, certificate expiry and chain
health, `Set-Cookie` attributes, and response-header policy (HSTS quality, framing protection,
`Referrer-Policy`, version disclosure). The analyzer's baseline checks run either way.

Unlike the WordPress probes above, the audit is **passive** — it reads the responses the crawl
already made and opens no extra connections. Its findings are host-wide server configuration,
so they are reported once per host rather than per page. The TLS and certificate checks need
`--render raw` (the default); headless rendering does not expose the handshake, and the report
notes when they were skipped for that reason.

```sh
gocrawl crawl https://example.com --security-audit
```

See the [`security` analyzer reference](analyzers.md#security--security-headers-insecure-forms-and-the-opt-in-tlscookie-audit)
for every issue code and threshold.

### Ignoring external-link UTM tagging

`analyzers.ignore_external_tagging` (or `--ignore-external-tagging`) is on by default. The
`utm` analyzer's 4 per-link tagging-quality checks (`utm-partial-tagging`, `utm-empty-value`,
`utm-duplicate-param`, `utm-inconsistent-casing`) are skipped for links where
`crawler.Link.External` is true — a page's own outbound links to a third party (e.g. a widget's
"powered by" badge) often carry tagging the site owner doesn't control and can't fix. The
`utm-summary` rollup and `utm-internal-tagged` are unaffected either way.

```sh
gocrawl crawl https://example.com --ignore-external-tagging=false
```

### Custom extraction

`extract.rules` pulls your own values out of every crawled page: a price, an SKU, an author,
a tag-manager container ID, the number of product cards. Each rule is a CSS selector or a
regular expression (Go's RE2 syntax). The values are listed per URL in the report — the JSON
`extractions` field, the HTML report's **Extraction** tab, and the wide CSV that
`output.extract_csv` / `--extract-csv` writes — and do not count as issues. See
[Extracted values](output.md#extracted-values) for the formats.

```yaml
extract:
  rules:
    - name: price
      type: css
      expr: "[itemprop=price]"
      value: attr
      attribute: content
      urls: "/products/"
      required: true
    - name: gtm
      type: regex
      expr: "GTM-[A-Z0-9]{4,8}"
    - name: old-checkout-links
      type: css
      expr: 'a[href*="/checkout-v1/"]'
      value: count
      forbidden: true
```

| Key | Default | Meaning |
| --- | --- | --- |
| `name` | *(required)* | Unique; letters, digits, `-` and `_`. The JSON key and CSV column, so `url` and `truncated` are reserved. |
| `type` | *(required)* | `css` or `regex`. XPath is not supported yet. |
| `expr` | *(required)* | The CSS selector (groups like `h1, h2` work) or the regular expression. |
| `value` | `text` (css), `match` (regex) | css: `text` (whitespace collapsed), `html` (outer HTML), `attr`, `count`. regex: `match`, `count`. `count` gives one value, the number of matches. |
| `attribute` | — | The attribute to read with `value: attr`. Elements without it are skipped. |
| `group` | `1` if the pattern has a capture group, else `0` | Regex only: which capture group is the value. `0` is the whole match. |
| `limit` | `10` | Values kept per page, `1` to `100`. More matches mark the page's row truncated. |
| `urls` | *(every page)* | A regex matched against the page URL; the rule runs only on pages that match. |
| `source` | `rendered` | With `--render headless`, `raw` reads the HTML as served, before JavaScript, instead of the rendered page. No effect in raw mode. |
| `required` | `false` | Report `extract-missing` on each page where the rule finds nothing (a count of zero is nothing). |
| `forbidden` | `false` | Report `extract-forbidden` on each page where the rule finds something. Not together with `required`. |
| `severity` | `warning` | Severity of the rule's `extract-missing` / `extract-forbidden` issues: `info`, `warning` or `error`. |

Rules run on HTML pages with a 2xx status; error pages, redirects and other content types are
skipped. A value longer than 1,000 characters is cut and ends in `…`. A regex rule scans at
most 10,000 matches per page, so a count above that is reported as `10000+`; a regex match
whose capture group took no part gives no value. At most 100 rules. A bad
rule (an invalid selector or pattern, a duplicate name, an unknown option) stops the crawl
before anything is fetched, with an error naming the rule.

On the command line, `--extract NAME=KIND:EXPR` adds a rule; repeat it for more. `KIND` ends
at the first colon, so the expression may contain colons:

| KIND | Rule |
| --- | --- |
| `css` | `type: css`, `value: text` |
| `css@ATTR` | `type: css`, `value: attr`, `attribute: ATTR` |
| `css-html` | `type: css`, `value: html` |
| `css-count` | `type: css`, `value: count` |
| `regex` | `type: regex`, `value: match` |
| `regex-count` | `type: regex`, `value: count` |

```sh
gocrawl crawl https://example.com --format html -o report.html \
  --extract 'h1=css:h1' \
  --extract 'og-image=css@content:meta[property="og:image"]' \
  --extract 'gtm=regex:GTM-[A-Z0-9]+' \
  --extract-csv extraction.csv
```

`required`, `forbidden`, `limit`, `urls`, `group`, `source` and `severity` are set in the
config file only. If `--extract-csv` is given but no rules ran, or the file can't be written,
the report says so in its notes and is still written. The MCP server and the web API do not accept rules yet.

### Crawl store

`store.dir` (or the `--store-dir` flag, or `GOCRAWL_STORE_DIR`) sets where `gocrawl crawl
--save` writes crawls and where `gocrawl history` / `gocrawl compare` read them. Empty means
`~/.gocrawl/crawls`. See [Storage & comparison](storage.md) for the full workflow.

## Environment variables

Environment variables use the prefix `GOCRAWL_`, with the config key uppercased and dots
replaced by underscores. They override the YAML file and are overridden by CLI flags. Every
YAML key in the [Options](#options) table has one; the most used are:

| Config key | Environment variable |
| --- | --- |
| `crawl.max_depth` | `GOCRAWL_CRAWL_MAX_DEPTH` |
| `crawl.max_pages` | `GOCRAWL_CRAWL_MAX_PAGES` |
| `crawl.concurrency` | `GOCRAWL_CRAWL_CONCURRENCY` |
| `crawl.rate_per_second` | `GOCRAWL_CRAWL_RATE_PER_SECOND` |
| `crawl.adaptive_delay` | `GOCRAWL_CRAWL_ADAPTIVE_DELAY` |
| `crawl.user_agent` | `GOCRAWL_CRAWL_USER_AGENT` |
| `crawl.timeout` | `GOCRAWL_CRAWL_TIMEOUT` |
| `crawl.max_duration` | `GOCRAWL_CRAWL_MAX_DURATION` |
| `crawl.max_body_bytes` | `GOCRAWL_CRAWL_MAX_BODY_BYTES` |
| `crawl.respect_robots` | `GOCRAWL_CRAWL_RESPECT_ROBOTS` |
| `crawl.header_file` | `GOCRAWL_CRAWL_HEADER_FILE` |
| `crawl.header_profile` | `GOCRAWL_CRAWL_HEADER_PROFILE` |
| `crawl.bearer_token` | `GOCRAWL_CRAWL_BEARER_TOKEN` |
| `render` | `GOCRAWL_RENDER` |
| `output.format` | `GOCRAWL_OUTPUT_FORMAT` |
| `store.dir` | `GOCRAWL_STORE_DIR` |

```sh
GOCRAWL_CRAWL_MAX_DEPTH=1 GOCRAWL_CRAWL_CONCURRENCY=8 gocrawl crawl https://example.com
```

> The same pattern covers the keys not listed, such as `GOCRAWL_CRAWL_ALLOW_SUBDOMAINS`,
> `GOCRAWL_OUTPUT_PATH` or `GOCRAWL_ANALYZERS_SPECIALIZED`. List values are comma-separated
> (`GOCRAWL_CRAWL_INCLUDE=/blog,/docs`), so a list whose items contain commas, such as
> `crawl.headers`, is better set in YAML or with `GOCRAWL_CRAWL_HEADER_FILE`.

## Example config file

`gocrawl init` writes the fully-commented template below (also at
[`configs/example.yaml`](../configs/example.yaml)):

```yaml
# gocrawl configuration file
#
# All values are optional and fall back to built-in defaults. Command-line flags and
# GOCRAWL_* environment variables override anything set here.
#
# Run a crawl with:  gocrawl crawl https://example.com --config gocrawl.yaml

# Seed URL to start from (the positional CLI argument overrides this).
seed: "https://example.com"

# Rendering mode: "raw" (HTTP fetch, fast) or "headless" (chromedp — renders JS and captures
# Core Web Vitals; needs a Chromium-class browser on PATH).
render: "raw"

# Report preset: "seo", "geo" (AI search readiness), "site-health", "sea" or "full". A preset
# picks the analyzers and opt-in checks for that audit (unless analyzers.enabled is set) and
# shapes the "audit" and "pdf" reports. Empty runs every analyzer. List them: gocrawl presets
preset: ""

crawl:
  max_depth: 2          # link hops from the seed; 0 = unlimited (bounded by max_pages instead).
                        # 2 is a conservative starter, not the built-in default (which is 0).
  max_pages: 500        # hard cap on pages crawled — the primary bound on crawl size
  concurrency: 4        # number of parallel fetch workers
  rate_per_second: 0    # max requests/second across the crawl (0 = unlimited)
  adaptive_delay: true  # slow down automatically on HTTP 429/503 responses
  verbose: false        # log each fetch and every rate change to stderr while crawling
  user_agent: "gocrawl/0.1 (+https://github.com/Patience-dot-devl/gocrawl)"
  # Optional User-Agent rotation. When user_agents is non-empty it supersedes user_agent, and
  # one is picked per request by user_agent_rotation: off, round-robin, or random.
  user_agents: []
  user_agent_rotation: "round-robin"
  # Optional proxy / IP rotation. Set a single proxy with "proxy", or a pool with "proxies"
  # (a single "proxy", if set, is prepended to the pool). Schemes: http, https, socks5;
  # credentials may be embedded as user:pass@host (raw mode only). proxy_rotation is off,
  # round-robin, random, or sticky-host (all requests to one host reuse the same proxy).
  # Headless mode uses only the first proxy. Leave empty to honor HTTP(S)_PROXY env vars.
  proxy: ""
  proxies: []
  proxy_rotation: "round-robin"
  # HTTP Basic Auth as "user:pass", for sites gated by server-level Basic Auth (common on
  # staging/acceptance environments). The Authorization header is sent only to the seed host —
  # plus its subdomains when allow_subdomains is set — and never over an https -> http
  # downgrade; both checks are re-applied on every redirect hop. Not supported with
  # render: "headless" (Chromium cannot scope the header per host), which errors out.
  basic_auth: ""
  # Raw Cookie header sent on every request, for sites gated by an app-level session cookie
  # (e.g. a Shopify storefront password page) rather than server-level Basic Auth — for an
  # operator who already has a valid session and supplies its cookie by hand. Scoped and
  # leak-guarded the same way as basic_auth; also not supported with render: "headless".
  cookie: ""
  # Extra request headers, one "Name: value" string each — e.g. the Signature /
  # Signature-Input / Signature-Agent triple of a Shopify crawler access key. Treated as
  # credentials: scoped and leak-guarded the same way as basic_auth, and not supported with
  # render: "headless". Keep secrets out of this file: point header_file at a separate file of
  # "Name: value" lines, or name a header_profile stored at ~/.gocrawl/headers/<name>.headers
  # (the only form the MCP server and web API accept). All three merge; for a header set more
  # than once, headers beats header_file, which beats header_profile.
  headers: []
  header_file: ""
  header_profile: ""
  # Token sent as "Authorization: Bearer <token>", scoped and leak-guarded the same way as
  # basic_auth, and not supported with render: "headless". Can't be combined with basic_auth
  # or a custom Authorization header. Prefer GOCRAWL_CRAWL_BEARER_TOKEN or --bearer-token to
  # writing the token into this file.
  bearer_token: ""
  timeout: "15s"        # per-request timeout
  max_duration: "0s"    # budget for active crawl time, paused time excluded (0 = unlimited); on expiry the
                        # crawl stops early and still writes a partial report
  max_body_bytes: 5242880  # 5 MiB cap on a single response body
  respect_robots: true  # obey robots.txt while crawling
  allow_subdomains: false  # follow links to subdomains of the seed host
  follow_external: false   # crawl links that leave the seed host
  follow_nofollow: false   # follow links marked rel="nofollow"
  # List mode: crawl exactly these URLs (and/or, with from_sitemap, every URL in the seed's
  # sitemap) and follow no links from them. Useful for ad landing pages. Scope, robots.txt and
  # max_pages still apply; the seed defaults to the first URL. --list FILE reads a list.
  urls: []
  from_sitemap: false
  strip_query: false       # ignore query strings (treat ?a=1 and ?a=2 as one URL).
                           # NOTE: this drops query params, so the query-dependent analyzers
                           # (utm, landing, wordpress) are automatically skipped while it is on.
  # include/exclude are Go regexes matched against the full *normalized* URL — a trailing slash
  # is stripped from a non-root path, so "/blog/" never matches a page at /blog. exclude is
  # evaluated first. NOTE: include is applied to the seed as well, so a pattern the seed itself
  # doesn't match yields a crawl of zero pages with no error: either seed inside the included
  # section, or alternate the seed into the pattern.
  include: []           # only crawl URLs matching at least one of these regexes
  exclude:              # never crawl URLs matching any of these regexes
    - "\\.(?:png|jpe?g|gif|svg|webp|ico|css|js|pdf|zip)(?:\\?|$)"

output:
  format: "json"        # "json", "csv", "html", "audit" (styled report) or "pdf" (needs Chromium)
  path: ""              # file to write to; empty = stdout
  sitemap_path: ""      # also write a standard sitemap.xml of the crawled pages here
  # An info finding that repeats identically across most of a host's pages is reported once
  # for the host, with the page count and example URLs. true lists it on every page instead.
  per_page_info: false
  # Exit with a non-zero status, after writing the report, if any issue is at or above this
  # severity: "error", "warning" or "info". Empty never fails. Useful as a CI gate.
  fail_on: ""
  # Also save every crawled HTML page (gzipped, with an index) to this directory as it is
  # fetched, for later analysis without recrawling. Must not hold another crawl's HTML.
  save_html: ""
  # Also write the values of the extract rules below to this CSV: one row per page, one
  # column per rule.
  extract_csv: ""

analyzers:
  # If "enabled" is non-empty, only those analyzers run. Otherwise all run except those
  # listed in "disabled". Names: seo, redirects, links, robots, sitemap, structured, perf,
  # images, urls, security, pagination, hreflang, amp, duplicates, content, botwall,
  # wordpress, shopify, the SEA analyzers utm, tracking, datalayer, landing, consent, and the
  # AI-search analyzers aeo, geo, and extract (custom extraction, below).
  enabled: []
  disabled: []
  # Turn on the opt-in specialized checks (off by default): the lower-confidence AI-search
  # heuristics (aeo-no-answer-lead, geo-low-quotable-density), the WordPress
  # security-endpoint probes, and the Shopify /products.json probe.
  specialized: false
  # Turn on the opt-in security audit (off by default): TLS protocol and certificate checks,
  # Set-Cookie attribute hygiene, and response-header policy. Passive — it reads the crawl's
  # own responses and opens no extra connections.
  security_audit: false
  # Suppress the utm analyzer's tagging-quality warnings for links leaving the domain
  # (on by default — the site doesn't control third-party tagging).
  ignore_external_tagging: true
  # Check outbound links and the images, scripts and stylesheets pages load (off by default):
  # one HEAD request per distinct URL, rate-limited and obeying each host's robots.txt, but it
  # does send requests to other sites.
  check_external: false

# Custom extraction: your own CSS-selector and regex rules, run on every 2xx HTML page. The
# values appear per URL in the report (JSON "extractions", the HTML report's Extraction tab,
# output.extract_csv). required / forbidden turn a rule into a check that reports pages where
# it found nothing / something. At most 100 rules. --extract NAME=KIND:EXPR adds rules too.
extract:
  rules: []
  # - name: price                # letters, digits, '-' and '_'
  #   type: css                  # css or regex
  #   expr: "[itemprop=price]"
  #   value: attr                # css: text (default), html, attr, count; regex: match (default), count
  #   attribute: content         # for value: attr
  #   limit: 10                  # values kept per page (1-100)
  #   urls: "/products/"         # only on pages whose URL matches this regex
  #   source: rendered           # rendered (default) or raw: with --render headless, the HTML
  #                              # as served, before JavaScript
  #   required: true             # report pages where the rule finds nothing
  #   severity: warning          # info, warning (default) or error
  # - name: sku
  #   type: regex
  #   expr: '"sku":\s*"([^"]+)"'
  #   group: 1                   # capture group; default 1 if the pattern has one, else 0
  # - name: old-checkout-links
  #   type: css
  #   expr: 'a[href*="/checkout-v1/"]'
  #   forbidden: true            # report pages where the rule finds anything

store:
  # Where 'gocrawl crawl --save' writes crawls and where 'gocrawl history' / 'gocrawl
  # compare' read them from. Empty = ~/.gocrawl/crawls. Saved crawls are addressable by
  # their "<host>/<timestamp>" ID, or by "latest" / a bare host name.
  dir: ""
```

Run it with:

```sh
gocrawl crawl https://example.com --config gocrawl.yaml
```

## See also

- [Analyzer reference](analyzers.md) — what each analyzer checks and emits.
- [Output reference](output.md) — the report schema.
- [MCP server guide](mcp.md) — the same options exposed as MCP tool arguments.
