// Package htmlarchive saves the HTML of every crawled page to disk while the crawl runs
// (`gocrawl crawl --save-html DIR`), so it can be read or analyzed again later without
// recrawling. The crawl itself drops each page's HTML as soon as the analyzers have read it;
// this is the opt-in way to keep it.
//
// An archive directory holds:
//
//	index.jsonl      one Entry per saved page, in the order pages were fetched, appended as
//	                 the crawl runs, so a crawl that is killed still leaves a readable index
//	pages/N.html.gz  the page's HTML as the analyzers saw it (rendered, under --render headless)
//	pages/N.raw.html.gz  under --render headless only: the HTML as served, before JavaScript ran
//	manifest.json    the crawl's seed, render mode, start and end, and page count; written last
//
// Only HTML pages are saved. Each entry keeps the response headers, so a later analysis sees
// what the crawl's analyzers saw, except that cookie values in Set-Cookie headers are replaced
// with "redacted": they are often session identifiers, and no check reads them (cookie checks
// read names and attributes).
package htmlarchive

import (
	"compress/gzip"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Patience-dot-devl/gocrawl/internal/atomicfile"
	"github.com/Patience-dot-devl/gocrawl/internal/crawler"
)

// File names inside an archive directory.
const (
	IndexFile    = "index.jsonl"
	ManifestFile = "manifest.json"
	PagesDir     = "pages"
)

// Entry is one saved page: one line of index.jsonl.
type Entry struct {
	// File is the gzipped HTML, relative to the archive directory ("pages/12.html.gz").
	File string `json:"file"`
	// RawFile is the gzipped pre-JavaScript HTML, under --render headless only.
	RawFile      string      `json:"raw_file,omitempty"`
	RequestedURL string      `json:"requested_url"`
	FinalURL     string      `json:"final_url"`
	StatusCode   int         `json:"status_code"`
	ContentType  string      `json:"content_type"`
	Header       http.Header `json:"header,omitempty"`
	FetchedAt    time.Time   `json:"fetched_at"`
	// Bytes is the size of the uncompressed HTML.
	Bytes int `json:"bytes"`
	// Truncated is true when the crawl's body size limit cut the response short, so the
	// saved HTML is incomplete too.
	Truncated bool `json:"truncated,omitempty"`
}

// Manifest describes the crawl an archive belongs to.
type Manifest struct {
	Seed       string    `json:"seed"`
	Render     string    `json:"render"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at"`
	Pages      int       `json:"pages"`
	// Error is set when saving stopped early (for example, the disk filled up); the pages
	// saved before it are intact.
	Error string `json:"error,omitempty"`
}

// Writer saves pages into one archive directory. Save is safe for concurrent use, so it can
// run in the crawl's per-page hook.
type Writer struct {
	dir      string
	manifest Manifest

	mu    sync.Mutex
	index *os.File
	next  int   // the number the next page's files get
	saved int   // pages in the index
	err   error // the first error; once set, Save does nothing
}

// Create opens dir as a new archive, creating it if needed. It refuses a directory that
// already holds an archive, so two crawls never mix their pages.
func Create(dir, seed, render string) (*Writer, error) {
	if err := os.MkdirAll(filepath.Join(dir, PagesDir), 0o755); err != nil {
		return nil, fmt.Errorf("creating HTML archive: %w", err)
	}
	f, err := os.OpenFile(filepath.Join(dir, IndexFile), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, os.ErrExist) {
		return nil, fmt.Errorf("%s already holds saved HTML from another crawl; choose an empty directory", dir)
	}
	if err != nil {
		return nil, fmt.Errorf("creating HTML archive: %w", err)
	}
	return &Writer{
		dir:      dir,
		index:    f,
		manifest: Manifest{Seed: seed, Render: render, StartedAt: time.Now().UTC()},
	}, nil
}

