package report

import (
	"fmt"
	"math"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/Patience-dot-devl/gocrawl/internal/analyze"
	"github.com/Patience-dot-devl/gocrawl/internal/analyze/extract"
	"github.com/Patience-dot-devl/gocrawl/internal/preset"
)

// Audit is the view model behind the styled audit report (the "audit" and "pdf" formats): the
// report's findings grouped by issue code, sorted into the preset's sections, and scored.
//
// It is also the compact summary the MCP "audit" tool returns, so its JSON shape is part of
// that tool's contract.
type Audit struct {
	Title       string         `json:"title"`
	Preset      string         `json:"preset"`
	Intro       string         `json:"-"`
	Host        string         `json:"host"`
	Seed        string         `json:"seed"`
	Date        string         `json:"date"`
	Pages       int            `json:"pages_crawled"`
	Score       int            `json:"score"`
	Grade       string         `json:"grade"`
	Errors      int            `json:"errors"`
	Warnings    int            `json:"warnings"`
	Infos       int            `json:"info"`
	IssueTypes  int            `json:"issue_types"`
	Highlights  []string       `json:"highlights"`
	Priorities  []Finding      `json:"priorities"`
	Sections    []AuditSection `json:"sections"`
	Notes       []string       `json:"notes,omitempty"`
	Partial     bool           `json:"partial_coverage"`
	RenderHint  string         `json:"-"`
	Analyzers   []string       `json:"-"`
	OutOfPreset int            `json:"-"`
}

// AuditSection is one scored chapter of the audit report.
type AuditSection struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Intro    string `json:"-"`
	Score    int    `json:"score"`
	Grade    string `json:"grade"`
	Checked  bool   `json:"checked"`
	Errors   int    `json:"errors"`
	Warnings int    `json:"warnings"`
	Infos    int    `json:"info"`
	// Findings are the section's errors and warnings; Observations its info findings.
	Findings     []Finding `json:"-"`
	Observations []Finding `json:"-"`
}

// Finding is every issue with one code, rolled into a single row.
type Finding struct {
	Code     string           `json:"code"`
	Analyzer string           `json:"analyzer"`
	Severity analyze.Severity `json:"severity"`
	// Headline is the explanation's "what" when one is registered, else the first message.
	Headline string `json:"headline"`
	// Sample is one concrete instance's message.
	Sample      string       `json:"-"`
	Pages       int          `json:"pages"`
	Examples    []string     `json:"-"`
	Explanation *Explanation `json:"-"`
	Section     string       `json:"section"`
}

// auditExamples caps the example URLs listed under one finding.
const auditExamples = 5

// auditPriorities caps the "top priorities" list.
const auditPriorities = 8

// Score weights. A section starts at 100 and loses up to scoreSpreadWeight points for the
// share of pages its errors and warnings touch (a warning counts warningPageWeight of an
// error), and up to scoreBreadthCap points for how many distinct problems it has. Info
// findings never cost points. docs/presets.md explains this to readers; keep the two in sync.
const (
	scoreSpreadWeight  = 60.0
	warningPageWeight  = 0.35
	errorCodePenalty   = 8
	warningCodePenalty = 3
	scoreBreadthCap    = 40
)

