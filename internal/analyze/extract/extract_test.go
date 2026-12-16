package extract_test

import (
	"bytes"
	"context"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/PuerkitoBio/goquery"

	"github.com/Patience-dot-devl/gocrawl/internal/analyze"
	"github.com/Patience-dot-devl/gocrawl/internal/analyze/extract"
	"github.com/Patience-dot-devl/gocrawl/internal/config"
	"github.com/Patience-dot-devl/gocrawl/internal/crawler"
)

const (
	productURL = "https://example.com/products/blue-tee"
	aboutURL   = "https://example.com/about"
)

func fixturePage(t *testing.T, url, file string) *crawler.Page {
	t.Helper()
	body, err := os.ReadFile("testdata/" + file)
	if err != nil {
		t.Fatal(err)
	}
	return htmlPage(t, url, body)
}

func htmlPage(t *testing.T, url string, body []byte) *crawler.Page {
	t.Helper()
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		t.Fatalf("parse fixture: %v", err)
	}
	return &crawler.Page{FinalURL: url, StatusCode: 200, ContentType: "text/html", HTML: true, Body: body, Doc: doc}
}

func compile(t *testing.T, specs ...config.ExtractRule) []extract.Rule {
	t.Helper()
	rules, err := extract.Compile(specs)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	return rules
}

func intp(n int) *int { return &n }

// run analyzes pages with rules and splits the result into findings and per-page values.
func run(t *testing.T, rules []extract.Rule, pages ...*crawler.Page) ([]analyze.Issue, []extract.PageValues) {
	t.Helper()
	issues := extract.New(rules).Analyze(context.Background(), &crawler.Result{Pages: pages})
	return extract.Split(issues)
}

func TestValueModes(t *testing.T) {
	rules := compile(t,
		config.ExtractRule{Name: "h1", Type: "css", Expr: "h1"},
		config.ExtractRule{Name: "price", Type: "css", Expr: "[itemprop=price]", Value: "attr", Attribute: "content"},
		config.ExtractRule{Name: "og", Type: "css", Expr: `meta[property="og:image"]`, Value: "attr", Attribute: "content"},
		config.ExtractRule{Name: "cards", Type: "css", Expr: "li.card", Value: "count"},
		config.ExtractRule{Name: "card-text", Type: "css", Expr: "li.card", Limit: 2},
		config.ExtractRule{Name: "price-html", Type: "css", Expr: "span.price", Value: "html"},
		config.ExtractRule{Name: "alt", Type: "css", Expr: "img", Value: "attr", Attribute: "alt"},
		config.ExtractRule{Name: "gtm", Type: "regex", Expr: `GTM-[A-Z0-9]+`},
		config.ExtractRule{Name: "sku", Type: "regex", Expr: `"sku":\s*"([^"]+)"`},
		config.ExtractRule{Name: "sku-whole", Type: "regex", Expr: `"sku":\s*"([^"]+)"`, Group: intp(0)},
		config.ExtractRule{Name: "scripts", Type: "regex", Expr: `<script`, Value: "count"},
		config.ExtractRule{Name: "none", Type: "css", Expr: "table.nope"},
	)
	findings, pages := run(t, rules, fixturePage(t, productURL, "product.html"))
	if len(findings) != 0 {
		t.Errorf("findings = %v, want none (no assertions)", findings)
	}
	if len(pages) != 1 {
		t.Fatalf("pages = %d, want 1", len(pages))
	}
	want := map[string][]string{
		"h1":         {"Blue Tee"},
		"price":      {"19.95"},
		"og":         {"https://example.com/tee.jpg"},
		"cards":      {"3"},
		"card-text":  {"One", "Two"},
		"price-html": {`<span class="price" itemprop="price" content="19.95">€ 19,95</span>`},
		"alt":        {"B"},
		"gtm":        {"GTM-ABC123"},
		"sku":        {"TEE-BLUE-M"},
		"sku-whole":  {`"sku":"TEE-BLUE-M"`},
		"scripts":    {"2"},
	}
	if got := pages[0].Values; !reflect.DeepEqual(got, want) {
		t.Errorf("values:\n got %v\nwant %v", got, want)
	}
	if !pages[0].Truncated {
		t.Error("Truncated = false, want true: card-text kept 2 of 3 matches")
	}
	if pages[0].URL != productURL {
		t.Errorf("URL = %q", pages[0].URL)
	}
}