// Save writes p's HTML and its index entry. Pages that are not HTML, or carry no body, are
// skipped. After the first error Save stops saving and returns nil; Close reports the error.
func (w *Writer) Save(p *crawler.Page) {
	if p == nil || !p.IsHTML() || len(p.Body) == 0 {
		return
	}
	w.mu.Lock()
	if w.err != nil {
		w.mu.Unlock()
		return
	}
	w.next++
	n := w.next
	w.mu.Unlock()

	// The page files are written outside the lock, so crawl workers compress in parallel.
	e := Entry{
		File:         fmt.Sprintf("%s/%d.html.gz", PagesDir, n),
		RequestedURL: p.RequestedURL,
		FinalURL:     p.FinalURL,
		StatusCode:   p.StatusCode,
		ContentType:  p.ContentType,
		Header:       redactCookies(p.Header),
		FetchedAt:    p.FetchedAt,
		Bytes:        len(p.Body),
		Truncated:    p.Truncated,
	}
	err := writeGzip(filepath.Join(w.dir, filepath.FromSlash(e.File)), p.Body)
	if err == nil && len(p.RawBody) > 0 {
		e.RawFile = fmt.Sprintf("%s/%d.raw.html.gz", PagesDir, n)
		err = writeGzip(filepath.Join(w.dir, filepath.FromSlash(e.RawFile)), p.RawBody)
	}
	var line []byte
	if err == nil {
		line, err = json.Marshal(e)
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	if w.err != nil {
		return
	}
	if err == nil {
		_, err = w.index.Write(append(line, '\n'))
	}
	if err != nil {
		w.err = fmt.Errorf("saving the HTML of %s: %w", p.FinalURL, err)
		return
	}
	w.saved++
}

// Close finishes the archive: it closes the index and writes the manifest. It returns how
// many pages were saved, and the error that stopped saving early, if any.
func (w *Writer) Close() (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	err := w.err
	if cerr := w.index.Close(); err == nil && cerr != nil {
		err = fmt.Errorf("closing the HTML archive index: %w", cerr)
	}
	m := w.manifest
	m.FinishedAt = time.Now().UTC()
	m.Pages = w.saved
	if err != nil {
		m.Error = err.Error()
	}
	if merr := atomicfile.Write(filepath.Join(w.dir, ManifestFile), 0o644, func(out io.Writer) error {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(m)
	}); err == nil && merr != nil {
		err = fmt.Errorf("writing the HTML archive manifest: %w", merr)
	}
	return w.saved, err
}

// Dir returns the archive directory.
func (w *Writer) Dir() string { return w.dir }

func writeGzip(path string, data []byte) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	zw := gzip.NewWriter(f)
	if _, err := zw.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := zw.Close(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// redactCookies returns a copy of h with the value of every Set-Cookie replaced by
// "redacted", keeping the cookie's name and attributes.
func redactCookies(h http.Header) http.Header {
	if h == nil {
		return nil
	}
	out := h.Clone()
	for i, c := range out.Values("Set-Cookie") {
		out["Set-Cookie"][i] = redactCookie(c)
	}
	return out
}

func redactCookie(c string) string {
	pair, attrs, hasAttrs := strings.Cut(c, ";")
	name, _, ok := strings.Cut(pair, "=")
	if !ok {
		return c // not a name=value pair; nothing that looks like a value to hide
	}
	out := strings.TrimSpace(name) + "=redacted"
	if hasAttrs {
		out += ";" + attrs
	}
	return out
}

// ReadEntries reads an archive's index.
func ReadEntries(dir string) ([]Entry, error) {
	data, err := os.ReadFile(filepath.Join(dir, IndexFile))
	if err != nil {
		return nil, err
	}
	var out []Entry
	for i, line := range strings.Split(strings.TrimRight(string(data), "\n"), "\n") {
		if line == "" {
			continue
		}
		var e Entry
		if err := jsonv2.Unmarshal([]byte(line), &e); err != nil {
			return nil, fmt.Errorf("%s line %d: %w", IndexFile, i+1, err)
		}
		out = append(out, e)
	}
	return out, nil
}

// ReadHTML returns the uncompressed contents of an archived file, given its path relative to
// the archive directory (an Entry's File or RawFile). A path that leaves the directory is
// refused, since an index may come from someone else's archive.
func ReadHTML(dir, file string) ([]byte, error) {
	rel := filepath.FromSlash(file)
	if !filepath.IsLocal(rel) {
		return nil, fmt.Errorf("archived file %q is outside the archive", file)
	}
	f, err := os.Open(filepath.Join(dir, rel))
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	defer func() { _ = zr.Close() }()
	return io.ReadAll(zr)
}
