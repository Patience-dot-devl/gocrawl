package structured

import (
	"github.com/Patience-dot-devl/gocrawl/internal/analyze"
	"github.com/Patience-dot-devl/gocrawl/internal/crawler"
)

// pageRecord is what one page contributes to the crawl-wide rollup and opportunity ranking.
// AnalyzePage runs concurrently, so it cannot add to shared accumulators; it records the calls
// it would have made, as plain data, and Finish replays every page's record in crawl order.
// Replaying in crawl order keeps the rollups' first-seen order and examples exactly as they
// were when the analyzer added to them directly.
type pageRecord struct {
	roll rollRecorder
	opp  oppRecorder
	// canonical is the page's canonical URL (analyze.CanonicalURL), which reads its DOM.
	canonical string
	// checked is true for a page the per-page checks ran on (HTML, 200); a page with a DOM
	// but another status still has a record, for its canonical.
	checked bool
	// ids are the @id values the page declares, and dangling the structured-unresolved-id
	// findings for references the page does not resolve itself, with danglingKeys their ids;
	// ids and keys are resolved against the page URL. Finish drops a dangling reference that
	// another crawled page declares (see unresolvedSiteWide).
	ids          []string
	dangling     []analyze.Issue
	danglingKeys []string
}

// canonicalOf returns p's canonical URL, from its record when AnalyzePage saw its DOM.
func canonicalOf(p *crawler.Page, facts analyze.Facts) string {
	if rec, ok := facts[p].(*pageRecord); ok {
		return rec.canonical
	}
	return p.FinalURL
}

// rollOp is one recorded call on the rollup. links and empty are set only for the breadcrumb
// candidate and empty-URL codes.
type rollOp struct {
	code, typ          string
	missing            []string
	pageURL, canonical string
	links, empty       int
}

// rollRecorder records a page's rollup calls. It has the rollup's adding methods, so the
// per-page checks call it the same way.
type rollRecorder struct{ ops []rollOp }

func (r *rollRecorder) add(code, typ string, missing []string, pageURL, canonical string) {
	if len(missing) == 0 {
		return // adds nothing to the rollup
	}
	r.ops = append(r.ops, rollOp{code: code, typ: typ, missing: missing, pageURL: pageURL, canonical: canonical})
}

func (r *rollRecorder) addBreadcrumb(pageURL, canonical string, links int) {
	r.ops = append(r.ops, rollOp{code: breadcrumbCandidateCode, pageURL: pageURL, canonical: canonical, links: links})
}

func (r *rollRecorder) addEmptyURL(typ string, props []string, pageURL, canonical string, empty int) {
	r.ops = append(r.ops, rollOp{code: emptyURLCode, typ: typ, missing: props, pageURL: pageURL, canonical: canonical, empty: empty})
}

// replay applies the recorded calls to roll.
func (r rollRecorder) replay(roll *rollup) {
	for _, op := range r.ops {
		switch op.code {
		case breadcrumbCandidateCode:
			roll.addBreadcrumb(op.pageURL, op.canonical, op.links)
		case emptyURLCode:
			roll.addEmptyURL(op.typ, op.missing, op.pageURL, op.canonical, op.empty)
		default:
			roll.add(op.code, op.typ, op.missing, op.pageURL, op.canonical)
		}
	}
}

// oppOp is one recorded opportunity, with the page's canonical and final URL resolved while
// its DOM was still there.
type oppOp struct {
	canonical, finalURL string
	typ, gap            string
	missing             []string
}

// oppRecorder records a page's opportunity calls.
type oppRecorder struct{ ops []oppOp }

// add records that p earns no rich result for typ. A noindex page adds nothing, as in
// opportunities.add; the check runs here because it reads the page's DOM.
func (o *oppRecorder) add(p *crawler.Page, typ, gap string, missing []string) {
	if !analyze.Indexable(p) {
		return
	}
	o.ops = append(o.ops, oppOp{canonical: analyze.CanonicalURL(p), finalURL: p.FinalURL, typ: typ, gap: gap, missing: missing})
}

// replay applies the recorded calls to opp.
func (o oppRecorder) replay(opp *opportunities) {
	for _, op := range o.ops {
		opp.addResolved(op.canonical, op.finalURL, op.typ, op.gap, op.missing)
	}
}
