package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Patience-dot-devl/gocrawl/internal/crawler"
	"github.com/Patience-dot-devl/gocrawl/internal/render"
	"github.com/Patience-dot-devl/gocrawl/internal/runner"
)

// connect wires a client to New's server over an in-memory transport, so the tools are
// exercised through the real MCP request path rather than by calling the handlers directly.
func connect(t *testing.T) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	serverT, clientT := mcp.NewInMemoryTransports()
	if _, err := New("test").Connect(ctx, serverT, nil); err != nil {
		t.Fatalf("server connect: %v", err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0"}, nil).Connect(ctx, clientT, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

func TestListToolsExposesCrawlAndListAnalyzers(t *testing.T) {
	cs := connect(t)
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, tool := range res.Tools {
		got[tool.Name] = true
	}
	for _, want := range []string{"crawl", "list_analyzers"} {
		if !got[want] {
			t.Errorf("tool %q not listed; got %v", want, got)
		}
	}
}

func TestListAnalyzersTool(t *testing.T) {
	cs := connect(t)
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "list_analyzers"})
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		t.Fatalf("tool error: %v", res.Content)
	}
	var out ListAnalyzersOutput
	decode(t, res.StructuredContent, &out)
	names := map[string]bool{}
	for _, a := range out.Analyzers {
		names[a.Name] = true
	}
	if !names["seo"] || !names["redirects"] {
		t.Fatalf("analyzers = %v, want at least seo and redirects", names)
	}
}

func TestCrawlToolReturnsReport(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			fmt.Fprint(w, "User-agent: *\nAllow: /\n")
			return
		}
		fmt.Fprint(w, `<html><head></head><body><a href="/about">about</a></body></html>`)
	}))
	defer ts.Close()

	cs := connect(t)
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "crawl",
		Arguments: map[string]any{"url": ts.URL, "depth": 1, "max_pages": 5, "analyzers": []string{"seo"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		t.Fatalf("tool error: %v", res.Content)
	}
	var out CrawlOutput
	decode(t, res.StructuredContent, &out)
	if out.Report.PagesCrawled < 2 {
		t.Fatalf("pages_crawled = %d, want >= 2 (seed and /about)", out.Report.PagesCrawled)
	}
	if out.Report.Seed != ts.URL+"/" {
		t.Errorf("seed = %q, want normalized %q", out.Report.Seed, ts.URL+"/")
	}
	sawMissingTitle := false
	for _, is := range out.Report.Issues {
		if is.Analyzer != "seo" {
			t.Errorf("issue from %q leaked past the analyzers filter", is.Analyzer)
		}
		if is.Code == "seo-missing-title" {
			sawMissingTitle = true
		}
	}
	if !sawMissingTitle {
		t.Error("expected seo-missing-title for a page with no <title>")
	}
}

func TestCrawlToolRejectsMissingURL(t *testing.T) {
	cs := connect(t)
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "crawl", Arguments: map[string]any{}})
	if err == nil && !res.IsError {
		t.Fatalf("crawl without url succeeded: %+v", res.StructuredContent)
	}
}

func decode(t *testing.T, structured any, into any) {
	t.Helper()
	b, err := json.Marshal(structured)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, into); err != nil {
		t.Fatalf("decode structured content %s: %v", b, err)
	}
}

