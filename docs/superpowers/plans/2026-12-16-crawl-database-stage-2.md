---
id: "2026-12-16-crawl-database-stage-2"
title: "Crawl Database (Stage 2) Implementation Plan"
scope: "PR-sized steps for stage 2 of the disk-backed crawl data design: a per-crawl SQLite database, then crawl data read from it instead of memory"
topic: "plan"
status: "current"
superseded_by: []
updated: 2026-12-16
depends_on: ["../specs/2026-11-26-disk-backed-crawl-data-design.md"]
sources: []
---
# Crawl Database (Stage 2) Implementation Plan

**Goal:** Stage 2 of
[Streaming analysis and a crawl database](../specs/2026-11-26-disk-backed-crawl-data-design.md):
keep each crawl's pages, links, redirects and issues in one SQLite file, written while the
crawl runs, and then read crawl data from that file instead of holding it all in memory. Stage 3
(the per-URL table, agent-sized MCP tools and resumable crawls) builds on it.

**Architecture:** A new leaf package, `internal/crawldb`, owns the schema and every SQL
statement. It knows nothing about the crawler or the analyzers: it takes and returns its own
row types. `runner.Run` converts crawl pages and issues into rows. One writer goroutine commits
rows in batches, so crawl workers never wait on disk. The engine/analyzer seam does not change:
analyzers never see the database.

**Driver:** `modernc.org/sqlite`, the pure-Go port, as the spec decided on 2026-12-03. It needs
no cgo, so the release builds (`CGO_ENABLED=0`, Linux, macOS and Windows on amd64 and arm64) do
not change. Measured when it was added (step 1, `modernc.org/sqlite` v1.64.0, darwin/arm64,
`-ldflags "-s -w"`): the binary grew from 19.3 MB to 23.3 MB, a little under the spec's estimate
of 4.6 MB.

**Invariant for every step:** `make check` passes, and the JSON report for a crawl is byte for
byte what it was before the step. `runner.TestStreamingMatchesBatchOnOneCrawl` and
`runner.TestRunStreamingMatchesBatchAnalysis` keep passing unchanged.

## Gaps between the spec and the code on `main` (2026-12-16)

The spec was written before stage 1 was built. Checked against `main` at `f6d62dd`:

1. **The direct `range result.Pages` loops are still there.** The spec says stage 1 moves them
   onto accessors, so that "`crawler.Result` becomes a view over the database" does not touch
   analyzers again. Stage 1 did not do this: 37 loops in 25 files (analyzers, `report`,
   `sitemapgen`, `rollup`, `runner`) still range over the slice. Step 2 adds the accessors and
   moves the loops.
2. **Page identity is a pointer.** `analyze.Facts` is `map[*crawler.Page]any`, and
   `analyze.Inbound` returns `map[*crawler.Page]*InboundLinks`. A view that loads pages from
   disk may load the same page twice, as two pointers. Step 1 adds `Page.Seq`, the page's
   position in the crawl; step 2 keys facts and inbound links by it, so identity no longer
   depends on keeping every `*Page` alive.
3. **`Finish` passes read more than the spec's `pages` table holds.** `perf` reads every page's
   `Render`, the security audit reads every page's `Header` and `TLS`, `sitemapgen` reads the
   `Last-Modified` header, and `rollup` counts HTML pages per host. Recommended (step 3): move
   what `perf` and the security audit read into their facts, as the other cross-page analyzers
   already do, and give `pages` a `last_modified` column. The alternative, storing whole headers
   and render results, would put session cookies and dataLayer contents (which can hold personal
   data) into a file that outlives the crawl.
4. **Facts cannot be written "unchanged".** The spec says facts can be written to the database
   unchanged. They are unexported Go types (structs with unexported fields, maps, a pointer to a
   struct holding `[]analyze.Issue`), so they need an encoder per analyzer. They are small, so
   they stay in memory for all of stage 2; only resume needs them on disk (step 8).
5. **The engine records only the title.** The spec moves title, word count and content hash into
   a per-page record. Stage 1 added `Page.HTML` and `Page.Title` only. Step 1 computes the other
   `pages` columns (meta description, canonical, indexable, word count, content hash) in the
   runner's per-page hook, through helpers in `analyze` that `content` and `duplicates` now share,
   so the database holds what the analyzers saw.
6. **A stored crawl's ID is known only after the crawl.** The store names a crawl after its start
   time, which the engine sets inside `Crawl`. The database is written while the crawl runs, so it
   starts under a temporary name in the host's store folder and is renamed to `<id>.db` when the
   report is saved.
7. **Credentials must stay out of the file.** The `crawl` table's options are a fixed list of
   scope and politeness settings. Basic Auth, the cookie, extra headers and proxy URLs are never
   written.
