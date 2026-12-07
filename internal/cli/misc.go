package cli

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/Microck/xianyu-cli/internal/agent"
	"github.com/Microck/xianyu-cli/internal/config"
	"github.com/Microck/xianyu-cli/internal/output"
	"github.com/Microck/xianyu-cli/internal/rates"
	"github.com/Microck/xianyu-cli/internal/throttle"
	"github.com/Microck/xianyu-cli/internal/xianyu"
)

// config

// configKey is one setting config.toml holds. There are three, with no tables
// and no dotted paths, so each key is one entry: its name, how to read it from
// the typed config, and how to write it after validating. Values are strings:
// a profile named `true` is a profile, not a boolean.
type configKey struct {
	name string
	get  func(config.Config) any
	set  func(*config.Config, string) error
}

var configKeys = []configKey{
	{
		name: "default_profile",
		get:  func(c config.Config) any { return c.DefaultProfile },
		set:  func(c *config.Config, v string) error { c.DefaultProfile = v; return nil },
	},
	{
		name: "request_interval",
		get:  func(c config.Config) any { return c.RequestInterval },
		set: func(c *config.Config, v string) error {
			if v != "" {
				d, err := time.ParseDuration(v)
				if err != nil {
					return fmt.Errorf("%q is not a duration like 2s", v)
				}
				if d != 0 && d < throttle.MinInterval {
					return fmt.Errorf("%s is below the floor of %s", d, throttle.MinInterval)
				}
			}
			c.RequestInterval = v
			return nil
		},
	},
	{
		name: "proxy",
		get:  func(c config.Config) any { return c.Proxy },
		set: func(c *config.Config, v string) error {
			if v != "" {
				u, err := xianyu.ParseProxy(v)
				if err != nil {
					return err
				}
				if u.User != nil {
					return errors.New("config.toml is world-readable, so it must not hold proxy credentials. Pass a proxy with credentials through XIANYU_PROXY instead")
				}
			}
			c.Proxy = v
			return nil
		},
	},
	{
		name: "currency",
		get:  func(c config.Config) any { return c.Currency },
		set: func(c *config.Config, v string) error {
			code, err := rates.Validate(v)
			if err != nil {
				return err
			}
			c.Currency = code
			return nil
		},
	},
	{
		name: "default_agent",
		get:  func(c config.Config) any { return c.DefaultAgent },
		set: func(c *config.Config, v string) error {
			if v == "" {
				c.DefaultAgent = ""
				return nil
			}
			ag, ok := agent.Lookup(v)
			if !ok {
				return fmt.Errorf("%q is not an agent. Agents: %s", v, strings.Join(agent.IDs(), ", "))
			}
			c.DefaultAgent = ag.ID
			return nil
		},
	},
}

func lookupConfigKey(name string) (configKey, bool) {
	for _, k := range configKeys {
		if k.name == name {
			return k, true
		}
	}
	return configKey{}, false
}

func configKeyNames() []string {
	names := make([]string, len(configKeys))
	for i, k := range configKeys {
		names[i] = k.name
	}
	return names
}

