// Package extract runs user-defined extraction rules (CSS selectors and regular expressions)
// over every crawled page. Each rule pulls values out of the page, such as a price, an SKU or
// a tag-manager ID, and the report lists them per URL; a rule can also assert that it must
// (required) or must not (forbidden) find something, which is an ordinary issue.
//
// It is a pure, streaming analyzer: every rule runs in AnalyzePage, while the page's body and
// DOM are in memory. The values travel out as one carrier issue per page (CodeValues), which
// runner.Run moves out of the issue list into the report's extractions table with Split.
// Design: docs/superpowers/specs/2026-12-16-custom-extraction-design.md.
package extract

import (
	"bytes"
	"context"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/PuerkitoBio/goquery"

	"github.com/Patience-dot-devl/gocrawl/internal/analyze"
	"github.com/Patience-dot-devl/gocrawl/internal/crawler"
)

// Name is the analyzer's registered name.
const Name = "extract"

// CodeValues is the code of the carrier issue holding a page's extracted values. It is not a
// finding, so it has no explanation: Split moves it out of the issue list before the report is
// built. The findings are extract-missing (a required rule found nothing on a page it applies
// to) and extract-forbidden (a forbidden rule found something).
const CodeValues = "extract-values"

// Analyzer runs the configured extraction rules.
type Analyzer struct {
	rules []Rule
}

// New returns an extract analyzer running rules. With no rules it does nothing.
func New(rules []Rule) *Analyzer { return &Analyzer{rules: rules} }

func (*Analyzer) Name() string { return Name }
func (*Analyzer) Description() string {
	return "Custom extraction: runs user-defined CSS-selector and regex rules on every page, lists the values per URL, and flags required or forbidden matches"
}

// Analyzer streams: runner.Run analyzes each page as it is fetched.
var _ analyze.PageAnalyzer = (*Analyzer)(nil)

// Analyze runs the analyzer without streaming; runner.Run streams it through AnalyzePage.
func (a *Analyzer) Analyze(ctx context.Context, result *crawler.Result) []analyze.Issue {
	return analyze.RunPages(ctx, a, result)
}

// Finish implements analyze.PageAnalyzer. Every rule reads one page, so there is nothing to do.
func (*Analyzer) Finish(context.Context, *crawler.Result, analyze.Facts) []analyze.Issue {
	return nil
}

// AnalyzePage implements analyze.PageAnalyzer. It returns the page's carrier issue (when at
// least one rule applies to the page) followed by its assertion issues.
func (a *Analyzer) AnalyzePage(_ context.Context, p *crawler.Page) ([]analyze.Issue, any) {
	if len(a.rules) == 0 || !p.IsHTML() || p.StatusCode < 200 || p.StatusCode > 299 {
		return nil, nil
	}
	pg := &pageSource{page: p}
	values := map[string][]string{}
	truncated := false
	var findings []analyze.Issue
	ran := false
	for i := range a.rules {
		r := &a.rules[i]
		if r.URLs != nil && !r.URLs.MatchString(p.FinalURL) {
			continue
		}
		ran = true
		vals, found, cut := r.run(pg)
		truncated = truncated || cut
		if len(vals) > 0 {
			values[r.Name] = vals
		}
		switch {
		case r.Required && !found:
			findings = append(findings, analyze.Issue{
				Analyzer: Name, URL: p.FinalURL, Severity: r.Severity, Code: "extract-missing",
				Message: fmt.Sprintf("Required extraction rule %q found nothing on this page", r.Name),
				Data:    map[string]any{"rule": r.Name, analyze.InstanceKey: r.Name},
			})
		case r.Forbidden && found:
			findings = append(findings, analyze.Issue{
				Analyzer: Name, URL: p.FinalURL, Severity: r.Severity, Code: "extract-forbidden",
				Message: fmt.Sprintf("Forbidden extraction rule %q matched on this page", r.Name),
				Data:    map[string]any{"rule": r.Name, analyze.InstanceKey: r.Name, "values": vals},
			})
		}
	}
	if !ran {
		return nil, nil
	}
	carrier := analyze.Issue{
		Analyzer: Name, URL: p.FinalURL, Severity: analyze.Info, Code: CodeValues,
		Message: "Extracted values",
		Data:    map[string]any{"values": values, "truncated": truncated},
	}
	return append([]analyze.Issue{carrier}, findings...), nil
}

