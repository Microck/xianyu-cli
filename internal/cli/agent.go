package cli

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/Microck/xianyu-cli/internal/agent"
	"github.com/Microck/xianyu-cli/internal/output"
)

// agentView is one conversion as the command prints it: the item's own fields at
// the top level, then one row per agent under `links`. A reverse conversion sets
// Agent and leaves Links empty.
type agentView struct {
	ID    string       `json:"id"`
	URL   string       `json:"url"`
	Agent string       `json:"agent,omitempty"`
	Links []agent.Link `json:"links,omitempty"`
}

func (v agentView) Pretty(w io.Writer, color bool) {
	rows := [][]string{{"id", v.ID}, {"url", output.Dim(v.URL, color)}}
	if v.Agent != "" {
		rows = append(rows, []string{"agent", v.Agent})
	}
	output.Table(w, color, nil, rows)
	if len(v.Links) > 0 {
		fmt.Fprintln(w)
		agentRows(w, color, v.Links)
	}
}

// agentRows prints the links. An unverified row carries its note under the
// link, in the same value column, so a reader sees which rows to try first.
func agentRows(w io.Writer, color bool, links []agent.Link) {
	out := make([][]string, 0, len(links))
	for _, l := range links {
		cell := output.Dim(l.URL, color)
		if l.Note != "" {
			cell += "\n" + output.Dim(l.Note, color)
		}
		out = append(out, []string{l.Agent, cell})
	}
	output.Table(w, color, []string{"AGENT", "LINK"}, out)
}

// shortLinkClient follows a share link with no cookie and no session: the link
// is a public page and must never carry the account's cookies.
func shortLinkClient() *http.Client {
	return &http.Client{
		Timeout: 15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return nil
		},
	}
}

func (a *App) agentCmd() *cobra.Command {
	var (
		names   []string
		reverse bool
	)
	cmd := &cobra.Command{
		Use:   "agent ITEM",
		Short: "Turn a listing into shopping-agent links, or read one back",
		Long: `Turn a xianyu listing into shopping-agent links, or read an agent link back
into the listing.

ITEM is a goofish item id, a goofish or 2.taobao item url, or an m.tb.cn share
link. A share link is followed once, with no cookie and no session, to learn the
id it names.

With no --agent the command prints every agent. A row whose Xianyu support could
not be confirmed here carries a note saying why. Links carry no referral or
affiliate code.

--reverse reads an agent link back to the item id and url.

Examples:
  xianyu agent 1045171414271
  xianyu agent 1045171414271 --agent superbuy,kakobuy --format pretty
  xianyu agent https://m.tb.cn/h.5abcDEF --agent superbuy
  xianyu agent --reverse "https://www.acbuy.com/product?url=https%3A%2F%2Fwww.goofish.com%2Fitem%3Fid%3D1045171414271"`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			arg := strings.TrimSpace(args[0])
			if reverse {
				it, owner, err := agent.Reverse(arg)
				if err != nil {
					return output.Usagef("%v", err)
				}
				return a.Printer.Print(agentView{ID: it.ID, URL: it.URL, Agent: owner.ID})
			}
			it, err := agent.Resolve(cmd.Context(), shortLinkClient(), arg)
			if err != nil {
				return output.Usagef("%v", err)
			}
			want, err := a.agentSelection(names)
			if err != nil {
				return err
			}
			links, err := agent.Links(want, it)
			if err != nil {
				return output.Usagef("%v", err)
			}
			return a.Printer.Print(agentView{ID: it.ID, URL: it.URL, Links: links})
		},
	}
	cmd.Flags().StringSliceVar(&names, "agent", nil, "agents to link (repeatable or comma separated; default all)")
	cmd.Flags().BoolVar(&reverse, "reverse", false, "read an agent link back into its item")
	_ = cmd.RegisterFlagCompletionFunc("agent", cobra.FixedCompletions(agent.IDs(), cobra.ShellCompDirectiveNoFileComp))
	return cmd
}

// agentSelection resolves which agents a run covers: --agent, then the
// configured default_agent, then every agent (an empty slice, meaning all).
func (a *App) agentSelection(names []string) ([]string, error) {
	if len(names) > 0 {
		var out []string
		for _, n := range names {
			n = strings.ToLower(strings.TrimSpace(n))
			if n == "" {
				continue
			}
			if _, ok := agent.Lookup(n); !ok {
				return nil, output.Usagef("%q is not an agent. Agents: %s", n, strings.Join(agent.IDs(), ", "))
			}
			out = append(out, n)
		}
		return out, nil
	}
	if a.Cfg.DefaultAgent == "" {
		return nil, nil
	}
	if _, ok := agent.Lookup(a.Cfg.DefaultAgent); !ok {
		return nil, output.Usagef("config default_agent %q is not an agent. Fix it with `xianyu config set default_agent superbuy` or clear it with `xianyu config unset default_agent`", a.Cfg.DefaultAgent)
	}
	return []string{a.Cfg.DefaultAgent}, nil
}
