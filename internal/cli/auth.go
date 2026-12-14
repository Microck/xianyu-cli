package cli

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Microck/galleton/cookiefile"
	"github.com/spf13/cobra"

	"github.com/Microck/xianyu-cli/internal/config"
	"github.com/Microck/xianyu-cli/internal/galleton"
	"github.com/Microck/xianyu-cli/internal/output"
	"github.com/Microck/xianyu-cli/internal/throttle"
	"github.com/Microck/xianyu-cli/internal/xianyu"
)

// authCookieHosts are the hosts a goofish cookie export is narrowed to: the
// gateway, the site, passport, and the taobao domains where `_m_h5_tk` and
// `cookie2` historically live.
var authCookieHosts = []string{
	"www.goofish.com", "goofish.com", "h5api.m.goofish.com", "passport.goofish.com",
	"www.taobao.com", "taobao.com", "login.taobao.com",
}

func (a *App) authCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "auth", Short: "Log in, inspect or remove the session for a profile"}
	cmd.AddCommand(a.authLoginCmd(), a.authStatusCmd(), a.authRefreshCmd(), a.authLogoutCmd(), a.authServiceCmd())
	return cmd
}

func (a *App) authLoginCmd() *cobra.Command {
	var cookiesFile, domain string
	var cookiesStdin, withService, noService bool
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "login",
		Short: "Log in with a QR code, or import a browser session",
		Long: `Log in to goofish.com for the active profile.

Without flags the CLI prints a QR code. Scan it with the Xianyu app, confirm on
the phone, and the CLI finishes the login and stores the session. It works over
plain HTTP against passport.goofish.com: no browser, no captcha, because the
phone authorises the desktop. The raw URL is printed too, for the case where the
terminal cannot draw the code.

Alternatively, export the cookies of a logged-in goofish.com tab (Cookie-Editor
or a Netscape cookies.txt) and pass --cookies FILE or --cookies-stdin. A
whole-browser export is fine: only goofish and taobao cookies are kept.

Either way the cookies go into the bundled Galleton session engine's encrypted
vault, never into credentials.toml. The engine attaches them to every request
and keeps the mtop token it rotates.

Examples:
  xianyu auth login
  xianyu auth login --cookies ~/Downloads/www.goofish.com_cookies.txt
  cat cookies.txt | xianyu auth login --cookies-stdin
  xianyu auth login --no-input --timeout 5m`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if cookiesFile != "" && cookiesStdin {
				return output.Usagef("--cookies and --cookies-stdin are exclusive; pass one")
			}
			if withService && noService {
				return output.Usagef("--service and --no-service are exclusive; pass one")
			}
			if cookiesFile != "" || cookiesStdin {
				var src io.Reader
				if cookiesFile != "" {
					f, err := openCookieFile(cookiesFile)
					if err != nil {
						return err
					}
					defer f.Close()
					src = f
				} else {
					src = a.Stdin
				}
				cookies, err := readCookieExport(src, domain)
				if err != nil {
					return output.Usagef("%v", err)
				}
				if err := a.importSession(cmd.Context(), cookies); err != nil {
					return err
				}
				return a.finishLogin(cmd.Context(), withService, noService)
			}
			if err := a.qrLogin(cmd.Context(), timeout); err != nil {
				return err
			}
			return a.finishLogin(cmd.Context(), withService, noService)
		},
	}
	cmd.Flags().StringVar(&cookiesFile, "cookies", "", "path to a cookie export (Netscape, JSON, or a Cookie header)")
	cmd.Flags().BoolVar(&cookiesStdin, "cookies-stdin", false, "read the cookie export from stdin")
	cmd.Flags().StringVar(&domain, "domain", "", "extra host to accept cookies from during import (the cookies keep their own domains; default www.goofish.com)")
	cmd.Flags().DurationVar(&timeout, "timeout", 3*time.Minute, "how long to wait for the QR code to be scanned")
	cmd.Flags().BoolVar(&withService, "service", false, "enable background renewal after the login without asking")
	cmd.Flags().BoolVar(&noService, "no-service", false, "do not enable background renewal and do not ask")
	return cmd
}

