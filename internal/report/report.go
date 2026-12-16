// Package report builds and serializes crawl reports (JSON, CSV, and HTML).
package report

import (
	"bytes"
	"context"
	"embed"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"sort"
	"strings"

	"github.com/Patience-dot-devl/gocrawl/internal/analyze"
	"github.com/Patience-dot-devl/gocrawl/internal/analyze/extract"
	"github.com/Patience-dot-devl/gocrawl/internal/crawler"
	"github.com/Patience-dot-devl/gocrawl/internal/preset"
	"github.com/Patience-dot-devl/gocrawl/internal/render"
	"github.com/Patience-dot-devl/gocrawl/internal/sitemapgen"
)

//go:embed report.html.tmpl audit.html.tmpl
var htmlTemplateFS embed.FS

// Report is the serializable result of a crawl plus analysis.
type Report struct {
	Seed         string `json:"seed"`
	StartedAt    string `json:"started_at"`
	FinishedAt   string `json:"finished_at"`
	PagesCrawled int    `json:"pages_crawled"`
	// Preset is the report preset the crawl ran under (see internal/preset), or empty. The
	// audit and PDF formats use it to title, group and score the findings.
	Preset string `json:"preset,omitempty"`
	// Analyzers lists the analyzers that ran, in run order. The audit report uses it to tell a
	// section that found nothing from a section that was never checked. Empty in reports from
	// before this field existed, which the audit report reads as "every analyzer ran".
	Analyzers []string        `json:"analyzers,omitempty"`
	Summary   Summary         `json:"summary"`
	Issues    []analyze.Issue `json:"issues"`
	// Notes carries human-readable advisories about the run itself (e.g. analyzers skipped
	// because of a conflicting option), not page findings. Omitted when empty.
	Notes []string `json:"notes,omitempty"`
	// Coverage reports whether the crawl reached every in-scope URL it found. When it didn't,
	// findings that depend on fetching a page (broken links especially) may be incomplete, and
	// the HTML report shows a banner saying so. A pointer so re-rendering an older JSON report
	// that predates this field doesn't falsely claim partial coverage.
	Coverage *crawler.Coverage `json:"coverage,omitempty"`
	// SiteMap is the crawled site as a tree, annotated with the issues found on each page. It
	// powers the "Site map" tab of the HTML report and the optional sitemap.xml side output.
	// It is serialized so a JSON report is a complete artifact that `gocrawl render` can turn
	// back into HTML (including the Site map tab) without recrawling.
	SiteMap *sitemapgen.Map `json:"site_map,omitempty"`
	// Extractions holds the values the custom extraction rules (config extract.rules) pulled
	// out of each page: report data rather than findings, so it is kept apart from Issues. It
	// powers the HTML report's "Extraction" tab and --extract-csv. Nil, and omitted, when the
	// crawl ran no rules.
	Extractions *extract.Table `json:"extractions,omitempty"`
}

// Summary aggregates issue counts.
type Summary struct {
	BySeverity map[string]int `json:"by_severity"`
	ByAnalyzer map[string]int `json:"by_analyzer"`
	ByStatus   map[string]int `json:"pages_by_status"`
}

// Build assembles a Report from a crawl Result and its issues.
func Build(result *crawler.Result, issues []analyze.Issue) *Report {
	if issues == nil {
		issues = []analyze.Issue{}
	}
	sum := Summary{
		BySeverity: map[string]int{},
		ByAnalyzer: map[string]int{},
		ByStatus:   map[string]int{},
	}
	for _, is := range issues {
		sum.BySeverity[string(is.Severity)]++
		sum.ByAnalyzer[is.Analyzer]++
	}
	for _, p := range result.Pages {
		sum.ByStatus[fmt.Sprintf("%d", p.StatusCode)]++
	}
	sm := sitemapgen.Generate(result, issues, result.Finished)
	cov := result.Coverage
	return &Report{
		Seed:         result.Seed,
		StartedAt:    result.StartedAt.Format("2006-01-02T15:04:05Z07:00"),
		FinishedAt:   result.Finished.Format("2006-01-02T15:04:05Z07:00"),
		PagesCrawled: len(result.Pages),
		Summary:      sum,
		Issues:       issues,
		SiteMap:      &sm,
		Coverage:     &cov,
	}
}

// Reporter serializes a Report to a writer.
type Reporter interface {
	Write(w io.Writer, r *Report) error
}

// For returns the Reporter for the given format ("json", "csv", "html", "audit" or "pdf";
// default json). The audit and PDF reporters draw the report with its own preset; use
// AuditReporter / PDFReporter directly to pick another.
func For(format string) Reporter {
	switch strings.ToLower(format) {
	case "csv":
		return CSVReporter{}
	case "html":
		return HTMLReporter{}
	case "audit":
		return AuditReporter{}
	case "pdf":
		return PDFReporter{}
	default:
		return JSONReporter{}
	}
}

// JSONReporter writes an indented JSON report.
type JSONReporter struct{}

// Write implements Reporter.
func (JSONReporter) Write(w io.Writer, r *Report) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(r)
}

// CSVReporter writes one row per issue.
type CSVReporter struct{}

