// Package botwall detects when a crawl was served a CAPTCHA or bot-protection challenge
// instead of the real page — reCAPTCHA, hCaptcha, Cloudflare Turnstile, and the full-page
// interstitials of Cloudflare, DataDome, AWS WAF, PerimeterX/HUMAN, and Imperva Incapsula.
//
// This matters because a challenge page looks like a successful (often HTTP 200) fetch, so
// every downstream analyzer then audits the challenge HTML — producing a page's worth of
// misleading "missing title / thin content / no structured data" findings. Surfacing the
// block tells the reader those findings are artefacts of being blocked, not real problems.
//
// It is a pure analyzer: it reads each page's status, response headers, body, title, and (in
// headless mode) the outbound request URLs the renderer captured, and emits Issues. It never
// fetches or solves anything.
package botwall

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/PuerkitoBio/goquery"

	"github.com/Patience-dot-devl/gocrawl/internal/analyze"
	"github.com/Patience-dot-devl/gocrawl/internal/crawler"
)

// Analyzer flags pages that are CAPTCHA / bot-protection challenge walls.
type Analyzer struct{}

// New returns a botwall analyzer.
func New() *Analyzer { return &Analyzer{} }

func (Analyzer) Name() string { return "botwall" }
func (Analyzer) Description() string {
	return "Detects CAPTCHA / bot-protection challenges (reCAPTCHA, Turnstile, hCaptcha, Cloudflare, DataDome, AWS WAF, Imperva) blocking the crawl"
}

// signature identifies one anti-bot vendor by substrings that appear in the page, its headers,
// or its outbound requests.
type signature struct {
	provider string
	markers  []string
	// interstitial markers appear only on a vendor's challenge/block page, so a match alone is
	// a confident "we were blocked". Non-interstitial markers identify a CAPTCHA widget that a
	// site may embed legitimately (e.g. on a contact form), so they need corroboration — a
	// blocking status, a challenge-style title, or a page with almost no other content.
	interstitial bool
}

var signatures = []signature{
	{"Cloudflare", []string{"/cdn-cgi/challenge-platform/", "cf-browser-verification", "cf_chl_opt", "_cf_chl_", "window._cf_chl", "cf-mitigated"}, true},
	{"AWS WAF", []string{"captcha.awswaf.com", "token.awswaf.com", "awswafintegration", "aws-waf-token"}, true},
	{"DataDome", []string{"geo.captcha-delivery.com", "captcha-delivery.com", "datadome-captcha"}, true},
	{"PerimeterX / HUMAN", []string{"px-captcha", "_pxcaptcha", "captcha.px-cdn.net"}, true},
	{"Imperva Incapsula", []string{"_incapsula_resource", "incapsula incident", "subject=incident"}, true},
	{"Cloudflare Turnstile", []string{"challenges.cloudflare.com/turnstile", "cf-turnstile", "turnstile/v0/"}, false},
	{"Google reCAPTCHA", []string{"g-recaptcha", "google.com/recaptcha/", "gstatic.com/recaptcha/", "recaptcha/api.js", "grecaptcha.execute"}, false},
	{"hCaptcha", []string{"h-captcha", "hcaptcha.com/1/", "js.hcaptcha.com"}, false},
}

// titleHints are page-title phrases typical of a challenge interstitial. They corroborate a
// CAPTCHA-widget match and, with a blocking status, can stand in for an unrecognised vendor.
var titleHints = []string{
	"just a moment", "attention required", "are you a robot", "are you human",
	"verify you are human", "access denied", "security check", "checking your browser",
	"one more step", "please verify",
}

// thinTextLimit is the visible-text length below which a page is "almost all challenge" — a
// CAPTCHA widget on such a page is the page, not an embedded form on real content.
const thinTextLimit = 1200

// Analyzer streams: runner.Run analyzes each page as it is fetched.
var _ analyze.PageAnalyzer = Analyzer{}

// Analyze runs the analyzer without streaming; runner.Run streams it through AnalyzePage.
func (a Analyzer) Analyze(ctx context.Context, result *crawler.Result) []analyze.Issue {
	return analyze.RunPages(ctx, a, result)
}

