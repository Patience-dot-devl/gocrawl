package crawler

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/PuerkitoBio/goquery"
)

// Engine crawls a website concurrently within the configured scope.
//
// Lock order, outermost first: Crawl's result mutex → progMu → ps.mu → the leaf locks
// (frontier.mu, activeClock.mu, hostPacer.mu, and the AdaptiveLimiter's mutex and its rate.Limiter's).
// One leaf edge: frontier.next calls hostPacer.busy, so frontier.mu → hostPacer.mu.
// A lock may skip levels (the result mutex reads frontier.queued directly; progMu takes the
// limiter's lock and ps.mu in turn, never together) but is never taken while a later one is
// held. OnProgress runs with progMu held, plus the result mutex for page events; ps.mu and
// the leaf locks are never held across it, and the activeClock's onLimit runs on a timer
// goroutine holding nothing. Callers outside the package add one edge: a job manager's lock
// (the web server's, held while it reads Control.Active → Engine.ActiveTime) is taken before
// ps.mu and then the activeClock's mutex, and no engine path takes a job lock while holding
// either, because ps.mu and the leaf locks are never held across OnProgress.
type Engine struct {
	opts     Options
	fetcher  Fetcher
	robots   *robotsManager
	limiter  *AdaptiveLimiter
	pacer    *hostPacer
	seedHost string

	// progMu serializes OnProgress calls and guards lastProgress, the snapshot that
	// state-only events (pause, resume) re-send with fresh live fields.
	progMu       sync.Mutex
	lastProgress Progress

	// ps is the pause state shared by Pause/Resume and the running crawl.
	ps pauseState
}

// New creates an Engine. fetcher is used to retrieve pages (raw or headless); a separate
// raw fetcher is always used for robots.txt regardless of render mode.
func New(opts Options, fetcher Fetcher) *Engine {
	if opts.Concurrency <= 0 {
		opts.Concurrency = 1
	}
	// robots.txt is fetched per host regardless of RespectRobots (get is also called to
	// populate Result.Robots for reporting), for any host the crawl reaches — including an
	// external one under FollowExternal — so this fetcher needs the same authHostAllowed
	// restriction as the main content fetcher below, not just the redirect gate.
	robotsFetcher := NewHTTPFetcher(opts)
	e := &Engine{
		opts:    opts,
		fetcher: fetcher,
		// NewUAPool(opts).Default() is the UA actually sent when UserAgents rotation is
		// configured — opts.UserAgent alone would test robots.txt against an identity the
		// crawler never sends once a pool supersedes it.
		robots:  newRobotsManager(robotsFetcher, NewUAPool(opts).Default()),
		limiter: NewAdaptiveLimiter(opts.RatePerSecond, opts.AdaptiveDelay),
		pacer:   newHostPacer(),
	}
	robotsFetcher.authHostAllowed = e.authHostAllowed
	// Gate every redirect hop the raw fetcher follows against the same scope/exclude/robots
	// check applied before a URL is ever enqueued, so a redirect can't escape crawl scope
	// mid-fetch. Only applies to the manual-hop HTTPFetcher; headless rendering follows
	// redirects inside the browser and isn't covered by this check.
	if hf, ok := fetcher.(*HTTPFetcher); ok {
		hf.allowRedirect = e.crawlable
		hf.authHostAllowed = e.authHostAllowed
	}
	return e
}

// logf writes a crawl progress line to stderr when verbose logging is enabled.
func (e *Engine) logf(format string, args ...any) {
	if !e.opts.Verbose {
		return
	}
	fmt.Fprintf(os.Stderr, "[crawl] "+format+"\n", args...)
}

type task struct {
	url      string
	depth    int
	referrer string
	// host is url's host, set by enqueue, so the frontier can skip a host a worker is waiting
	// on without parsing the URL again.
	host string
	// paced is set when the task already waited out its host's Crawl-delay slot but was handed
	// back unfetched (a pause). That slot was its own and no request used it, so the task does
	// not book another one.
	paced bool
}