func TestAssertions(t *testing.T) {
	rules := compile(t,
		config.ExtractRule{Name: "price", Type: "css", Expr: "[itemprop=price]", Required: true, URLs: "/products/"},
		config.ExtractRule{Name: "h1", Type: "css", Expr: "h1", Required: true, Severity: "error"},
		config.ExtractRule{Name: "old-checkout", Type: "css", Expr: `a[href*="/checkout-v1/"]`, Value: "attr", Attribute: "href", Forbidden: true},
		config.ExtractRule{Name: "staging", Type: "regex", Expr: `staging\.example\.com`, Forbidden: true},
		config.ExtractRule{Name: "cards", Type: "css", Expr: "li.card", Value: "count", Required: true},
	)
	product := fixturePage(t, productURL, "product.html")
	about := fixturePage(t, aboutURL, "about.html")
	findings, pages := run(t, rules, product, about)

	type key struct{ url, code, rule string }
	got := map[key]analyze.Severity{}
	for _, f := range findings {
		got[key{f.URL, f.Code, f.Data["rule"].(string)}] = f.Severity
		if f.Data[analyze.InstanceKey] != f.Data["rule"] {
			t.Errorf("%s: instance key %v, want the rule name", f.Code, f.Data[analyze.InstanceKey])
		}
	}
	want := map[key]analyze.Severity{
		{productURL, "extract-forbidden", "old-checkout"}: analyze.Warning,
		// The price rule is limited to /products/, so the about page is not checked for it.
		// A count of zero is "found nothing".
		{aboutURL, "extract-missing", "cards"}: analyze.Warning,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("findings:\n got %v\nwant %v", got, want)
	}
	for _, f := range findings {
		if f.Code == "extract-forbidden" {
			if v := f.Data["values"]; !reflect.DeepEqual(v, []string{"/checkout-v1/start"}) {
				t.Errorf("forbidden values = %v", v)
			}
		}
	}
	if len(pages) != 2 || pages[1].URL != aboutURL {
		t.Fatalf("pages = %+v, want product then about", pages)
	}
	if _, ok := pages[1].Values["price"]; ok {
		t.Error("about page has a price value; the rule's urls pattern excludes it")
	}
}

func TestPagesSkipped(t *testing.T) {
	rules := compile(t, config.ExtractRule{Name: "h1", Type: "css", Expr: "h1", Required: true})
	notFound := fixturePage(t, "https://example.com/gone", "about.html")
	notFound.StatusCode = 404
	image := &crawler.Page{FinalURL: "https://example.com/a.png", StatusCode: 200, ContentType: "image/png", Body: []byte("png")}
	findings, pages := run(t, rules, notFound, image)
	if len(findings) != 0 || len(pages) != 0 {
		t.Errorf("got findings %v and pages %v; error pages and non-HTML responses are skipped", findings, pages)
	}

	// A page no rule applies to (urls pattern) gets no row either.
	rules = compile(t, config.ExtractRule{Name: "price", Type: "css", Expr: ".price", URLs: "/products/"})
	if _, pages := run(t, rules, fixturePage(t, aboutURL, "about.html")); len(pages) != 0 {
		t.Errorf("pages = %v, want none", pages)
	}

	// No rules: nothing at all.
	if issues := extract.New(nil).Analyze(context.Background(), &crawler.Result{Pages: []*crawler.Page{fixturePage(t, aboutURL, "about.html")}}); len(issues) != 0 {
		t.Errorf("issues without rules = %v", issues)
	}
}

func TestRawSource(t *testing.T) {
	// A headless crawl: Body/Doc are the rendered page, RawBody the HTML as served.
	raw := []byte(`<html><body><div id="app"></div></body></html>`)
	rendered := []byte(`<html><body><div id="app"><h1>Rendered title</h1></div></body></html>`)
	p := htmlPage(t, aboutURL, rendered)
	p.RawBody = raw
	rules := compile(t,
		config.ExtractRule{Name: "h1", Type: "css", Expr: "h1"},
		config.ExtractRule{Name: "h1-raw", Type: "css", Expr: "h1", Source: "raw", Required: true},
		config.ExtractRule{Name: "re-raw", Type: "regex", Expr: `<h1>([^<]*)`, Source: "raw"},
		config.ExtractRule{Name: "re", Type: "regex", Expr: `<h1>([^<]*)`},
	)
	findings, pages := run(t, rules, p)
	want := map[string][]string{"h1": {"Rendered title"}, "re": {"Rendered title"}}
	if !reflect.DeepEqual(pages[0].Values, want) {
		t.Errorf("values = %v, want %v", pages[0].Values, want)
	}
	if len(findings) != 1 || findings[0].Data["rule"] != "h1-raw" {
		t.Errorf("findings = %v, want extract-missing for h1-raw", findings)
	}

	// In raw mode RawBody is nil, and source: raw reads the body like any other rule.
	p.RawBody = nil
	_, pages = run(t, rules, p)
	if got := pages[0].Values["h1-raw"]; !reflect.DeepEqual(got, []string{"Rendered title"}) {
		t.Errorf("raw mode h1-raw = %v", got)
	}
}

