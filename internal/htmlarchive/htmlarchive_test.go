package htmlarchive

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Patience-dot-devl/gocrawl/internal/crawler"
)

func htmlPage(url, body string) *crawler.Page {
	return &crawler.Page{
		RequestedURL: url, FinalURL: url, StatusCode: 200, ContentType: "text/html",
		HTML: true, Body: []byte(body), FetchedAt: time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC),
		Header: http.Header{"Content-Type": {"text/html"}},
	}
}

func TestSaveAndReadBack(t *testing.T) {
	dir := t.TempDir()
	w, err := Create(dir, "https://example.com/", "raw")
	if err != nil {
		t.Fatal(err)
	}
	home := htmlPage("https://example.com/", "<html><title>Home</title></html>")
	home.Header.Add("Set-Cookie", "session=abc123secret; Path=/; HttpOnly; Secure")
	home.Header.Add("Set-Cookie", "_ga=GA1.2.3; Max-Age=63072000")
	rendered := htmlPage("https://example.com/app", "<html><body>rendered by JS</body></html>")
	rendered.RawBody = []byte("<html><body><div id=app></div></body></html>")
	image := &crawler.Page{RequestedURL: "https://example.com/logo.png", FinalURL: "https://example.com/logo.png", StatusCode: 200, ContentType: "image/png", Body: []byte("PNG")}
	empty := htmlPage("https://example.com/empty", "")

	for _, p := range []*crawler.Page{home, image, rendered, empty, nil} {
		w.Save(p)
	}
	n, err := w.Close()
	if err != nil || n != 2 {
		t.Fatalf("Close() = %d, %v; want 2 pages, no error (the image, empty page and nil are skipped)", n, err)
	}

	entries, err := ReadEntries(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("index has %d entries, want 2: %+v", len(entries), entries)
	}
	e := entries[0]
	if e.FinalURL != home.FinalURL || e.StatusCode != 200 || e.Bytes != len(home.Body) || !e.FetchedAt.Equal(home.FetchedAt) || e.RawFile != "" {
		t.Errorf("entry = %+v", e)
	}
	got, err := ReadHTML(dir, e.File)
	if err != nil || string(got) != string(home.Body) {
		t.Errorf("ReadHTML(%s) = %q, %v; want the page body", e.File, got, err)
	}
	cookies := e.Header.Values("Set-Cookie")
	want := []string{"session=redacted; Path=/; HttpOnly; Secure", "_ga=redacted; Max-Age=63072000"}
	if strings.Join(cookies, "|") != strings.Join(want, "|") {
		t.Errorf("Set-Cookie = %q, want values redacted and attributes kept: %q", cookies, want)
	}
	if home.Header.Get("Set-Cookie") != "session=abc123secret; Path=/; HttpOnly; Secure" {
		t.Error("redaction changed the crawled page's own header")
	}

	raw, err := ReadHTML(dir, entries[1].RawFile)
	if err != nil || string(raw) != string(rendered.RawBody) {
		t.Errorf("raw HTML = %q, %v; want the pre-JavaScript body", raw, err)
	}

	var m Manifest
	data, err := os.ReadFile(filepath.Join(dir, ManifestFile))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	if m.Seed != "https://example.com/" || m.Render != "raw" || m.Pages != 2 || m.Error != "" || m.FinishedAt.Before(m.StartedAt) {
		t.Errorf("manifest = %+v", m)
	}
}

func TestCreateRefusesAnExistingArchive(t *testing.T) {
	dir := t.TempDir()
	w, err := Create(dir, "https://example.com/", "raw")
	if err != nil {
		t.Fatal(err)
	}
	w.Save(htmlPage("https://example.com/", "<html></html>"))
	if _, err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := Create(dir, "https://example.com/", "raw"); err == nil || !strings.Contains(err.Error(), "already holds") {
		t.Fatalf("Create on an archive = %v, want a refusal", err)
	}
	if entries, _ := ReadEntries(dir); len(entries) != 1 {
		t.Errorf("the refused Create changed the archive: %d entries", len(entries))
	}
}

func TestSaveIsSafeForConcurrentUse(t *testing.T) {
	dir := t.TempDir()
	w, err := Create(dir, "https://example.com/", "raw")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w.Save(htmlPage(fmt.Sprintf("https://example.com/p%d", i), fmt.Sprintf("<html>%d</html>", i)))
		}()
	}
	wg.Wait()
	if n, err := w.Close(); n != 50 || err != nil {
		t.Fatalf("Close() = %d, %v; want 50", n, err)
	}
	entries, err := ReadEntries(dir)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]bool{}
	for _, e := range entries {
		body, err := ReadHTML(dir, e.File)
		if err != nil {
			t.Fatal(err)
		}
		if want := fmt.Sprintf("<html>%s</html>", strings.TrimPrefix(e.FinalURL, "https://example.com/p")); string(body) != want {
			t.Errorf("%s holds %q, want %q", e.File, body, want)
		}
		files[e.File] = true
	}
	if len(files) != 50 {
		t.Errorf("%d distinct files for 50 pages", len(files))
	}
}

func TestSaveStopsAtTheFirstError(t *testing.T) {
	dir := t.TempDir()
	w, err := Create(dir, "https://example.com/", "raw")
	if err != nil {
		t.Fatal(err)
	}
	w.Save(htmlPage("https://example.com/a", "<html>a</html>"))
	// Make the pages directory unusable, as a full disk or a removed directory would.
	if err := os.RemoveAll(filepath.Join(dir, PagesDir)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, PagesDir), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	w.Save(htmlPage("https://example.com/b", "<html>b</html>"))
	w.Save(htmlPage("https://example.com/c", "<html>c</html>"))
	n, err := w.Close()
	if err == nil || !strings.Contains(err.Error(), "https://example.com/b") {
		t.Fatalf("Close() error = %v, want the failure on /b", err)
	}
	if n != 1 {
		t.Errorf("saved = %d, want 1 (only /a made it)", n)
	}
	data, _ := os.ReadFile(filepath.Join(dir, ManifestFile))
	var m Manifest
	_ = json.Unmarshal(data, &m)
	if m.Pages != 1 || m.Error == "" {
		t.Errorf("manifest = %+v, want 1 page and the error", m)
	}
}

func TestReadHTMLRefusesPathsOutsideTheArchive(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"../secret.gz", "/etc/passwd", "pages/../../x.gz"} {
		if _, err := ReadHTML(dir, f); err == nil || !strings.Contains(err.Error(), "outside the archive") {
			t.Errorf("ReadHTML(%q) = %v, want a refusal", f, err)
		}
	}
}
