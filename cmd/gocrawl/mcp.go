package main

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/cobra"

	"github.com/Patience-dot-devl/gocrawl/internal/mcpserver"
)

func newMCPCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "mcp",
		Short: "Run gocrawl as an MCP server over stdio",
		Long: "Starts a Model Context Protocol server on stdin/stdout exposing the 'crawl', 'audit',\n" +
			"'list_presets' and 'list_analyzers' tools, so agentic tools like Conductor or Claude Code\n" +
			"can drive gocrawl directly. 'audit' writes its report files under --reports-dir.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			var opts []mcpserver.Option
			if dir, _ := cmd.Flags().GetString("reports-dir"); dir != "" {
				opts = append(opts, mcpserver.WithReportsDir(dir))
			}
			server := mcpserver.New(resolveVersion(), opts...)
			return server.Run(context.Background(), &mcp.StdioTransport{})
		},
	}
	cmd.Flags().String("reports-dir", "", "where the audit tool writes report files (default: ~/.gocrawl/reports)")
	return cmd
}
