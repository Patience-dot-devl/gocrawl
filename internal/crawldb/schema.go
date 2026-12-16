package crawldb

// SchemaVersion is the version of the schema below. It is stored in PRAGMA user_version and
// in crawl.schema_version, and Open refuses a file with any other version. Until stage 2 of
// the crawl database design is done, the schema may change without a migration: bump the
// version when it does.
const SchemaVersion = 1

// schema creates every table and index. Columns are named after the fields of the row types
// in crawldb.go; times are RFC 3339 text in UTC with nanoseconds, booleans are 0 or 1.
const schema = `
CREATE TABLE crawl (
	id             INTEGER PRIMARY KEY CHECK (id = 1),
	schema_version INTEGER NOT NULL,
	gocrawl        TEXT NOT NULL DEFAULT '',
	seed           TEXT NOT NULL DEFAULT '',
	preset         TEXT NOT NULL DEFAULT '',
	started_at     TEXT NOT NULL DEFAULT '',
	finished_at    TEXT NOT NULL DEFAULT '',
	options        TEXT NOT NULL DEFAULT '{}',
	analyzers      TEXT NOT NULL DEFAULT '[]',
	coverage       TEXT NOT NULL DEFAULT '{}',
	notes          TEXT NOT NULL DEFAULT '[]'
);

CREATE TABLE pages (
	seq              INTEGER PRIMARY KEY,
	requested_url    TEXT NOT NULL,
	final_url        TEXT NOT NULL,
	status           INTEGER NOT NULL,
	depth            INTEGER NOT NULL,
	referrer         TEXT NOT NULL DEFAULT '',
	content_type     TEXT NOT NULL DEFAULT '',
	response_ms      INTEGER NOT NULL DEFAULT 0,
	fetched_at       TEXT NOT NULL DEFAULT '',
	error            TEXT NOT NULL DEFAULT '',
	truncated        INTEGER NOT NULL DEFAULT 0,
	html             INTEGER NOT NULL DEFAULT 0,
	title            TEXT NOT NULL DEFAULT '',
	meta_description TEXT NOT NULL DEFAULT '',
	canonical        TEXT NOT NULL DEFAULT '',
	indexable        INTEGER NOT NULL DEFAULT 0,
	word_count       INTEGER NOT NULL DEFAULT 0,
	content_hash     TEXT NOT NULL DEFAULT '',
	inlinks          INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX pages_final_url ON pages (final_url);

CREATE TABLE redirects (
	page_seq INTEGER NOT NULL REFERENCES pages (seq),
	hop      INTEGER NOT NULL,
	from_url TEXT NOT NULL,
	to_url   TEXT NOT NULL,
	status   INTEGER NOT NULL,
	PRIMARY KEY (page_seq, hop)
);

CREATE TABLE links (
	page_seq     INTEGER NOT NULL REFERENCES pages (seq),
	pos          INTEGER NOT NULL,
	url          TEXT NOT NULL,
	resolved_url TEXT NOT NULL DEFAULT '',
	anchor       TEXT NOT NULL DEFAULT '',
	rel          TEXT NOT NULL DEFAULT '',
	nofollow     INTEGER NOT NULL DEFAULT 0,
	external     INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (page_seq, pos)
);
CREATE INDEX links_url ON links (url);

CREATE TABLE issues (
	seq      INTEGER PRIMARY KEY,
	page_seq INTEGER REFERENCES pages (seq),
	analyzer TEXT NOT NULL,
	code     TEXT NOT NULL,
	severity TEXT NOT NULL,
	url      TEXT NOT NULL,
	message  TEXT NOT NULL,
	data     TEXT
);
CREATE INDEX issues_code ON issues (code);
CREATE INDEX issues_page ON issues (page_seq);
`
