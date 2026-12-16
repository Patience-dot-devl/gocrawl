// Package crawldb keeps one crawl's data in a SQLite file: the crawl's settings and coverage,
// one row per fetched page with its redirects and links, and the report's issues. It is stage
// 2 of the crawl database design (docs/superpowers/specs/2026-11-26-disk-backed-crawl-data-design.md).
//
// The package is a leaf: it knows nothing about the crawler or the analyzers and takes and
// returns its own row types, which runner.Run fills from a crawl. Writes go through one
// goroutine that commits them in batches, so the crawl workers that queue them never wait on
// the disk. The file uses SQLite's WAL journal, so another process (sqlite3, or Open) can read
// it while the crawl runs, and a crawl that is killed leaves every committed batch readable.
//
// It uses modernc.org/sqlite, a pure-Go port of SQLite, so the binary needs no cgo.
package crawldb

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite" // registers the "sqlite" database/sql driver
)

// Crawl is the crawl's single row: what was crawled, how, and how it went.
type Crawl struct {
	// Gocrawl is the version of gocrawl that wrote the file.
	Gocrawl string
	Seed    string
	Preset  string
	// StartedAt and FinishedAt are zero until known; FinishedAt stays zero in the file of a
	// crawl that did not finish.
	StartedAt  time.Time
	FinishedAt time.Time
	// Options is a JSON object of the crawl's scope and politeness settings. It never holds
	// credentials; the caller builds it from a fixed list of fields.
	Options json.RawMessage
	// Analyzers names the analyzers that ran, in report order.
	Analyzers []string
	// Coverage is the report's coverage object, as JSON.
	Coverage json.RawMessage
	// Notes are the report's notes.
	Notes []string
}

// Page is one fetched URL.
type Page struct {
	// Seq is the page's position in the crawl, from 0: the order the report lists pages and
	// their issues in.
	Seq          int
	RequestedURL string
	FinalURL     string
	Status       int
	Depth        int
	Referrer     string
	ContentType  string
	// ResponseTime is stored in whole milliseconds.
	ResponseTime time.Duration
	FetchedAt    time.Time
	Error        string
	Truncated    bool
	// HTML is true when the body parsed as an HTML document; the fields after it are only
	// set for HTML pages.
	HTML            bool
	Title           string
	MetaDescription string
	Canonical       string
	Indexable       bool
	WordCount       int
	ContentHash     string
	// Inlinks is the number of internal links from other crawled pages to this one. It is
	// known only when the crawl ends, so it is 0 until Finish.
	Inlinks   int
	Redirects []Redirect
	Links     []Link
}

// Redirect is one hop of a page's redirect chain.
type Redirect struct {
	From   string
	To     string
	Status int
}

// Link is one outbound link on a page.
type Link struct {
	URL      string
	Resolved string
	Anchor   string
	Rel      string
	Nofollow bool
	External bool
}

// Issue is one finding of the report.
type Issue struct {
	// Seq is the issue's position in the report.
	Seq int
	// PageSeq is the crawled page the issue's URL names, or nil when it names none (a
	// finding about another host, or about a URL that was never fetched).
	PageSeq  *int
	Analyzer string
	Code     string
	Severity string
	URL      string
	Message  string
	// Data is the issue's data object as JSON, or nil when it has none.
	Data json.RawMessage
}

// batchSize is the most writes one transaction commits. The writer commits sooner whenever
// nothing more is queued.
const batchSize = 256

// queueSize is how many writes can wait for the writer before AddPage blocks.
const queueSize = 1024

// DB is a crawl database open for writing. Its methods queue writes for the writer goroutine
// and return at once; Close waits for them. AddPage is safe for concurrent use; Start, Finish
// and Close are called by the one goroutine that runs the crawl.
type DB struct {
	path  string
	sql   *sql.DB
	ops   chan op
	done  chan struct{}
	close sync.Once

	mu  sync.Mutex
	err error
}

// Create makes a new crawl database at path and starts its writer. It refuses a path that
// already exists, so a crawl never writes into another crawl's file.
func Create(path string) (*DB, error) {
	if strings.ContainsRune(path, '?') {
		return nil, fmt.Errorf("crawl database path %q: a '?' is not allowed", path)
	}
	if _, err := os.Stat(path); err == nil {
		return nil, fmt.Errorf("crawl database %s already exists", path)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	db, err := open(path)
	if err != nil {
		return nil, err
	}
	setup := "PRAGMA journal_mode=WAL; PRAGMA synchronous=NORMAL; " + schema +
		fmt.Sprintf("; PRAGMA user_version=%d; INSERT INTO crawl (id, schema_version) VALUES (1, %d);", SchemaVersion, SchemaVersion)
	if _, err := db.Exec(setup); err != nil {
		_ = db.Close()
		_ = removeFiles(path)
		return nil, fmt.Errorf("creating crawl database %s: %w", path, err)
	}
	d := &DB{path: path, sql: db, ops: make(chan op, queueSize), done: make(chan struct{})}
	go d.run()
	return d, nil
}

// open opens path with one connection, so the per-connection settings Create applies hold
// for every statement and writes are serialized by database/sql itself.
func open(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)
	return db, nil
}