// Crawl walks the site starting at seed and returns the collected Result.
func (e *Engine) Crawl(ctx context.Context, seed string) (*Result, error) {
	// MaxDuration counts active time only: the clock stops while the crawl is paused and
	// cancels the crawl with errMaxDuration once the budget is used up.
	ctx, cancelRun := context.WithCancelCause(ctx)
	defer cancelRun(nil)
	clock := newActiveClock(e.opts.MaxDuration, func() { cancelRun(errMaxDuration) })

	// The seed is fetched as given (trailing slash kept); SetSeed's dedup form only keys it.
	fetchSeed := normalizeURLKeepSlash(seed, e.opts.StripQuery)
	seed, err := e.SetSeed(seed)
	if err != nil {
		return nil, err
	}

	rateDesc := "unlimited"
	if e.opts.RatePerSecond > 0 {
		rateDesc = fmt.Sprintf("%.3g req/s", e.opts.RatePerSecond)
	}
	durationDesc := "unlimited"
	if e.opts.MaxDuration > 0 {
		durationDesc = e.opts.MaxDuration.String()
	}
	e.logf("starting crawl of %s (depth=%d, max-pages=%d, concurrency=%d, rate=%s, max-duration=%s, adaptive-delay=%t)",
		seed, e.opts.MaxDepth, e.opts.MaxPages, e.opts.Concurrency, rateDesc, durationDesc, e.opts.AdaptiveDelay)

	result := &Result{
		Seed:      seed,
		Robots:    make(map[string]*RobotsData),
		StartedAt: time.Now(),
		Opts:      e.opts,
		index:     make(map[string]*Page),
	}
	e.progMu.Lock()
	e.lastProgress = Progress{}
	e.progMu.Unlock()

	var (
		mu        sync.Mutex // guards visited, result.Pages, result.index, notCrawled, limit flags
		visited   = make(map[string]bool)
		pageCount int64

		// Coverage tracking: in-scope, robots-allowed URLs we discovered but declined to fetch
		// because a limit was reached, plus which limit it was. Reconciled against the crawled
		// set at the end (a URL reachable by a shorter path may still have been crawled).
		notCrawled        = make(map[string]bool)
		pageLimitReached  bool
		depthLimitReached bool
	)

	fr := newFrontier()
	fr.busy = e.pacer.busy
	stopWatching := fr.watchCancellation(ctx)
	defer stopWatching()
	e.beginRun(fr, clock)

	// enqueue applies dedup, scope/robots, and the page-budget check, then pushes an eligible
	// task onto the frontier for a worker to pick up. Called for the seed and for every link
	// a worker discovers while processing a task.
	//
	// A URL has two forms here. The dedup key (normalizeURL) strips a trailing slash, so /a
	// and /a/ are crawled once; scope and include/exclude match it, as documented. The URL
	// fetched keeps the slash as written (normalizeURLKeepSlash): fetching the stripped form
	// cost a slash-canonical site (WordPress) a redirect on every page, and robots.txt rules
	// such as "Disallow: /blog/" must be matched against the path actually requested.
	enqueue := func(t task) {
		norm := normalizeURL(t.url, e.opts.StripQuery)
		fetch := normalizeURLKeepSlash(t.url, e.opts.StripQuery)
		mu.Lock()
		if visited[norm] {
			mu.Unlock()
			return
		}
		visited[norm] = true
		mu.Unlock()

		u, perr := url.Parse(norm)
		fu, ferr := url.Parse(fetch)
		if perr != nil || ferr != nil || !e.inScope(u) {
			return
		}
		if e.opts.RespectRobots && !e.robots.allowed(ctx, fu) {
			return
		}
		if e.opts.MaxPages > 0 && atomic.AddInt64(&pageCount, 1) > int64(e.opts.MaxPages) {
			// This URL passed scope + robots + dedup but exceeds the page budget: a genuine,
			// reportable coverage gap.
			mu.Lock()
			notCrawled[norm] = true
			pageLimitReached = true
			mu.Unlock()
			return
		}
		t.url = fetch
		t.host = u.Host
		fr.push(t)
	}

	// process fetches and analyzes one task, then enqueues its children. taskDone is deferred
	// so it fires (marking the task no longer pending) only after any children are already
	// pushed — otherwise the frontier could see pending hit zero while a child is about to
	// arrive.
	process := func(t task) {
		defer fr.taskDone()

		if !t.paced {
			slept, err := e.waitCrawlDelay(ctx, t.url)
			if slept {
				// The host is free again: wake the workers that next held back from it.
				fr.wake()
			}
			if err != nil {
				return
			}
			t.paced = true
		}
		if err := e.limiter.Wait(ctx); err != nil {
			return
		}
		if e.Paused() {
			// Paused while this task waited for the rate limiter: hand it back so it is the
			// first fetch after Resume, instead of sending one more request to a server that
			// may just have asked us to stop.
			fr.pushFront(t)
			return
		}

		page, _ := e.fetcher.Fetch(ctx, t.url)
		if page == nil {
			return
		}
		if page.Err != "" {
			e.logf("error fetching %s (depth=%d): %s", t.url, t.depth, page.Err)
		} else {
			e.logf("fetched %s -> %d (%s, depth=%d)", t.url, page.StatusCode, page.Duration.Round(time.Millisecond), t.depth)
		}
		if adjusted, next := e.limiter.OnResponse(page.StatusCode, page.Header); adjusted {
			target := page.FinalURL
			if target == "" {
				target = page.RequestedURL
			}
			e.logf("HTTP %d from %s — reducing crawl rate to %.3g req/s", page.StatusCode, target, next)
		}
		e.maybeAutoPause(page.StatusCode)
		page.Depth = t.depth
		page.Referrer = t.referrer
		page.Links = e.extractLinks(page)
		if page.Doc != nil {
			page.HTML = true
			page.Title = strings.TrimSpace(page.Doc.Find("title").First().Text())
		}

		var finalNorm string
		if page.FinalURL != "" {
			finalNorm = normalizeURL(page.FinalURL, e.opts.StripQuery)
		}

		mu.Lock()
		if finalNorm != "" && result.index[finalNorm] != nil {
			// A concurrent fetch already recorded this exact final URL — e.g. two links
			// discovered on the same page, one a redirect and one pointing directly at
			// the redirect's destination, enqueued before either fetch completed. Drop
			// this duplicate rather than double-reporting every per-page analyzer issue
			// for the same content.
			mu.Unlock()
			return
		}
		page.Seq = len(result.Pages)
		result.Pages = append(result.Pages, page)
		result.index[normalizeURL(page.RequestedURL, e.opts.StripQuery)] = page
		if finalNorm != "" {
			result.index[finalNorm] = page
			// Mark the redirect's destination visited too, so a separate link pointing
			// directly at it doesn't trigger a second fetch (and duplicate per-page
			// issues) for content already covered by this page.
			visited[finalNorm] = true
		}
		if e.opts.OnProgress != nil {
			// Emitted under mu so events arrive in recording order: Fetched rises by exactly
			// one per event, which is what lets a consumer append one tape tick per call.
			e.emitPage(Progress{
				Fetched:    len(result.Pages),
				Queued:     fr.queued(),
				CurrentURL: page.RequestedURL,
				FinalURL:   page.FinalURL,
				Status:     progressStatus(page),
				DurationMS: page.Duration.Milliseconds(),
			})
		}
		mu.Unlock()

		// The per-page hook runs here, in this worker, once the page is recorded: nothing else
		// reads the page until the crawl ends, so the hook may use its body and DOM, and the
		// engine may then drop them.
		if e.opts.OnPage != nil {
			e.opts.OnPage(ctx, page)
		}
		if e.opts.DropBodies {
			page.Body, page.RawBody, page.Doc = nil, nil, nil
		}

		if len(e.opts.URLs) > 0 {
			return // list mode: fetch only the listed URLs, follow nothing
		}
		// MaxDepth == 0 means unlimited: the crawl is bounded by the page budget instead.
		atDepthLimit := e.opts.MaxDepth > 0 && t.depth >= e.opts.MaxDepth
		for _, link := range page.Links {
			if link.External && !e.opts.FollowExternal {
				continue
			}
			if link.Nofollow && !e.opts.FollowNofollow {
				continue
			}
			if atDepthLimit {
				// We won't follow links past the depth limit. Record in-scope, allowed
				// targets as a coverage gap so the report can flag partial coverage.
				ln := normalizeURL(link.URL, e.opts.StripQuery)
				if lu, err := url.Parse(ln); err == nil && e.crawlable(ctx, lu) {
					mu.Lock()
					notCrawled[ln] = true
					depthLimitReached = true
					mu.Unlock()
				}
				continue
			}
			target := link.Resolved // as written, trailing slash kept; enqueue dedups on link.URL's form
			if target == "" {
				target = link.URL
			}
			enqueue(task{url: target, depth: t.depth + 1, referrer: page.FinalURL})
		}
	}

	// Seed the frontier before starting any worker: next() treats "nothing queued and
	// nothing pending" as exhaustion, so a worker started first could see an empty frontier
	// and exit before the seed ever arrived.
	if len(e.opts.URLs) > 0 {
		for _, u := range e.opts.URLs {
			enqueue(task{url: u, depth: 0})
		}
	} else {
		enqueue(task{url: fetchSeed, depth: 0})
	}

	// A fixed pool of workers pulls from the frontier, so the goroutine count is bounded by
	// Concurrency regardless of how large the frontier grows — unlike spawning a goroutine
	// per discovered URL, which scales with the frontier instead of with concurrency.
	var wg sync.WaitGroup
	wg.Add(e.opts.Concurrency)
	for range e.opts.Concurrency {
		go func() {
			defer wg.Done()
			for {
				t, ok := fr.next(ctx)
				if !ok {
					return
				}
				process(t)
			}
		}()
	}

	wg.Wait()
	if e.endRun() {
		e.emitState() // the crawl ended while paused: report it as no longer paused
	}

	result.ThrottleEvents = e.limiter.ThrottleCount()
	result.FinalRate = e.limiter.CurrentRate()

	// Reconcile the discovered-but-declined set against what actually got crawled: a URL we
	// declined on one path may have been reached by a shorter one. Whatever remains is a real
	// coverage gap.
	uncrawled := 0
	for u := range notCrawled {
		if _, ok := result.index[u]; !ok {
			uncrawled++
		}
	}
	interrupted := ctx.Err() != nil
	// The duration limit (--max-duration) and an external cancellation (e.g. Ctrl-C) both stop
	// the crawl via the same context-cancellation path, but are worth reporting distinctly.
	durationLimitReached := errors.Is(context.Cause(ctx), errMaxDuration)
	result.Coverage = Coverage{
		Complete:             uncrawled == 0 && !interrupted,
		DiscoveredNotCrawled: uncrawled,
		PageLimitReached:     pageLimitReached && uncrawled > 0,
		DepthLimitReached:    depthLimitReached && uncrawled > 0,
		Interrupted:          interrupted,
		DurationLimitReached: durationLimitReached,
		MaxPages:             e.opts.MaxPages,
		MaxDepth:             e.opts.MaxDepth,
	}

	result.Finished = time.Now()
	e.collectRobots(ctx, result)
	// A canceled context (e.g. an operator's Ctrl-C) stops the crawl early rather than
	// failing it: whatever was fetched before cancellation is a legitimate partial result,
	// reported honestly via Coverage.Interrupted rather than discarded by returning an error.
	return result, nil
}