8. **Site-wide findings have no single page.** After `RollupSiteWide`, a finding can be reported
   against the site's base URL. An issue row links to a page only when its URL is a crawled page's
   URL (the home page, for a site-wide finding on the base URL); otherwise `page_seq` is null.
9. **Write failures.** The spec does not say what happens when the disk fills up mid-crawl.
   Decision: a database error never fails the crawl and never changes the report. The writer
   stops at the first error, `Close` returns it, the CLI warns on stderr and deletes the partial
   file.
10. **Schema changes.** Until stage 2 is done the schema can change without a migration. The file
    records its version (`PRAGMA user_version` and `crawl.schema_version`); readers refuse a
    version they do not know. Migrations start once something other than gocrawl's own tests
    reads the file.

No decision here needed the user: the driver and the JSON report's role were decided with the
spec, and the rest follow from the code.

## Steps

Each step is one pull request.

### Step 1: the crawl database, written for saved crawls

- [x] `internal/crawldb`: schema version 1 with the `crawl`, `pages`, `redirects`, `links` and
  `issues` tables; `Create` (WAL mode, refuses an existing file), a single writer goroutine that
  commits batched transactions, `Close` that drains it and returns the first error; `Open` with
  read accessors for tests and later steps.
- [x] `crawler.Page.Seq`: the page's index in `Result.Pages`, set by the engine when it records
  the page.
- [x] `analyze.WordCount`, `analyze.ContentHash`, `analyze.MetaDescription`: the definitions
  `content` and `duplicates` used inline, now shared.
- [x] `runner.WithCrawlDB(w)`: the per-page hook writes each page's row (with its redirects and
  links) before the crawl drops its DOM; at the end, `Run` writes inbound link counts, the issues
  in report order and the `crawl` row.
- [x] `gocrawl crawl --save` and the web UI's save write `<store>/<host>/<timestamp>.db` next to
  the JSON report (`store.NewCrawlDB`, `store.AttachCrawlDB`).
- [x] Tests: row round trip, concurrent writers under `-race`, a database left open (a killed
  crawl) is readable up to its last batch, a report is byte-identical with and without the
  database, and `--save` leaves both files.

### Step 2: page accessors on `crawler.Result`

- [ ] `Result.Len()`, `Result.All() iter.Seq[*Page]`, `Result.At(seq)`; `analyze.EachPage` on top.
- [ ] Move the 37 `range result.Pages` loops onto them. No behaviour change.
- [ ] Key `analyze.Facts` and `analyze.Inbound` by `Page.Seq` behind accessors (`facts.Of(p)`),
  so a page loaded twice from the database is still the same page.

### Step 3: no `Finish` reads a field the database does not hold

- [ ] `perf` records each page's render metrics as facts in `AnalyzePage`.
- [ ] The security audit records per page what its host-wide checks read (TLS summary, cookie
  attributes, the headers it checks) as facts.
- [ ] `pages.last_modified` for `sitemapgen`; `rollup` counts HTML pages from `pages.html`.
- [ ] Extend the equivalence test so a `Finish` that reads `Header`, `TLS` or `Render` after the
  hook fails it (the test can clear those fields, as it clears bodies).

### Step 4: every crawl writes a database

- [ ] An unsaved crawl writes to a temporary file (`os.CreateTemp`), deleted when `Run` returns;
  `--save` keeps the step 1 behaviour.
- [ ] Rerun the 20,000-page load test: database size, write overhead, peak memory. Record the
  numbers in the spec.

### Step 5: `crawler.Result` reads pages and links from the database

- [ ] `pages` gets normalized URL key columns and indexes so `Result.Page` and `ResolveHref` are
  one indexed query; a bounded cache keeps the pages `Finish` passes revisit.
- [ ] The engine stops appending to an in-memory slice; `Result` keeps only metadata and the
  database handle. Links are read per page.
- [ ] The engine keeps importing nothing check-specific; `crawler` may import `crawldb` (a leaf).
- [ ] Measure memory on the load test; the expected result is memory bounded by batch size and
  caches instead of crawl size.

### Step 6: the report and `history` read the database

- [ ] `report.Build` and `sitemapgen.Generate` stream pages and issues from the database.
- [ ] `gocrawl history` and the web UI's crawl list read the `crawl` table when a `.db` exists,
  and fall back to the JSON report for older crawls.

### Step 7: robustness and docs

- [ ] A crawl killed mid-run (the test kills a child process) leaves a database `sqlite3` and
  `crawldb.Open` can read.
- [ ] Update `docs/architecture.md`, `docs/storage.md` and the spec's status line; archive this
  plan when the last box is ticked.

### Step 8: resume groundwork

- [ ] The `frontier` table (queued URLs with depth and referrer) and the visited set, written as
  the crawl runs.
- [ ] The `facts` table with an optional `analyze.FactsCodec` interface per analyzer.
- [ ] Resume itself (`--resume <crawl id>`) is stage 3.
