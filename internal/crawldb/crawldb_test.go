package crawldb

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func samplePage(seq int) Page {
	return Page{
		Seq:             seq,
		RequestedURL:    fmt.Sprintf("https://example.com/p%d/", seq),
		FinalURL:        fmt.Sprintf("https://example.com/p%d", seq),
		Status:          200,
		Depth:           1,
		Referrer:        "https://example.com/",
		ContentType:     "text/html",
		ResponseTime:    42 * time.Millisecond,
		FetchedAt:       time.Date(2026, 12, 16, 12, 0, 0, 123456789, time.UTC),
		HTML:            true,
		Title:           "Page " + fmt.Sprint(seq),
		MetaDescription: "About page",
		Canonical:       fmt.Sprintf("https://example.com/p%d", seq),
		Indexable:       true,
		WordCount:       120,
		ContentHash:     "abc",
		Redirects:       []Redirect{{From: fmt.Sprintf("https://example.com/p%d/", seq), To: fmt.Sprintf("https://example.com/p%d", seq), Status: 301}},
		Links: []Link{
			{URL: "https://example.com", Resolved: "https://example.com/", Anchor: "Home"},
			{URL: "https://other.example/x", Anchor: "Out", Rel: "nofollow", Nofollow: true, External: true},
		},
	}
}

func TestRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "crawl.db")
	db, err := Create(path)
	if err != nil {
		t.Fatal(err)
	}
	started := time.Date(2026, 12, 16, 11, 59, 0, 0, time.UTC)
	db.Start(Crawl{Gocrawl: "test", Seed: "https://example.com", StartedAt: started})
	db.AddPage(samplePage(0))
	plain := Page{Seq: 1, RequestedURL: "https://example.com/img.png", FinalURL: "https://example.com/img.png", Status: 404}
	db.AddPage(plain)
	zero := 0
	issues := []Issue{
		{Seq: 0, PageSeq: &zero, Analyzer: "seo", Code: "seo-missing-h1", Severity: "warning", URL: "https://example.com/p0", Message: "No H1"},
		{Seq: 1, Analyzer: "security", Code: "security-tls", Severity: "info", URL: "https://example.com", Message: "Site wide", Data: json.RawMessage(`{"pages":3}`)},
	}
	final := Crawl{
		Gocrawl: "test", Seed: "https://example.com", Preset: "seo", StartedAt: started, FinishedAt: started.Add(time.Minute),
		Options: json.RawMessage(`{"max_pages":500}`), Analyzers: []string{"seo", "security"},
		Coverage: json.RawMessage(`{"complete":true}`), Notes: []string{"a note"},
	}
	db.Finish(final, map[int]int{0: 7}, issues)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		if _, err := os.Stat(path + suffix); err == nil {
			t.Errorf("%s left behind after Close", path+suffix)
		}
	}

	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	c, err := r.Crawl()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(c, final) {
		t.Errorf("crawl = %+v\nwant   %+v", c, final)
	}
	pages, err := r.Pages()
	if err != nil {
		t.Fatal(err)
	}
	want0 := samplePage(0)
	want0.Inlinks = 7
	if len(pages) != 2 || !reflect.DeepEqual(pages[0], want0) || !reflect.DeepEqual(pages[1], plain) {
		t.Errorf("pages = %+v\nwant   %+v", pages, []Page{want0, plain})
	}
	got, err := r.Issues()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, issues) {
		t.Errorf("issues = %+v\nwant    %+v", got, issues)
	}
}

func TestConcurrentPages(t *testing.T) {
	path := filepath.Join(t.TempDir(), "crawl.db")
	db, err := Create(path)
	if err != nil {
		t.Fatal(err)
	}
	const workers, each = 8, 300 // more than queueSize and batchSize together
	var wg sync.WaitGroup
	for w := range workers {
		wg.Go(func() {
			for i := range each {
				db.AddPage(samplePage(w*each + i))
			}
		})
	}
	wg.Wait()
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	pages, err := r.Pages()
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != workers*each {
		t.Fatalf("%d pages, want %d", len(pages), workers*each)
	}
	for i, p := range pages {
		if p.Seq != i || len(p.Links) != 2 || len(p.Redirects) != 1 {
			t.Fatalf("page %d = seq %d with %d links and %d redirects", i, p.Seq, len(p.Links), len(p.Redirects))
		}
	}
}

