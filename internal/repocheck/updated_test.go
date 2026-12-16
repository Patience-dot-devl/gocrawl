package repocheck

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// TestDocsUpdatedBumped checks that a document under docs/ whose content changed since the
// base branch also moved its `updated` date forward. Content is the body plus the frontmatter
// a person writes; the generated `depends_on` and `sources` don't count, so `make docs`
// alone never needs a new date.
//
// The base is GOCRAWL_DOCS_BASE, or origin/main by default. The test compares the working tree
// with the merge base of HEAD and that ref, so it also sees uncommitted edits. It skips when
// git or the base ref is missing (a shallow clone, a tarball), unless GOCRAWL_DOCS_REQUIRE_BASE
// is set, as CI's Linux job does, so losing the full checkout there can't turn it off quietly.
//
// A date that is already today's on the base is fine: a document dated today can be edited
// again the same day.
func TestDocsUpdatedBumped(t *testing.T) {
	base := os.Getenv("GOCRAWL_DOCS_BASE")
	if base == "" {
		base = "origin/main"
	}
	git := func(args ...string) (string, error) {
		out, err := exec.Command("git", append([]string{"-C", root}, args...)...).Output()
		return string(out), err
	}
	mergeBase, err := git("merge-base", "HEAD", base)
	if err != nil {
		if os.Getenv("GOCRAWL_DOCS_REQUIRE_BASE") != "" {
			t.Fatalf("no merge base with %s to compare docs against, and GOCRAWL_DOCS_REQUIRE_BASE is set: %v", base, err)
		}
		t.Skipf("no merge base with %s to compare docs against (set GOCRAWL_DOCS_BASE): %v", base, err)
	}
	mergeBase = strings.TrimSpace(mergeBase)
	changed, err := git("diff", "-z", "--name-only", mergeBase, "--", "docs")
	if err != nil {
		t.Fatalf("git diff: %v", err)
	}
	today := time.Now().UTC().Format("2006-01-02")
	for _, rel := range strings.Split(changed, "\x00") {
		if !strings.HasSuffix(rel, ".md") || rel == docsIndex {
			continue
		}
		old, err := git("show", mergeBase+":"+rel)
		if err != nil {
			continue // a new document
		}
		cur, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			continue // a deleted document
		}
		oldFM, oldBody, ok1 := parseDoc(old)
		curFM, curBody, ok2 := parseDoc(string(cur))
		if !ok1 || !ok2 {
			continue // TestDocsFrontmatter reports a broken block
		}
		if oldBody == curBody && reflect.DeepEqual(authored(oldFM), authored(curFM)) {
			continue
		}
		if was, is := oldFM.scalars["updated"], curFM.scalars["updated"]; is < was || (is == was && was != today) {
			t.Errorf("%s: content changed since %s but `updated` is still %s; set it to today's date", rel, base, is)
		}
	}
}

// parseDoc splits and parses a document, with line endings normalized so a Windows checkout
// compares equal to the blob git stores.
func parseDoc(src string) (frontmatter, string, bool) {
	block, body, ok := splitFrontmatter(strings.ReplaceAll(src, "\r\n", "\n"))
	if !ok {
		return frontmatter{}, "", false
	}
	fm, err := parseFrontmatter(block)
	if err != nil {
		return frontmatter{}, "", false
	}
	return fm, body, true
}

// authored is the frontmatter a person writes: every key but the date itself and the two
// lists `make docs` generates.
func authored(fm frontmatter) map[string]any {
	out := map[string]any{}
	for k, v := range fm.scalars {
		if k != "updated" {
			out[k] = v
		}
	}
	for k, v := range fm.lists {
		if k != "depends_on" && k != "sources" {
			out[k] = v
		}
	}
	return out
}
