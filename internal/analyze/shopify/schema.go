package shopify

import (
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/Patience-dot-devl/gocrawl/internal/analyze"
	"github.com/Patience-dot-devl/gocrawl/internal/analyze/schemaorg"
	"github.com/Patience-dot-devl/gocrawl/internal/crawler"
	"github.com/Patience-dot-devl/gocrawl/internal/jsonopts"
	"github.com/PuerkitoBio/goquery"
)

// themeSource is the attribution given to a JSON-LD block with no recognizable app before it.
// A Shopify theme renders its structured data inline from Liquid, so it leaves no marker of
// its own — "not an app" is the only signal available, and it is the right default.
const themeSource = "theme"

// schemaApps maps a marker found in a script's URL or attributes to the app that owns it.
// Attribution reads attributes only, never a script's contents: an app's name routinely
// appears inside unrelated inline JSON, and matching on that would misattribute blocks.
var schemaApps = []struct{ marker, name string }{
	{"json-ld-for-seo", "JSON-LD for SEO"},
	{"jsonld-for-seo", "JSON-LD for SEO"},
	{"schemaplus", "Schema Plus"},
	{"schema-plus", "Schema Plus"},
	{"searchpie", "SearchPie"},
	{"schemaapp", "Schema App"},
	{"seoant", "SEOAnt"},
	{"yoast", "Yoast for Shopify"},
	{"tinyimg", "TinyIMG"},
	{"smart-seo", "Smart SEO"},
	{"avada-seo", "Avada SEO"},
}

// appFor returns the app owning a marker string, or "" when none matches.
func appFor(s string) string {
	lower := strings.ToLower(s)
	for _, app := range schemaApps {
		if strings.Contains(lower, app.marker) {
			return app.name
		}
	}
	return ""
}

// scriptMarkers returns the attribute text worth fingerprinting on a script element.
func scriptMarkers(s *goquery.Selection) string {
	src, _ := s.Attr("src")
	id, _ := s.Attr("id")
	class, _ := s.Attr("class")
	return src + " " + id + " " + class
}

// blockSources attributes each JSON-LD block on the page to the app that emitted it, indexed
// the same way schemaorg.Node.Block is: by position among the page's ld+json scripts in
// document order. A block is attributed by its own attributes first, then by the theme app
// extension whose app block wraps it (see extensionSource), then by the nearest recognized
// app script preceding it, and falls back to the theme.
func blockSources(doc *goquery.Document) []string {
	var sources []string
	current := themeSource
	ext := newExtensionNames()
	doc.Find("script").Each(func(_ int, s *goquery.Selection) {
		typ, _ := s.Attr("type")
		marker := scriptMarkers(s)
		if typ != "application/ld+json" {
			if app := appFor(marker); app != "" {
				current = app
			}
			return
		}
		if own := appFor(marker); own != "" {
			sources = append(sources, own)
			return
		}
		if app := ext.source(s); app != "" {
			sources = append(sources, app)
			return
		}
		sources = append(sources, current)
	})
	return sources
}

// appBlockSelector matches the wrapper Shopify renders around a theme app extension's block.
const appBlockSelector = `[id^="shopify-block-"], .shopify-app-block`

// extensionURLRe matches a theme app extension asset URL, which Shopify serves as
// /extensions/<uuid>/<handle>-<version>/assets/<file>. It captures the UUID and the handle.
var extensionURLRe = regexp.MustCompile(`/extensions/([0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12})/([a-z0-9][a-z0-9-]*?)(?:-\d+)?/`)

// extensionNames names the apps behind theme app extensions not in schemaApps. A UUID and a
// version-free handle seen together share one name: the first handle seen of the pair. Both
// directions are kept, so an app whose first UUID renders reviews and then bundles, and whose
// second UUID renders only bundles, is still one name rather than two.
//
// This is the exit condition the earlier rejection of a generic fallback set. A bundled app
// (Vitals) registers several extensions, and keying on each one's handle would make the app
// conflict with itself. Keying on the UUID collapses one app's extensions to one source, and
// using the version-free handle as the name collapses two releases of one extension as well.
// Only a block inside an app block wrapper is attributed this way, never one that merely
// follows an extension's script: apps that write no structured data (reviews widgets, chat)
// load scripts all over the page, and treating them like the schema apps in schemaApps would
// hand the theme's own blocks to whichever app happened to load just before.
type extensionNames struct {
	byUUID, byHandle map[string]string
}

// newExtensionNames returns an empty naming table.
func newExtensionNames() extensionNames {
	return extensionNames{byUUID: make(map[string]string), byHandle: make(map[string]string)}
}