// BuildAudit groups r's findings into p's sections and scores them.
func BuildAudit(r *Report, p preset.Preset) *Audit {
	a := &Audit{
		Title:      p.Title,
		Preset:     p.Name,
		Intro:      p.Intro,
		Host:       hostOfURL(r.Seed),
		Seed:       r.Seed,
		Date:       humanDate(r.FinishedAt),
		Pages:      r.PagesCrawled,
		Notes:      r.Notes,
		RenderHint: p.RenderHint,
		Analyzers:  r.Analyzers,
	}
	if r.Coverage != nil && !r.Coverage.Complete {
		a.Partial = true
	}

	// Which section each analyzer's findings belong to. Presets name an analyzer in at most
	// one section (preset tests enforce it), so this is a plain map.
	sectionOf := map[string]int{}
	for i, s := range p.Sections {
		for _, an := range s.Analyzers {
			sectionOf[an] = i
		}
	}

	type group struct {
		f    *Finding
		urls map[string]bool
	}
	groups := map[string]*group{}
	var order []string
	perSection := make([][]analyze.Issue, len(p.Sections))
	for _, is := range r.Issues {
		si, ok := sectionOf[is.Analyzer]
		if !ok {
			a.OutOfPreset++
			continue
		}
		perSection[si] = append(perSection[si], is)
		key := is.Analyzer + "\x00" + is.Code
		g, ok := groups[key]
		if !ok {
			g = &group{
				f: &Finding{
					Code:        is.Code,
					Analyzer:    is.Analyzer,
					Severity:    is.Severity,
					Sample:      is.Message,
					Explanation: explain(is.Code),
					Section:     p.Sections[si].ID,
				},
				urls: map[string]bool{},
			}
			if g.f.Explanation != nil {
				g.f.Headline = g.f.Explanation.What
			} else {
				g.f.Headline = is.Message
			}
			groups[key] = g
			order = append(order, key)
		}
		if severityRank(is.Severity) > severityRank(g.f.Severity) {
			g.f.Severity = is.Severity
			g.f.Sample = is.Message
		}
		if sw, ok := siteWide(is); ok {
			g.f.Pages += sw.pages
			for _, u := range sw.examples {
				g.urls[u] = true
			}
			continue
		}
		if is.URL != "" && !g.urls[is.URL] {
			g.urls[is.URL] = true
			g.f.Pages++
		}
	}

	ran := map[string]bool{}
	for _, an := range r.Analyzers {
		ran[an] = true
	}
	// A report without an analyzer list predates that field, so every analyzer counts as run.
	// extract is the exception: it checks something only when the crawl ran extraction rules,
	// which the report's extractions say, so an empty "Custom extraction" section is not scored.
	legacy := len(r.Analyzers) == 0
	checked := func(an string) bool {
		if an == extract.Name {
			return r.Extractions != nil
		}
		return legacy || ran[an]
	}
	for _, s := range p.Sections {
		sec := AuditSection{ID: s.ID, Title: s.Title, Intro: s.Intro}
		for _, an := range s.Analyzers {
			if checked(an) {
				sec.Checked = true
			}
		}
		a.Sections = append(a.Sections, sec)
	}
	for _, key := range order {
		g := groups[key]
		f := g.f
		f.Examples = sortedExamples(g.urls)
		sec := &a.Sections[sectionOf[f.Analyzer]]
		switch f.Severity {
		case analyze.Error, analyze.Warning:
			sec.Findings = append(sec.Findings, *f)
		default:
			sec.Observations = append(sec.Observations, *f)
		}
	}

	var scored, total int
	var all []Finding
	for i := range a.Sections {
		sec := &a.Sections[i]
		sortFindings(sec.Findings)
		sortFindings(sec.Observations)
		for _, is := range perSection[i] {
			switch is.Severity {
			case analyze.Error:
				sec.Errors++
			case analyze.Warning:
				sec.Warnings++
			default:
				sec.Infos++
			}
		}
		a.Errors += sec.Errors
		a.Warnings += sec.Warnings
		a.Infos += sec.Infos
		a.IssueTypes += len(sec.Findings)
		all = append(all, sec.Findings...)
		if !sec.Checked {
			continue
		}
		sec.Score = sectionScore(perSection[i], sec.Findings, r.PagesCrawled)
		sec.Grade = grade(sec.Score)
		total += sec.Score
		scored++
	}
	if scored > 0 {
		a.Score = int(math.Round(float64(total) / float64(scored)))
	} else {
		a.Score = 100
	}
	a.Grade = grade(a.Score)

	sortFindings(all)
	if len(all) > auditPriorities {
		all = all[:auditPriorities]
	}
	a.Priorities = all
	a.Highlights = highlights(a)
	return a
}

// sectionScore scores one section from 0 to 100; see the weights above.
func sectionScore(issues []analyze.Issue, findings []Finding, pages int) int {
	if pages < 1 {
		pages = 1
	}
	penalty := map[string]float64{}
	for _, is := range issues {
		var w float64
		switch is.Severity {
		case analyze.Error:
			w = 1
		case analyze.Warning:
			w = warningPageWeight
		default:
			continue
		}
		key := is.URL
		if key == "" {
			key = "\x00site"
		}
		if w > penalty[key] {
			penalty[key] = w
		}
	}
	var spread float64
	for _, w := range penalty {
		spread += w
	}
	spread = math.Min(1, spread/float64(pages))
	breadth := 0
	for _, f := range findings {
		if f.Severity == analyze.Error {
			breadth += errorCodePenalty
		} else {
			breadth += warningCodePenalty
		}
	}
	if breadth > scoreBreadthCap {
		breadth = scoreBreadthCap
	}
	score := int(math.Round(100 - scoreSpreadWeight*spread - float64(breadth)))
	return max(0, min(100, score))
}

// grade turns a score into a letter: A ≥ 90, B ≥ 80, C ≥ 65, D ≥ 50, otherwise F.
func grade(score int) string {
	switch {
	case score >= 90:
		return "A"
	case score >= 80:
		return "B"
	case score >= 65:
		return "C"
	case score >= 50:
		return "D"
	default:
		return "F"
	}
}