// pageSource hands rules the HTML they read, parsing the pre-JavaScript HTML at most once and
// only when a raw-source CSS rule asks for it.
type pageSource struct {
	page      *crawler.Page
	rawDoc    *goquery.Document
	rawParsed bool
}

// body returns the HTML a regex rule reads.
func (s *pageSource) body(source string) []byte {
	if source == SourceRaw && s.page.RawBody != nil {
		return s.page.RawBody
	}
	return s.page.Body
}

// doc returns the document a CSS rule reads, or nil when there is none.
func (s *pageSource) doc(source string) *goquery.Document {
	if source != SourceRaw || s.page.RawBody == nil {
		return s.page.Doc
	}
	if !s.rawParsed {
		s.rawParsed = true
		if d, err := goquery.NewDocumentFromReader(bytes.NewReader(s.page.RawBody)); err == nil {
			s.rawDoc = d
		}
	}
	return s.rawDoc
}

// run applies the rule to one page. It returns the values kept, whether the rule found
// anything (a count above zero for count rules), and whether values were dropped or cut.
func (r *Rule) run(s *pageSource) (vals []string, found, truncated bool) {
	if r.Type == TypeRegex {
		return r.runRegex(s.body(r.Source))
	}
	doc := s.doc(r.Source)
	if doc == nil {
		return nil, false, false
	}
	sel := doc.FindMatcher(r.sel)
	if r.Value == ValueCount {
		n := sel.Length()
		return []string{strconv.Itoa(n)}, n > 0, false
	}
	sel.EachWithBreak(func(_ int, m *goquery.Selection) bool {
		attr := ""
		if r.Value == ValueAttr {
			a, ok := m.Attr(r.Attribute)
			if !ok {
				return true // an element without the attribute is no value
			}
			attr = a
		}
		found = true
		// Check the limit before building the value, so the match past it costs nothing.
		if len(vals) == r.Limit {
			truncated = true
			return false
		}
		var v string
		switch r.Value {
		case ValueAttr:
			v = strings.TrimSpace(attr)
		case ValueHTML:
			h, err := goquery.OuterHtml(m)
			if err != nil {
				return true
			}
			v = h
		default:
			v = strings.Join(strings.Fields(m.Text()), " ")
		}
		v, cut := clip(v)
		truncated = truncated || cut
		vals = append(vals, v)
		return true
	})
	return vals, found, truncated
}

func (r *Rule) runRegex(body []byte) (vals []string, found, truncated bool) {
	if r.Value == ValueCount {
		// Capped, so a pattern that matches everywhere (".", "a*") on a large body costs at most
		// MaxCount small allocations.
		n := len(r.re.FindAllIndex(body, MaxCount+1))
		if n > MaxCount {
			return []string{strconv.Itoa(MaxCount) + "+"}, true, true
		}
		return []string{strconv.Itoa(n)}, n > 0, false
	}
	// Ask for one match past the limit, so a page with more is marked truncated without
	// scanning the rest of the body. A match whose capture group took no part (an optional
	// group) is no value; if such matches used up that budget, scan further, up to MaxCount.
	ms := r.re.FindAllSubmatchIndex(body, r.Limit+1)
	if len(ms) == r.Limit+1 && valued(ms, r.Group) <= r.Limit {
		ms = r.re.FindAllSubmatchIndex(body, MaxCount)
	}
	for _, m := range ms {
		start, end := m[2*r.Group], m[2*r.Group+1]
		if start < 0 {
			continue
		}
		found = true
		if len(vals) == r.Limit {
			truncated = true
			break
		}
		v, cut := clip(string(body[start:end]))
		truncated = truncated || cut
		vals = append(vals, v)
	}
	return vals, found, truncated
}

// valued counts the matches whose capture group took part.
func valued(ms [][]int, group int) int {
	n := 0
	for _, m := range ms {
		if m[2*group] >= 0 {
			n++
		}
	}
	return n
}

// clip cuts v to MaxValueRunes characters, ending a cut value in "…".
func clip(v string) (string, bool) {
	if utf8.RuneCountInString(v) <= MaxValueRunes {
		return v, false
	}
	n := 0
	for i := range v {
		if n == MaxValueRunes {
			return v[:i] + "…", true
		}
		n++
	}
	return v, false
}