// source returns the app owning the extension whose app block wraps the ld+json script s, or
// "" when s is not inside an app block or the block names no extension asset.
func (e extensionNames) source(s *goquery.Selection) string {
	block := s.Closest(appBlockSelector)
	if block.Length() == 0 {
		return ""
	}
	html, err := goquery.OuterHtml(block)
	if err != nil {
		return ""
	}
	m := extensionURLRe.FindStringSubmatch(html)
	if m == nil {
		return ""
	}
	uuid, handle := m[1], m[2]
	if app := appFor(handle); app != "" {
		return app
	}
	name, ok := e.byUUID[uuid]
	if !ok {
		name, ok = e.byHandle[handle]
	}
	if !ok {
		name = handle
	}
	e.byUUID[uuid] = name
	if _, seen := e.byHandle[handle]; !seen {
		e.byHandle[handle] = name
	}
	return name
}

// pageApps returns every schema app whose script appears on the page.
func pageApps(doc *goquery.Document) []string {
	seen := make(map[string]bool)
	var out []string
	doc.Find("script").Each(func(_ int, s *goquery.Selection) {
		app := appFor(scriptMarkers(s))
		if app == "" || seen[app] {
			return
		}
		seen[app] = true
		out = append(out, app)
	})
	return out
}

// schemaIssues reports structured data emitted by two competing sources, and pages where an
// SEO app is installed but the raw HTML carries no JSON-LD at all.
func schemaIssues(p *crawler.Page, g schemaorg.Graph, tmpl Template) []analyze.Issue {
	var issues []analyze.Issue
	sources := blockSources(p.Doc)

	// Attribute each block that declares a page-level Product, then look for disagreement
	// about who owns it. Two blocks from one source are a duplicate, which the structured
	// analyzer already reports; two *sources* is the Shopify-specific failure, because
	// neither the theme nor the app knows the other exists.
	seen := make(map[string]bool)
	var attributed []string
	for _, n := range g.OfType("Product") {
		if n.Block >= len(sources) {
			continue
		}
		src := sources[n.Block]
		if seen[src] {
			continue
		}
		seen[src] = true
		attributed = append(attributed, src)
	}
	if len(attributed) > 1 {
		sort.Strings(attributed)
		issues = append(issues, analyze.Issue{
			Analyzer: "shopify", URL: p.FinalURL, Severity: analyze.Error,
			Code:    "shopify-schema-app-conflict",
			Message: "Product structured data is emitted by more than one source on this page",
			Data:    map[string]any{"sources": attributed},
		})
	}

	// A store that pays for an SEO app and shows no JSON-LD in the raw HTML is almost
	// certainly having it injected client-side, which a raw crawl cannot see. Say so rather
	// than reporting the page as bare. Only the templates an SEO app writes schema for count:
	// apps load sitewide, so on /pages/* and policy pages an app script with no JSON-LD says
	// nothing about where the app's markup went.
	if len(g.Nodes) == 0 && injectedTemplates[tmpl] {
		if apps := pageApps(p.Doc); len(apps) > 0 {
			issues = append(issues, analyze.Issue{
				Analyzer: "shopify", URL: p.FinalURL, Severity: analyze.Info,
				Code:    "shopify-schema-client-injected",
				Message: "A structured-data app is installed but the raw HTML carries no JSON-LD",
				Data:    map[string]any{"app": apps[0], "apps": apps, "template": string(tmpl)},
			})
		}
	}
	return issues
}

// injectedTemplates are the templates shopify-schema-client-injected checks: the ones SEO apps
// emit structured data for (Product, CollectionPage/ItemList, BlogPosting).
var injectedTemplates = map[Template]bool{
	TemplateProduct: true, TemplateCollection: true, TemplateArticle: true,
}

// flatVariant records a product page whose markup describes one item while the page sells
// several variants. It is a property of the product template, so Finish rolls the pages up
// into one site-wide finding (see flatVariantIssue).
type flatVariant struct {
	variants int
	source   string
}

