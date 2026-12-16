// Package store persists crawl reports to disk and reads them back, so crawls can be listed,
// reopened, and compared over time. A report is already a complete, self-contained JSON
// artifact (see internal/report), so the store is a thin filesystem layer over it: one JSON
// file per crawl, laid out by host and timestamp.
//
// Layout:
//
//	<root>/<host>/<timestamp>.json
//	<root>/<host>/<timestamp>.db     the crawl database (internal/crawldb), when one was written
//
// e.g. ~/.gocrawl/crawls/example.com/20260630T120000Z.json. The crawl ID is the
// "<host>/<timestamp>" stem — sortable (newest = lexicographically greatest) and readable.
//
// A crawl database is written while its crawl runs, before the crawl's ID is known, so it
// starts as <root>/<host>/inprogress-<random>.db and AttachCrawlDB renames it once the report
// is saved. A crawl that is killed leaves its in-progress file behind.
package store

import (
	"crypto/rand"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Patience-dot-devl/gocrawl/internal/atomicfile"
	"github.com/Patience-dot-devl/gocrawl/internal/crawldb"
	"github.com/Patience-dot-devl/gocrawl/internal/crawler"
	"github.com/Patience-dot-devl/gocrawl/internal/report"
)

// idTimeLayout formats the timestamp segment of a crawl ID: filesystem-safe (no colons) and
// lexicographically sortable so the newest crawl is the greatest ID.
const idTimeLayout = "20060102T150405Z"

// Store reads and writes crawl reports under a root directory.
type Store struct {
	root string
}

// DefaultRoot is the store directory used when none is configured: ~/.gocrawl/crawls, or
// ./.gocrawl/crawls if the home directory can't be determined.
func DefaultRoot() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return filepath.Join(".gocrawl", "crawls")
	}
	return filepath.Join(home, ".gocrawl", "crawls")
}

// New returns a Store rooted at dir. An empty dir uses DefaultRoot.
func New(dir string) *Store {
	if dir == "" {
		dir = DefaultRoot()
	}
	return &Store{root: dir}
}

// Root returns the store's root directory.
func (s *Store) Root() string { return s.root }

// Entry is the metadata of one saved crawl, cheap to list without rendering the full report.
type Entry struct {
	ID           string         `json:"id"`
	Host         string         `json:"host"`
	Seed         string         `json:"seed"`
	FinishedAt   string         `json:"finished_at"`
	PagesCrawled int            `json:"pages_crawled"`
	BySeverity   map[string]int `json:"by_severity"`
	// ByStatus, SitemapTotal and SitemapFetched let a crawl list draw a status tape and
	// sitemap coverage per crawl without loading the report again.
	ByStatus       map[string]int `json:"pages_by_status,omitempty"`
	SitemapTotal   int            `json:"sitemap_total,omitempty"`
	SitemapFetched int            `json:"sitemap_fetched,omitempty"`
	// StatusClasses counts the report's coverage.tape per status class, so a saved crawl shows
	// the same classes the live tape did. Empty for reports saved before tapes were stored
	// (use ByStatus then).
	StatusClasses map[string]int `json:"status_classes,omitempty"`
	// TapePreview is crawler.TapePreview of the report's coverage.tape (at most 160
	// characters); empty for reports saved before tapes were stored.
	TapePreview string `json:"tape_preview,omitempty"`
	Path        string `json:"path"`
}

// Save writes rep to the store and returns its crawl ID. The host comes from the report's
// seed and the timestamp from its StartedAt (falling back to FinishedAt, then now). The write
// is atomic: a failure partway through leaves any previously saved crawl at that path intact.
func (s *Store) Save(rep *report.Report) (string, error) {
	host := hostOf(rep.Seed)
	if host == "" {
		host = "unknown-host"
	}
	ts := stamp(rep)
	dir, err := safeJoin(s.root, host)
	if err != nil {
		return "", fmt.Errorf("invalid host in seed %q: %w", rep.Seed, err)
	}
	path := filepath.Join(dir, ts+".json")
	if err := atomicfile.Write(path, 0o644, func(w io.Writer) error {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(rep)
	}); err != nil {
		return "", err
	}
	return host + "/" + ts, nil
}

// Load reads the report stored under the given crawl ID ("<host>/<timestamp>").
func (s *Store) Load(id string) (*report.Report, error) {
	path, err := s.pathForID(id)
	if err != nil {
		return nil, err
	}
	return readReport(path)
}