// highlights writes the executive summary's plain-language bullets.
func highlights(a *Audit) []string {
	var out []string
	pages := fmt.Sprintf("%d page%s", a.Pages, plural(a.Pages))
	out = append(out, fmt.Sprintf("gocrawl crawled %s of %s on %s.", pages, a.Host, a.Date))

	var best, worst *AuditSection
	for i := range a.Sections {
		s := &a.Sections[i]
		if !s.Checked {
			continue
		}
		if best == nil || s.Score > best.Score {
			best = s
		}
		if worst == nil || s.Score < worst.Score {
			worst = s
		}
	}
	line := fmt.Sprintf("The site scores %d out of 100 (grade %s).", a.Score, a.Grade)
	if best != nil && worst != nil && best != worst && best.Score != worst.Score {
		line += fmt.Sprintf(" Strongest area: %s (%d). Needs the most work: %s (%d).", best.Title, best.Score, worst.Title, worst.Score)
	}
	out = append(out, line)

	if a.Errors+a.Warnings == 0 {
		out = append(out, "No errors or warnings were found in the areas this audit covers.")
	} else {
		out = append(out, fmt.Sprintf("%d error%s and %d warning%s across %d distinct issue type%s; the top priorities are listed below, most urgent first.",
			a.Errors, plural(a.Errors), a.Warnings, plural(a.Warnings), a.IssueTypes, plural(a.IssueTypes)))
	}
	if a.Infos > 0 {
		out = append(out, fmt.Sprintf("%d informational observation%s are listed per section; they do not affect the score.", a.Infos, pluralVerb(a.Infos)))
	}
	if a.Partial {
		out = append(out, "Coverage was partial: the crawl stopped before reaching every page it found, so page-level findings may be incomplete (see About this audit).")
	}
	return out
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// pluralVerb is plural for a phrase ending in "is"/"are": "1 observation is", "2 observations are".
func pluralVerb(n int) string {
	if n == 1 {
		return " is"
	}
	return "s are"
}

func severityRank(s analyze.Severity) int {
	switch s {
	case analyze.Error:
		return 3
	case analyze.Warning:
		return 2
	default:
		return 1
	}
}

// sortFindings orders findings by severity, then pages affected, then code.
func sortFindings(fs []Finding) {
	sort.SliceStable(fs, func(i, j int) bool {
		if ri, rj := severityRank(fs[i].Severity), severityRank(fs[j].Severity); ri != rj {
			return ri > rj
		}
		if fs[i].Pages != fs[j].Pages {
			return fs[i].Pages > fs[j].Pages
		}
		return fs[i].Code < fs[j].Code
	})
}

func sortedExamples(urls map[string]bool) []string {
	out := make([]string, 0, len(urls))
	for u := range urls {
		out = append(out, u)
	}
	sort.Strings(out)
	if len(out) > auditExamples {
		out = out[:auditExamples]
	}
	return out
}

type siteWideInfo struct {
	pages    int
	examples []string
}

// siteWide reads a rolled-up issue's page count and examples (analyze.SiteWideKey). It reads
// the data loosely because a report re-read from JSON holds float64s and []any, not ints and
// []string.
func siteWide(is analyze.Issue) (siteWideInfo, bool) {
	raw, ok := is.Data[analyze.SiteWideKey].(map[string]any)
	if !ok {
		return siteWideInfo{}, false
	}
	var info siteWideInfo
	switch n := raw["pages"].(type) {
	case int:
		info.pages = n
	case float64:
		info.pages = int(n)
	}
	switch ex := raw["examples"].(type) {
	case []string:
		info.examples = ex
	case []any:
		for _, v := range ex {
			if s, ok := v.(string); ok {
				info.examples = append(info.examples, s)
			}
		}
	}
	if info.pages == 0 {
		info.pages = 1
	}
	return info, true
}

func hostOfURL(raw string) string {
	if u, err := url.Parse(raw); err == nil && u.Host != "" {
		return u.Host
	}
	return raw
}

// humanDate renders a report timestamp as "3 December 2026", or returns it unchanged when it
// doesn't parse.
func humanDate(ts string) string {
	t, err := time.Parse(time.RFC3339, ts)
	if err != nil {
		return ts
	}
	return t.Format("2 January 2006")
}

// auditPreset resolves the preset an audit report is drawn with: the report's own preset, or
// the full audit for a report that names none (or one this build doesn't know).
func auditPreset(r *Report) preset.Preset {
	if r.Preset != "" {
		if p, err := preset.Lookup(r.Preset); err == nil {
			return p
		}
	}
	return preset.Default()
}

// pageWord is "page" or "pages" for a count, for the template.
func pageWord(n int) string {
	if n == 1 {
		return "page"
	}
	return "pages"
}

// scoreClass buckets a score for colouring.
func scoreClass(score int) string {
	switch {
	case score >= 80:
		return "good"
	case score >= 50:
		return "fair"
	default:
		return "poor"
	}
}

// trimURL shortens a URL for display: the scheme is dropped and the middle of a long path
// elided.
func trimURL(raw string) string {
	s := strings.TrimPrefix(strings.TrimPrefix(raw, "https://"), "http://")
	const maxLen = 90
	if r := []rune(s); len(r) > maxLen {
		return string(r[:maxLen/2-1]) + "…" + string(r[len(r)-maxLen/2:])
	}
	return s
}
