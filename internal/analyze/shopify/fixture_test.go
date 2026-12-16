package shopify_test

import (
	"os"
	"path/filepath"
	"testing"
)

// fixture returns the HTML of testdata/<name>.
func fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestFlatVariantRollsUpPerSite: Shopify's own structured_data filter emits a flat Product, so
// the finding is true of every product page. It is reported once for the site, counting each
// canonical product once, rather than once per product page.
func TestFlatVariantRollsUpPerSite(t *testing.T) {
	flat := fixture(t, "product-flat.html")
	nested := flat[:len("<!doctype html>\n<html><head>")] +
		`<link rel="canonical" href="https://shop.test/products/a">` + flat[len("<!doctype html>\n<html><head>"):]
	res := store(t, "https://shop.test", map[string]string{
		"https://shop.test/":                          shopifyHome,
		"https://shop.test/products/a":                flat,
		"https://shop.test/products/b":                flat,
		"https://shop.test/products/c":                flat,
		"https://shop.test/collections/x/products/a": nested,
	})
	got := findAll(run(t, res), "shopify-flat-variant-product")
	if len(got) != 1 {
		t.Fatalf("want one site-wide finding, got %d: %+v", len(got), got)
	}
	is := got[0]
	if is.URL != "https://shop.test" || is.Data["pages"] != 3 || is.Data["variants"] != 2 || sourceOf(is) != "dom" {
		t.Errorf("rollup = %s %+v", is.URL, is.Data)
	}
	if ex, _ := is.Data["examples"].([]string); len(ex) != 3 {
		t.Errorf("examples = %v, want the three canonical products", ex)
	}
}

// TestSingleOfferRangeReadsDawnVariantPicker: Dawn emits no ProductJson script; its variant
// picker carries the variants as a JSON array, which the check now reads.
func TestSingleOfferRangeReadsDawnVariantPicker(t *testing.T) {
	res := store(t, "https://shop.test", map[string]string{"https://shop.test/products/a": fixture(t, "product-dawn-picker.html")})
	is, ok := find(run(t, res), "shopify-single-offer-range")
	if !ok {
		t.Fatal("expected shopify-single-offer-range from the Dawn variant picker's JSON")
	}
	if is.Data["prices"] != 2 || is.Data["price_source"] != "variant-picker" {
		t.Errorf("data = %+v", is.Data)
	}
}

// TestSingleOfferRangeReadsAnalyticsMeta: the ShopifyAnalytics meta object Shopify injects on
// every storefront carries the variant prices whatever the theme.
func TestSingleOfferRangeReadsAnalyticsMeta(t *testing.T) {
	res := store(t, "https://shop.test", map[string]string{"https://shop.test/products/a": fixture(t, "product-analytics-meta.html")})
	is, ok := find(run(t, res), "shopify-single-offer-range")
	if !ok {
		t.Fatal("expected shopify-single-offer-range from the analytics meta object")
	}
	if is.Data["prices"] != 2 || is.Data["price_source"] != "analytics" {
		t.Errorf("data = %+v", is.Data)
	}
}

// TestClientInjectedOnlyOnSchemaTemplates: SEO apps load sitewide, so an app script on a
// /pages/* or policy page with no JSON-LD is not reported; the same page shape on a product,
// collection or article URL is.
func TestClientInjectedOnlyOnSchemaTemplates(t *testing.T) {
	html := fixture(t, "seo-app-no-jsonld.html")
	res := store(t, "https://shop.test", map[string]string{
		"https://shop.test/pages/about":            html,
		"https://shop.test/policies/refund-policy": html,
		"https://shop.test/products/a":             html,
		"https://shop.test/collections/shoes":      html,
		"https://shop.test/blogs/news/hello":       html,
	})
	got := map[string]bool{}
	for _, is := range findAll(run(t, res), "shopify-schema-client-injected") {
		got[is.URL] = true
	}
	for _, u := range []string{"https://shop.test/products/a", "https://shop.test/collections/shoes", "https://shop.test/blogs/news/hello"} {
		if !got[u] {
			t.Errorf("expected shopify-schema-client-injected on %s", u)
		}
	}
	for _, u := range []string{"https://shop.test/pages/about", "https://shop.test/policies/refund-policy"} {
		if got[u] {
			t.Errorf("did not expect shopify-schema-client-injected on %s", u)
		}
	}
}