// TestReadableWhileOpen reads the file while its writer is still open, as for a crawl that is
// running or was killed: every committed batch is there.
func TestReadableWhileOpen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "crawl.db")
	db, err := Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	db.Start(Crawl{Seed: "https://example.com"})
	for i := range 10 {
		db.AddPage(samplePage(i))
	}
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		pages, err := r.Pages()
		if err != nil {
			t.Fatal(err)
		}
		if len(pages) == 10 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d pages readable after 5s, want 10", len(pages))
		}
		time.Sleep(10 * time.Millisecond)
	}
	c, err := r.Crawl()
	if err != nil {
		t.Fatal(err)
	}
	if c.Seed != "https://example.com" || !c.FinishedAt.IsZero() {
		t.Errorf("crawl = %+v, want the seed and no finish time", c)
	}
}

func TestCreateRefusesExistingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "crawl.db")
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Create(path); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Errorf("Create over an existing file: err = %v", err)
	}
}

func TestWriteErrorStopsWriterAndIsReported(t *testing.T) {
	path := filepath.Join(t.TempDir(), "crawl.db")
	db, err := Create(path)
	if err != nil {
		t.Fatal(err)
	}
	db.AddPage(samplePage(0))
	db.AddPage(samplePage(0)) // the same seq twice violates the primary key
	for i := 1; i < 600; i++ {
		db.AddPage(samplePage(i)) // must not block once the writer has failed
	}
	err = db.Close()
	if err == nil || !strings.Contains(err.Error(), "writing crawl database") {
		t.Fatalf("Close: err = %v, want the write error", err)
	}
	if again := db.Close(); again == nil || again.Error() != err.Error() {
		t.Errorf("second Close: err = %v, want %v", again, err)
	}
	if err := db.Remove(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("Remove left %s: %v", path, err)
	}
}

func TestOpenRefusesOtherSchemaVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "crawl.db")
	db, err := Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	raw, err := open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(fmt.Sprintf("PRAGMA user_version=%d", SchemaVersion+1)); err != nil {
		t.Fatal(err)
	}
	_ = raw.Close()
	if _, err := Open(path); err == nil || !strings.Contains(err.Error(), "schema version") {
		t.Errorf("Open: err = %v, want a schema version error", err)
	}
}

// TestCloseWithAnotherConnectionOpen: a second connection open when the crawl ends (someone
// watching the file in a SQLite client) keeps the file in WAL mode, so the last batches may be
// only in the -wal file beside it. Close must report that, so the store drops the file instead
// of moving half of it.
func TestCloseWithAnotherConnectionOpen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "crawl.db")
	db, err := Create(path)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 20 {
		db.AddPage(samplePage(i))
	}
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Pages(); err != nil { // the reader now has the log mapped
		t.Fatal(err)
	}
	db.Finish(Crawl{Seed: "https://example.com"}, map[int]int{0: 1}, nil)
	err = db.Close()
	_ = r.Close() // before Remove: Windows cannot delete a file another handle has open
	if err == nil || !strings.Contains(err.Error(), "another program") {
		t.Fatalf("Close with another connection open: err = %v, want an error naming the open file", err)
	}
	if err := db.Remove(); err != nil {
		t.Fatal(err)
	}
}

// TestCloseLeavesOneFile: after Close the database is a single file in rollback-journal mode.
func TestCloseLeavesOneFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "crawl.db")
	db, err := Create(path)
	if err != nil {
		t.Fatal(err)
	}
	db.AddPage(samplePage(0))
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	raw, err := open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = raw.Close() }()
	var mode string
	if err := raw.QueryRow(`PRAGMA journal_mode`).Scan(&mode); err != nil || mode != "delete" {
		t.Errorf("journal_mode = %q (%v), want delete", mode, err)
	}
}