func TestValueLength(t *testing.T) {
	long := strings.Repeat("é", extract.MaxValueRunes+5)
	p := htmlPage(t, aboutURL, []byte("<html><body><p>"+long+"</p></body></html>"))
	rules := compile(t, config.ExtractRule{Name: "p", Type: "css", Expr: "p"})
	_, pages := run(t, rules, p)
	v := pages[0].Values["p"][0]
	if want := strings.Repeat("é", extract.MaxValueRunes) + "…"; v != want {
		t.Errorf("value has %d runes, want %d plus an ellipsis", len([]rune(v)), extract.MaxValueRunes)
	}
	if !pages[0].Truncated {
		t.Error("Truncated = false for a cut value")
	}
}

func TestStreamingMatchesBatch(t *testing.T) {
	rules := compile(t,
		config.ExtractRule{Name: "h1", Type: "css", Expr: "h1", Required: true},
		config.ExtractRule{Name: "gtm", Type: "regex", Expr: `GTM-[A-Z0-9]+`, Forbidden: true},
	)
	a := extract.New(rules)
	pages := []*crawler.Page{fixturePage(t, productURL, "product.html"), fixturePage(t, aboutURL, "about.html")}
	batch := a.Analyze(context.Background(), &crawler.Result{Pages: pages})

	pl := analyze.NewPipeline([]analyze.Analyzer{a})
	if !pl.Streams() {
		t.Fatal("extract does not stream")
	}
	for _, p := range pages {
		pl.OnPage(context.Background(), p)
		p.Body, p.Doc = nil, nil // what the crawl does with DropBodies
	}
	streamed := pl.Finish(context.Background(), &crawler.Result{Pages: pages})
	if !reflect.DeepEqual(batch, streamed) {
		t.Errorf("streamed issues differ from batch:\n%v\n%v", streamed, batch)
	}
}

func TestSplitAndTable(t *testing.T) {
	other := analyze.Issue{Analyzer: "seo", Code: "seo-missing-title", URL: aboutURL}
	carrier := analyze.Issue{Analyzer: extract.Name, Code: extract.CodeValues, URL: aboutURL,
		Data: map[string]any{"values": map[string][]string{"h1": {"About us"}}, "truncated": true}}
	finding := analyze.Issue{Analyzer: extract.Name, Code: "extract-missing", URL: aboutURL}
	rest, pages := extract.Split([]analyze.Issue{other, carrier, finding})
	if !reflect.DeepEqual(rest, []analyze.Issue{other, finding}) {
		t.Errorf("rest = %v", rest)
	}
	want := []extract.PageValues{{URL: aboutURL, Values: map[string][]string{"h1": {"About us"}}, Truncated: true}}
	if !reflect.DeepEqual(pages, want) {
		t.Errorf("pages = %+v", pages)
	}

	if extract.NewTable(nil, pages) != nil {
		t.Error("NewTable without rules is not nil")
	}
	rules := compile(t,
		config.ExtractRule{Name: "h1", Type: "css", Expr: "h1"},
		config.ExtractRule{Name: "sku", Type: "regex", Expr: `sku=(\w+)`, Source: "raw", URLs: "/p/", Required: true},
	)
	tab := extract.NewTable(rules, nil)
	wantRules := []extract.RuleInfo{
		{Name: "h1", Type: "css", Expr: "h1", Value: "text"},
		{Name: "sku", Type: "regex", Expr: `sku=(\w+)`, Value: "match", Group: 1, Source: "raw", URLs: "/p/", Required: true},
	}
	if !reflect.DeepEqual(tab.Rules, wantRules) {
		t.Errorf("rules = %+v", tab.Rules)
	}
	if tab.Pages == nil {
		t.Error("Pages is nil; an empty table should still serialize pages as []")
	}
}

