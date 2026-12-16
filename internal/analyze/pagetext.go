package analyze

import (
	"crypto/md5"
	"encoding/hex"
	"strings"

	"github.com/Patience-dot-devl/gocrawl/internal/crawler"
)

// BodyText returns the text of the page's <body>, or "" when the page has no DOM. The content
// and duplicates analyzers, and the crawl database's word count and content hash, all start
// from it, so they agree on what a page says.
func BodyText(p *crawler.Page) string {
	if p.Doc == nil {
		return ""
	}
	return p.Doc.Find("body").Text()
}

// WordCount returns the number of whitespace-separated words in text.
func WordCount(text string) int {
	return len(strings.Fields(text))
}

// ContentHash returns a hex MD5 of text, lowercased with its whitespace collapsed, so pages
// that differ only in markup or spacing hash alike. It is "" for text with no words.
func ContentHash(text string) string {
	norm := strings.ToLower(strings.Join(strings.Fields(text), " "))
	if norm == "" {
		return ""
	}
	sum := md5.Sum([]byte(norm))
	return hex.EncodeToString(sum[:])
}

// MetaDescription returns the trimmed content of the page's <head> meta description, or ""
// when it has none or no DOM.
func MetaDescription(p *crawler.Page) string {
	if p.Doc == nil {
		return ""
	}
	desc, _ := p.Doc.Find(`head meta[name="description"]`).Attr("content")
	return strings.TrimSpace(desc)
}