// crawlable reports whether u is eligible to be fetched: in scope and not robots-disallowed.
// It deliberately ignores depth/page limits and the visited set, so it can also classify a
// frontier link the crawl declined to follow (was it skipped because it's out of scope, or
// because we hit a limit?).
func (e *Engine) crawlable(ctx context.Context, u *url.URL) bool {
	if !e.inScope(u) {
		return false
	}
	if e.opts.RespectRobots && !e.robots.allowed(ctx, u) {
		return false
	}
	return true
}

// waitCrawlDelay blocks until a request to rawURL's host respects that host's robots.txt
// Crawl-delay, when RespectRobots is set. The delay is per host and comes on top of the global
// rate limit: a host that asks for 5 seconds gets at most one request every 5 seconds, from
// all workers together, while other hosts are not slowed (the frontier skips a host that a
// worker is waiting on). slept reports whether it had to wait. It returns ctx's error if ctx
// ends first. Redirect hops inside one fetch are not paced separately.
func (e *Engine) waitCrawlDelay(ctx context.Context, rawURL string) (slept bool, err error) {
	if !e.opts.RespectRobots {
		return false, nil
	}
	u, perr := url.Parse(rawURL)
	if perr != nil || u.Host == "" {
		return false, nil
	}
	delay := e.robots.get(ctx, u).CrawlDelay(e.robots.userAgent)
	return e.pacer.wait(ctx, u.Host, delay)
}