// Coverage.Tape / TapeOff are for the web UI: the report keeps them, the MCP response must not
// carry them (they grow with the page count and are noise to an agent).
func TestCrawlToolOmitsTheTape(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/sitemap.xml" {
			w.Header().Set("Content-Type", "application/xml")
			fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?><urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9"><url><loc>http://%[1]s/</loc></url></urlset>`, r.Host)
			return
		}
		fmt.Fprint(w, `<html><head><title>x</title></head><body><a href="/about">about</a></body></html>`)
	}))
	defer ts.Close()

	maxPages := 5
	cfg, seed, err := (CrawlInput{URL: ts.URL, MaxPages: &maxPages, Analyzers: []string{"seo"}}).ToConfig()
	if err != nil {
		t.Fatal(err)
	}
	rep, err := runner.Run(context.Background(), cfg, seed)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Coverage == nil || rep.Coverage.Tape == "" || rep.Coverage.TapeOff == "" {
		t.Fatalf("report coverage = %+v, want the tape saved in the report itself", rep.Coverage)
	}

	cs := connect(t)
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "crawl",
		Arguments: map[string]any{"url": ts.URL, "max_pages": 5, "analyzers": []string{"seo"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		t.Fatalf("tool error: %v", res.Content)
	}
	b, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var raw struct {
		Report struct {
			Coverage map[string]any `json:"coverage"`
		} `json:"report"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	if raw.Report.Coverage == nil {
		t.Fatalf("MCP response has no coverage: %s", b)
	}
	for _, key := range []string{"tape", "tape_off"} {
		if _, ok := raw.Report.Coverage[key]; ok {
			t.Errorf("MCP coverage carries %q: %s", key, b)
		}
	}
}

// CrawlInput is crawlrequest.Params, so new crawl parameters reach MCP through the generated
// input schema. login_session is web-only and must not.
func TestCrawlToolSchemaListsCrawlParams(t *testing.T) {
	cs := connect(t)
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range res.Tools {
		if tool.Name != "crawl" {
			continue
		}
		raw, err := json.Marshal(tool.InputSchema)
		if err != nil {
			t.Fatal(err)
		}
		var schema struct {
			Properties map[string]json.RawMessage `json:"properties"`
		}
		if err := json.Unmarshal(raw, &schema); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"strip_query", "adaptive_delay", "follow_nofollow", "timeout", "bearer_token"} {
			if _, ok := schema.Properties[name]; !ok {
				t.Errorf("crawl input schema has no %q property", name)
			}
		}
		if _, ok := schema.Properties["login_session"]; ok {
			t.Error("crawl input schema exposes login_session, which is web-only")
		}
		return
	}
	t.Fatal("no crawl tool listed")
}

// hasBrowser mirrors internal/render's test helper: headless crawls need a Chromium-class
// browser, so the headless tool tests skip without one.
func hasBrowser() bool {
	for _, name := range []string{
		"google-chrome", "google-chrome-stable", "chromium", "chromium-browser",
		"Google Chrome", "msedge",
	} {
		if _, err := exec.LookPath(name); err == nil {
			return true
		}
	}
	for _, p := range []string{
		"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
		"/Applications/Chromium.app/Contents/MacOS/Chromium",
	} {
		if _, err := exec.LookPath(p); err == nil {
			return true
		}
	}
	return false
}

// crawlCodes runs the MCP crawl tool with args and returns the issue codes it reported.
func crawlCodes(t *testing.T, args map[string]any) map[string]bool {
	t.Helper()
	cs := connect(t)
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "crawl", Arguments: args})
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		t.Fatalf("tool error: %s", toolText(res))
	}
	var out CrawlOutput
	decode(t, res.StructuredContent, &out)
	codes := map[string]bool{}
	for _, is := range out.Report.Issues {
		codes[is.Code] = true
	}
	return codes
}

// render: "headless" over MCP really renders: the crawl tool goes through runner.Run, which
// builds the headless fetcher, so the perf analyzer sees lab Core Web Vitals. Raw mode, by
// contrast, reports that none were collected.
func TestCrawlToolHeadlessRendersPages(t *testing.T) {
	if !hasBrowser() {
		t.Skip("no Chromium-class browser available on PATH")
	}
	// A browser on PATH may still fail to launch, e.g. Chromium's sandbox on Ubuntu 23.10+
	// where AppArmor restricts unprivileged user namespaces. Skip then, as internal/render's
	// headless tests do, rather than report the environment as a gocrawl failure.
	probe, err := render.NewHeadlessFetcher(crawler.DefaultOptions())
	if err != nil {
		t.Skipf("could not launch headless browser: %v", err)
	}
	_ = probe.Close()

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			fmt.Fprint(w, "User-agent: *\nAllow: /\n")
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><html><head><title>t</title></head><body><h1>Hello</h1></body></html>`)
	}))
	defer ts.Close()

	args := map[string]any{"url": ts.URL, "depth": 0, "max_pages": 1, "analyzers": []string{"perf"}}

	raw := crawlCodes(t, args)
	if !raw["perf-cwv-not-collected"] || raw["perf-cwv-measured"] {
		t.Fatalf("raw crawl codes = %v, want perf-cwv-not-collected and no perf-cwv-measured", raw)
	}

	args["render"] = "headless"
	headless := crawlCodes(t, args)
	if headless["perf-cwv-render-failed"] {
		t.Skipf("headless render failed in this environment: %v", headless)
	}
	if !headless["perf-cwv-measured"] {
		t.Fatalf("headless crawl codes = %v, want perf-cwv-measured", headless)
	}
	if headless["perf-cwv-not-collected"] {
		t.Errorf("headless crawl reported perf-cwv-not-collected: %v", headless)
	}
}

// Credentials can't be scoped to the target host in headless mode, so the crawl tool refuses
// them rather than leaking them to third-party subresources. The refusal happens before a
// browser launches, so this needs no Chromium.
func TestCrawlToolHeadlessRefusesCredentials(t *testing.T) {
	cs := connect(t)
	for name, extra := range map[string]map[string]any{
		"basic_auth": {"basic_auth": "user:pass"},
		"cookie":     {"cookie": "session=abc"},
		"headers":    {"headers": []string{"X-Token: abc"}},
		"bearer":     {"bearer_token": "abc"},
	} {
		t.Run(name, func(t *testing.T) {
			args := map[string]any{"url": "http://127.0.0.1:1", "render": "headless"}
			for k, v := range extra {
				args[k] = v
			}
			res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "crawl", Arguments: args})
			if err == nil && !res.IsError {
				t.Fatalf("headless crawl with %s succeeded: %+v", name, res.StructuredContent)
			}
			msg := fmt.Sprint(err)
			if res != nil {
				msg += " " + toolText(res)
			}
			if !strings.Contains(msg, "not supported with --render headless") {
				t.Errorf("error = %q, want the headless credential refusal", msg)
			}
		})
	}
}

// toolText joins a tool result's text content, so a tool error prints its message rather than
// content pointers.
func toolText(res *mcp.CallToolResult) string {
	var parts []string
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			parts = append(parts, tc.Text)
		}
	}
	return strings.Join(parts, " ")
}
