package shopify_test

import "testing"

const shopifyShell = `<script src="https://cdn.shopify.com/s/files/1/0/assets/theme.js"></script>
		<script>Shopify.theme = {"name":"Dawn","id":123456};</script>`

func TestIndexableUtilityPage(t *testing.T) {
	res := store(t, "https://shop.test", map[string]string{
		"https://shop.test/":             shopifyHome,
		"https://shop.test/search?q=tee": `<html><head>` + shopifyShell + `</head><body>Results</body></html>`,
	})
	is, ok := find(run(t, res), "shopify-indexable-utility")
	if !ok {
		t.Fatal("expected shopify-indexable-utility for a crawlable /search page")
	}
	if is.URL != "https://shop.test/search?q=tee" {
		t.Errorf("expected the finding on the utility URL, got %q", is.URL)
	}
}

func TestNoindexedUtilityPageIsFine(t *testing.T) {
	res := store(t, "https://shop.test", map[string]string{
		"https://shop.test/": shopifyHome,
		"https://shop.test/search?q=tee": `<html><head>` + shopifyShell +
			`<meta name="robots" content="noindex,follow"></head><body>Results</body></html>`,
	})
	issues := run(t, res)
	// Guard against a vacuous pass: if detection failed, Analyze returns nil and the absence
	// of shopify-indexable-utility below would prove nothing.
	if _, ok := find(issues, "shopify-detected"); !ok {
		t.Fatal("expected shopify-detected, otherwise this test passes vacuously")
	}
	if _, ok := find(issues, "shopify-indexable-utility"); ok {
		t.Error("a noindexed utility page is already handled")
	}
}

func TestUtilityNoindexViaHeader(t *testing.T) {
	res := store(t, "https://shop.test", map[string]string{
		"https://shop.test/":     shopifyHome,
		"https://shop.test/cart": `<html><head>` + shopifyShell + `</head><body>Cart</body></html>`,
	})
	for _, p := range res.Pages {
		if p.FinalURL == "https://shop.test/cart" {
			p.Header = map[string][]string{"X-Robots-Tag": {"noindex"}}
		}
	}
	issues := run(t, res)
	if _, ok := find(issues, "shopify-detected"); !ok {
		t.Fatal("expected shopify-detected, otherwise this test passes vacuously")
	}
	if _, ok := find(issues, "shopify-indexable-utility"); ok {
		t.Error("X-Robots-Tag: noindex must count the same as a meta robots tag")
	}
}

func TestIndexableFacetedCollection(t *testing.T) {
	faceted := `<html><head>` + shopifyShell +
		`<link rel="canonical" href="https://shop.test/collections/all?sort_by=price-asc"></head><body>Grid</body></html>`
	res := store(t, "https://shop.test", map[string]string{
		"https://shop.test/": shopifyHome,
		"https://shop.test/collections/all?sort_by=price-asc": faceted,
	})
	is, ok := find(run(t, res), "shopify-indexable-facet")
	if !ok {
		t.Fatal("expected shopify-indexable-facet for a self-canonical sorted collection")
	}
	if is.Data["parameter"] != "sort_by" {
		t.Errorf("expected parameter sort_by, got %v", is.Data["parameter"])
	}
}

func TestFacetCanonicalisedToUnfilteredCollectionIsFine(t *testing.T) {
	faceted := `<html><head>` + shopifyShell +
		`<link rel="canonical" href="https://shop.test/collections/all"></head><body>Grid</body></html>`
	res := store(t, "https://shop.test", map[string]string{
		"https://shop.test/": shopifyHome,
		"https://shop.test/collections/all?sort_by=price-asc": faceted,
	})
	issues := run(t, res)
	if _, ok := find(issues, "shopify-detected"); !ok {
		t.Fatal("expected shopify-detected, otherwise this test passes vacuously")
	}
	if _, ok := find(issues, "shopify-indexable-facet"); ok {
		t.Error("a facet canonicalised to the unfiltered collection is correctly handled")
	}
}

// TestPolicyPageNeverFlaggedAsUtility pins the reason TemplatePolicy exists as a template
// separate from TemplateUtility: refund/privacy/terms pages are meant to be indexed, so
// seoIssues must never fire shopify-indexable-utility on them. This is the guardrail for a
// classification decision made in Task 9 — a future change that folded TemplatePolicy back
// into TemplateUtility would false-positive on every store's policy pages, and this test
// would catch it.
func TestPolicyPageNeverFlaggedAsUtility(t *testing.T) {
	res := store(t, "https://shop.test", map[string]string{
		"https://shop.test/":                       shopifyHome,
		"https://shop.test/policies/refund-policy": `<html><head>` + shopifyShell + `</head><body>Refunds</body></html>`,
	})
	issues := run(t, res)
	if _, ok := find(issues, "shopify-detected"); !ok {
		t.Fatal("expected shopify-detected, otherwise this test passes vacuously")
	}
	if is, ok := find(issues, "shopify-indexable-utility"); ok {
		t.Errorf("a policy page must never be flagged as an indexable utility page, got %+v", is)
	}
}

