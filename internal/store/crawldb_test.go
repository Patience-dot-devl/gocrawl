package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Patience-dot-devl/gocrawl/internal/crawldb"
)

// TestCrawlDBSavedNextToReport: a crawl database starts under a temporary name in the host's
// folder and ends as <id>.db next to the saved report, which List still finds alone.
func TestCrawlDBSavedNextToReport(t *testing.T) {
	root := t.TempDir()
	s := New(root)
	db, err := s.CreateCrawlDB("https://example.com/start")
	if err != nil {
		t.Fatal(err)
	}
	if dir := filepath.Dir(db.Path()); dir != filepath.Join(root, "example.com") || !strings.HasPrefix(filepath.Base(db.Path()), "inprogress-") {
		t.Errorf("in-progress database at %s", db.Path())
	}
	db.AddPage(crawldb.Page{Seq: 0, RequestedURL: "https://example.com/start", FinalURL: "https://example.com/start", Status: 200})
	id := mustSave(t, s, rep("https://example.com/start", "2026-06-30T12:00:00Z", 1))
	path, err := s.AttachCrawlDB(id, db)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(root, "example.com", "20260630T120000Z.db"); path != want {
		t.Errorf("database saved at %s, want %s", path, want)
	}
	r, err := crawldb.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	pages, err := r.Pages()
	_ = r.Close()
	if err != nil || len(pages) != 1 {
		t.Errorf("saved database holds %d pages (%v), want 1", len(pages), err)
	}
	left, _ := filepath.Glob(filepath.Join(root, "example.com", "inprogress-*"))
	if len(left) != 0 {
		t.Errorf("in-progress files left: %v", left)
	}
	entries, err := s.List("")
	if err != nil || len(entries) != 1 || entries[0].ID != id {
		t.Errorf("List = %+v (%v), want only %s", entries, err, id)
	}
}

// TestAttachCrawlDBDropsFailedDatabase: a database whose writes failed is deleted, not saved.
func TestAttachCrawlDBDropsFailedDatabase(t *testing.T) {
	root := t.TempDir()
	s := New(root)
	db, err := s.CreateCrawlDB("https://example.com")
	if err != nil {
		t.Fatal(err)
	}
	p := crawldb.Page{Seq: 0, RequestedURL: "https://example.com", FinalURL: "https://example.com", Status: 200}
	db.AddPage(p)
	db.AddPage(p) // a duplicate seq fails the write
	id := mustSave(t, s, rep("https://example.com", "2026-06-30T12:00:00Z", 1))
	if _, err := s.AttachCrawlDB(id, db); err == nil {
		t.Fatal("AttachCrawlDB kept a database whose writes failed")
	}
	files, _ := filepath.Glob(filepath.Join(root, "example.com", "*.db*"))
	if len(files) != 0 {
		t.Errorf("database files left: %v", files)
	}
	if _, err := os.Stat(filepath.Join(root, "example.com", "20260630T120000Z.json")); err != nil {
		t.Errorf("the report itself must stay saved: %v", err)
	}
}