// widget is what a page that embeds a CAPTCHA widget, without being a wall, adds to the
// site-wide botwall-captcha-widget finding.
type widget struct {
	providers, signals []string
}

// AnalyzePage implements analyze.PageAnalyzer. A challenge is reported on its page; an embedded
// CAPTCHA widget is returned as facts for the site-wide rollup in Finish.
func (a Analyzer) AnalyzePage(_ context.Context, p *crawler.Page) ([]analyze.Issue, any) {
	issues, w := a.analyzePage(p)
	if w == nil {
		return issues, nil
	}
	return issues, w
}

// maxExamples caps the example URLs on the rolled-up widget finding.
const maxExamples = 5

// Finish implements analyze.PageAnalyzer. It reports the pages that embed a CAPTCHA widget
// once for the site. A widget in a sitewide newsletter or contact form is on every page, so a
// per-page finding would repeat one fact as many times as the crawl has pages.
func (Analyzer) Finish(_ context.Context, result *crawler.Result, facts analyze.Facts) []analyze.Issue {
	providers := make(map[string]bool)
	signals := make(map[string]bool)
	pages := 0
	var examples []string
	for _, p := range result.Pages {
		w, ok := facts[p].(*widget)
		if !ok {
			continue
		}
		pages++
		if len(examples) < maxExamples {
			examples = append(examples, p.FinalURL)
		}
		for _, pr := range w.providers {
			providers[pr] = true
		}
		for _, sg := range w.signals {
			signals[sg] = true
		}
	}
	if pages == 0 {
		return nil
	}
	names := sortedKeys(providers)
	noun := "pages embed"
	if pages == 1 {
		noun = "page embeds"
	}
	return []analyze.Issue{{
		Analyzer: "botwall", URL: analyze.SiteBase(result), Severity: analyze.Info,
		Code:    "botwall-captcha-widget",
		Message: fmt.Sprintf("%d %s a CAPTCHA widget (%s)", pages, noun, strings.Join(names, ", ")),
		Data: map[string]any{
			"provider": names[0], "providers": names, "signals": sortedKeys(signals),
			"pages": pages, "examples": examples,
		},
	}}
}

// analyzePage returns the page's challenge finding, or, for a page that only embeds a CAPTCHA
// widget, the widget for the site-wide rollup.
func (a Analyzer) analyzePage(p *crawler.Page) ([]analyze.Issue, *widget) {
	hay := haystack(p)
	if hay == "" {
		return nil, nil
	}
	title, textLen := pageText(p)

	var providers, signals []string
	widgetOnly := true
	for _, sig := range signatures {
		for _, m := range sig.markers {
			if strings.Contains(hay, m) {
				signals = append(signals, m)
				providers = appendUnique(providers, sig.provider)
				if sig.interstitial {
					widgetOnly = false
				}
				break
			}
		}
	}

	blocking := isBlockingStatus(p.StatusCode)
	titleChallenge := containsAny(title, titleHints)

	switch {
	case len(providers) == 0:
		// No known vendor. A challenge-style title on a blocking response is still a clear
		// "we were blocked" — flag it as an unrecognised challenge so it isn't silent.
		if blocking && titleChallenge {
			return []analyze.Issue{challenge(p, "Unknown", []string{"title: " + strings.TrimSpace(title)})}, nil
		}
		return nil, nil
	case !widgetOnly:
		// An interstitial vendor marker matched: confident block.
		return []analyze.Issue{challenge(p, primary(providers), signals)}, nil
	case blocking || titleChallenge || (textLen < thinTextLimit && !formCaptcha(p)):
		// Only CAPTCHA-widget markers matched, but the page looks like a wall, not a form.
		return []analyze.Issue{challenge(p, primary(providers), signals)}, nil
	default:
		// A CAPTCHA widget embedded in an otherwise-real page (a contact or newsletter form).
		// Not a block: Finish reports it once for the site, at info.
		return nil, &widget{providers: providers, signals: signals}
	}
}

// widgetSelector matches the visible CAPTCHA widgets: reCAPTCHA v2, hCaptcha, Turnstile, and
// any widget container carrying a site key.
const widgetSelector = `.g-recaptcha, .h-captcha, .cf-turnstile, [data-sitekey]`