// Path returns the file the database writes to.
func (d *DB) Path() string { return d.path }

// run is the writer goroutine: it takes queued writes and commits them in batches until the
// queue is closed. After the first error it stops writing and only drains the queue, so
// nothing that queues a write ever blocks for good.
func (d *DB) run() {
	defer close(d.done)
	batch := make([]op, 0, batchSize)
	for first := range d.ops {
		batch = append(batch[:0], first)
	fill:
		for len(batch) < batchSize {
			select {
			case next, ok := <-d.ops:
				if !ok {
					break fill
				}
				batch = append(batch, next)
			default:
				break fill
			}
		}
		if d.failed() {
			continue
		}
		if err := d.commit(batch); err != nil {
			d.setErr(err)
		}
	}
}

// op is one queued write, run inside the batch's transaction.
type op func(*txWriter) error

// txWriter is one batch's transaction, with the statements its writes use prepared once per
// batch rather than once per row.
type txWriter struct {
	tx    *sql.Tx
	stmts map[string]*sql.Stmt
}

// exec runs query with args, preparing it on first use in this batch.
func (w *txWriter) exec(query string, args ...any) error {
	st, ok := w.stmts[query]
	if !ok {
		var err error
		if st, err = w.tx.Prepare(query); err != nil {
			return err
		}
		w.stmts[query] = st
	}
	_, err := st.Exec(args...)
	return err
}

func (d *DB) commit(batch []op) error {
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	w := &txWriter{tx: tx, stmts: map[string]*sql.Stmt{}}
	for _, op := range batch {
		if err := op(w); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	return tx.Commit() // closes the batch's statements too
}

func (d *DB) failed() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.err != nil
}

func (d *DB) setErr(err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.err == nil {
		d.err = fmt.Errorf("writing crawl database %s: %w", d.path, err)
	}
}

// Start records what is known when the crawl begins. Finish overwrites it with the final
// values.
func (d *DB) Start(c Crawl) {
	d.ops <- func(w *txWriter) error { return writeCrawl(w, c) }
}

// AddPage queues one page with its redirects and links. It blocks only when the writer has
// fallen queueSize writes behind.
func (d *DB) AddPage(p Page) {
	d.ops <- func(w *txWriter) error { return writePage(w, p) }
}

// Finish queues what is known when the crawl and its analysis end: the inbound link count of
// every page that has any (by page Seq), the report's issues in order, and the final crawl
// row.
func (d *DB) Finish(c Crawl, inlinks map[int]int, issues []Issue) {
	d.ops <- func(w *txWriter) error {
		if err := writeInlinks(w, inlinks); err != nil {
			return err
		}
		if err := writeIssues(w, issues); err != nil {
			return err
		}
		return writeCrawl(w, c)
	}
}

// Close waits for every queued write, folds SQLite's write-ahead log back into the file and
// leaves WAL mode, closes the file, and returns the first error any write hit. After a nil
// error the database is the one file at Path, with no -wal or -shm beside it, so it can be
// moved. When another connection keeps the log from being folded back (a SQLite client that
// still has the file open), Close returns an error: the last batches may exist only in the log,
// so the file alone is not the whole crawl. It must not be called while AddPage may still be
// running. Calling it again returns the same error.
func (d *DB) Close() error {
	d.close.Do(func() {
		close(d.ops)
		<-d.done
		if !d.failed() {
			if err := d.leaveWAL(); err != nil {
				d.setErr(err)
			}
		}
		if err := d.sql.Close(); err != nil {
			d.setErr(err)
		}
	})
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.err
}