// variantIssues reports product pages whose markup describes fewer things than the page sells.
// Shopify's own variant machinery is visible in the DOM, so the gap between what the page
// offers and what the markup says is directly measurable.
//
// The flattened-variant finding is returned as a flatVariant rather than an issue: Shopify's
// own | structured_data filter emits a flat Product, so it is true of every product page of
// most stores, and Finish reports it once for the site.
func variantIssues(p *crawler.Page, g schemaorg.Graph, tmpl Template) ([]analyze.Issue, *flatVariant) {
	if tmpl != TemplateProduct {
		return nil, nil
	}
	variants, source := pageVariants(p.Doc, g)
	if variants < 2 {
		return nil, nil
	}
	var issues []analyze.Issue
	var flat *flatVariant

	products := g.OfType("Product")
	modelled := g.HasType("ProductGroup")
	for _, n := range products {
		if g.HasValue(n, "hasVariant") || g.HasValue(n, "isVariantOf") {
			modelled = true
		}
	}
	if len(products) > 0 && !modelled {
		flat = &flatVariant{variants: variants, source: source}
	}

	// A single Offer states one price. When the variants do not share a price, that price is
	// wrong for most of them, and an AggregateOffer with a low/high range is the honest shape.
	prices, priceSource := variantPrices(p.Doc)
	if len(prices) > 1 && !g.HasType("AggregateOffer") {
		singleOffer := false
		for _, n := range products {
			if len(g.NodesAt(n, "offers")) == 1 {
				singleOffer = true
			}
		}
		if singleOffer {
			issues = append(issues, analyze.Issue{
				Analyzer: "shopify", URL: p.FinalURL, Severity: analyze.Info,
				Code:    "shopify-single-offer-range",
				Message: "Variants are priced differently but the markup states a single Offer price",
				Data:    map[string]any{"prices": len(prices), "variants": variants, "price_source": priceSource},
			})
		}
	}
	return issues, flat
}

// variantSelectors are the DOM shapes Shopify themes use to let a shopper pick a variant.
var variantSelectors = []string{
	`select[name="id"] option`,
	`input[name="id"]`,
	`variant-radios input`,
	`variant-selects option`,
	`[data-variant-id]`,
}

// variantCount returns the largest number of distinct variants any selector on the page
// exposes. It counts distinct non-empty values, not elements: a theme that renders the buy
// form twice (main plus sticky add-to-cart) repeats the same hidden input[name="id"], and a
// swatch grid can attach the same [data-variant-id] to several elements per variant. Neither
// is a second variant. The value read is the value attribute, except for [data-variant-id],
// whose own attribute carries the id. It takes the maximum across selector shapes, not the
// sum: themes routinely render the same variant set twice — a <select> for narrow viewports,
// radio inputs for wide — and summing would double-count, letting a single-variant product
// trip the >= 2 gate on nothing more than a duplicated control. A placeholder <option> with
// no value (or an empty one) carries no variant and is not counted.
func variantCount(doc *goquery.Document) int {
	most := 0
	for _, sel := range variantSelectors {
		attr := "value"
		if sel == `[data-variant-id]` {
			attr = "data-variant-id"
		}
		distinct := make(map[string]bool)
		doc.Find(sel).Each(func(_ int, s *goquery.Selection) {
			if v := strings.TrimSpace(s.AttrOr(attr, "")); v != "" {
				distinct[v] = true
			}
		})
		if n := len(distinct); n > most {
			most = n
		}
	}
	return most
}

// listProperties name the places schema.org nests thin copies of an entity — a listing's
// tiles, a group's variants, a related-products rail. A Product under one of them describes
// some other item, so its offers say nothing about the variants this page sells. This mirrors
// the structured analyzer's eligibility exemption.
var listProperties = []string{
	".itemListElement", ".hasVariant", ".isVariantOf",
	".isSimilarTo", ".isRelatedTo", ".isAccessoryOrSparePartFor",
}

// offerVariantCount returns the number of distinct variant ids named by the ?variant= query
// parameter of the offer URLs on the page's own Products. Shopify themes emit one Offer per
// variant, each linking to its variant URL, so this sees variant pickers the DOM selectors
// do not recognize.
func offerVariantCount(g schemaorg.Graph) int {
	distinct := make(map[string]bool)
	for _, n := range g.OfType("Product") {
		if inListProperty(n.Path) {
			continue
		}
		for _, raw := range g.Strs(n, "offers.url") {
			u, err := url.Parse(raw)
			if err != nil {
				continue
			}
			if id := strings.TrimSpace(u.Query().Get("variant")); id != "" {
				distinct[id] = true
			}
		}
	}
	return len(distinct)
}

// inListProperty reports whether a node's path puts it inside one of listProperties.
func inListProperty(path string) bool {
	for _, prop := range listProperties {
		if strings.Contains(path, prop) {
			return true
		}
	}
	return false
}

