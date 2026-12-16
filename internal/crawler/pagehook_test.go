package crawler

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
)

// TestEnginePageHookAndDropBodies: the hook sees every recorded page once, with its DOM, and
// with DropBodies the page keeps its HTML flag, title and links but no body or DOM.
func TestEnginePageHookAndDropBodies(t *testing.T) {
	var hits atomic.Int32
	ts := hubSite(t, 5, &hits)

	var (
		mu      sync.Mutex
		seen    = map[*Page]int{}
		withDOM = 0
	)
	opts := DefaultOptions()
	opts.UserAgent = "gocrawl-test"
	opts.Concurrency = 4
	e := New(opts, NewHTTPFetcher(opts))
	e.SetPageHook(func(_ context.Context, p *Page) {
		mu.Lock()
		defer mu.Unlock()
		seen[p]++
		if p.Doc != nil && len(p.Body) > 0 {
			withDOM++
		}
	}, true)
	r, err := e.Crawl(context.Background(), ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Pages) != 6 || len(seen) != 6 || withDOM != 6 {
		t.Fatalf("pages=%d hooked=%d hooked-with-DOM=%d, want 6 each", len(r.Pages), len(seen), withDOM)
	}
	for i, p := range r.Pages {
		if p.Seq != i {
			t.Errorf("%s: Seq = %d, want its position %d", p.RequestedURL, p.Seq, i)
		}
		if seen[p] != 1 {
			t.Errorf("%s hooked %d times, want once", p.RequestedURL, seen[p])
		}
		if p.Body != nil || p.Doc != nil || p.RawBody != nil {
			t.Errorf("%s kept its body or DOM with DropBodies", p.RequestedURL)
		}
		if !p.IsHTML() || p.Title == "" {
			t.Errorf("%s: IsHTML=%v Title=%q; both must outlive the DOM", p.RequestedURL, p.IsHTML(), p.Title)
		}
	}
	if home, ok := r.Page(ts.URL + "/"); !ok || len(home.Links) != 5 || home.Title != "Hub" {
		t.Errorf("home page lost its links or title after the DOM was dropped")
	}
}

// TestEngineKeepsBodiesByDefault: without DropBodies the hook changes nothing.
func TestEngineKeepsBodiesByDefault(t *testing.T) {
	var hits atomic.Int32
	ts := hubSite(t, 2, &hits)
	opts := DefaultOptions()
	opts.UserAgent = "gocrawl-test"
	e := New(opts, NewHTTPFetcher(opts))
	e.SetPageHook(func(context.Context, *Page) {}, false)
	r, err := e.Crawl(context.Background(), ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range r.Pages {
		if p.Doc == nil || len(p.Body) == 0 {
			t.Errorf("%s lost its body or DOM without DropBodies", p.RequestedURL)
		}
	}
}
