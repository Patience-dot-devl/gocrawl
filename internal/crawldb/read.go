package crawldb

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

// Reader reads a crawl database, finished or not. A crawl that is still running, or was
// killed, shows every batch its writer committed.
type Reader struct {
	sql *sql.DB
}

// Open opens the crawl database at path for reading. It fails when the file does not exist or
// was written with another schema version.
func Open(path string) (*Reader, error) {
	if strings.ContainsRune(path, '?') {
		return nil, fmt.Errorf("crawl database path %q: a '?' is not allowed", path)
	}
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	db, err := open(path)
	if err != nil {
		return nil, err
	}
	var version int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("reading crawl database %s: %w", path, err)
	}
	if version != SchemaVersion {
		_ = db.Close()
		return nil, fmt.Errorf("crawl database %s has schema version %d; this gocrawl reads version %d", path, version, SchemaVersion)
	}
	return &Reader{sql: db}, nil
}

// Close closes the file.
func (r *Reader) Close() error { return r.sql.Close() }

// Crawl returns the crawl row.
func (r *Reader) Crawl() (Crawl, error) {
	var (
		c                                  Crawl
		started, finished                  string
		options, analyzers, coverage, note string
	)
	err := r.sql.QueryRow(`SELECT gocrawl, seed, preset, started_at, finished_at, options, analyzers, coverage, notes
		FROM crawl WHERE id = 1`).Scan(&c.Gocrawl, &c.Seed, &c.Preset, &started, &finished, &options, &analyzers, &coverage, &note)
	if err != nil {
		return Crawl{}, err
	}
	if c.StartedAt, err = parseTime(started); err != nil {
		return Crawl{}, err
	}
	if c.FinishedAt, err = parseTime(finished); err != nil {
		return Crawl{}, err
	}
	c.Options, c.Coverage = json.RawMessage(options), json.RawMessage(coverage)
	if err := json.Unmarshal([]byte(analyzers), &c.Analyzers); err != nil {
		return Crawl{}, fmt.Errorf("crawl.analyzers: %w", err)
	}
	if err := json.Unmarshal([]byte(note), &c.Notes); err != nil {
		return Crawl{}, fmt.Errorf("crawl.notes: %w", err)
	}
	return c, nil
}

// Pages returns every page in crawl order, with its redirects and links.
func (r *Reader) Pages() ([]Page, error) {
	rows, err := r.sql.Query(`SELECT seq, requested_url, final_url, status, depth, referrer, content_type, response_ms,
		fetched_at, error, truncated, html, title, meta_description, canonical, indexable, word_count, content_hash, inlinks
		FROM pages ORDER BY seq`)
	if err != nil {
		return nil, err
	}
	var pages []Page
	bySeq := map[int]int{}
	for rows.Next() {
		var (
			p       Page
			ms      int64
			fetched string
		)
		if err := rows.Scan(&p.Seq, &p.RequestedURL, &p.FinalURL, &p.Status, &p.Depth, &p.Referrer, &p.ContentType, &ms,
			&fetched, &p.Error, &p.Truncated, &p.HTML, &p.Title, &p.MetaDescription, &p.Canonical, &p.Indexable,
			&p.WordCount, &p.ContentHash, &p.Inlinks); err != nil {
			_ = rows.Close()
			return nil, err
		}
		p.ResponseTime = time.Duration(ms) * time.Millisecond
		if p.FetchedAt, err = parseTime(fetched); err != nil {
			_ = rows.Close()
			return nil, err
		}
		bySeq[p.Seq] = len(pages)
		pages = append(pages, p)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}

	rows, err = r.sql.Query(`SELECT page_seq, from_url, to_url, status FROM redirects ORDER BY page_seq, hop`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var (
			seq int
			rd  Redirect
		)
		if err := rows.Scan(&seq, &rd.From, &rd.To, &rd.Status); err != nil {
			_ = rows.Close()
			return nil, err
		}
		if i, ok := bySeq[seq]; ok {
			pages[i].Redirects = append(pages[i].Redirects, rd)
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}

	rows, err = r.sql.Query(`SELECT page_seq, url, resolved_url, anchor, rel, nofollow, external FROM links ORDER BY page_seq, pos`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var (
			seq int
			l   Link
		)
		if err := rows.Scan(&seq, &l.URL, &l.Resolved, &l.Anchor, &l.Rel, &l.Nofollow, &l.External); err != nil {
			_ = rows.Close()
			return nil, err
		}
		if i, ok := bySeq[seq]; ok {
			pages[i].Links = append(pages[i].Links, l)
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	return pages, nil
}

// Issues returns every issue in report order.
func (r *Reader) Issues() ([]Issue, error) {
	rows, err := r.sql.Query(`SELECT seq, page_seq, analyzer, code, severity, url, message, data FROM issues ORDER BY seq`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var issues []Issue
	for rows.Next() {
		var (
			is   Issue
			page sql.NullInt64
			data sql.NullString
		)
		if err := rows.Scan(&is.Seq, &page, &is.Analyzer, &is.Code, &is.Severity, &is.URL, &is.Message, &data); err != nil {
			return nil, err
		}
		if page.Valid {
			seq := int(page.Int64)
			is.PageSeq = &seq
		}
		if data.Valid {
			is.Data = json.RawMessage(data.String)
		}
		issues = append(issues, is)
	}
	return issues, rows.Err()
}
