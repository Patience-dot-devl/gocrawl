package runner

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Patience-dot-devl/gocrawl/internal/config"
)

func extractSite(t *testing.T) *httptest.Server {
	t.Helper()
	pages := map[string]string{
		"/":  `<html><head><title>Home</title></head><body><h1>Home</h1><span class="price">€ 5</span><a href="/a">a</a></body></html>`,
		"/a": `<html><head><title>Page A</title></head><body><p>No heading.</p></body></html>`,
	}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := pages[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(ts.Close)
	return ts
}

// TestRunExtraction checks the runner's side of custom extraction: values land in
// rep.Extractions (not in the issues), assertions are issues, the rules run even when
// analyzers.enabled leaves extract out, and --extract-csv writes the wide CSV.
func TestRunExtraction(t *testing.T) {
	site := extractSite(t)
	cfg := config.Default()
	cfg.Crawl.Concurrency = 1
	cfg.Analyzers.Enabled = []string{"seo"} // as a preset without extract would
	cfg.Extract.Rules = []config.ExtractRule{
		{Name: "h1", Type: "css", Expr: "h1", Required: true},
		{Name: "price", Type: "css", Expr: ".price"},
	}
	cfg.Output.ExtractCSV = filepath.Join(t.TempDir(), "extract.csv")

	rep, err := Run(context.Background(), cfg, site.URL)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if rep.Extractions == nil || len(rep.Extractions.Rules) != 2 || len(rep.Extractions.Pages) != 2 {
		t.Fatalf("Extractions = %+v, want 2 rules and 2 pages", rep.Extractions)
	}
	home := rep.Extractions.Pages[0]
	if got := home.Values["price"]; len(got) != 1 || got[0] != "€ 5" {
		t.Errorf("home price = %v", got)
	}
	var missing int
	for _, is := range rep.Issues {
		if is.Code == "extract-values" {
			t.Error("a carrier issue reached the report")
		}
		if is.Code == "extract-missing" {
			missing++
			if !strings.HasSuffix(is.URL, "/a") {
				t.Errorf("extract-missing on %s, want /a", is.URL)
			}
		}
	}
	if missing != 1 {
		t.Errorf("extract-missing findings = %d, want 1", missing)
	}
	if rep.Summary.ByAnalyzer["extract"] != 1 {
		t.Errorf("summary counts %d extract issues, want 1 (carriers excluded)", rep.Summary.ByAnalyzer["extract"])
	}
	csv, err := os.ReadFile(cfg.Output.ExtractCSV)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(csv), "url,h1,price,truncated\n") || !strings.Contains(string(csv), ",Home,€ 5,false") {
		t.Errorf("extraction CSV:\n%s", csv)
	}
}

func TestRunExtractionDisabledAndInvalid(t *testing.T) {
	site := extractSite(t)
	cfg := config.Default()
	cfg.Analyzers.Disabled = []string{"extract"}
	cfg.Extract.Rules = []config.ExtractRule{{Name: "h1", Type: "css", Expr: "h1"}}
	rep, err := Run(context.Background(), cfg, site.URL)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if rep.Extractions != nil {
		t.Error("Extractions set although extract is disabled")
	}
	noted := false
	for _, n := range rep.Notes {
		noted = noted || strings.Contains(n, "extract analyzer is disabled")
	}
	if !noted {
		t.Errorf("no note about the disabled rules: %v", rep.Notes)
	}

	cfg = config.Default()
	cfg.Extract.Rules = []config.ExtractRule{{Name: "bad", Type: "css", Expr: "h1[["}}
	if _, err := Run(context.Background(), cfg, site.URL); err == nil || !strings.Contains(err.Error(), "extract rule bad") {
		t.Errorf("Run with an invalid rule: err = %v", err)
	}
}

// Without rules the extract analyzer is left out, so rep.Analyzers does not claim it checked
// anything, and an extract CSV path is noted as not written. A failed CSV write is a note too,
// not the loss of the whole report.
func TestRunExtractionNoRulesAndCSVFailure(t *testing.T) {
	site := extractSite(t)
	cfg := config.Default()
	cfg.Output.ExtractCSV = filepath.Join(t.TempDir(), "extract.csv")
	rep, err := Run(context.Background(), cfg, site.URL)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if slices.Contains(rep.Analyzers, "extract") {
		t.Errorf("rep.Analyzers = %v, lists extract without rules", rep.Analyzers)
	}
	if !hasNote(rep.Notes, "no extraction rules ran") {
		t.Errorf("no note about the unwritten CSV: %v", rep.Notes)
	}
	if _, err := os.Stat(cfg.Output.ExtractCSV); err == nil {
		t.Error("extraction CSV written without rules")
	}

	cfg.Extract.Rules = []config.ExtractRule{{Name: "h1", Type: "css", Expr: "h1"}}
	// The CSV's parent is a file, so its directory can't be created.
	parent := filepath.Join(t.TempDir(), "a-file")
	if err := os.WriteFile(parent, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg.Output.ExtractCSV = filepath.Join(parent, "extract.csv")
	rep, err = Run(context.Background(), cfg, site.URL)
	if err != nil {
		t.Fatalf("Run with an unwritable CSV path: %v", err)
	}
	if rep.Extractions == nil || !hasNote(rep.Notes, "writing the extraction CSV failed") {
		t.Errorf("extractions = %v, notes = %v; want the report kept and a note", rep.Extractions, rep.Notes)
	}
}

func hasNote(notes []string, part string) bool {
	for _, n := range notes {
		if strings.Contains(n, part) {
			return true
		}
	}
	return false
}
