package render

import (
	"context"
	"fmt"
	"html"
	"os"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
)

// pdfTimeout bounds one PDF print, browser start-up included.
const pdfTimeout = 2 * time.Minute

// PrintPDF renders an HTML document to PDF in a headless Chromium, honouring the document's
// own @page size and margins and printing backgrounds. footer, when non-empty, is printed at
// the bottom of every page next to the page number. It needs the same Chromium-class browser
// as --render headless and returns ErrNoBrowser-wrapped advice when none is found.
//
// The document is loaded with SetDocumentContent rather than a navigation, so nothing is
// written to disk and the page has no origin to fetch from; the audit template is fully
// self-contained anyway.
func PrintPDF(ctx context.Context, doc []byte, footer string) ([]byte, error) {
	opts := append([]chromedp.ExecAllocatorOption{}, chromedp.DefaultExecAllocatorOptions[:]...)
	if path, err := FindBrowser(); err == nil {
		opts = append(opts, chromedp.ExecPath(path))
	}
	if os.Geteuid() == 0 {
		// Chromium refuses to start as root with its sandbox on, which is the norm in CI
		// containers. The page printed here is gocrawl's own template, not a crawled page.
		opts = append(opts, chromedp.NoSandbox)
	}
	ctx, cancel := context.WithTimeout(ctx, pdfTimeout)
	defer cancel()
	allocCtx, allocCancel := chromedp.NewExecAllocator(ctx, opts...)
	defer allocCancel()
	tabCtx, tabCancel := chromedp.NewContext(allocCtx, chromedp.WithErrorf(quietErrorf))
	defer tabCancel()

	footerTmpl := `<div style="width:100%;font-size:8px;color:#888;padding:0 14mm;display:flex;justify-content:space-between;font-family:-apple-system,Segoe UI,Helvetica,Arial,sans-serif">` +
		`<span>` + html.EscapeString(footer) + `</span><span><span class="pageNumber"></span> / <span class="totalPages"></span></span></div>`

	yes := true
	var out []byte
	err := chromedp.Do(tabCtx,
		chromedp.Navigate("about:blank"),
		chromedp.Func(func(c context.Context, t *chromedp.Target) error {
			tree, err := cdp.Call(c, t, page.GetFrameTree, cdp.Empty{})
			if err != nil {
				return err
			}
			if tree.FrameTree == nil || tree.FrameTree.Frame == nil {
				return fmt.Errorf("blank page has no frame")
			}
			_, err = cdp.Call(c, t, page.SetDocumentContent, page.SetDocumentContentParams{
				FrameID: tree.FrameTree.Frame.ID,
				HTML:    string(doc),
			})
			return err
		}),
		chromedp.Func(func(c context.Context, t *chromedp.Target) error {
			hasFooter := footer != ""
			res, err := cdp.Call(c, t, page.PrintToPDF, page.PrintToPDFParams{
				PrintBackground:         &yes,
				PreferCSSPageSize:       &yes,
				GenerateTaggedPDF:       &yes,
				GenerateDocumentOutline: &yes,
				DisplayHeaderFooter:     &hasFooter,
				HeaderTemplate:          `<span></span>`,
				FooterTemplate:          footerTmpl,
			})
			if err != nil {
				return err
			}
			out = res.Data
			return nil
		}),
	)
	if err != nil {
		if _, ferr := FindBrowser(); ferr != nil {
			return nil, fmt.Errorf("PDF output needs Chrome or Chromium installed (%w); write --format audit instead and print it from a browser", ferr)
		}
		return nil, fmt.Errorf("printing PDF: %w", err)
	}
	return out, nil
}