// TestFacetParamIsDeterministicWithMultipleParams pins facetParam's fix for the nondeterminism
// in ranging over a URL's query map: a collection URL that carries two faceting parameters at
// once must always report the same one, in facetParams' declared order (sort_by before
// filter.), regardless of Go's randomized map iteration order. Reports are diffed between
// crawls, so a nondeterministic Data value here would show up as a spurious diff on an
// unchanged page.
func TestFacetParamIsDeterministicWithMultipleParams(t *testing.T) {
	url := "https://shop.test/collections/all?sort_by=price-asc&filter.v.price.gte=10"
	faceted := `<html><head>` + shopifyShell + `</head><body>Grid</body></html>`
	res := store(t, "https://shop.test", map[string]string{
		"https://shop.test/": shopifyHome,
		url:                  faceted,
	})
	for i := 0; i < 20; i++ {
		is, ok := find(run(t, res), "shopify-indexable-facet")
		if !ok {
			t.Fatal("expected shopify-indexable-facet")
		}
		if is.Data["parameter"] != "sort_by" {
			t.Fatalf("expected the deterministic first match sort_by, got %v", is.Data["parameter"])
		}
	}
}

func TestDuplicateProductPathPreservesLocale(t *testing.T) {
	// A Markets storefront serves the product under its locale prefix. The canonical we
	// recommend must keep that prefix; /products/tee does not exist in the en-ca market.
	nested := `<html><head>` + shopifyShell + `</head><body><h1>Tee</h1></body></html>`
	res := store(t, "https://shop.test", map[string]string{
		"https://shop.test/": shopifyHome,
		"https://shop.test/en-ca/collections/all/products/tee": nested,
	})
	is, ok := find(run(t, res), "shopify-duplicate-product-path")
	if !ok {
		t.Fatal("expected shopify-duplicate-product-path on a locale-prefixed nested product URL")
	}
	if is.Data["canonical_should_be"] != "https://shop.test/en-ca/products/tee" {
		t.Errorf("canonical must keep the locale prefix, got %v", is.Data["canonical_should_be"])
	}
}

func TestDuplicateProductPath(t *testing.T) {
	nested := `<html><head>` + shopifyShell + `</head><body><h1>Tee</h1></body></html>`
	res := store(t, "https://shop.test", map[string]string{
		"https://shop.test/":                             shopifyHome,
		"https://shop.test/collections/all/products/tee": nested,
	})
	is, ok := find(run(t, res), "shopify-duplicate-product-path")
	if !ok {
		t.Fatal("expected shopify-duplicate-product-path for an uncanonicalised nested product URL")
	}
	if is.Data["canonical_should_be"] != "https://shop.test/products/tee" {
		t.Errorf("expected the canonical target in data, got %v", is.Data["canonical_should_be"])
	}
}

func TestNestedProductWithCorrectCanonicalIsFine(t *testing.T) {
	nested := `<html><head>` + shopifyShell +
		`<link rel="canonical" href="https://shop.test/products/tee"></head><body><h1>Tee</h1></body></html>`
	res := store(t, "https://shop.test", map[string]string{
		"https://shop.test/":                             shopifyHome,
		"https://shop.test/collections/all/products/tee": nested,
	})
	issues := run(t, res)
	// Guard against a vacuous pass: if detection failed, Analyze returns nil and the absence
	// of shopify-duplicate-product-path below would prove nothing.
	if _, ok := find(issues, "shopify-detected"); !ok {
		t.Fatal("expected shopify-detected, otherwise this test passes vacuously")
	}
	if _, ok := find(issues, "shopify-duplicate-product-path"); ok {
		t.Error("a nested product URL canonicalised to /products/<handle> is correct")
	}
}

func TestCanonicalProductPathIsNotFlagged(t *testing.T) {
	res := store(t, "https://shop.test", map[string]string{
		"https://shop.test/":             shopifyHome,
		"https://shop.test/products/tee": `<html><head>` + shopifyShell + `</head><body><h1>Tee</h1></body></html>`,
	})
	issues := run(t, res)
	if _, ok := find(issues, "shopify-detected"); !ok {
		t.Fatal("expected shopify-detected, otherwise this test passes vacuously")
	}
	if _, ok := find(issues, "shopify-duplicate-product-path"); ok {
		t.Error("the canonical product path is not a duplicate of itself")
	}
}