// leaveWAL checkpoints the whole write-ahead log into the database file and switches the file
// to the rollback journal, which SQLite deletes after each transaction. Either step fails when
// another connection holds the log open.
func (d *DB) leaveWAL() error {
	var busy, logFrames, checkpointed int
	if err := d.sql.QueryRow(`PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &logFrames, &checkpointed); err != nil {
		return fmt.Errorf("checkpointing the write-ahead log: %w", err)
	}
	if busy != 0 || logFrames != checkpointed {
		return fmt.Errorf("checkpointing the write-ahead log: %d of %d frames copied; another program has the file open", checkpointed, logFrames)
	}
	var mode string
	if err := d.sql.QueryRow(`PRAGMA journal_mode=DELETE`).Scan(&mode); err != nil {
		return fmt.Errorf("leaving WAL mode (another program may have the file open): %w", err)
	}
	if !strings.EqualFold(mode, "delete") {
		return fmt.Errorf("leaving WAL mode: the journal is still %q; another program has the file open", mode)
	}
	return nil
}

// Remove closes the database and deletes its file, for a crawl whose database is not wanted
// (it failed, or the crawl it belongs to was not saved).
func (d *DB) Remove() error {
	_ = d.Close()
	return removeFiles(d.path)
}

// removeFiles deletes a database file and the WAL and shared-memory files SQLite keeps next to
// it while it is open.
func removeFiles(path string) error {
	var errs []error
	for _, p := range []string{path, path + "-wal", path + "-shm"} {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

const (
	updateCrawl = `UPDATE crawl SET gocrawl = ?, seed = ?, preset = ?, started_at = ?, finished_at = ?,
		options = ?, analyzers = ?, coverage = ?, notes = ? WHERE id = 1`
	insertPage = `INSERT INTO pages (seq, requested_url, final_url, status, depth, referrer, content_type,
		response_ms, fetched_at, error, truncated, html, title, meta_description, canonical, indexable,
		word_count, content_hash, inlinks) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
	insertRedirect = `INSERT INTO redirects (page_seq, hop, from_url, to_url, status) VALUES (?, ?, ?, ?, ?)`
	insertLink     = `INSERT INTO links (page_seq, pos, url, resolved_url, anchor, rel, nofollow, external)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`
	updateInlinks = `UPDATE pages SET inlinks = ? WHERE seq = ?`
	insertIssue   = `INSERT INTO issues (seq, page_seq, analyzer, code, severity, url, message, data)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`
)

func writeCrawl(w *txWriter, c Crawl) error {
	analyzers, err := jsonList(c.Analyzers)
	if err != nil {
		return err
	}
	notes, err := jsonList(c.Notes)
	if err != nil {
		return err
	}
	return w.exec(updateCrawl, c.Gocrawl, c.Seed, c.Preset, timeText(c.StartedAt), timeText(c.FinishedAt),
		jsonObject(c.Options), analyzers, jsonObject(c.Coverage), notes)
}

func writePage(w *txWriter, p Page) error {
	err := w.exec(insertPage, p.Seq, p.RequestedURL, p.FinalURL, p.Status, p.Depth, p.Referrer, p.ContentType,
		p.ResponseTime.Milliseconds(), timeText(p.FetchedAt), p.Error, p.Truncated, p.HTML, p.Title,
		p.MetaDescription, p.Canonical, p.Indexable, p.WordCount, p.ContentHash, p.Inlinks)
	if err != nil {
		return err
	}
	for i, r := range p.Redirects {
		if err := w.exec(insertRedirect, p.Seq, i, r.From, r.To, r.Status); err != nil {
			return err
		}
	}
	for i, l := range p.Links {
		if err := w.exec(insertLink, p.Seq, i, l.URL, l.Resolved, l.Anchor, l.Rel, l.Nofollow, l.External); err != nil {
			return err
		}
	}
	return nil
}

func writeInlinks(w *txWriter, inlinks map[int]int) error {
	for seq, n := range inlinks {
		if err := w.exec(updateInlinks, n, seq); err != nil {
			return err
		}
	}
	return nil
}

func writeIssues(w *txWriter, issues []Issue) error {
	for _, is := range issues {
		var page, data any
		if is.PageSeq != nil {
			page = *is.PageSeq
		}
		if len(is.Data) > 0 {
			data = string(is.Data)
		}
		if err := w.exec(insertIssue, is.Seq, page, is.Analyzer, is.Code, is.Severity, is.URL, is.Message, data); err != nil {
			return err
		}
	}
	return nil
}

// timeText formats t for a TEXT column: RFC 3339 in UTC with nanoseconds, or "" for the zero
// time.
func timeText(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}

func parseTime(s string) (time.Time, error) {
	if s == "" {
		return time.Time{}, nil
	}
	return time.Parse(time.RFC3339Nano, s)
}

func jsonList(items []string) (string, error) {
	if items == nil {
		items = []string{}
	}
	b, err := json.Marshal(items)
	return string(b), err
}

func jsonObject(raw json.RawMessage) string {
	if len(raw) == 0 {
		return "{}"
	}
	return string(raw)
}
