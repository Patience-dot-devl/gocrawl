package preset_test

import (
	"testing"

	"github.com/Patience-dot-devl/gocrawl/internal/config"
	"github.com/Patience-dot-devl/gocrawl/internal/preset"
	"github.com/Patience-dot-devl/gocrawl/internal/runner"
)

func registered() map[string]bool {
	out := map[string]bool{}
	for _, a := range runner.ListAnalyzers() {
		out[a.Name] = true
	}
	return out
}

// Every analyzer a preset names must exist, or the preset silently runs less than it claims.
func TestPresetsNameRegisteredAnalyzers(t *testing.T) {
	reg := registered()
	for _, p := range preset.All() {
		for _, a := range p.Analyzers() {
			if !reg[a] {
				t.Errorf("preset %q names unknown analyzer %q", p.Name, a)
			}
		}
	}
}

// The audit report files each finding under one section, so no preset may name an analyzer in
// two sections.
func TestPresetSectionsDoNotOverlap(t *testing.T) {
	for _, p := range preset.All() {
		seen := map[string]string{}
		ids := map[string]bool{}
		for _, s := range p.Sections {
			if ids[s.ID] {
				t.Errorf("preset %q has two sections with id %q", p.Name, s.ID)
			}
			ids[s.ID] = true
			if s.Title == "" || s.Intro == "" || len(s.Analyzers) == 0 {
				t.Errorf("preset %q section %q is missing a title, intro or analyzers", p.Name, s.ID)
			}
			for _, a := range s.Analyzers {
				if other, ok := seen[a]; ok {
					t.Errorf("preset %q names analyzer %q in sections %q and %q", p.Name, a, other, s.ID)
				}
				seen[a] = s.ID
			}
		}
	}
}

// The full preset is the audit report's fallback, so it must cover every analyzer: a new
// analyzer that isn't added to it would have its findings dropped from audit reports.
func TestFullPresetCoversEveryAnalyzer(t *testing.T) {
	covered := map[string]bool{}
	for _, a := range preset.Default().Analyzers() {
		covered[a] = true
	}
	for a := range registered() {
		if !covered[a] {
			t.Errorf("analyzer %q is in no section of the full preset (internal/preset/preset.go)", a)
		}
	}
}

func TestLookup(t *testing.T) {
	if p, err := preset.Lookup(" SEO "); err != nil || p.Name != "seo" {
		t.Errorf("preset.Lookup(SEO) = %q, %v", p.Name, err)
	}
	if _, err := preset.Lookup("nope"); err == nil {
		t.Error("preset.Lookup(nope) succeeded")
	}
}

func TestApplyFillsDefaultsOnly(t *testing.T) {
	geo, _ := preset.Lookup("geo")

	cfg := config.Default()
	geo.Apply(&cfg)
	if cfg.Preset != "geo" || !cfg.Analyzers.Specialized || len(cfg.Analyzers.Enabled) == 0 {
		t.Errorf("after Apply: %+v", cfg.Analyzers)
	}

	cfg = config.Default()
	cfg.Analyzers.Enabled = []string{"seo"}
	geo.Apply(&cfg)
	if len(cfg.Analyzers.Enabled) != 1 {
		t.Errorf("Apply replaced an explicit analyzer list: %v", cfg.Analyzers.Enabled)
	}
}

func TestResolve(t *testing.T) {
	cfg := config.Default()
	if err := preset.Resolve(&cfg); err != nil || len(cfg.Analyzers.Enabled) != 0 {
		t.Errorf("Resolve with no preset: %v, %v", err, cfg.Analyzers.Enabled)
	}
	cfg.Preset = "site-health"
	if err := preset.Resolve(&cfg); err != nil || !cfg.Analyzers.SecurityAudit {
		t.Errorf("preset.Resolve(site-health): %v, security audit %v", err, cfg.Analyzers.SecurityAudit)
	}
	cfg = config.Default()
	cfg.Preset = "bogus"
	if err := preset.Resolve(&cfg); err == nil {
		t.Error("preset.Resolve(bogus) succeeded")
	}
}