// userFieldSelector matches the fields a visitor fills in on a contact, newsletter or sign-in
// form. A challenge page's form holds only the CAPTCHA, hidden tokens and a submit button.
const userFieldSelector = `input[type="email"], input[type="tel"], input[type="password"], textarea, input[name*="email" i]`

// formCaptcha reports whether the page's CAPTCHA belongs to a form a visitor fills in, rather
// than standing in front of the page: some form has a user field, and every visible widget, if
// there is one, sits inside such a form. reCAPTCHA v3 and invisible widgets render nothing, so
// a page with a script-only CAPTCHA and a newsletter form qualifies — that is the sitewide
// newsletter signup that used to read as a wall on every short page (a policy page, a thin
// collection). A thin page whose only form is the CAPTCHA itself still reads as a wall.
func formCaptcha(p *crawler.Page) bool {
	if p.Doc == nil {
		return false
	}
	userForm := func(f *goquery.Selection) bool { return f.Find(userFieldSelector).Length() > 0 }
	if p.Doc.Find("form").FilterFunction(func(_ int, f *goquery.Selection) bool { return userForm(f) }).Length() == 0 {
		return false
	}
	inForm := true
	p.Doc.Find(widgetSelector).EachWithBreak(func(_ int, w *goquery.Selection) bool {
		f := w.Closest("form")
		inForm = f.Length() > 0 && userForm(f)
		return inForm
	})
	return inForm
}

// challenge builds the warning Issue for a detected bot-protection wall.
func challenge(p *crawler.Page, provider string, signals []string) analyze.Issue {
	return analyze.Issue{
		Analyzer: "botwall", URL: p.FinalURL, Severity: analyze.Warning,
		Code:    "botwall-challenge",
		Message: "Bot-protection challenge served (" + provider + "); the crawler was likely blocked, so this page's content is not the real page",
		Data:    map[string]any{"provider": provider, "signals": signals, "status": p.StatusCode},
	}
}

// haystack assembles a single lowercased string to scan: the response body, every response
// header key/value (catches cf-mitigated, x-datadome, challenge cookies, …), and any outbound
// request URLs captured during headless rendering (catches challenge scripts even when the DOM
// is a shell).
func haystack(p *crawler.Page) string {
	var b strings.Builder
	b.Write(p.Body)
	if p.Header != nil {
		for k, vs := range p.Header {
			b.WriteByte(' ')
			b.WriteString(k)
			for _, v := range vs {
				b.WriteByte(' ')
				b.WriteString(v)
			}
		}
	}
	if p.Render != nil {
		for _, r := range p.Render.Requests {
			b.WriteByte(' ')
			b.WriteString(r)
		}
	}
	return strings.ToLower(b.String())
}

// pageText returns the lowercased <title> and the length of the visible body text, used to tell
// a challenge interstitial (tiny) from a real page that merely embeds a CAPTCHA.
func pageText(p *crawler.Page) (title string, textLen int) {
	if p.Doc == nil {
		return "", len(p.Body)
	}
	title = strings.ToLower(strings.TrimSpace(p.Doc.Find("title").First().Text()))
	textLen = len(strings.TrimSpace(p.Doc.Find("body").Text()))
	return title, textLen
}

// sortedKeys returns a set's members in a stable order.
func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func isBlockingStatus(code int) bool {
	switch code {
	case 401, 403, 429, 503:
		return true
	}
	return false
}

func containsAny(s string, subs []string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

func appendUnique(xs []string, x string) []string {
	for _, e := range xs {
		if e == x {
			return xs
		}
	}
	return append(xs, x)
}

// primary returns the provider to name in the message: interstitial vendors are listed first in
// `signatures`, so the first matched provider is the most specific block signal.
func primary(providers []string) string {
	if len(providers) == 0 {
		return "Unknown"
	}
	if len(providers) == 1 {
		return providers[0]
	}
	rest := append([]string(nil), providers[1:]...)
	sort.Strings(rest)
	return providers[0] + " (+ " + strings.Join(rest, ", ") + ")"
}
