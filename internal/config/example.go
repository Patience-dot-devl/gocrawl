package config

import (
	"fmt"
	"os"
)

// ExampleYAML is a fully-commented starter configuration written by `gocrawl init`. It is the
// single source of truth for that template: configs/example.yaml and the "Example config file"
// block in docs/configuration.md are copies, and TestExampleYAMLCopiesAreInSync fails if either
// drifts from this constant.
const ExampleYAML = `# gocrawl configuration file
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
`

// WriteExample writes the example configuration to path, refusing to overwrite an existing
// file.
func WriteExample(path string) error {
	if _, err := os.Stat(path); err == nil {
		return fmt.Errorf("%s already exists; refusing to overwrite", path)
	}
	return os.WriteFile(path, []byte(ExampleYAML), 0o644)
}
