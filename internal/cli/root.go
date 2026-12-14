// Package cli wires cobra commands to the xianyu client and the output layer.
// One file per noun. Command handlers stay thin: parse flags, call the client,
// print.
package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/Microck/xianyu-cli/internal/config"
	"github.com/Microck/xianyu-cli/internal/galleton"
	"github.com/Microck/xianyu-cli/internal/output"
	"github.com/Microck/xianyu-cli/internal/rates"
	"github.com/Microck/xianyu-cli/internal/throttle"
	"github.com/Microck/xianyu-cli/internal/xianyu"
)

// App is the per-invocation state shared by every command.
type App struct {
	Version string
	Paths   config.Paths
	Cfg     config.Config
	Creds   config.Credentials
	Profile string
	Client  *xianyu.Client
	// Account is the logged-in profile's session in the Galleton daemon; nil
	// when the profile has none.
	Account *managedAccount
	// Gate is the shared cooldown, pacing and budget for the gateway.
	Gate *throttle.Gate
	// Proxy is the one proxy configuration every Goofish request goes
	// through, without credentials; a zero Proxy means a direct connection.
	Proxy   xianyu.Proxy
	Printer output.Printer
	// sessionClient is this invocation's lease on the session engine.
	sessionClient *galleton.Client

	Stdout io.Writer
	Stderr io.Writer
	Stdin  io.Reader

	// cfgErr is why config.toml could not be read, if it could not. It stops
	// every goofish request without hiding the commands that fix the file.
	cfgErr error

	// Interactive is true only when stdin, stdout and stderr are all TTYs and
	// --no-input is absent. Prompts happen only then.
	Interactive bool

	flagProfile     string
	flagFormat      string
	flagNoColor     bool
	flagErrorFormat string
	flagNoInput     bool
	flagDebug       bool
	// flagCurrency is the --currency override; empty falls back to the config.
	flagCurrency string
	// conv is this invocation's price converter, nil until a price is printed.
	conv *converter
	// priceCode is the resolved --currency/config currency; empty means prices
	// stay in yuan. It is validated in setup, so a typo fails every command
	// as a usage error before any request.
	priceCode string
}

// Execute runs the CLI and returns the process exit code.
func Execute(version string, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	// The bundled session engine's host process is this same executable.
	if handled, err := galleton.HandleHost(args); handled {
		if err != nil {
			fmt.Fprintln(stderr, "xianyu: session host:", err)
			return 1
		}
		return 0
	}
	app := &App{Version: version, Stdin: stdin, Stdout: stdout, Stderr: stderr}
	defer func() {
		if app.sessionClient != nil {
			app.sessionClient.Close()
		}
	}()
	root := app.rootCmd()
	root.SetArgs(args)
	root.SetIn(stdin)
	root.SetOut(stdout)
	root.SetErr(stderr)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cmd, err := root.ExecuteContextC(ctx)
	if err == nil {
		return 0
	}
	if errors.Is(err, context.Canceled) || ctx.Err() != nil {
		fmt.Fprintln(stderr, "xianyu: interrupted")
		return 130
	}
	path := "xianyu"
	if cmd != nil {
		path = cmd.CommandPath()
	}
	ef := output.ErrorFormat(app.flagErrorFormat)
	if v := os.Getenv("XIANYU_ERROR_FORMAT"); v != "" && app.flagErrorFormat == "text" {
		ef = output.ErrorFormat(v)
	}
	return output.PrintError(stderr, err, ef, version, path)
}

