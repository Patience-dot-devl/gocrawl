package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func connectWith(t *testing.T, opts ...Option) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	serverT, clientT := mcp.NewInMemoryTransports()
	if _, err := New("test", opts...).Connect(ctx, serverT, nil); err != nil {
		t.Fatalf("server connect: %v", err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0"}, nil).Connect(ctx, clientT, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

func testSite(t *testing.T) *httptest.Server {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/", "/about":
			fmt.Fprint(w, `<html><head><title>x</title></head><body><a href="/about">about</a><a href="/gone">gone</a></body></html>`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(ts.Close)
	return ts
}

// The audit tool takes every crawl parameter (it embeds crawlrequest.Params) plus formats.
func TestAuditToolSchema(t *testing.T) {
	cs := connect(t)
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range res.Tools {
		if tool.Name != "audit" {
			continue
		}
		raw, _ := json.Marshal(tool.InputSchema)
		var schema struct {
			Properties map[string]json.RawMessage `json:"properties"`
		}
		if err := json.Unmarshal(raw, &schema); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"url", "preset", "max_pages", "render", "formats"} {
			if _, ok := schema.Properties[name]; !ok {
				t.Errorf("audit input schema has no %q property: %s", name, raw)
			}
		}
		return
	}
	t.Fatal("no audit tool listed")
}

func TestAuditToolWritesReport(t *testing.T) {
	ts := testSite(t)
	dir := t.TempDir()
	cs := connectWith(t, WithReportsDir(dir))
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "audit",
		Arguments: map[string]any{"url": ts.URL, "preset": "site-health", "max_pages": 5, "respect_robots": false},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		t.Fatalf("tool error: %v", res.Content)
	}
	var out AuditOutput
	decode(t, res.StructuredContent, &out)
	if out.Summary == nil || out.Summary.Preset != "site-health" {
		t.Fatalf("summary = %+v, want the site-health preset", out.Summary)
	}
	if out.Summary.Errors == 0 {
		t.Errorf("summary has no errors; the site links to a 404: %+v", out.Summary)
	}
	for _, f := range []string{"audit", "json"} {
		path := out.Files[f]
		if !strings.HasPrefix(path, dir) {
			t.Errorf("%s file %q is not under the reports dir %q", f, path, dir)
		}
		if _, err := os.Stat(path); err != nil {
			t.Errorf("%s file: %v", f, err)
		}
	}
	html, err := os.ReadFile(out.Files["audit"])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(html), "Site health check") {
		t.Error("audit HTML does not carry the preset's title")
	}
	if filepath.Ext(out.Files["audit"]) != ".html" {
		t.Errorf("audit file %q, want .html", out.Files["audit"])
	}
}

func TestAuditToolNeedsAPreset(t *testing.T) {
	cs := connectWith(t, WithReportsDir(t.TempDir()))
	for _, args := range []map[string]any{
		{"url": "https://example.com"},
		{"url": "https://example.com", "preset": "nope"},
		{"url": "https://example.com", "preset": "seo", "formats": []string{"docx"}},
	} {
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "audit", Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		if !res.IsError {
			t.Errorf("audit %v succeeded, want an error", args)
		}
	}
}

func TestListPresetsTool(t *testing.T) {
	cs := connect(t)
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "list_presets"})
	if err != nil {
		t.Fatal(err)
	}
	var out ListPresetsOutput
	decode(t, res.StructuredContent, &out)
	names := map[string]bool{}
	for _, p := range out.Presets {
		names[p.Name] = true
	}
	for _, want := range []string{"seo", "geo", "site-health", "sea", "full"} {
		if !names[want] {
			t.Errorf("list_presets has no %q", want)
		}
	}
}

func TestSafeName(t *testing.T) {
	for in, want := range map[string]string{
		"example.com":      "example.com",
		"127.0.0.1:8080":   "127.0.0.1_8080",
		"..":               "site",
		"a/../../etc":      "a_.._.._etc",
		"xn--bcher-kva.de": "xn--bcher-kva.de",
	} {
		if got := safeName(in); got != want {
			t.Errorf("safeName(%q) = %q, want %q", in, got, want)
		}
	}
}
