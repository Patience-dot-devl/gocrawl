---
name: site-report
description: Produce a finished, pre-styled website audit report — SEO, GEO / AI-search readiness, site health, SEA / paid-search tracking, or a full audit — as a shareable artifact (self-contained HTML) or a PDF, by running the gocrawl crawler with a report preset. Use whenever someone asks for an SEO report, SEO audit, technical SEO check, GEO or AEO report, AI search / LLM visibility audit, site health check, broken-link or redirect audit, SEA / Google Ads / tracking / UTM / consent audit, or a "full website audit" of a URL, including "as a PDF" or "as an artifact".
argument-hint: <url> [seo|geo|site-health|sea|full] [pdf|artifact]
---

# Site report with gocrawl

Turn one request ("SEO report for example.com as a PDF") into a finished, styled report. The
report is produced entirely by **gocrawl** — a crawler with analyzers, scoring and a print-ready
template built in. Your job is to pick the preset, make sure gocrawl is available, run it, and
deliver the file. You do not write the report yourself.

## Hard rules

- **Never build your own crawler.** Do not fetch the site's pages yourself, and do not write a
  crawler or scraper of any kind to produce or supplement the findings: no curl/wget loops,
  Python `requests`/BeautifulSoup, Node fetch, Playwright/Puppeteer scripts, or WebFetch of the
  site's pages. Every finding, score and page count comes from gocrawl.
- If gocrawl can't be installed or the crawl fails, stop. Tell the user what failed and the
  exact command to fix it. Never improvise a substitute, and never invent or "estimate" findings.
- Don't edit the generated report's numbers or findings. The file gocrawl writes is the
  deliverable.
- Crawl politely. Keep `robots.txt` respected (the default). Start at `--max-pages 500` unless
  the user asks for more, and confirm before going over 2,000 pages. For a site the user doesn't
  seem to own, add `--rate 2`.

## 1. Read the request

- **URL**: required. If it's missing, ask for it. A bare domain is fine.
- **Preset**: map what they asked for to one of these:

  | They ask for | Preset |
  | --- | --- |
  | SEO, technical SEO, on-page, indexing, rankings | `seo` |
  | GEO, AEO, AI search, LLM / ChatGPT / Perplexity / AI Overviews visibility | `geo` |
  | site health, broken links, redirects, "is anything broken", security headers | `site-health` |
  | SEA, PPC, Google Ads, paid search, tracking, GA4/GTM, UTM, consent / cookies | `sea` |
  | full audit, everything, "complete" report | `full` |

  If it's ambiguous, use `seo` and say so in one line. Several presets mean one crawl per preset.
  `geo` and `full` turn on the specialized checks, which include active WordPress security
  probes and a Shopify `/products.json` probe; use `full` only when the user asks for everything.
- **Output**: if they say **PDF**, produce a PDF. Otherwise produce the styled HTML report and,
  if an `Artifact` tool is available, publish it as an artifact. They may ask for both.

## 2. Pick how to run gocrawl, in this order

**A. The gocrawl MCP server.** If a gocrawl `audit` MCP tool is available (named like
`mcp__gocrawl__audit` or `mcp__plugin_gocrawl_gocrawl__audit`), use it and skip to step 4.

**B. The gocrawl CLI.** Otherwise check for the binary:

```bash
gocrawl presets
```

If it lists the presets, use the CLI (step 3). If `gocrawl` exists but has no `presets`
command, it's an old version: upgrade it as in step C.

**C. Install gocrawl.** Say in one line what you're installing, then try these in order and stop
at the first that works. Check with `gocrawl presets` after each one.

1. **Inside a gocrawl source checkout** (`go.mod` says `module github.com/Patience-dot-devl/gocrawl`):
   build it there and call it by path:
   ```bash
   go build -o ./bin/gocrawl ./cmd/gocrawl
   ```
   Then use `./bin/gocrawl` everywhere below.
2. **Go is installed** (`go version` works; Go 1.27+ is needed):
   ```bash
   go install github.com/Patience-dot-devl/gocrawl/cmd/gocrawl@latest
   ```
   If the result has no `presets` command, the newest stable release predates presets (`@latest`
   skips pre-releases). Install the first release with presets, or a newer one:
   `go install github.com/Patience-dot-devl/gocrawl/cmd/gocrawl@v1.0.0-beta.4`.
   The binary lands in `$(go env GOPATH)/bin`. If `gocrawl` isn't found afterwards, call it by
   that full path, or run `"$(go env GOPATH)/bin/gocrawl" path --yes` to add it to `PATH`.