// qrLogin runs the QR code flow: passport generates, draws, polls, exchanges
// and rotates under one deadline, then hands the resulting cookies to the
// engine. Passport calls show for the first code and for the one replacement a
// second expiry allows, so a replacement is drawn and its URL printed too.
func (a *App) qrLogin(ctx context.Context, timeout time.Duration) error {
	p, err := xianyu.NewPassport(a.Proxy)
	if err != nil {
		return err
	}
	p.Gate = a.Gate
	p.Notice = func(s string) { fmt.Fprintln(a.Stderr, "xianyu: "+s) }
	if a.flagDebug {
		p.Debug = a.Stderr
	}
	cookies, err := p.Login(ctx, timeout, func(qr xianyu.QR) error {
		if err := drawQR(a.Stderr, qr.Content); err != nil {
			return err
		}
		_, err := fmt.Fprintf(a.Stderr, "\nScan this with the Xianyu app, or open:\n  %s\n\n", qr.Content)
		return err
	})
	if err != nil {
		return err
	}
	return a.importSession(ctx, cookies)
}

// finishLogin prints the session and offers background renewal.
func (a *App) finishLogin(ctx context.Context, withService, noService bool) error {
	want := ""
	if withService {
		want = "on"
	} else if noService {
		want = "off"
	}
	serr := a.offerRenewalService(ctx, want)
	if err := a.Printer.Print(a.currentStatus()); err != nil {
		return err
	}
	return serr
}

