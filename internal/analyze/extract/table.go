package extract

import (
	"github.com/Patience-dot-devl/gocrawl/internal/analyze"
)

// Table is the report's "extractions" section: the rules that ran and, per page, the values
// they kept. It is part of the report contract (JSON field "extractions").
type Table struct {
	Rules []RuleInfo   `json:"rules"`
	Pages []PageValues `json:"pages"`
}

// RuleInfo describes one rule in the report.
type RuleInfo struct {
	Name      string `json:"name"`
	Type      string `json:"type"`
	Expr      string `json:"expr"`
	Value     string `json:"value"`
	Attribute string `json:"attribute,omitempty"`
	Group     int    `json:"group,omitempty"`
	Source    string `json:"source,omitempty"`
	URLs      string `json:"urls,omitempty"`
	Required  bool   `json:"required,omitempty"`
	Forbidden bool   `json:"forbidden,omitempty"`
}

// PageValues is one page's row: the values each rule kept, keyed by rule name. A rule that
// found nothing has no key. Truncated is set when a value was cut or values were dropped.
type PageValues struct {
	URL       string              `json:"url"`
	Values    map[string][]string `json:"values"`
	Truncated bool                `json:"truncated,omitempty"`
}

// Split moves the extract analyzer's carrier issues (CodeValues) out of issues, returning the
// remaining issues in their order and the pages' values in crawl order. runner.Run calls it
// right after the analyzers finish, so carriers never reach the summary, the site-wide
// rollup, --fail-on or compare.
func Split(issues []analyze.Issue) ([]analyze.Issue, []PageValues) {
	var pages []PageValues
	rest := issues[:0:0]
	for _, is := range issues {
		if is.Analyzer != Name || is.Code != CodeValues {
			rest = append(rest, is)
			continue
		}
		pv := PageValues{URL: is.URL, Values: map[string][]string{}}
		if v, ok := is.Data["values"].(map[string][]string); ok && v != nil {
			pv.Values = v
		}
		pv.Truncated, _ = is.Data["truncated"].(bool)
		pages = append(pages, pv)
	}
	return rest, pages
}

// NewTable builds the report's extractions section. It is nil when there are no rules, so the
// JSON field is omitted.
func NewTable(rules []Rule, pages []PageValues) *Table {
	if len(rules) == 0 {
		return nil
	}
	t := &Table{Rules: make([]RuleInfo, len(rules)), Pages: pages}
	for i, r := range rules {
		t.Rules[i] = r.Info()
	}
	if t.Pages == nil {
		t.Pages = []PageValues{}
	}
	return t
}