func (a *App) rootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:   "xianyu",
		Short: "Search and inspect Xianyu (Goofish) listings from the terminal",
		Long: `Search and inspect Xianyu (Goofish) listings from the terminal.
Use --guest on search and item to browse without an account through Hubbuy
and Fishgoo. Guest mode needs Chrome or Chromium.

Output is JSON by default so every command pipes into jq. Use --format pretty
for humans. Errors go to stderr; exit codes are documented in docs/cli-spec.md.

Login is a QR code you scan with the Xianyu app, or a cookie export from a
logged-in browser. The cookies live in the bundled Galleton session engine's
encrypted vault, never in credentials.toml.

Examples:
  xianyu auth login
  xianyu search "iphone 15" --price-to 3000 --order newest --format pretty
  xianyu item 1045171414271 --format pretty
  xianyu me listings --format pretty
  xianyu auth status --check`,
		SilenceUsage:  true,
		SilenceErrors: true,
		Version:       a.Version,
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			return a.setup(cmd)
		},
	}
	root.SetVersionTemplate("xianyu {{.Version}}\n")
	root.CompletionOptions.HiddenDefaultCmd = false
	root.SetFlagErrorFunc(func(cmd *cobra.Command, err error) error {
		return output.Usagef("%s. See `%s --help`", err.Error(), cmd.CommandPath())
	})

	pf := root.PersistentFlags()
	pf.StringVar(&a.flagProfile, "profile", "", "profile to act as (env XIANYU_PROFILE)")
	pf.StringVar(&a.flagFormat, "format", "json", "output format: json, jsonl, pretty, toon")
	pf.BoolVar(&a.flagNoColor, "no-color", false, "disable colour in pretty output (also NO_COLOR)")
	pf.StringVar(&a.flagErrorFormat, "error-format", "text", "error rendering on stderr: text or json")
	pf.BoolVar(&a.flagNoInput, "no-input", false, "never prompt; fail when input is missing")
	pf.BoolVar(&a.flagDebug, "debug", false, "log every http request to stderr (secrets redacted)")
	pf.StringVar(&a.flagCurrency, "currency", "", "convert prices into this currency (EUR, USD, JPY...; default from config)")
	_ = root.RegisterFlagCompletionFunc("format", cobra.FixedCompletions([]string{"json", "jsonl", "pretty", "toon"}, cobra.ShellCompDirectiveNoFileComp))
	_ = root.RegisterFlagCompletionFunc("error-format", cobra.FixedCompletions([]string{"text", "json"}, cobra.ShellCompDirectiveNoFileComp))
	_ = root.RegisterFlagCompletionFunc("currency", cobra.FixedCompletions(rates.Codes, cobra.ShellCompDirectiveNoFileComp))

	root.AddCommand(
		a.authCmd(), a.profileCmd(),
		a.searchCmd(),
		a.itemCmd(), a.userCmd(), a.meCmd(),
		a.agentCmd(),
		a.mcpCmd(),
		a.configCmd(), a.doctorCmd(), a.cooldownCmd(),
	)
	strictArgs(root)
	return root
}

// setup loads config and credentials and builds the client. It runs for every
// command, so it must stay cheap: no network.
func (a *App) setup(cmd *cobra.Command) error {
	if cmd.Name() == "help" || cmd.Name() == "completion" || (cmd.Parent() != nil && cmd.Parent().Name() == "completion") {
		return nil
	}
	format, err := output.ParseFormat(a.flagFormat)
	if err != nil {
		return err
	}
	if a.flagErrorFormat != "text" && a.flagErrorFormat != "json" {
		return output.Usagef("--error-format must be text or json")
	}
	stdoutFile, _ := a.Stdout.(*os.File)
	stdinFile, _ := a.Stdin.(*os.File)
	stderrFile, _ := a.Stderr.(*os.File)
	a.Interactive = !a.flagNoInput && output.IsTerminal(stdinFile) && output.IsTerminal(stdoutFile) && output.IsTerminal(stderrFile)
	a.Printer = output.Printer{W: a.Stdout, Format: format, Color: output.ColorEnabled(a.flagNoColor, stdoutFile)}

	a.Paths = config.DefaultPaths()
	// A config.toml that cannot be read is remembered, not fatal: `config set`
	// is the command that repairs it, and it must run before any command that
	// would refuse. Every command that talks to goofish fails at the gate.
	a.Cfg, a.cfgErr = config.Load(a.Paths.ConfigFile)
	a.Profile = config.ResolveProfile(a.flagProfile, a.Cfg)
	// The currency is validated here, before any request: a typo must be a
	// usage error, not something discovered after a search has been sent.
	if a.priceCode, err = a.priceCurrency(); err != nil {
		return err
	}

	if guest, _ := cmd.Flags().GetBool("guest"); guest {
		return nil
	}
	a.Creds, err = config.LoadCredentials(a.Paths.CredentialsFile)
	if err != nil {
		return err
	}
	a.Client = xianyu.New()
	if a.flagDebug {
		a.Client.Debug = a.Stderr
	}
	return a.attachSession()
}

// throttleClock is the gate's time source; tests replace it so pacing and
// cooldowns run on a fake clock.
var throttleClock = throttle.System

// UseThrottleClock swaps the gate clock for tests.
func UseThrottleClock(c throttle.Clock) func() {
	prev := throttleClock
	throttleClock = c
	return func() { throttleClock = prev }
}