// authHostAllowed reports whether host may receive Basic Auth credentials. Unlike inScope,
// this never bypasses the seed-host check for FollowExternal: crawl scope and credential
// scope are different questions, and a crawl following external links must never carry the
// seed's Authorization header to them.
func (e *Engine) authHostAllowed(host string) bool {
	return sameSite(e.seedHost, host, e.opts.AllowSubdomains)
}

// SetSeed normalizes seed and fixes the host scope that InScope, enqueue and the credential
// guard check against. Crawl calls it itself; call it first only when something needs InScope
// or RobotsFor before the crawl starts (runner.Run's sitemap pre-pass). It must not be called
// while a crawl is running. It returns the normalized seed.
func (e *Engine) SetSeed(seed string) (string, error) {
	seed = normalizeURL(seed, e.opts.StripQuery)
	su, err := url.Parse(seed)
	if err != nil {
		return "", err
	}
	e.seedHost = su.Host
	return seed, nil
}

// SetURLs switches the next crawl to list mode with urls (see Options.URLs), replacing any list
// from the options. runner.Run calls it after the sitemap pre-pass, which is what produces the
// list for --from-sitemap. It must not be called while a crawl is running.
func (e *Engine) SetURLs(urls []string) {
	e.opts.URLs = urls
}

// SetPageHook installs the per-page hook (Options.OnPage) and whether to drop each page's body
// and DOM after it (Options.DropBodies) for the next crawl. runner.Run calls it once the
// analyzers are chosen. It must not be called while a crawl is running.
func (e *Engine) SetPageHook(hook func(ctx context.Context, p *Page), dropBodies bool) {
	e.opts.OnPage = hook
	e.opts.DropBodies = dropBodies
}