func (a *App) configCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config",
		Short: "Read and write config.toml",
		Long: `Read and write config.toml. It holds five keys:

  default_profile   the profile a command acts as when --profile is absent
  request_interval  the gap between two mtop calls ("2s"; floor 350ms)
  proxy             http(s)/socks5(h) proxy for every goofish request, no credentials
  currency          convert prices into this currency ("EUR", "USD", "JPY"; default CNY, no conversion)
  default_agent     the shopping agent "xianyu agent" links when --agent is absent

Examples:
  xianyu config path
  xianyu config set request_interval 3s
  xianyu config set proxy http://127.0.0.1:8080
  xianyu config set currency EUR
  xianyu config set default_agent superbuy
  xianyu config get request_interval`,
	}
	cmd.AddCommand(
		&cobra.Command{Use: "path", Short: "Print the config file path", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
			return a.Printer.Print(map[string]string{"config": a.Paths.ConfigFile, "credentials": a.Paths.CredentialsFile, "state": a.Paths.StateDir})
		}},
		&cobra.Command{Use: "list", Short: "Print the whole config", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
			return a.Printer.Print(a.Cfg)
		}},
		&cobra.Command{Use: "get KEY", Short: "Print one key", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
			key, ok := lookupConfigKey(args[0])
			if !ok {
				return output.Usagef("config has no key %q. Keys: %s", args[0], strings.Join(configKeyNames(), ", "))
			}
			return a.Printer.Print(key.get(a.Cfg))
		}},
		&cobra.Command{Use: "set KEY VALUE", Short: "Set one key", Args: cobra.ExactArgs(2), RunE: func(cmd *cobra.Command, args []string) error {
			key, ok := lookupConfigKey(args[0])
			if !ok {
				return output.Usagef("%q is not a config key. Keys: %s", args[0], strings.Join(configKeyNames(), ", "))
			}
			if a.cfgErr != nil {
				// Repairing a damaged file starts from an empty config rather
				// than refusing: this is the command that fixes it.
				a.Cfg = config.Config{}
			}
			// Validated before the write, so a bad value never lands on disk.
			updated := a.Cfg
			if err := key.set(&updated, strings.TrimSpace(args[1])); err != nil {
				return output.Usagef("%s: %v", args[0], err)
			}
			a.Cfg = updated
			if err := a.saveConfig(); err != nil {
				return err
			}
			return a.Printer.Print(map[string]any{args[0]: key.get(a.Cfg)})
		}},
	)
	return cmd
}

// doctor

type doctorCheck struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Warn   bool   `json:"warning,omitempty"`
	Detail string `json:"detail,omitempty"`
}

type doctorReport struct {
	Checks []doctorCheck `json:"checks"`
	OK     bool          `json:"ok"`
}

func (r doctorReport) Pretty(w io.Writer, color bool) {
	rows := make([][]string, 0, len(r.Checks))
	for _, c := range r.Checks {
		mark := "ok"
		if !c.OK {
			mark = "FAIL"
		} else if c.Warn {
			mark = "WARN"
		}
		rows = append(rows, []string{mark, c.Name, c.Detail})
	}
	output.Table(w, color, nil, rows)
}