// TestRelativeCanonicalResolvesBeforeComparing pins canonicalOf's resolution. A custom theme
// emitting a root-relative canonical is correctly pointing the nested copy at /products/tee;
// compared unresolved against the absolute recommendation it would be flagged anyway.
func TestRelativeCanonicalResolvesBeforeComparing(t *testing.T) {
	nested := `<html><head>` + shopifyShell +
		`<link rel="canonical" href="/products/tee"></head><body><h1>Tee</h1></body></html>`
	res := store(t, "https://shop.test", map[string]string{
		"https://shop.test/":                             shopifyHome,
		"https://shop.test/collections/all/products/tee": nested,
	})
	issues := run(t, res)
	if _, ok := find(issues, "shopify-detected"); !ok {
		t.Fatal("expected shopify-detected, otherwise this test passes vacuously")
	}
	if is, ok := find(issues, "shopify-duplicate-product-path"); ok {
		t.Errorf("a relative canonical to /products/tee is correct, got %+v", is)
	}
}

// TestRelativeSelfCanonicalFacetStillFlagged is the other direction of the same bug: an
// unresolved relative self-canonical never equals the absolute page URL, which silenced the
// facet check on exactly the page it exists for.
func TestRelativeSelfCanonicalFacetStillFlagged(t *testing.T) {
	faceted := `<html><head>` + shopifyShell +
		`<link rel="canonical" href="/collections/all?sort_by=price-asc"></head><body>Grid</body></html>`
	res := store(t, "https://shop.test", map[string]string{
		"https://shop.test/": shopifyHome,
		"https://shop.test/collections/all?sort_by=price-asc": faceted,
	})
	is, ok := find(run(t, res), "shopify-indexable-facet")
	if !ok {
		t.Fatal("expected shopify-indexable-facet for a relative self-canonical sorted collection")
	}
	if is.Data["canonical"] != "https://shop.test/collections/all?sort_by=price-asc" {
		t.Errorf("expected the resolved canonical in data, got %v", is.Data["canonical"])
	}
}

// TestFacetCanonicalisedToAnotherCollectionIsFlagged: a sorted collection whose canonical names
// a different collection is not canonicalised to the collection it came from, so it is
// reported, with the canonical it should have.
func TestFacetCanonicalisedToAnotherCollectionIsFlagged(t *testing.T) {
	res := store(t, "https://shop.test", map[string]string{
		"https://shop.test/": shopifyHome,
		"https://shop.test/collections/shoes?sort_by=price-asc": `<html><head>` + shopifyShell +
			`<link rel="canonical" href="https://shop.test/collections/all"></head><body>Grid</body></html>`,
	})
	is, ok := find(run(t, res), "shopify-indexable-facet")
	if !ok {
		t.Fatal("expected shopify-indexable-facet for a facet canonicalised to another collection")
	}
	if is.Data["canonical_should_be"] != "https://shop.test/collections/shoes" {
		t.Errorf("canonical_should_be = %v", is.Data["canonical_should_be"])
	}
}

// TestFacetCanonicalOnPrimaryDomainIsFine: a store crawled on its .myshopify.com domain
// canonicalises to its primary domain. Same collection path, so the facet is handled.
func TestFacetCanonicalOnPrimaryDomainIsFine(t *testing.T) {
	res := store(t, "https://shop.myshopify.com", map[string]string{
		"https://shop.myshopify.com/": shopifyHome,
		"https://shop.myshopify.com/collections/shoes?filter.v.availability=1": `<html><head>` + shopifyShell +
			`<link rel="canonical" href="https://shop.test/collections/shoes/"></head><body>Grid</body></html>`,
	})
	issues := run(t, res)
	if _, ok := find(issues, "shopify-detected"); !ok {
		t.Fatal("expected shopify-detected, otherwise this test passes vacuously")
	}
	if is, ok := find(issues, "shopify-indexable-facet"); ok {
		t.Errorf("a facet canonicalised to its own collection on the primary domain is fine, got %+v", is.Data)
	}
}

// TestFacetCanonicalKeepingAFacetIsFlagged: a canonical that drops one facet but keeps another
// is still a permutation of the collection.
func TestFacetCanonicalKeepingAFacetIsFlagged(t *testing.T) {
	res := store(t, "https://shop.test", map[string]string{
		"https://shop.test/": shopifyHome,
		"https://shop.test/collections/shoes?sort_by=price-asc&filter.v.price.gte=10": `<html><head>` + shopifyShell +
			`<link rel="canonical" href="https://shop.test/collections/shoes?filter.v.price.gte=10"></head><body>Grid</body></html>`,
	})
	if _, ok := find(run(t, res), "shopify-indexable-facet"); !ok {
		t.Error("expected shopify-indexable-facet for a canonical that keeps a facet parameter")
	}
}