// Write implements Reporter.
func (CSVReporter) Write(w io.Writer, r *Report) error {
	cw := csv.NewWriter(w)
	defer cw.Flush()
	if err := cw.Write([]string{"analyzer", "severity", "code", "url", "message", "data"}); err != nil {
		return err
	}
	for _, is := range r.Issues {
		data := ""
		if len(is.Data) > 0 {
			b, _ := json.Marshal(is.Data)
			data = string(b)
		}
		row := []string{is.Analyzer, string(is.Severity), is.Code, is.URL, is.Message, data}
		for i, v := range row {
			row[i] = sanitizeCSVField(v)
		}
		if err := cw.Write(row); err != nil {
			return err
		}
	}
	return cw.Error()
}

// csvFormulaLeadChars are the leading characters Excel and Google Sheets interpret as the
// start of a formula. A crawled value that starts with one of these (e.g. a page title of
// "=HYPERLINK(...)") would execute as a formula when the CSV is opened (CWE-1236), so any cell
// starting with one is prefixed with a single quote to force spreadsheet apps to treat it as
// plain text instead.
const csvFormulaLeadChars = "=+-@"

func sanitizeCSVField(s string) string {
	if s != "" && strings.ContainsRune(csvFormulaLeadChars, rune(s[0])) {
		return "'" + s
	}
	return s
}

// HTMLReporter writes a self-contained HTML report (inline CSS, no external assets) suitable
// for opening in a browser or sharing as an artifact.
type HTMLReporter struct{}

// Write implements Reporter.
func (HTMLReporter) Write(w io.Writer, r *Report) error {
	tmpl, err := template.New("report.html.tmpl").Funcs(template.FuncMap{
		"severityClass": severityClass,
		"statusClass":   statusClass,
		"dataJSON":      dataJSON,
		"explain":       explain,
		"extractCells":  extractCells,
		"ruleSummary":   ruleSummary,
	}).ParseFS(htmlTemplateFS, "report.html.tmpl")
	if err != nil {
		return fmt.Errorf("parse html template: %w", err)
	}
	return tmpl.Execute(w, r)
}

// AuditReporter writes the styled audit report: a self-contained, print-ready HTML page with an
// overall score, an executive summary, top priorities and one scored section per area of the
// preset. Preset overrides the report's own preset when set.
type AuditReporter struct {
	Preset *preset.Preset
}

// Write implements Reporter.
func (a AuditReporter) Write(w io.Writer, r *Report) error {
	p := auditPreset(r)
	if a.Preset != nil {
		p = *a.Preset
	}
	tmpl, err := template.New("audit.html.tmpl").Funcs(template.FuncMap{
		"pageWord":   pageWord,
		"scoreClass": scoreClass,
		"trimURL":    trimURL,
	}).ParseFS(htmlTemplateFS, "audit.html.tmpl")
	if err != nil {
		return fmt.Errorf("parse audit template: %w", err)
	}
	return tmpl.Execute(w, BuildAudit(r, p))
}

// PDFReporter writes the audit report as a PDF, printed by a headless Chromium (see
// render.PrintPDF), so it needs Chrome or Chromium installed. Preset is as for AuditReporter.
type PDFReporter struct {
	Preset *preset.Preset
}

// Write implements Reporter.
func (p PDFReporter) Write(w io.Writer, r *Report) error {
	var buf bytes.Buffer
	if err := AuditReporter(p).Write(&buf, r); err != nil {
		return err
	}
	pr := auditPreset(r)
	if p.Preset != nil {
		pr = *p.Preset
	}
	pdf, err := render.PrintPDF(context.Background(), buf.Bytes(), pr.Title+" · "+hostOfURL(r.Seed))
	if err != nil {
		return err
	}
	_, err = w.Write(pdf)
	return err
}

func severityClass(s string) string {
	switch strings.ToLower(s) {
	case "error":
		return "sev-error"
	case "warning":
		return "sev-warning"
	default:
		return "sev-info"
	}
}

// statusClass maps an HTTP status to a CSS class for the site-map tree (0 = synthetic node).
func statusClass(status int) string {
	switch {
	case status == 0:
		return "st-none"
	case status >= 200 && status < 300:
		return "st-ok"
	case status >= 300 && status < 400:
		return "st-redirect"
	default:
		return "st-error"
	}
}

func dataJSON(d map[string]any) (string, error) {
	b, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// SummaryLines returns a short human-readable summary for stderr.
func (r *Report) SummaryLines() []string {
	lines := []string{
		fmt.Sprintf("Crawled %d pages from %s", r.PagesCrawled, r.Seed),
		fmt.Sprintf("Issues: %d (errors %d, warnings %d, info %d)",
			len(r.Issues), r.Summary.BySeverity["error"], r.Summary.BySeverity["warning"], r.Summary.BySeverity["info"]),
	}
	if len(r.Summary.ByAnalyzer) > 0 {
		keys := make([]string, 0, len(r.Summary.ByAnalyzer))
		for k := range r.Summary.ByAnalyzer {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var parts []string
		for _, k := range keys {
			parts = append(parts, fmt.Sprintf("%s=%d", k, r.Summary.ByAnalyzer[k]))
		}
		lines = append(lines, "By analyzer: "+strings.Join(parts, " "))
	}
	return lines
}
