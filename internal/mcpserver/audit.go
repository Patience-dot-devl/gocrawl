package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Patience-dot-devl/gocrawl/internal/atomicfile"
	"github.com/Patience-dot-devl/gocrawl/internal/crawlrequest"
	"github.com/Patience-dot-devl/gocrawl/internal/preset"
	"github.com/Patience-dot-devl/gocrawl/internal/report"
	"github.com/Patience-dot-devl/gocrawl/internal/runner"
)

// AuditInput is the MCP "audit" tool input: every crawl parameter, plus which report files to
// write. Preset is required here (it is optional on "crawl").
type AuditInput struct {
	crawlrequest.Params
	Formats []string `json:"formats,omitempty" jsonschema:"Report files to write: any of 'audit' (styled, self-contained HTML), 'pdf' (the same report as a print-ready PDF; needs Chrome or Chromium on the server's machine) and 'json' (the raw report, re-renderable with gocrawl render). Default ['audit', 'json']"`
}

// AuditOutput is the MCP "audit" tool output.
type AuditOutput struct {
	// Files maps each written format to its absolute path.
	Files map[string]string `json:"files"`
	// Summary is the compact audit: score, grade, section scores, top priorities.
	Summary *report.Audit `json:"summary"`
	// Warnings are formats that could not be written (e.g. PDF without a browser); the other
	// files were still written.
	Warnings []string `json:"warnings,omitempty"`
}

var auditFormats = map[string]string{"audit": "html", "pdf": "pdf", "json": "json"}

func (st settings) handleAudit(ctx context.Context, _ *mcp.CallToolRequest, in AuditInput) (*mcp.CallToolResult, AuditOutput, error) {
	if strings.TrimSpace(in.Preset) == "" {
		return nil, AuditOutput{}, fmt.Errorf("preset is required (one of: %s)", strings.Join(preset.Names(), ", "))
	}
	p, err := preset.Lookup(in.Preset)
	if err != nil {
		return nil, AuditOutput{}, err
	}
	formats := in.Formats
	if len(formats) == 0 {
		formats = []string{"audit", "json"}
	}
	for _, f := range formats {
		if _, ok := auditFormats[f]; !ok {
			return nil, AuditOutput{}, fmt.Errorf("unknown format %q (want audit, pdf, or json)", f)
		}
	}

	cfg, seed, err := in.ToConfig()
	if err != nil {
		return nil, AuditOutput{}, err
	}
	rep, err := runner.Run(ctx, cfg, seed)
	if err != nil {
		return nil, AuditOutput{}, err
	}

	dir := filepath.Join(st.reportsDir, safeName(hostOf(rep.Seed)))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, AuditOutput{}, fmt.Errorf("creating reports directory: %w", err)
	}
	stem := time.Now().UTC().Format("20060102T150405Z") + "-" + p.Name
	out := AuditOutput{Files: map[string]string{}, Summary: report.BuildAudit(rep, p)}
	for _, f := range formats {
		if _, done := out.Files[f]; done {
			continue
		}
		path, err := filepath.Abs(filepath.Join(dir, stem+"."+auditFormats[f]))
		if err != nil {
			return nil, AuditOutput{}, err
		}
		reporter := report.For(f)
		if err := atomicfile.Write(path, 0o644, func(w io.Writer) error { return reporter.Write(w, rep) }); err != nil {
			if f == "pdf" {
				out.Warnings = append(out.Warnings, "pdf not written: "+err.Error())
				continue
			}
			return nil, AuditOutput{}, fmt.Errorf("writing %s report: %w", f, err)
		}
		out.Files[f] = path
	}
	if len(out.Files) == 0 {
		return nil, AuditOutput{}, errors.New(strings.Join(out.Warnings, "; "))
	}
	return nil, out, nil
}

func hostOf(seed string) string {
	s := seed
	if i := strings.Index(s, "://"); i >= 0 {
		s = s[i+3:]
	}
	if i := strings.IndexAny(s, "/?#"); i >= 0 {
		s = s[:i]
	}
	return s
}

// safeName keeps a host usable as one directory name: letters, digits, '.', '-'; anything
// else (a port's ':', say) becomes '_', and a name of only dots becomes "site".
func safeName(s string) string {
	b := []byte(s)
	for i, c := range b {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '.', c == '-':
		default:
			b[i] = '_'
		}
	}
	name := string(b)
	if strings.Trim(name, ".") == "" {
		return "site"
	}
	return name
}
