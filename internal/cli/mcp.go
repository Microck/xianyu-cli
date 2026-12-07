package cli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Microck/xianyu-cli/internal/config"
	"github.com/Microck/xianyu-cli/internal/mcp"
	"github.com/Microck/xianyu-cli/internal/output"
)

func (a *App) mcpCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "mcp",
		Short: "Serve the read commands to an agent harness over MCP",
		Long: `Run a Model Context Protocol server on stdin/stdout.

Tools mirror the CLI: each one runs the command it is named after and returns
the same JSON. Only reads are tools: publishing, favoriting, messaging and
logging in change the account or reach another person, and stay with the person
at the terminal.

Tools: ` + strings.Join(mcp.ToolNames(), ", ") + `

Examples:
  xianyu mcp install claude-code
  xianyu mcp install codex --profile work
  xianyu mcp                       # usually started by the harness, not by hand`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			// Hold a session engine lease for the server's lifetime, so the
			// engine keeps rotating the mtop token between tool calls instead
			// of stopping after its idle grace. A failure is only a warning:
			// tools report engine errors themselves.
			if a.Account != nil {
				if _, err := a.Account.status(cmd.Context()); err != nil && cmd.Context().Err() == nil {
					fmt.Fprintf(a.Stderr, "xianyu: session engine: %v\n", err)
				}
			}
			srv := &mcp.Server{Version: a.Version, Run: a.runCommand}
			return srv.Serve(cmd.Context(), a.Stdin, a.Stdout)
		},
	}
	cmd.AddCommand(a.mcpInstallCmd())
	return cmd
}

func (a *App) mcpInstallCmd() *cobra.Command {
	return &cobra.Command{
		Use:       "install " + strings.Join(mcp.Harnesses, "|"),
		Short:     "Write the server entry into a harness's config, idempotently",
		Args:      cobra.ExactArgs(1),
		ValidArgs: mcp.Harnesses,
		Long: `Add this binary as an MCP server to an agent harness.

The entry points at the running executable, so a binary outside PATH still
works. Other entries in the file are left alone, comments included, and a
second run reports "unchanged".

Files written: ~/.claude.json (claude-code), ~/.codex/config.toml (codex),
~/.cursor/mcp.json (cursor).`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if !slicesContains(mcp.Harnesses, args[0]) {
				return output.Usagef("unknown harness %q. Choose one of %s", args[0], strings.Join(mcp.Harnesses, ", "))
			}
			exe, err := os.Executable()
			if err != nil || exe == "" {
				exe = "xianyu" // fall back to PATH lookup by the harness
			}
			// The profile is part of the server identity: a harness installed
			// for a chosen profile keeps acting as that account. A bare install
			// stays unpinned so the config default keeps applying, including
			// after a later `xianyu profile use`.
			serverArgs := []string{"mcp"}
			if chosen := config.ResolveProfile(a.flagProfile, config.Config{}); a.flagProfile != "" || os.Getenv("XIANYU_PROFILE") != "" {
				serverArgs = append(serverArgs, "--profile", chosen)
			}
			change, err := mcp.Install(args[0], exe, serverArgs)
			if err != nil {
				return err
			}
			return a.Printer.Print(installView(change))
		},
	}
}

func slicesContains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

type installView mcp.Change

func (v installView) Pretty(w io.Writer, color bool) {
	fmt.Fprintf(w, "%s %s\n", v.Action, v.Path)
	fmt.Fprintln(w, output.Dim(v.Command+" "+strings.Join(v.Args, " "), color))
}

// runCommand executes one CLI invocation inside this process and reports what
// it printed. Tools are defined as argv, so what the agent reads is literally
// what the command prints; there is no second rendering path to drift.
//
// Each call builds a fresh App: config and credentials are re-read, so a
// long-running server does not serve a stale account. The session engine lease
// is per call too.
func (a *App) runCommand(ctx context.Context, argv []string) mcp.Result {
	var out bytes.Buffer
	sub := &App{
		Version: a.Version,
		Stdin:   strings.NewReader(""),
		Stdout:  &out,
		// Notices belong on the server's stderr, which the harness logs;
		// stdout is the transport.
		Stderr: a.Stderr,
	}
	root := sub.rootCmd()
	// --no-input: nothing here has a terminal to prompt at. The server's own
	// profile carries over.
	global := []string{"--no-input"}
	if a.flagProfile != "" {
		global = append(global, "--profile", a.flagProfile)
	}
	root.SetArgs(append(global, argv...))
	root.SetIn(sub.Stdin)
	root.SetOut(sub.Stdout)
	root.SetErr(sub.Stderr)

	cmd, err := root.ExecuteContextC(ctx)
	if sub.sessionClient != nil {
		sub.sessionClient.Close() // release the session engine lease
	}
	// A login made after the server started: hold the lifetime lease from now
	// on, so the engine keeps renewing between tool calls.
	if a.sessionClient == nil && sub.Account != nil {
		if _, err := a.galletonClient(ctx); err != nil && ctx.Err() == nil {
			fmt.Fprintf(a.Stderr, "xianyu: session engine: %v\n", err)
		}
	}
	if err == nil {
		return mcp.Result{Stdout: out.String()}
	}
	path := "xianyu"
	if cmd != nil {
		path = cmd.CommandPath()
	}
	var envelope bytes.Buffer
	output.PrintError(&envelope, err, output.ErrJSON, a.Version, path)
	return mcp.Result{Stdout: out.String(), ErrorJSON: envelope.String()}
}
