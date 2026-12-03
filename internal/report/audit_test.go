package report_test

import (
	"bytes"
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/Patience-dot-devl/gocrawl/internal/analyze"
	"github.com/Patience-dot-devl/gocrawl/internal/crawler"
	"github.com/Patience-dot-devl/gocrawl/internal/preset"
	"github.com/Patience-dot-devl/gocrawl/internal/report"
)

func mustPreset(t *testing.T, name string) preset.Preset {
	t.Helper()
	p, err := preset.Lookup(name)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// auditFixture is a ten-page crawl with a mix of findings across the seo preset's sections, one
// rolled-up info finding, and one finding from an analyzer outside the seo preset.
func auditFixture() *report.Report {
	start := time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)
	result := &crawler.Result{Seed: "https://example.com/", StartedAt: start, Finished: start.Add(time.Minute)}
	for i := range 10 {
		result.Pages = append(result.Pages, &crawler.Page{FinalURL: "https://example.com/p" + string(rune('0'+i)), StatusCode: 200})
	}
	issues := []analyze.Issue{
		{Analyzer: "links", URL: "https://example.com/p1", Severity: analyze.Error, Code: "link-broken", Message: "Broken link to /gone"},
		{Analyzer: "links", URL: "https://example.com/p2", Severity: analyze.Error, Code: "link-broken", Message: "Broken link to /gone"},
		{Analyzer: "seo", URL: "https://example.com/p1", Severity: analyze.Warning, Code: "seo-missing-meta-description", Message: "No meta description"},
		{Analyzer: "seo", URL: "https://example.com/", Severity: analyze.Info, Code: "seo-missing-opengraph", Message: "No Open Graph tags",
			Data: map[string]any{analyze.SiteWideKey: map[string]any{"pages": float64(9), "of": float64(10), "examples": []any{"https://example.com/p3"}}}},
		{Analyzer: "utm", URL: "https://example.com/p4", Severity: analyze.Warning, Code: "utm-partial", Message: "Partial UTM tags"},
	}
	rep := report.Build(result, issues)
	rep.Preset = "seo"
	seo, _ := preset.Lookup("seo")
	rep.Analyzers = seo.Analyzers()
	return rep
}

func TestBuildAuditGroupsAndScores(t *testing.T) {
	a := report.BuildAudit(auditFixture(), mustPreset(t, "seo"))

	if a.Title != "SEO audit" || a.Host != "example.com" || a.Date != "3 December 2026" {
		t.Errorf("header = %q %q %q", a.Title, a.Host, a.Date)
	}
	if a.Errors != 2 || a.Warnings != 1 || a.Infos != 1 {
		t.Errorf("counts = %d/%d/%d, want 2 errors, 1 warning, 1 info", a.Errors, a.Warnings, a.Infos)
	}
	if a.OutOfPreset != 1 {
		t.Errorf("OutOfPreset = %d, want the utm finding left out", a.OutOfPreset)
	}
	if len(a.Priorities) != 2 || a.Priorities[0].Code != "link-broken" || a.Priorities[0].Pages != 2 {
		t.Fatalf("priorities = %+v, want the broken links (2 pages) first", a.Priorities)
	}
	if a.Priorities[0].Explanation == nil {
		t.Error("a registered code carries no explanation")
	}

	byID := map[string]report.AuditSection{}
	for _, s := range a.Sections {
		byID[s.ID] = s
	}
	links, onPage := byID["links"], byID["on-page"]
	if len(links.Findings) != 1 || links.Score >= 100 {
		t.Errorf("links section = %+v", links)
	}
	if len(onPage.Observations) != 1 || onPage.Observations[0].Pages != 9 {
		t.Errorf("rolled-up observation = %+v, want 9 pages from its site_wide data", onPage.Observations)
	}
	if links.Score >= onPage.Score {
		t.Errorf("links (errors) scored %d, on-page (one warning) %d: errors should cost more", links.Score, onPage.Score)
	}
	if s := byID["performance"]; !s.Checked || s.Score != 100 || s.Grade != "A" {
		t.Errorf("clean section = %+v, want checked, 100, A", s)
	}
	if a.Score <= 0 || a.Score > 100 {
		t.Errorf("overall score %d out of range", a.Score)
	}
}

// A section whose analyzers didn't run is "not checked", not a perfect 100.
func TestBuildAuditUncheckedSection(t *testing.T) {
	rep := auditFixture()
	rep.Analyzers = []string{"links", "seo"}
	a := report.BuildAudit(rep, mustPreset(t, "seo"))
	for _, s := range a.Sections {
		want := s.ID == "links" || s.ID == "on-page"
		if s.Checked != want {
			t.Errorf("section %q checked = %v, want %v", s.ID, s.Checked, want)
		}
	}
}

// Errors everywhere drive a section's score down hard.
func TestAuditScoreFloor(t *testing.T) {
	rep := auditFixture()
	rep.Issues = nil
	for i := range 10 {
		rep.Issues = append(rep.Issues, analyze.Issue{Analyzer: "links", URL: "https://example.com/p" + string(rune('0'+i)), Severity: analyze.Error, Code: "link-broken"})
	}
	a := report.BuildAudit(rep, mustPreset(t, "seo"))
	for _, s := range a.Sections {
		if s.ID == "links" && s.Score > 40 {
			t.Errorf("links score %d with a broken link on every page, want ≤ 40", s.Score)
		}
	}
}

func TestAuditReporterHTML(t *testing.T) {
	var buf bytes.Buffer
	if err := report.For("audit").Write(&buf, auditFixture()); err != nil {
		t.Fatal(err)
	}
	html := buf.String()
	for _, want := range []string{"<title>SEO audit — example.com</title>", "Top priorities", "Links, redirects &amp; URLs", "link-broken", "How the score works"} {
		if !strings.Contains(html, want) {
			t.Errorf("audit HTML lacks %q", want)
		}
	}
	for _, bad := range []string{"<no value>", "ZgotmplZ", "<script"} {
		if strings.Contains(html, bad) {
			t.Errorf("audit HTML contains %q", bad)
		}
	}
}

// A report re-read from JSON (float64 numbers, []any examples) and one without a preset still
// render; the latter falls back to the full audit.
func TestAuditReporterRoundTrip(t *testing.T) {
	rep := auditFixture()
	rep.Preset = ""
	b, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	var back report.Report
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := (report.AuditReporter{}).Write(&buf, &back); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "Full site audit") {
		t.Error("a report with no preset should be drawn as the full audit")
	}
	geo := mustPreset(t, "geo")
	buf.Reset()
	if err := (report.AuditReporter{Preset: &geo}).Write(&buf, &back); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "AI search readiness") {
		t.Error("AuditReporter.Preset did not override the report's preset")
	}
}

func TestPDFReporter(t *testing.T) {
	if testing.Short() {
		t.Skip("launches a browser")
	}
	found := false
	for _, name := range []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser"} {
		if _, err := exec.LookPath(name); err == nil {
			found = true
		}
	}
	if !found {
		t.Skip("no Chromium-class browser on PATH")
	}
	var buf bytes.Buffer
	if err := report.For("pdf").Write(&buf, auditFixture()); err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(buf.Bytes(), []byte("%PDF-")) {
		t.Errorf("output does not start with %%PDF-: %q", buf.Bytes()[:min(16, buf.Len())])
	}
}
