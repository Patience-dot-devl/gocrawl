package botwall_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/Patience-dot-devl/gocrawl/internal/analyze"
	"github.com/Patience-dot-devl/gocrawl/internal/analyze/botwall"
	"github.com/Patience-dot-devl/gocrawl/internal/crawler"
)

func fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// crawl analyzes the fixtures as one crawl, each at its own URL under https://example.com.
func crawl(t *testing.T, pages map[string]string) []analyze.Issue {
	t.Helper()
	res := &crawler.Result{Seed: "https://example.com"}
	for path, name := range pages {
		p := mkPage(t, fixture(t, name))
		p.RequestedURL, p.FinalURL = "https://example.com"+path, "https://example.com"+path
		res.Pages = append(res.Pages, p)
	}
	return botwall.New().Analyze(context.Background(), res)
}

// TestNewsletterRecaptchaIsNotAWall: a sitewide newsletter form protected by reCAPTCHA (v3,
// script only, or a v2 widget inside the form) is on every page. On a short page it used to
// read as a bot wall; it is a form, so no page gets botwall-challenge, and the widget is one
// site-wide info finding instead of one per page.
func TestNewsletterRecaptchaIsNotAWall(t *testing.T) {
	issues := crawl(t, map[string]string{
		"/policies/refund-policy": "policy-newsletter-recaptcha-v3.html",
		"/policies/privacy":       "policy-newsletter-recaptcha-v3.html",
		"/blogs/news/basics":      "article-newsletter-recaptcha-v2.html",
		"/blogs/news/more":        "article-newsletter-recaptcha-v2.html",
	})
	if is, ok := find(issues, "botwall-challenge"); ok {
		t.Fatalf("a newsletter reCAPTCHA is not a bot wall, got %s %+v", is.URL, is.Data)
	}
	var widgets []analyze.Issue
	for _, is := range issues {
		if is.Code == "botwall-captcha-widget" {
			widgets = append(widgets, is)
		}
	}
	if len(widgets) != 1 {
		t.Fatalf("want one site-wide widget finding, got %d: %+v", len(widgets), widgets)
	}
	w := widgets[0]
	if w.URL != "https://example.com" || w.Severity != analyze.Info || w.Data["pages"] != 4 || w.Data["provider"] != "Google reCAPTCHA" {
		t.Errorf("widget rollup = %s %s %+v", w.URL, w.Severity, w.Data)
	}
}

// TestCaptchaOnlyFormIsStillAWall: a short page whose CAPTCHA sits in a form with nothing to
// fill in but the CAPTCHA is a challenge, even with a newsletter form in its footer.
func TestCaptchaOnlyFormIsStillAWall(t *testing.T) {
	if _, ok := find(crawl(t, map[string]string{"/": "captcha-form-wall.html"}), "botwall-challenge"); !ok {
		t.Error("expected botwall-challenge for a CAPTCHA-only form on a thin page")
	}
}
