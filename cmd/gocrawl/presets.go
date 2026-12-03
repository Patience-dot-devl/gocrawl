package main

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Patience-dot-devl/gocrawl/internal/preset"
)

func newPresetsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "presets",
		Short: "List the report presets (seo, geo, site-health, sea, full)",
		Long: "A preset is a ready-made audit: it picks the analyzers and opt-in checks for one kind of\n" +
			"report and decides how the styled audit report groups and scores the findings. Use one\n" +
			"with --preset, and ask for the styled report with --format audit (HTML) or --format pdf:\n\n" +
			"  gocrawl crawl example.com --preset seo --format audit -o seo-audit.html\n" +
			"  gocrawl crawl example.com --preset geo --format pdf -o ai-search.pdf",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			out := cmd.OutOrStdout()
			if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
				enc := json.NewEncoder(out)
				enc.SetIndent("", "  ")
				return enc.Encode(preset.All())
			}
			for _, p := range preset.All() {
				var extras []string
				if p.Specialized {
					extras = append(extras, "specialized checks")
				}
				if p.SecurityAudit {
					extras = append(extras, "security audit")
				}
				if p.RenderHint != "" {
					extras = append(extras, "best with --render "+p.RenderHint)
				}
				if _, err := fmt.Fprintf(out, "%-12s %s\n%-12s %s\n%-12s analyzers: %s\n", p.Name, p.Title, "", p.Description, "", strings.Join(p.Analyzers(), ", ")); err != nil {
					return err
				}
				if len(extras) > 0 {
					if _, err := fmt.Fprintf(out, "%-12s also: %s\n", "", strings.Join(extras, "; ")); err != nil {
						return err
					}
				}
				if _, err := fmt.Fprintln(out); err != nil {
					return err
				}
			}
			return nil
		},
	}
	cmd.Flags().Bool("json", false, "print the presets as JSON, sections included")
	return cmd
}