func (a *App) authStatusCmd() *cobra.Command {
	var check bool
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show the active profile's session",
		Long: `Show the active profile's stored session offline. With --check, ask the
session engine for its state and check the account identity with goofish.
An inconclusive check leaves session_valid unset.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if !check || a.Account == nil {
				st := a.currentStatus()
				if check {
					st.Valid = new(bool)
					st.Reason = "session_missing"
				}
				return a.Printer.Print(st)
			}
			_, err := a.Client.Me(cmd.Context())
			var ve *xianyu.Error
			if errors.As(err, &ve) && ve.Kind == xianyu.KindBlocked {
				return err
			}
			valid := err == nil
			meta, merr := a.Account.status(cmd.Context())
			st := a.currentStatus()
			if valid || (ve != nil && ve.NeedsLogin()) {
				st.Valid = &valid
				st.LoggedIn = valid
			}
			if ve != nil {
				st.Reason = cmp.Or(ve.Reason, ve.Kind.String())
				st.CheckError = ve.Msg
			} else if err != nil {
				st.Reason = "check_failed"
				st.CheckError = "the authenticated session check could not be completed"
			}
			if merr == nil {
				st.Engine = engineStateOf(meta)
			}
			return a.Printer.Print(st)
		},
	}
	cmd.Flags().BoolVar(&check, "check", false, "ask the session engine and goofish whether the session still works")
	return cmd
}

// authStatus is the JSON shape `auth status` prints.
type authStatus struct {
	Profile       string           `json:"profile"`
	LoggedIn      bool             `json:"logged_in"`
	SessionStored bool             `json:"session_stored"`
	Reason        string           `json:"reason,omitempty"`
	CheckError    string           `json:"check_error,omitempty"`
	Account       string           `json:"account,omitempty"`
	UserID        string           `json:"user_id,omitempty"`
	Source        string           `json:"source,omitempty"`
	SessionID     string           `json:"session_id,omitempty"`
	UpdatedAt     *time.Time       `json:"updated_at,omitempty"`
	Engine        *engineState     `json:"engine,omitempty"`
	Valid         *bool            `json:"session_valid,omitempty"`
	Cooldown      *throttle.Status `json:"cooldown,omitempty"`
}

// engineState is the non-secret session metadata the Galleton daemon keeps.
type engineState struct {
	Status        string     `json:"status"`
	LastRefresh   *time.Time `json:"last_refresh,omitempty"`
	NextRefresh   *time.Time `json:"next_refresh,omitempty"`
	AccessExpires *time.Time `json:"access_expires,omitempty"`
	Cookies       int        `json:"cookies"`
}

func engineStateOf(m galleton.Metadata) *engineState {
	return &engineState{Status: m.Status, LastRefresh: timePtr(m.LastRefresh), NextRefresh: timePtr(m.NextRefresh), AccessExpires: timePtr(m.AccessExpiresAt), Cookies: m.CookieCount}
}

func (s authStatus) Pretty(w io.Writer, color bool) {
	rows := [][]string{{"profile", s.Profile}}
	switch {
	case s.CheckError != "":
		rows = append(rows, []string{"session", "stored, but the authenticated check did not succeed"})
		if s.Engine != nil {
			rows = append(rows, []string{"engine", s.Engine.Status})
		}
		rows = append(rows, []string{"check error", s.CheckError})
	case !s.LoggedIn:
		rows = append(rows, []string{"session", "none (run `xianyu auth login`)"})
	default:
		rows = append(rows, []string{"account", strings.TrimSpace(s.Account + " " + output.Dim(s.UserID, color))}, []string{"source", s.Source})
		if s.UpdatedAt != nil {
			rows = append(rows, []string{"logged in", s.UpdatedAt.Local().Format(time.RFC3339)})
		}
		if e := s.Engine; e != nil {
			rows = append(rows, []string{"engine", e.Status})
			if e.LastRefresh != nil {
				rows = append(rows, []string{"renewed", e.LastRefresh.Local().Format(time.RFC3339)})
			}
			if e.NextRefresh != nil {
				rows = append(rows, []string{"next renewal", e.NextRefresh.Local().Format(time.RFC3339)})
			}
			rows = append(rows, []string{"cookies", fmt.Sprint(e.Cookies)})
		}
		if s.Valid != nil {
			rows = append(rows, []string{"valid", fmt.Sprint(*s.Valid)})
		}
	}
	if c := s.Cooldown; c != nil && c.Blocked {
		rows = append(rows, []string{"cooldown", "blocked by goofish; no requests until " + c.BlockedUntil.Local().Format("2006-01-02 15:04 MST") + " (" + c.Remaining + " left), see `xianyu cooldown`"})
	}
	output.Table(w, color, nil, rows)
}

// currentStatus describes the active profile's session as stored right now.
func (a *App) currentStatus() authStatus {
	st := authStatus{Profile: a.Profile}
	if a.Gate != nil {
		if cd, err := a.Gate.Status(); err == nil && cd.Blocked {
			st.Cooldown = &cd
		}
	}
	if s, ok := a.Creds.Profiles[a.Profile]; ok && s.GalletonID != "" {
		st.SessionStored = true
		st.LoggedIn, st.Source, st.SessionID = true, "galleton", s.GalletonID
		st.Account, st.UserID = s.Login, s.UserID
		st.UpdatedAt = timePtr(s.UpdatedAt)
	}
	return st
}

func timePtr(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func (a *App) authRefreshCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "refresh",
		Short: "Rotate the mtop token now",
		Long: `Ask the session engine to rotate a stale mtop token now. A successful
renewal does not prove that the account is still signed in.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.requireSession(); err != nil {
				return err
			}
			if err := a.Gate.Wait(cmd.Context()); err != nil {
				return err
			}
			if err := a.Account.Renew(cmd.Context()); err != nil {
				return err
			}
			meta, merr := a.Account.status(cmd.Context())
			st := a.currentStatus()
			if merr == nil {
				st.Engine = engineStateOf(meta)
			}
			return a.Printer.Print(st)
		},
	}
}

func (a *App) authLogoutCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "logout",
		Short: "Forget the active profile's session (keeps config)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.dropProfileSession(cmd.Context(), a.Profile); err != nil {
				return err
			}
			return a.Printer.Print(authStatus{Profile: a.Profile})
		},
	}
	cmd.Flags().Bool("yes", false, "accepted for symmetry; logout never prompts")
	return cmd
}

// profile

type profileRow struct {
	Name      string    `json:"name"`
	Account   string    `json:"account,omitempty"`
	UserID    string    `json:"user_id,omitempty"`
	Default   bool      `json:"default"`
	SessionID string    `json:"session_id,omitempty"`
	UpdatedAt time.Time `json:"updated_at,omitzero"`
}

type profileList []profileRow

func (l profileList) Pretty(w io.Writer, color bool) {
	rows := make([][]string, 0, len(l))
	for _, p := range l {
		mark := ""
		if p.Default {
			mark = "*"
		}
		login := ""
		if !p.UpdatedAt.IsZero() {
			login = p.UpdatedAt.Local().Format(time.RFC3339)
		}
		rows = append(rows, []string{mark, p.Name, p.Account, output.Dim(p.UserID, color), login})
	}
	output.Table(w, color, []string{"", "PROFILE", "ACCOUNT", "USER ID", "LOGGED IN"}, rows)
}

