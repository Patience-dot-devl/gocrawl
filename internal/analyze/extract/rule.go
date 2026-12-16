package extract

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/andybalholm/cascadia"

	"github.com/Patience-dot-devl/gocrawl/internal/analyze"
	"github.com/Patience-dot-devl/gocrawl/internal/config"
)

// Limits on what a crawl's rules may ask for and keep.
const (
	// MaxRules is the most rules one crawl may run.
	MaxRules = 100
	// DefaultLimit is how many values a rule keeps per page when its limit is unset.
	DefaultLimit = 10
	// MaxLimit is the highest per-page value limit a rule may set.
	MaxLimit = 100
	// MaxCount is the highest match count a regex rule reports, and the most matches a regex
	// rule scans for values; a count above it is reported as "10000+".
	MaxCount = 10000
	// MaxValueRunes is the longest value kept, in characters; a longer one is cut and ends in "…".
	MaxValueRunes = 1000
)

// Rule types, value modes and sources.
const (
	TypeCSS   = "css"
	TypeRegex = "regex"

	ValueText  = "text"
	ValueHTML  = "html"
	ValueAttr  = "attr"
	ValueCount = "count"
	ValueMatch = "match"

	SourceRendered = "rendered"
	SourceRaw      = "raw"
)

// validName is the shape of a rule name: it becomes a JSON key and a CSV column header.
var validName = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// reservedNames are the extraction CSV's fixed columns, which a rule name would collide with.
var reservedNames = map[string]bool{"url": true, "truncated": true}

// Rule is a compiled extraction rule. Build one with Compile.
type Rule struct {
	Name      string
	Type      string // TypeCSS or TypeRegex
	Expr      string
	Value     string // ValueText, ValueHTML, ValueAttr, ValueCount or ValueMatch
	Attribute string
	Group     int
	Limit     int
	Source    string // SourceRendered or SourceRaw
	URLs      *regexp.Regexp
	Required  bool
	Forbidden bool
	Severity  analyze.Severity

	sel cascadia.Selector
	re  *regexp.Regexp
}

// Info describes the rule in the report.
func (r Rule) Info() RuleInfo {
	info := RuleInfo{Name: r.Name, Type: r.Type, Expr: r.Expr, Value: r.Value, Attribute: r.Attribute}
	if r.Type == TypeRegex && r.Value == ValueMatch {
		info.Group = r.Group
	}
	if r.Source == SourceRaw {
		info.Source = r.Source
	}
	if r.URLs != nil {
		info.URLs = r.URLs.String()
	}
	info.Required, info.Forbidden = r.Required, r.Forbidden
	return info
}

// Compile validates the configured rules and compiles their selectors and patterns. The error
// names the first bad rule; nothing should be crawled when it is non-nil.
func Compile(specs []config.ExtractRule) ([]Rule, error) {
	if len(specs) > MaxRules {
		return nil, fmt.Errorf("extract: %d rules configured, at most %d allowed", len(specs), MaxRules)
	}
	seen := map[string]bool{}
	rules := make([]Rule, 0, len(specs))
	for i, s := range specs {
		r, err := compileOne(s)
		if err != nil {
			label := s.Name
			if label == "" {
				label = fmt.Sprintf("#%d", i+1)
			}
			return nil, fmt.Errorf("extract rule %s: %w", label, err)
		}
		if seen[r.Name] {
			return nil, fmt.Errorf("extract rule %s: the name is used twice", r.Name)
		}
		seen[r.Name] = true
		rules = append(rules, r)
	}
	return rules, nil
}

func compileOne(s config.ExtractRule) (Rule, error) {
	r := Rule{
		Name:      strings.TrimSpace(s.Name),
		Type:      strings.ToLower(strings.TrimSpace(s.Type)),
		Expr:      s.Expr,
		Value:     strings.ToLower(strings.TrimSpace(s.Value)),
		Attribute: strings.TrimSpace(s.Attribute),
		Limit:     s.Limit,
		Source:    strings.ToLower(strings.TrimSpace(s.Source)),
		Required:  s.Required,
		Forbidden: s.Forbidden,
		Severity:  analyze.Severity(strings.ToLower(strings.TrimSpace(s.Severity))),
	}
	if r.Name == "" {
		return r, fmt.Errorf("name is required")
	}
	if !validName.MatchString(r.Name) {
		return r, fmt.Errorf("name %q may only hold letters, digits, '-' and '_'", r.Name)
	}
	if reservedNames[strings.ToLower(r.Name)] {
		return r, fmt.Errorf("name %q is reserved for a column of the extraction CSV", r.Name)
	}
	if strings.TrimSpace(r.Expr) == "" {
		return r, fmt.Errorf("expr is required")
	}

	switch r.Type {
	case TypeCSS:
		if r.Value == "" {
			r.Value = ValueText
		}
		switch r.Value {
		case ValueText, ValueHTML, ValueCount:
		case ValueAttr:
			if r.Attribute == "" {
				return r, fmt.Errorf("value attr needs an attribute")
			}
		default:
			return r, fmt.Errorf("unknown value %q for a css rule (want text, html, attr or count)", r.Value)
		}
		sel, err := cascadia.Compile(r.Expr)
		if err != nil {
			return r, fmt.Errorf("invalid CSS selector %q: %w", r.Expr, err)
		}
		r.sel = sel
	case TypeRegex:
		if r.Value == "" {
			r.Value = ValueMatch
		}
		if r.Value != ValueMatch && r.Value != ValueCount {
			return r, fmt.Errorf("unknown value %q for a regex rule (want match or count)", r.Value)
		}
		re, err := regexp.Compile(r.Expr)
		if err != nil {
			return r, fmt.Errorf("invalid regular expression: %w", err)
		}
		r.re = re
		switch {
		case s.Group != nil:
			r.Group = *s.Group
			if r.Group < 0 || r.Group > re.NumSubexp() {
				return r, fmt.Errorf("group %d does not exist; the pattern has %d", r.Group, re.NumSubexp())
			}
		case re.NumSubexp() > 0:
			r.Group = 1
		}
	case "xpath":
		return r, fmt.Errorf("type xpath is not supported yet (use css or regex)")
	case "":
		return r, fmt.Errorf("type is required (css or regex)")
	default:
		return r, fmt.Errorf("unknown type %q (want css or regex)", r.Type)
	}
	if r.Type == TypeCSS && s.Group != nil {
		return r, fmt.Errorf("group only applies to regex rules")
	}

	switch {
	case r.Limit == 0:
		r.Limit = DefaultLimit
	case r.Limit < 0 || r.Limit > MaxLimit:
		return r, fmt.Errorf("limit %d is out of range (1 to %d)", r.Limit, MaxLimit)
	}
	switch r.Source {
	case "":
		r.Source = SourceRendered
	case SourceRendered, SourceRaw:
	default:
		return r, fmt.Errorf("unknown source %q (want rendered or raw)", r.Source)
	}
	if s.URLs != "" {
		re, err := regexp.Compile(s.URLs)
		if err != nil {
			return r, fmt.Errorf("invalid urls pattern: %w", err)
		}
		r.URLs = re
	}
	if r.Required && r.Forbidden {
		return r, fmt.Errorf("required and forbidden cannot both be set")
	}
	switch r.Severity {
	case "":
		r.Severity = analyze.Warning
	case analyze.Info, analyze.Warning, analyze.Error:
	default:
		return r, fmt.Errorf("unknown severity %q (want info, warning or error)", r.Severity)
	}
	return r, nil
}