func (s *Store) pathForID(id string) (string, error) {
	return safeJoin(s.root, filepath.FromSlash(id)+".json")
}

// CreateCrawlDB creates the crawl database for a crawl of seed that is about to run, under a
// temporary name in seed's host folder. Pass it to runner.WithCrawlDB; after the report is
// saved, AttachCrawlDB gives it the crawl's ID. When the crawl is not saved, call its Remove.
func (s *Store) CreateCrawlDB(seed string) (*crawldb.DB, error) {
	host := hostOf(seed)
	if host == "" {
		host = "unknown-host"
	}
	dir, err := safeJoin(s.root, host)
	if err != nil {
		return nil, fmt.Errorf("invalid host in seed %q: %w", seed, err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	return crawldb.Create(filepath.Join(dir, "inprogress-"+rand.Text()+".db"))
}

// AttachCrawlDB closes db and moves it next to the saved report with ID id, as <id>.db, and
// returns its new path. When a write to db failed, or db could not be closed into one file (a
// SQLite client still had it open), it deletes db and returns that error: a crawl database is
// never kept with gaps in it.
//
// It never replaces an existing <id>.db, or a -wal or -shm file at that name, which SQLite
// would apply to the new file. IDs have one-second resolution, so two crawls of one host
// started in the same second share an ID: the second one's database is dropped instead of
// pairing the first one's report with it.
func (s *Store) AttachCrawlDB(id string, db *crawldb.DB) (string, error) {
	if err := db.Close(); err != nil {
		_ = db.Remove()
		return "", err
	}
	dst, err := safeJoin(s.root, filepath.FromSlash(id)+".db")
	if err != nil {
		_ = db.Remove()
		return "", err
	}
	for _, p := range []string{dst, dst + "-wal", dst + "-shm"} {
		if _, err := os.Lstat(p); err == nil {
			_ = db.Remove()
			return "", fmt.Errorf("crawl database not saved: %s already exists", p)
		}
	}
	if err := moveExclusive(db.Path(), dst); err != nil {
		_ = db.Remove()
		return "", err
	}
	return dst, nil
}

// moveExclusive moves src to dst and fails if dst exists. A hard link is created only when dst
// does not exist, so two moves to one name cannot both succeed; on a file system without hard
// links it falls back to a rename after the caller's existence check.
func moveExclusive(src, dst string) error {
	err := os.Link(src, dst)
	switch {
	case err == nil:
		return os.Remove(src)
	case errors.Is(err, os.ErrExist):
		return fmt.Errorf("crawl database not saved: %s already exists", dst)
	default:
		return os.Rename(src, dst)
	}
}

// List returns every saved crawl, newest first. An optional host filters to one site
// (matched against the report seed's host); empty lists all.
func (s *Store) List(host string) ([]Entry, error) {
	var entries []Entry
	err := filepath.WalkDir(s.root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil // an empty/absent store is not an error
			}
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".json") {
			return nil
		}
		rep, rerr := readReport(path)
		if rerr != nil {
			return nil // skip unreadable / non-report files rather than failing the whole list
		}
		if host != "" && hostOf(rep.Seed) != host {
			return nil
		}
		entries = append(entries, entryFor(s.root, path, rep))
		return nil
	})
	if err != nil {
		return nil, err
	}
	// Newest first by crawl time; the ID (host/timestamp) is a stable tiebreaker for crawls
	// that finished at the same instant.
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].FinishedAt != entries[j].FinishedAt {
			return entries[i].FinishedAt > entries[j].FinishedAt
		}
		return entries[i].ID > entries[j].ID
	})
	return entries, nil
}

// Resolve turns a user-supplied reference into a report. A ref may be:
//   - a path to an existing JSON file (loaded directly, not from the store);
//   - "latest" — the newest crawl in the store;
//   - a bare host like "example.com" — that host's newest crawl;
//   - a crawl ID "<host>/<timestamp>".
//
// It returns the resolved report and the ID it resolved to (empty for a direct file path).
func (s *Store) Resolve(ref string) (*report.Report, string, error) {
	if ref == "" {
		return nil, "", fmt.Errorf("empty crawl reference")
	}
	// A real file on disk wins, so explicit paths always work regardless of the store.
	if fi, err := os.Stat(ref); err == nil && !fi.IsDir() {
		rep, rerr := readReport(ref)
		return rep, "", rerr
	}
	return s.ResolveStored(ref)
}

