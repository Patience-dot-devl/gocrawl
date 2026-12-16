package shopify

import (
	"net/url"
	"strings"

	"github.com/Patience-dot-devl/gocrawl/internal/analyze"
	"github.com/Patience-dot-devl/gocrawl/internal/crawler"
)

// facetParams are the query parameters Shopify's own collection filtering and sorting use.
// Each one multiplies a single collection into an unbounded set of near-identical URLs. Order
// matters: facetParam walks this slice in order rather than the URL's query map, so the
// parameter it reports is deterministic even when a URL carries more than one of these at
// once (see facetParam).
var facetParams = []string{"sort_by", "filter.", "constraint", "pf_", "grid_list"}

// canonicalOf returns the page's declared canonical URL resolved against the page's own URL,
// or "" when it has none. The "" matters to seoIssues, which treats a missing canonical
// differently from a self-canonical one; resolution itself lives in analyze.DeclaredCanonical
// so the site-wide counts that dedupe on analyze.CanonicalURL resolve exactly the same way.
func canonicalOf(p *crawler.Page) string {
	return analyze.DeclaredCanonical(p)
}

// seoIssues reports the crawlable URLs Shopify generates by default that a store rarely wants
// in an index.
func seoIssues(p *crawler.Page, tmpl Template) []analyze.Issue {
	var issues []analyze.Issue

	// Utility pages carry no content worth ranking, and /search in particular generates an
	// unbounded set of URLs from whatever anyone links to. TemplatePolicy (refund, privacy,
	// terms) is deliberately a separate template from TemplateUtility precisely so it is
	// excluded here — those pages are meant to be indexed.
	if tmpl == TemplateUtility && analyze.Indexable(p) {
		issues = append(issues, analyze.Issue{
			Analyzer: "shopify", URL: p.FinalURL, Severity: analyze.Warning,
			Code:    "shopify-indexable-utility",
			Message: "A Shopify utility page is crawlable and open to indexing",
			Data:    map[string]any{"path": pathOf(p.FinalURL)},
		})
	}

	// A sorted or filtered collection is the same set of products in a different order. Left
	// self-canonical, each permutation competes with the collection it came from; canonicalised
	// to some other collection, it tells search engines the wrong page is the original.
	if tmpl == TemplateCollection {
		if param, ok := facetParam(p.FinalURL); ok {
			canonical := canonicalOf(p)
			if want := unfilteredURL(p.FinalURL); !canonicalisedTo(canonical, want) {
				issues = append(issues, analyze.Issue{
					Analyzer: "shopify", URL: p.FinalURL, Severity: analyze.Warning,
					Code:    "shopify-indexable-facet",
					Message: "A sorted or filtered collection URL is indexable and not canonicalised to the unfiltered collection",
					Data:    map[string]any{"parameter": param, "canonical": canonical, "canonical_should_be": want},
				})
			}
		}
	}

	// Shopify serves every product at /products/<handle> and again under each collection it
	// belongs to. The nested copies are the same page; without a canonical pointing at the
	// short path, a product with ten collections is ten competing URLs.
	if want, ok := canonicalProductURL(p.FinalURL); ok {
		if canonical := canonicalOf(p); canonical == "" || !sameURL(canonical, want) {
			issues = append(issues, analyze.Issue{
				Analyzer: "shopify", URL: p.FinalURL, Severity: analyze.Warning,
				Code:    "shopify-duplicate-product-path",
				Message: "A product is served under a collection path without a canonical pointing at /products/<handle>",
				Data:    map[string]any{"canonical": canonical, "canonical_should_be": want},
			})
		}
	}
	return issues
}

// facetParam returns the first faceting parameter present in a URL's query, checked in
// facetParams' declared order. It must walk facetParams as the outer loop and the URL's query
// as the inner membership check, not the other way around: u.Query() is a map, and Go
// randomizes map iteration order, so ranging over it as the outer loop would make the
// reported parameter (and therefore the finding's Data) nondeterministic between runs on a
// URL that carries more than one faceting parameter (e.g. ?sort_by=price&filter.v.price.gte=10).
// Reports are diffed between crawls, so that nondeterminism would show up as a spurious diff
// on an unchanged page.
func facetParam(rawURL string) (string, bool) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", false
	}
	q := u.Query()
	for _, f := range facetParams {
		for key := range q {
			if key == f || strings.HasPrefix(key, f) {
				return f, true
			}
		}
	}
	return "", false
}

// unfilteredURL returns a collection URL without its query and fragment: the collection every
// sorted or filtered permutation of it should be canonicalised to.
func unfilteredURL(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	u.RawQuery, u.Fragment = "", ""
	return u.String()
}

// canonicalisedTo reports whether a faceted collection's canonical points at its unfiltered
// collection. Only the path is compared, ignoring a trailing slash: a store crawled on its
// .myshopify.com domain canonicalises to its primary domain, which is right. A canonical that
// keeps a pagination parameter is right too, but one that keeps a facet parameter is still a
// permutation, and one naming another path names the wrong collection.
func canonicalisedTo(canonical, want string) bool {
	if canonical == "" {
		return false
	}
	if _, faceted := facetParam(canonical); faceted {
		return false
	}
	c, err := url.Parse(canonical)
	if err != nil {
		return false
	}
	w, err := url.Parse(want)
	if err != nil {
		return false
	}
	return strings.TrimRight(c.Path, "/") == strings.TrimRight(w.Path, "/")
}

// sameURL compares two URLs ignoring a trailing slash and fragment, which differ without
// meaning anything.
func sameURL(a, b string) bool {
	return analyze.URLKey(a) == analyze.URLKey(b)
}

// canonicalProductURL returns the /products/<handle> form of a nested
// /collections/<c>/products/<handle> URL. It returns false for any other URL, including the
// canonical product path itself.
//
// A Shopify Markets storefront serves every route under a locale prefix, so the match skips
// that prefix via localeOffset — but the returned URL PUTS IT BACK. Recommending a canonical
// that drops the locale would point the store at a path that does not exist in that market.
func canonicalProductURL(rawURL string) (string, bool) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", false
	}
	segs := pathSegments(u.Path)
	off := localeOffset(segs)
	rest := segs[off:]
	if len(rest) < 4 || rest[0] != "collections" || rest[2] != "products" {
		return "", false
	}
	prefix := ""
	if off > 0 {
		prefix = "/" + segs[0]
	}
	return u.Scheme + "://" + u.Host + prefix + "/products/" + rest[3], true
}

// pathOf returns a URL's path for use in a finding's data.
func pathOf(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	return u.Path
}