func (a *App) doctorCmd() *cobra.Command {
	return &cobra.Command{
		Use: "doctor", Short: "Check config, proxy, cooldown, gateway and session", Args: cobra.NoArgs,
		Long: `Run these checks, in order, and print one line each:

  config    config.toml loaded (shows its path)
  proxy     the proxy setting parses (shown without credentials), or none
  cooldown  no cooldown after a block is running; shows the request interval
  gateway   the mtop gateway answers one signed call
  session   the profile's session works and names the account

While a cooldown lasts the gateway and session checks are skipped (they would
be refused) and doctor exits 5. Any other failed check exits 1.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			rep := doctorReport{OK: true}
			add := func(name string, err error, detail string) {
				c := doctorCheck{Name: name, OK: err == nil, Detail: detail}
				if err != nil {
					c.Detail = err.Error()
					rep.OK = false
				}
				rep.Checks = append(rep.Checks, c)
			}
			add("config", nil, a.Paths.ConfigFile)
			switch {
			case a.Proxy.Err != nil:
				add("proxy", a.Proxy.Err, "")
			case a.Proxy.URL != nil:
				add("proxy", nil, a.Proxy.Label+" (all goofish traffic, no direct fallback)")
			default:
				add("proxy", nil, "none (direct connection)")
			}
			// The cooldown is checked first and, while it lasts, replaces the
			// network checks: sending them is exactly what it forbids.
			cooling := a.Gate.Check()
			if cd, err := a.Gate.Status(); err != nil {
				add("cooldown", err, "")
			} else if cd.Blocked {
				add("cooldown", fmt.Errorf("goofish blocked requests; the cli sends nothing until %s (%s left). See `xianyu cooldown`", cd.BlockedUntil.Local().Format("2006-01-02 15:04 MST"), cd.Remaining), "")
			} else {
				add("cooldown", nil, "none; request interval "+cd.RequestInterval)
			}
			if cooling == nil {
				if a.Account == nil {
					add("session", fmt.Errorf("profile %q has no session", a.Profile), "")
				} else {
					// The gateway check is one signed, guest-safe call: it
					// proves signing and transport without needing a live
					// account, so a dead account does not hide a dead gateway.
					if err := a.Client.GatewayCheck(ctx); err != nil {
						add("gateway", err, "")
					} else {
						add("gateway", nil, a.Client.Base+" (signed call accepted)")
					}
					if me, err := a.Client.Me(ctx); err != nil {
						add("session", err, "")
					} else {
						add("session", nil, "logged in as "+me.Nick+" ("+me.ID+")")
					}
				}
			}
			if err := a.Printer.Print(rep); err != nil {
				return err
			}
			if cooling != nil {
				return cooling
			}
			if !rep.OK {
				return errors.New("doctor found problems")
			}
			return nil
		},
	}
}

// cooldown

// cooldownView is the shared cooldown as the command prints it. Blocked sits at
// the top level so a script reads `.blocked` and `.remaining` directly.
type cooldownView struct {
	throttle.Status
	// Before is the cooldown `clear` lifted; omitted otherwise.
	Before *throttle.Status `json:"before,omitempty"`
}

func (v cooldownView) Pretty(w io.Writer, color bool) {
	rows := [][]string{{"host", v.Host}, {"blocked", fmt.Sprint(v.Blocked)}}
	if v.Blocked {
		rows = append(rows, []string{"since", v.BlockedAt.Local().Format("2006-01-02 15:04 MST")})
		rows = append(rows, []string{"until", v.BlockedUntil.Local().Format("2006-01-02 15:04 MST")})
		rows = append(rows, []string{"remaining", v.Remaining})
		if v.Cause != "" {
			rows = append(rows, []string{"cause", v.Cause})
		}
	}
	rows = append(rows, []string{"request interval", v.RequestInterval})
	output.Table(w, color, nil, rows)
}

func (a *App) cooldownCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "cooldown",
		Short: "Show the cooldown after a block",
		Long: `Every process honours one shared cooldown after goofish blocks a request:
until it ends no command sends anything. This shows it, and how long is left.

Clearing it early sends requests while goofish is still likely to refuse them,
which extends the block; the cooldown clears itself when it ends.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			st, err := a.Gate.Status()
			if err != nil {
				return err
			}
			return a.Printer.Print(cooldownView{Status: st})
		},
	}
	var yes bool
	clear := &cobra.Command{
		Use: "clear", Short: "Lift the cooldown early", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.confirm(yes, "Lift the cooldown early? goofish may still refuse requests, which extends it."); err != nil {
				return err
			}
			// Read and clear one prior status under the lock, and resume the
			// engine before publishing the lift: a block that lands meanwhile
			// is ordered after the clear instead of being lifted by it.
			var before throttle.Status
			if err := a.Gate.HoldCooldown(cmd.Context(), func(time.Duration) error {
				st, err := a.Gate.Status()
				if err != nil {
					return err
				}
				before = st
				return nil
			}); err != nil {
				return err
			}
			if c := a.engineForCooldown(cmd.Context()); c != nil {
				if err := a.reconcileCooldown(cmd.Context(), c, false); err != nil {
					fmt.Fprintf(a.Stderr, "xianyu: the session engine's pause could not be lifted yet: %v\n", err)
				}
			}
			after, err := a.Gate.Clear(cmd.Context())
			if err != nil {
				return err
			}
			return a.Printer.Print(cooldownView{Status: after, Before: &before})
		},
	}
	clear.Flags().BoolVar(&yes, "yes", false, "do not prompt")
	cmd.AddCommand(clear)
	return cmd
}

// hash8 is the short digest a service unit name carries, so two state
// directories do not collide.
func hash8(s string) string {
	sum := sha256.Sum256([]byte(s))
	return fmt.Sprintf("%x", sum[:4])
}