func (a *App) profileCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "profile", Short: "Manage named accounts"}
	cmd.AddCommand(
		&cobra.Command{
			Use: "list", Short: "List profiles with a session", Args: cobra.NoArgs,
			RunE: func(cmd *cobra.Command, args []string) error {
				def := config.ResolveProfile("", a.Cfg)
				list := profileList{}
				for name, s := range a.Creds.Profiles {
					list = append(list, profileRow{Name: name, Account: s.Login, UserID: s.UserID, Default: name == def, SessionID: s.GalletonID, UpdatedAt: s.UpdatedAt})
				}
				sortProfiles(list)
				return a.Printer.Print(list)
			},
		},
		&cobra.Command{
			Use: "use NAME", Short: "Make a profile the default", Args: cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				if _, ok := a.Creds.Profiles[args[0]]; !ok {
					return output.Usagef("profile %q has no session. Run `xianyu auth login --profile %s` first", args[0], args[0])
				}
				a.Cfg.DefaultProfile = args[0]
				if err := a.saveConfig(); err != nil {
					return err
				}
				return a.Printer.Print(map[string]string{"default_profile": args[0]})
			},
		},
		a.profileRemoveCmd(),
	)
	return cmd
}

func (a *App) profileRemoveCmd() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use: "remove NAME", Short: "Delete a profile's session and config", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]
			if err := a.confirm(yes, fmt.Sprintf("Remove profile %q and its session?", name)); err != nil {
				return err
			}
			if err := a.dropProfileSession(cmd.Context(), name); err != nil {
				return err
			}
			if a.Cfg.DefaultProfile == name {
				a.Cfg.DefaultProfile = ""
			}
			if err := a.saveConfig(); err != nil {
				return err
			}
			return a.Printer.Print(map[string]string{"removed": name})
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "do not prompt")
	return cmd
}

func sortProfiles(l profileList) {
	slices.SortFunc(l, func(a, b profileRow) int { return strings.Compare(a.Name, b.Name) })
}

// openCookieFile opens a cookie export, expanding a leading ~/ the way a
// shell would have: a path pasted at the prompt never went through one.
func openCookieFile(path string) (*os.File, error) {
	if rest, ok := strings.CutPrefix(path, "~/"); ok {
		path = filepath.Join(config.UserHome(), rest)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, output.Usagef("cannot read the cookie export: %v", err)
	}
	if st, err := f.Stat(); err == nil && st.IsDir() {
		f.Close()
		return nil, output.Usagef("%s is a directory, not a cookie export", path)
	}
	return f, nil
}

// readCookieExport parses an export with galleton's cookiefile package,
// narrowed to the goofish and taobao hosts. The account id is not taken from
// the export: managedLogin proves the session with a real call and records the
// id that call answers for.
func readCookieExport(r io.Reader, domain string) ([]cookiefile.Cookie, error) {
	hosts := append([]string{}, authCookieHosts...)
	if domain != "" {
		hosts = append(hosts, strings.TrimPrefix(domain, "."))
	}
	cookies, _, err := cookiefile.Read(r, cookiefile.Auto, hosts...)
	if err != nil {
		return nil, err
	}
	if !hasCookie(cookies, "unb") {
		return nil, errors.New("no `unb` (account id) in the export; export a logged-in goofish.com tab, not a guest one")
	}
	if !hasCookie(cookies, "cookie2") {
		return nil, errors.New("no `cookie2` (session) in the export; the tab was not logged in")
	}
	return cookies, nil
}

// offerRenewalService is the post-login question about background renewal.
// want is "on", "off" or "" to ask.
func (a *App) offerRenewalService(ctx context.Context, want string) error {
	if want == "" {
		if !a.Interactive || galleton.Configured() {
			return nil
		}
		fmt.Fprint(a.Stderr, "Keep the session renewed in the background? [y/N] ")
		line, _ := bufio.NewReader(a.Stdin).ReadString('\n')
		s := strings.ToLower(strings.TrimSpace(line))
		if s != "y" && s != "yes" {
			return nil
		}
		want = "on"
	}
	if want != "on" {
		return nil
	}
	return a.enableService(ctx)
}