func TestCompileErrors(t *testing.T) {
	ok := config.ExtractRule{Name: "a", Type: "css", Expr: "h1"}
	cases := map[string][]config.ExtractRule{
		"name is required":            {{Type: "css", Expr: "h1"}},
		"may only hold":               {{Name: "a b", Type: "css", Expr: "h1"}},
		"expr is required":            {{Name: "a", Type: "css"}},
		"type is required":            {{Name: "a", Expr: "h1"}},
		"not supported yet":           {{Name: "a", Type: "xpath", Expr: "//h1"}},
		`unknown type "jq"`:           {{Name: "a", Type: "jq", Expr: "."}},
		"invalid CSS selector":        {{Name: "a", Type: "css", Expr: "h1[["}},
		"invalid regular expression":  {{Name: "a", Type: "regex", Expr: "(unclosed"}},
		"needs an attribute":          {{Name: "a", Type: "css", Expr: "a", Value: "attr"}},
		`unknown value "match"`:       {{Name: "a", Type: "css", Expr: "a", Value: "match"}},
		`unknown value "text"`:        {{Name: "a", Type: "regex", Expr: "a", Value: "text"}},
		"group 2 does not exist":      {{Name: "a", Type: "regex", Expr: "(a)", Group: intp(2)}},
		"group only applies":          {{Name: "a", Type: "css", Expr: "a", Group: intp(1)}},
		"limit 101 is out of range":   {{Name: "a", Type: "css", Expr: "a", Limit: 101}},
		`unknown source "dom"`:        {{Name: "a", Type: "css", Expr: "a", Source: "dom"}},
		"invalid urls pattern":        {{Name: "a", Type: "css", Expr: "a", URLs: "("}},
		"cannot both be set":          {{Name: "a", Type: "css", Expr: "a", Required: true, Forbidden: true}},
		`unknown severity "critical"`: {{Name: "a", Type: "css", Expr: "a", Severity: "critical"}},
		"used twice":                  {ok, ok},
		"is reserved":                 {{Name: "URL", Type: "css", Expr: "a"}},
		"reserved for a column":       {{Name: "truncated", Type: "css", Expr: "a"}},
		"at most 100":                 make([]config.ExtractRule, extract.MaxRules+1),
	}
	for want, specs := range cases {
		_, err := extract.Compile(specs)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Compile(%v) error = %v, want one containing %q", specs, err, want)
		}
	}
	if _, err := extract.Compile([]config.ExtractRule{ok, {Name: "b", Type: "regex", Expr: "x"}}); err != nil {
		t.Errorf("valid rules: %v", err)
	}
}

func TestRegexCountIsCapped(t *testing.T) {
	body := []byte("<html><body>" + strings.Repeat("x", extract.MaxCount*2) + "</body></html>")
	p := htmlPage(t, aboutURL, body)
	rules := compile(t, config.ExtractRule{Name: "any", Type: "regex", Expr: ".", Value: "count", Required: true})
	findings, pages := run(t, rules, p)
	if got := pages[0].Values["any"]; !reflect.DeepEqual(got, []string{"10000+"}) {
		t.Errorf("count = %v, want [10000+]", got)
	}
	if !pages[0].Truncated || len(findings) != 0 {
		t.Errorf("truncated = %v, findings = %v; want truncated and no extract-missing", pages[0].Truncated, findings)
	}
}

// A match whose capture group took no part gives no value: it does not use up the limit, does
// not count as found for required, and does not mark the row truncated.
func TestRegexOptionalGroup(t *testing.T) {
	p := htmlPage(t, aboutURL, []byte(`<html><body>id= id= id= id=7 id=</body></html>`))
	rules := compile(t,
		config.ExtractRule{Name: "id", Type: "regex", Expr: `id=(\d)?`, Limit: 1},
		config.ExtractRule{Name: "none", Type: "regex", Expr: `id=(z)?`, Required: true},
	)
	findings, pages := run(t, rules, p)
	if got := pages[0].Values["id"]; !reflect.DeepEqual(got, []string{"7"}) {
		t.Errorf("id = %v, want [7]", got)
	}
	if pages[0].Truncated {
		t.Error("truncated, but only one match had a value")
	}
	if len(findings) != 1 || findings[0].Data["rule"] != "none" || findings[0].Code != "extract-missing" {
		t.Errorf("findings = %v, want extract-missing for none", findings)
	}
}
