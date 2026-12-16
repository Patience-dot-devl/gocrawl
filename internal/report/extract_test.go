package report_test

import (
	"bytes"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"strings"
	"testing"

	"github.com/Patience-dot-devl/gocrawl/internal/analyze/extract"
	"github.com/Patience-dot-devl/gocrawl/internal/report"
)

func extractionReport() *report.Report {
	r := fixtureReport()
	r.Extractions = &extract.Table{
		Rules: []extract.RuleInfo{
			{Name: "h1", Type: "css", Expr: "h1", Value: "text", Required: true},
			{Name: "price", Type: "css", Expr: "[itemprop=price]", Value: "attr", Attribute: "content"},
		},
		Pages: []extract.PageValues{
			{URL: "https://example.com/", Values: map[string][]string{"h1": {"Home"}, "price": {"5", "=6"}}},
			{URL: "https://example.com/about", Values: map[string][]string{"h1": {"<b>About</b>"}}, Truncated: true},
		},
	}
	return r
}

func TestWriteExtractionCSV(t *testing.T) {
	var buf bytes.Buffer
	if err := report.WriteExtractionCSV(&buf, extractionReport().Extractions); err != nil {
		t.Fatal(err)
	}
	want := "url,h1,price 1,price 2,truncated\n" +
		"https://example.com/,Home,5,'=6,false\n" +
		"https://example.com/about,<b>About</b>,,,true\n"
	if buf.String() != want {
		t.Errorf("CSV:\n%s\nwant:\n%s", buf.String(), want)
	}
}

func TestExtractionsJSONRoundTrip(t *testing.T) {
	orig := extractionReport()
	var buf bytes.Buffer
	if err := (report.JSONReporter{}).Write(&buf, orig); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), `"extractions"`) {
		t.Fatal("JSON report has no extractions field")
	}
	// The store reads reports back with encoding/json/v2.
	var got report.Report
	if err := jsonv2.Unmarshal(buf.Bytes(), &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got.Extractions == nil || len(got.Extractions.Pages) != 2 || got.Extractions.Pages[0].Values["price"][1] != "=6" || !got.Extractions.Pages[1].Truncated {
		t.Errorf("round trip lost extractions: %+v", got.Extractions)
	}

	// A report without rules has no extractions field at all.
	plain, _ := json.Marshal(fixtureReport())
	if strings.Contains(string(plain), "extractions") {
		t.Error("a report without extraction rules carries an extractions field")
	}
}

func TestHTMLReporterRendersExtractionTab(t *testing.T) {
	var buf bytes.Buffer
	if err := (report.HTMLReporter{}).Write(&buf, extractionReport()); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{
		`data-tab="extract"`, `id="tab-extract"`, `<th>price</th>`,
		`css · attr · content`, `<div>=6</div>`, `&lt;b&gt;About&lt;/b&gt;`, `class="ex-trunc"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("HTML report lacks %q", want)
		}
	}

	buf.Reset()
	if err := (report.HTMLReporter{}).Write(&buf, fixtureReport()); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), `data-tab="extract"`) {
		t.Error("Extraction tab drawn for a report without extractions")
	}
}

// The Custom extraction section is checked only when the crawl ran rules: an idle extract
// analyzer must not add a free 100 to the audit score, nor must a report from before it existed.
func TestAuditExtractionSectionCheckedOnlyWithRules(t *testing.T) {
	full := mustPreset(t, "full")
	section := func(r *report.Report) report.AuditSection {
		for _, s := range report.BuildAudit(r, full).Sections {
			if s.ID == "extraction" {
				return s
			}
		}
		t.Fatal("full preset has no extraction section")
		return report.AuditSection{}
	}

	rep := auditFixture()
	rep.Analyzers = append(full.Analyzers(), "extract")
	if section(rep).Checked {
		t.Error("extraction section checked although the crawl ran no rules")
	}
	rep.Analyzers = nil // a report from before the analyzer list existed
	if section(rep).Checked {
		t.Error("extraction section checked for a legacy report without extractions")
	}
	rep.Extractions = extractionReport().Extractions
	if s := section(rep); !s.Checked {
		t.Errorf("extraction section = %+v, want checked when extractions exist", s)
	}
}