// pageVariants returns the page's variant count, the larger of what the DOM and the offer
// URLs expose, and which source supplied it: "dom", "offers", or "dom+offers" when both agree.
func pageVariants(doc *goquery.Document, g schemaorg.Graph) (int, string) {
	dom, offers := variantCount(doc), offerVariantCount(g)
	switch {
	case dom == offers:
		return dom, "dom+offers"
	case dom > offers:
		return dom, "dom"
	default:
		return offers, "offers"
	}
}

// variantPrices returns the distinct variant prices the page embeds for its own JavaScript, and
// which source supplied them. The units do not matter — themes emit cents in one place and
// decimals in another — because only the count of distinct values is used.
//
// Three sources are read, first match wins:
//   - "product-json": a <script type="application/json"> whose id starts with ProductJson or
//     contains product-json, an object with a variants array (Debut-era themes);
//   - "variant-picker": the JSON array of variants inside Dawn's <variant-radios> or
//     <variant-selects> element (Dawn and the themes built on it);
//   - "analytics": the var meta = {"product":{"variants":[...]}} object Shopify itself injects
//     into every storefront's head for ShopifyAnalytics, whatever the theme.
//
// The first two are theme choices; the third is the platform's, so the check works on modern
// themes that emit neither of the others.
func variantPrices(doc *goquery.Document) ([]float64, string) {
	if raw := productJSON(doc); raw != "" {
		var payload struct {
			Variants []variantPrice `json:"variants"`
		}
		if jsonv2.Unmarshal([]byte(raw), &payload, jsonopts.Crawled) == nil {
			if out := distinctPrices(payload.Variants); len(out) > 0 {
				return out, "product-json"
			}
		}
	}
	var picker []float64
	doc.Find(`variant-radios script[type="application/json"], variant-selects script[type="application/json"]`).EachWithBreak(func(_ int, s *goquery.Selection) bool {
		var variants []variantPrice
		if jsonv2.Unmarshal([]byte(s.Text()), &variants, jsonopts.Crawled) != nil {
			return true
		}
		picker = distinctPrices(variants)
		return len(picker) == 0
	})
	if len(picker) > 0 {
		return picker, "variant-picker"
	}
	if out := analyticsPrices(doc); len(out) > 0 {
		return out, "analytics"
	}
	return nil, ""
}

// productJSON returns the text of the Debut-era product JSON script, or "".
func productJSON(doc *goquery.Document) string {
	var raw string
	doc.Find(`script[type="application/json"]`).EachWithBreak(func(_ int, s *goquery.Selection) bool {
		id, _ := s.Attr("id")
		if !strings.HasPrefix(id, "ProductJson") && !strings.Contains(id, "product-json") {
			return true
		}
		raw = s.Text()
		return false
	})
	return raw
}

// analyticsMetaMarker starts the object Shopify's storefront analytics bootstrap assigns.
const analyticsMetaMarker = "var meta = "

// analyticsPrices reads the variant prices out of the ShopifyAnalytics meta object. The object
// is followed by more script, so it is read as one JSON value from the marker on and the rest
// of the script is ignored.
func analyticsPrices(doc *goquery.Document) []float64 {
	var out []float64
	doc.Find("script").EachWithBreak(func(_ int, s *goquery.Selection) bool {
		text := s.Text()
		i := strings.Index(text, analyticsMetaMarker)
		if i < 0 {
			return true
		}
		val, err := jsontext.NewDecoder(strings.NewReader(text[i+len(analyticsMetaMarker):])).ReadValue()
		if err != nil {
			return true
		}
		var meta struct {
			Product struct {
				Variants []variantPrice `json:"variants"`
			} `json:"product"`
		}
		if jsonv2.Unmarshal(val, &meta, jsonopts.Crawled) != nil {
			return true
		}
		out = distinctPrices(meta.Product.Variants)
		return false
	})
	return out
}

// variantPrice is the one field every variant source shares.
type variantPrice struct {
	Price any `json:"price"`
}

// distinctPrices returns the distinct parseable prices of a variant list, in first-seen order.
// A price may be a JSON number or a numeric string; anything else is skipped.
func distinctPrices(variants []variantPrice) []float64 {
	seen := make(map[float64]bool)
	var out []float64
	for _, v := range variants {
		var price float64
		switch t := v.Price.(type) {
		case float64:
			price = t
		case string:
			parsed, err := strconv.ParseFloat(strings.ReplaceAll(t, ",", ""), 64)
			if err != nil {
				continue
			}
			price = parsed
		default:
			continue
		}
		if seen[price] {
			continue
		}
		seen[price] = true
		out = append(out, price)
	}
	return out
}