// ResolveStored resolves ref the way Resolve does, but only inside the store: "latest", a
// bare host, or a crawl ID. It never reads a file path. Callers that take refs from the
// network (the web API's compare endpoint) use it, so a request cannot make the server read
// an arbitrary JSON file from disk.
func (s *Store) ResolveStored(ref string) (*report.Report, string, error) {
	if ref == "" {
		return nil, "", fmt.Errorf("empty crawl reference")
	}
	if strings.EqualFold(ref, "latest") {
		return s.latest("")
	}
	// A "<host>/<timestamp>" ID addresses a stored file directly.
	if strings.Contains(ref, "/") {
		path, perr := s.pathForID(ref)
		if perr != nil {
			return nil, "", perr
		}
		if fi, err := os.Stat(path); err == nil && !fi.IsDir() {
			rep, rerr := s.Load(ref)
			return rep, ref, rerr
		}
		return nil, "", fmt.Errorf("no stored crawl with ID %q (looked in %s)", ref, s.root)
	}
	// Otherwise treat it as a host name and take that site's newest crawl.
	return s.latest(ref)
}

func (s *Store) latest(host string) (*report.Report, string, error) {
	entries, err := s.List(host)
	if err != nil {
		return nil, "", err
	}
	if len(entries) == 0 {
		where := "the store"
		if host != "" {
			where = fmt.Sprintf("host %q", host)
		}
		return nil, "", fmt.Errorf("no saved crawls for %s (in %s)", where, s.root)
	}
	rep, rerr := readReport(entries[0].Path)
	return rep, entries[0].ID, rerr
}

func entryFor(root, path string, rep *report.Report) Entry {
	rel, err := filepath.Rel(root, path)
	id := strings.TrimSuffix(filepath.ToSlash(rel), ".json")
	if err != nil {
		id = strings.TrimSuffix(filepath.Base(path), ".json")
	}
	e := Entry{
		ID:           id,
		Host:         hostOf(rep.Seed),
		Seed:         rep.Seed,
		FinishedAt:   rep.FinishedAt,
		PagesCrawled: rep.PagesCrawled,
		BySeverity:   rep.Summary.BySeverity,
		ByStatus:     rep.Summary.ByStatus,
		Path:         path,
	}
	if rep.Coverage != nil {
		e.SitemapTotal, e.SitemapFetched = rep.Coverage.SitemapTotal, rep.Coverage.SitemapFetched
		e.StatusClasses = crawler.TapeClasses(rep.Coverage.Tape)
		e.TapePreview = crawler.TapePreview(rep.Coverage.Tape, crawler.TapePreviewLen)
	}
	return e
}

func readReport(path string) (*report.Report, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var rep report.Report
	if err := jsonv2.Unmarshal(data, &rep); err != nil {
		return nil, fmt.Errorf("parsing report %q as JSON: %w", path, err)
	}
	return &rep, nil
}

// safeJoin joins root with elem and ensures the result stays within root, rejecting a
// path-traversal attempt smuggled in via a hostile hostname (e.g. a seed whose host is
// literally "..") or a crawl ID containing "..".
func safeJoin(root string, elem ...string) (string, error) {
	full := filepath.Join(append([]string{root}, elem...)...)
	rel, err := filepath.Rel(root, full)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path %q escapes the store root", filepath.Join(elem...))
	}
	return full, nil
}

// hostOf extracts the host from a seed URL, tolerating a missing scheme.
func hostOf(seed string) string {
	if seed == "" {
		return ""
	}
	if !strings.Contains(seed, "://") {
		seed = "https://" + seed
	}
	u, err := url.Parse(seed)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// stamp returns the timestamp segment for a report's ID, derived from StartedAt then
// FinishedAt. An unparseable/empty time yields a zero-value stamp so saving never fails on a
// bad timestamp.
func stamp(rep *report.Report) string {
	for _, candidate := range []string{rep.StartedAt, rep.FinishedAt} {
		if t, err := time.Parse(time.RFC3339, candidate); err == nil {
			return t.UTC().Format(idTimeLayout)
		}
	}
	return time.Time{}.UTC().Format(idTimeLayout)
}