// InScope reports whether rawURL falls inside the crawl scope: the same scheme, host,
// subdomain, include and exclude rules enqueue applies, after the same normalization. It does
// not consult robots.txt or depth. Call SetSeed (or Crawl) first.
func (e *Engine) InScope(rawURL string) bool {
	u, err := url.Parse(normalizeURL(rawURL, e.opts.StripQuery))
	if err != nil {
		return false
	}
	return e.inScope(u)
}

// Normalize canonicalizes rawURL the way the crawl does for deduplication, so a URL from
// outside the crawl (a sitemap <loc>) can be matched against recorded pages.
func (e *Engine) Normalize(rawURL string) string {
	return normalizeURL(rawURL, e.opts.StripQuery)
}

// RobotsFor returns the parsed robots.txt for rawURL's scheme and host, fetching and caching
// it the way the crawl does (the crawl reuses the cached copy). Nil when rawURL has no host.
func (e *Engine) RobotsFor(ctx context.Context, rawURL string) *RobotsData {
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return nil
	}
	return e.robots.get(ctx, u)
}

// inScope reports whether u should be crawled given host scope and include/exclude rules.
func (e *Engine) inScope(u *url.URL) bool {
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	if !e.opts.FollowExternal && !sameSite(e.seedHost, u.Host, e.opts.AllowSubdomains) {
		return false
	}
	s := u.String()
	for _, re := range e.opts.Exclude {
		if re.MatchString(s) {
			return false
		}
	}
	if len(e.opts.Include) > 0 {
		for _, re := range e.opts.Include {
			if re.MatchString(s) {
				return true
			}
		}
		return false
	}
	return true
}

// extractLinks pulls outbound links from a page's parsed document.
func (e *Engine) extractLinks(page *Page) []Link {
	if page.Doc == nil {
		return nil
	}
	base, err := url.Parse(page.FinalURL)
	if err != nil {
		return nil
	}
	// <base href> overrides the document URL as the resolution base for relative links.
	// Only the first base element with an href counts, matching HTML semantics; not scoped
	// to <head> for parser leniency (a stray <base> outside <head> is still honored). A
	// relative base href is itself resolved against the document URL.
	if href, ok := page.Doc.Find("base[href]").First().Attr("href"); ok {
		if href = strings.TrimSpace(href); href != "" {
			if b, berr := url.Parse(href); berr == nil {
				base = base.ResolveReference(b)
			}
		}
	}
	seen := make(map[string]bool)
	var links []Link
	page.Doc.Find("a[href]").Each(func(_ int, s *goquery.Selection) {
		href, _ := s.Attr("href")
		abs, resolved, ok := resolveURL(base, href, e.opts.StripQuery)
		if !ok || seen[abs] {
			return
		}
		seen[abs] = true
		rel, _ := s.Attr("rel")
		lu, perr := url.Parse(abs)
		external := true
		if perr == nil {
			external = !sameSite(e.seedHost, lu.Host, e.opts.AllowSubdomains)
		}
		links = append(links, Link{
			URL:      abs,
			Resolved: resolved,
			Anchor:   strings.TrimSpace(s.Text()),
			Rel:      rel,
			Nofollow: strings.Contains(strings.ToLower(rel), "nofollow"),
			External: external,
		})
	})
	return links
}

// collectRobots ensures Result.Robots has an entry for every host that was crawled, so
// the robots analyzer has data even when RespectRobots is disabled.
func (e *Engine) collectRobots(ctx context.Context, result *Result) {
	hosts := make(map[string]*url.URL)
	for _, p := range result.Pages {
		ref := p.FinalURL
		if ref == "" {
			ref = p.RequestedURL
		}
		if u, err := url.Parse(ref); err == nil && u.Host != "" {
			if _, ok := hosts[u.Host]; !ok {
				hosts[u.Host] = u
			}
		}
	}
	for host, u := range hosts {
		result.Robots[host] = e.robots.get(ctx, u)
	}
}