3. **Homebrew** (macOS/Linux): `brew install patience-dot-devl/tap/gocrawl`.
   **Scoop** (Windows): `scoop bucket add gocrawl https://github.com/Patience-dot-devl/scoop-bucket`,
   then `scoop install gocrawl`. Skip either one if the tap or bucket doesn't exist yet.
4. **A prebuilt binary** from the GitHub releases page: the archive is
   `gocrawl_<version>_<os>_<arch>.tar.gz` (`.zip` on Windows), e.g. with the GitHub CLI:
   `gh release download --repo Patience-dot-devl/gocrawl --pattern "*_linux_amd64.tar.gz"`.
   Extract it and use `./gocrawl`.
5. **Docker**, as a last resort. The image has no browser, so it can write the HTML report but
   not the PDF. There is no `latest` tag while every release is a pre-release: use the newest
   release's version, such as `1.0.0-beta.4`:
   ```bash
   docker run --rm --user "$(id -u):$(id -g)" -v "$PWD/reports:/reports" ghcr.io/patience-dot-devl/gocrawl:<version> crawl <url> --preset <preset> --format json -o /reports/<name>.json
   ```

If none of these work, stop and tell the user (see Hard rules). Installing gocrawl mid-session
does not start its MCP server, so use the CLI for the rest of this session. To get the MCP
server and this skill in every future session, the user can run:
`/plugin marketplace add Patience-dot-devl/gocrawl`, then `/plugin install gocrawl@gocrawl`.
Or, for the MCP server alone: `claude mcp add gocrawl -- gocrawl mcp`.

**PDF needs Chrome or Chromium** on the machine running gocrawl (check with
`which google-chrome chromium chromium-browser`). If there's none, produce the HTML report,
tell the user it prints to PDF from any browser, and say that installing Chrome gives a direct PDF.

## 3. Run it with the CLI

Crawl **once** to JSON, then render each output from that file. Rendering doesn't recrawl the
site. Name files `reports/<host>-<preset>-<YYYY-MM-DD>`:

```bash
mkdir -p reports
gocrawl crawl https://example.com --preset seo --max-pages 500 --format json -o reports/example.com-seo-2026-12-03.json
gocrawl render reports/example.com-seo-2026-12-03.json --format audit -o reports/example.com-seo-2026-12-03.html
gocrawl render reports/example.com-seo-2026-12-03.json --format pdf -o reports/example.com-seo-2026-12-03.pdf
```

- Run the crawl in the background if it may take more than a couple of minutes. It prints
  progress notes and a summary to stderr.
- `render --format audit|pdf` prints the overall score, the grade and each section's score.
  Use those lines for your summary. Don't open the HTML to read numbers out of it.
- **`geo` preset**: if Chrome or Chromium is installed, add `--render headless` to the crawl. The
  JavaScript-dependency checks need it. If the headless crawl fails, re-run without it and say so.
- For a login-protected or staging site, use gocrawl's own auth flags (`--basic-auth`,
  `--cookie`, `--header-profile`). See `gocrawl crawl --help`.

## 4. Run it with the MCP `audit` tool

Call it with `url`, `preset`, `max_pages` (500 by default) and `formats`: `["audit","json"]`,
plus `"pdf"` when a PDF is wanted. It also takes every `crawl` parameter (`render`, `rate`,
`include`, `exclude`, `header_profile`, ...). It returns:

- `files`: absolute paths of the written reports, under `~/.gocrawl/reports/<host>/`;
- `summary`: overall `score` and `grade`, error/warning counts, `sections` with their scores,
  and the top `priorities`;
- `warnings`: e.g. the PDF couldn't be printed because there's no browser. The HTML was still
  written.

Copy the files into `./reports/` in the working directory, so the user can find them next to
their project.

## 5. Deliver

- **Artifact**: publish the audit `.html` file as it is with the `Artifact` tool. It is
  self-contained (inline CSS, no scripts, no external assets) and supports light and dark mode,
  so don't rewrite or restyle it. Use the report's own `<title>`. If there's no `Artifact`
  tool, give the file path instead.
- **PDF**: give the path. If a tool for sending files to the user is available, send it.
- In chat, write three to six lines: the overall score and grade, the weakest section, the top
  two or three priorities in plain words, and any partial-coverage warning. Don't paste the
  whole report into chat.
- For a partial crawl (the page limit was reached), say so and offer to re-run with a higher
  `--max-pages`.
