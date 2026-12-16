package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Patience-dot-devl/gocrawl/internal/config"
	"github.com/Patience-dot-devl/gocrawl/internal/crawldb"
	"github.com/Patience-dot-devl/gocrawl/internal/report"
)

// comparable drops what differs between two crawls of the same site (start and finish times,
// measured response times and what is derived from them), so the rest of two reports can be
// compared byte for byte.
func comparable(t *testing.T, rep *report.Report) []byte {
	t.Helper()
	c := *rep
	c.StartedAt, c.FinishedAt, c.SiteMap, c.Summary = "", "", nil, report.Summary{}
	c.Issues = withoutTimings(rep.Issues)
	var buf bytes.Buffer
	if err := (report.JSONReporter{}).Write(&buf, &c); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// TestRunWritesCrawlDB crawls the equivalence site with a crawl database: the report must be
// what it is without one, and the database must hold every page with its redirects and links,
// the report's issues in order, and the crawl's settings without its credentials.
func TestRunWritesCrawlDB(t *testing.T) {
	site := equivalenceSite(t)
	cfg := config.Default()
	cfg.Crawl.Concurrency = 1
	cfg.Crawl.BasicAuth = "auditor:s3cret-pass"
	cfg.Preset = "full"

	plain, err := Run(context.Background(), cfg, site.URL)
	if err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(t.TempDir(), "crawl.db")
	db, err := crawldb.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	rep, err := Run(context.Background(), cfg, site.URL, WithCrawlDB(db, "test-version"))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("closing the crawl database: %v", err)
	}
	if got, want := comparable(t, rep), comparable(t, plain); !bytes.Equal(got, want) {
		t.Errorf("the report changed when a crawl database was written\n got  %s\n want %s", got, want)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte("s3cret-pass")) {
		t.Error("the crawl database holds the Basic Auth password")
	}

	r, err := crawldb.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()

	c, err := r.Crawl()
	if err != nil {
		t.Fatal(err)
	}
	if c.Gocrawl != "test-version" || c.Seed != rep.Seed || c.Preset != "full" || c.FinishedAt.IsZero() ||
		!slices.Equal(c.Analyzers, rep.Analyzers) || !slices.Equal(c.Notes, rep.Notes) {
		t.Errorf("crawl row = %+v", c)
	}
	if started, _ := time.Parse(time.RFC3339, rep.StartedAt); !c.StartedAt.Truncate(time.Second).Equal(started) {
		t.Errorf("crawl started_at = %v, report says %s", c.StartedAt, rep.StartedAt)
	}
	cov, _ := json.Marshal(rep.Coverage)
	if string(c.Coverage) != string(cov) {
		t.Errorf("crawl coverage = %s, want %s", c.Coverage, cov)
	}
	var opts map[string]any
	if err := json.Unmarshal(c.Options, &opts); err != nil || opts["max_pages"] != float64(cfg.Crawl.MaxPages) || opts["concurrency"] != float64(1) {
		t.Errorf("crawl options = %s (%v)", c.Options, err)
	}

	pages, err := r.Pages()
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != rep.PagesCrawled {
		t.Fatalf("%d pages in the database, %d in the report", len(pages), rep.PagesCrawled)
	}
	byPath := map[string]crawldb.Page{}
	for i, p := range pages {
		if p.Seq != i {
			t.Errorf("page %d has seq %d", i, p.Seq)
		}
		byPath[strings.TrimPrefix(p.FinalURL, site.URL)] = p
	}
	home := byPath["/"]
	if home.Seq != 0 || home.Title != "Home of the equivalence test site" || !home.HTML || !home.Indexable || home.WordCount == 0 || len(home.Links) < 10 {
		t.Errorf("home page row = %+v", home)
	}
	if b := byPath["/b"]; len(b.Redirects) != 1 || !strings.HasSuffix(b.Redirects[0].From, "/old") || b.Redirects[0].Status != 301 || b.Inlinks != 1 {
		t.Errorf("/b row = %+v, want the /old redirect and one inlink", b)
	}
	if red := byPath["/products/tee-red"]; red.Canonical != site.URL+"/products/tee" {
		t.Errorf("/products/tee-red canonical = %q", red.Canonical)
	}
	d1, d2 := byPath["/d1"], byPath["/d2"]
	if d1.ContentHash == "" || d1.ContentHash != d2.ContentHash || d1.WordCount != 6 {
		t.Errorf("/d1 and /d2: hash %q and %q, words %d; want one hash and 6 words", d1.ContentHash, d2.ContentHash, d1.WordCount)
	}

	issues, err := r.Issues()
	if err != nil {
		t.Fatal(err)
	}
	if len(issues) != len(rep.Issues) {
		t.Fatalf("%d issues in the database, %d in the report", len(issues), len(rep.Issues))
	}
	linked := 0
	for i, is := range issues {
		want := rep.Issues[i]
		if is.Seq != i || is.Code != want.Code || is.URL != want.URL || is.Analyzer != want.Analyzer ||
			is.Severity != string(want.Severity) || is.Message != want.Message {
			t.Errorf("issue %d = %+v, want %+v", i, is, want)
		}
		if len(want.Data) > 0 {
			data, _ := json.Marshal(want.Data)
			if string(is.Data) != string(data) {
				t.Errorf("issue %d data = %s, want %s", i, is.Data, data)
			}
		}
		if is.PageSeq != nil {
			linked++
			// A finding on the site's base URL (a site-wide one) links to the home page.
			u, p := strings.TrimSuffix(is.URL, "/"), pages[*is.PageSeq]
			if strings.TrimSuffix(p.FinalURL, "/") != u && strings.TrimSuffix(p.RequestedURL, "/") != u {
				t.Errorf("issue %d (%s) links to page %s", i, is.URL, p.FinalURL)
			}
		}
	}
	if linked == 0 {
		t.Error("no issue links to its page")
	}
}