// useGateway points the client at a gateway, resolves the one proxy every
// Goofish request goes through, and puts every request behind the shared gate.
// A bad request_interval or proxy does not fail here: it fails every request
// (nothing goes out, least of all direct), so `xianyu config set` can still fix
// it.
// useGateway points the client at a gateway, resolves the one proxy every
// Goofish request goes through, and puts every request behind the shared gate.
// A bad request_interval or proxy does not fail here: it fails every request
// (nothing goes out, least of all direct), so `xianyu config set` can still fix
// it.
func (a *App) useGateway(base string) {
	a.Client.Base = base
	a.Proxy = xianyu.ResolveProxy(os.Getenv("XIANYU_PROXY"), a.Cfg.Proxy)
	a.Proxy.Redact(a.Client)
	gap, gapErr := a.Cfg.RequestGap()
	if gapErr == nil && gap != 0 && gap < throttle.MinInterval {
		gapErr = fmt.Errorf("%s is below the floor of %s", gap, throttle.MinInterval)
	}
	err := a.Proxy.Err
	if err == nil && gapErr != nil {
		err = output.Usagef("config request_interval: %v. Fix it with `xianyu config set request_interval 2s`", gapErr)
	}
	// A goofish request needs a readable config: request_interval and proxy both
	// come from it. The commands that repair the file do not reach this gate.
	err = errors.Join(a.cfgErr, err)
	a.Gate = throttle.New(a.Paths.StateDir, base, throttle.Options{
		Interval: gap, Clock: throttleClock, Err: err,
		// Every block path funnels through the gate, so this is the one place
		// a block reaches the engine. It is bounded: a block is reported to the
		// user first, and an engine that cannot be reached is a warning, never
		// a slower error.
		OnBlock: func(left time.Duration) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			c := a.engineForCooldown(ctx)
			if c == nil {
				return
			}
			if perr := a.reconcileCooldown(ctx, c, false); perr != nil {
				fmt.Fprintf(a.Stderr, "xianyu: the session engine could not be paused for the cooldown: %v\n", perr)
			}
		},
	})
	a.Client.Gate = a.Gate
}

// attachSession binds the active profile's session in the Galleton daemon.
// It stays offline: the daemon starts on the first request that needs it.
func (a *App) attachSession() error {
	a.Account = nil
	a.Client.Account = nil
	// The gateway is fixed; there is no per-site choice to make.
	a.useGateway(a.Client.Base)
	s, ok := a.Creds.Profiles[a.Profile]
	if !ok || s.GalletonID == "" {
		return nil
	}
	a.Account = &managedAccount{app: a, id: s.GalletonID, userID: s.UserID}
	a.Client.Account = a.Account
	return nil
}

// requireSession produces the exit-3 error when the profile has no session.
func (a *App) requireSession() error {
	if a.Account != nil {
		return nil
	}
	return &xianyu.Error{Kind: xianyu.KindAuth, Reason: "session_missing", Msg: fmt.Sprintf("profile %q has no session. Run `xianyu auth login`", a.Profile)}
}

// confirm asks a yes/no question when interactive. Non-interactive callers
// must pass --yes; otherwise this is a usage error, never a silent proceed.
func (a *App) confirm(yes bool, prompt string) error {
	if yes {
		return nil
	}
	if !a.Interactive {
		return output.Usagef("%s Pass --yes to confirm without a prompt", prompt)
	}
	fmt.Fprintf(a.Stderr, "%s [y/N] ", prompt)
	line, _ := bufio.NewReader(a.Stdin).ReadString('\n')
	if s := strings.ToLower(strings.TrimSpace(line)); s != "y" && s != "yes" {
		return output.Usagef("cancelled")
	}
	return nil
}

// credStore is the single owner of credentials.toml. Every write re-reads the
// file under its lock, so two logins never lose one another's update.
func (a *App) credStore() config.Store { return config.Store{Path: a.Paths.CredentialsFile} }

// profileStore is the single owner of config.toml's default selection.
func (a *App) profileStore() config.ProfileStore {
	return config.ProfileStore{Path: a.Paths.ConfigFile}
}

// saveConfig writes the whole of config.toml. Only `config set`, `profile use`
// and `profile remove` do that, and each owns every field it writes.
func (a *App) saveConfig() error { return config.Save(a.Paths.ConfigFile, a.Cfg) }
