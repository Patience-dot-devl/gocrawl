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
		"https://shop.test/":                         shopifyHome,
		"https://shop.test/products/a":               flat,
		"https://shop.test/products/b":               flat,
		"https://shop.test/products/c":               flat,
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

// TestAppBlockExtensionConflict: an app not in the attribution list that prints a Product
// inside its app block conflicts with the theme's Product. The app is named by its extension
// handle, without the version suffix.
func TestAppBlockExtensionConflict(t *testing.T) {
	res := store(t, "https://shop.test", map[string]string{"https://shop.test/products/a": fixture(t, "app-block-conflict.html")})
	is, ok := find(run(t, res), "shopify-schema-app-conflict")
	if !ok {
		t.Fatal("expected shopify-schema-app-conflict between the theme and the app block")
	}
	sources, _ := is.Data["sources"].([]string)
	if len(sources) != 2 || sources[0] != "rich-snippets" || sources[1] != "theme" {
		t.Errorf("sources = %v, want [rich-snippets theme]", sources)
	}
}

// TestSameAppExtensionsAreOneSource is the guard the generic fallback was rejected for lacking:
// one bundled app with several extensions (one UUID, two handles), and a second release of one
// of them (another UUID, the same version-free handle), is one source, not a conflict.
func TestSameAppExtensionsAreOneSource(t *testing.T) {
	res := store(t, "https://shop.test", map[string]string{"https://shop.test/products/a": fixture(t, "app-block-same-app.html")})
	issues := run(t, res)
	if _, ok := find(issues, "shopify-detected"); !ok {
		t.Fatal("expected shopify-detected, otherwise this test passes vacuously")
	}
	if is, ok := find(issues, "shopify-schema-app-conflict"); ok {
		t.Errorf("one app's extensions must not conflict with each other, got %v", is.Data["sources"])
	}
}

// TestExtensionScriptOutsideAppBlockDoesNotClaimThemeBlocks: an unlisted extension's script
// that merely precedes the theme's blocks (a reviews widget, an upsell popup) does not take
// them over, so two theme blocks separated by two such scripts are not an app conflict.
func TestExtensionScriptOutsideAppBlockDoesNotClaimThemeBlocks(t *testing.T) {
	res := store(t, "https://shop.test", map[string]string{"https://shop.test/products/a": fixture(t, "extension-script-outside-block.html")})
	issues := run(t, res)
	if _, ok := find(issues, "shopify-detected"); !ok {
		t.Fatal("expected shopify-detected, otherwise this test passes vacuously")
	}
	if is, ok := find(issues, "shopify-schema-app-conflict"); ok {
		t.Errorf("scripts outside an app block must not attribute theme blocks, got %v", is.Data["sources"])
	}
}

// TestExtensionHandleLinksUUIDs: the first UUID renders reviews then bundles; a second UUID
// renders only bundles. The shared bundles handle ties the second UUID to the first one's name,
// so the page has one app source and no conflict.
func TestExtensionHandleLinksUUIDs(t *testing.T) {
	res := store(t, "https://shop.test", map[string]string{"https://shop.test/products/a": fixture(t, "app-block-shared-handle.html")})
	issues := run(t, res)
	if _, ok := find(issues, "shopify-detected"); !ok {
		t.Fatal("expected shopify-detected, otherwise this test passes vacuously")
	}
	if is, ok := find(issues, "shopify-schema-app-conflict"); ok {
		t.Errorf("one app across two UUIDs must not conflict with itself, got %v", is.Data["sources"])
	}
}
