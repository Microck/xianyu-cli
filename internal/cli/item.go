package cli

import (
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Microck/xianyu-cli/internal/agent"
	"github.com/Microck/xianyu-cli/internal/output"
	"github.com/Microck/xianyu-cli/internal/xianyu"
)

// itemView is one listing as the command prints it: the item's own fields at
// the top level (so an agent reads the same shape the detail call returns), and
// the seller block only when --seller asks for it.
type itemView struct {
	xianyu.Item
	Seller *xianyu.Seller `json:"seller,omitempty"`
	// AgentLinks are the shopping-agent links for --agent (or the config's
	// default_agent); empty when neither names one.
	AgentLinks []agent.Link `json:"agent_links,omitempty"`
	// Rate is the conversion the prices were rendered with; omitted when they
	// stay in yuan.
	Rate *xianyu.Rate `json:"rate,omitempty"`
}

func (v itemView) Pretty(w io.Writer, color bool) {
	it := v.Item
	rows := [][]string{
		{"id", it.ID},
		{"title", it.Title},
		{"price", priceCell(it)},
	}
	if it.OriginalPrice > 0 {
		original := "¥" + strconv.FormatFloat(it.OriginalPrice, 'f', -1, 64)
		if it.OriginalPriceConverted != nil {
			original += " (" + money(*it.OriginalPriceConverted) + ")"
		}
		rows = append(rows, []string{"original", original})
	}
	if it.Status != "" {
		rows = append(rows, []string{"status", it.Status})
	}
	if it.Condition != "" {
		rows = append(rows, []string{"condition", it.Condition})
	}
	if it.Brand != "" {
		rows = append(rows, []string{"brand", it.Brand})
	}
	if it.Model != "" {
		rows = append(rows, []string{"model", it.Model})
	}
	if it.Storage != "" {
		rows = append(rows, []string{"storage", it.Storage})
	}
	if it.Uploaded != "" {
		rows = append(rows, []string{"published", it.Uploaded})
	}
	if it.PriceDrop != "" {
		drop := it.PriceDrop
		if it.DroppedAt != "" {
			drop += " (" + it.DroppedAt + ")"
		}
		rows = append(rows, []string{"price drop", drop})
	}
	if it.Appraised {
		rows = append(rows, []string{"inspection", "验货宝"})
	}
	if it.Quantity > 1 {
		rows = append(rows, []string{"quantity", strconv.Itoa(it.Quantity)})
	}
	if it.ShippingFee != nil {
		if *it.ShippingFee == 0 {
			rows = append(rows, []string{"shipping", "包邮 (free)"})
		} else {
			rows = append(rows, []string{"shipping", "¥" + strconv.FormatFloat(*it.ShippingFee, 'f', 2, 64)})
		}
	} else if it.FreeShipping {
		rows = append(rows, []string{"shipping", "包邮 (free)"})
	}
	if it.Video != nil {
		video := it.Video.PlayURL
		if video == "" {
			video = it.Video.Cover
		}
		rows = append(rows, []string{"video", output.Dim(video, color)})
	}
	if it.Location != "" {
		rows = append(rows, []string{"place", it.Location})
	}
	if it.Seller != "" {
		who := it.Seller
		if it.SellerID != "" {
			who += " " + output.Dim(it.SellerID, color)
		}
		rows = append(rows, []string{"seller", who})
	}
	if it.Wants > 0 {
		rows = append(rows, []string{"wants", strconv.Itoa(it.Wants)})
	}
	if it.Views > 0 {
		rows = append(rows, []string{"views", strconv.Itoa(it.Views)})
	}
	if it.Collected > 0 {
		rows = append(rows, []string{"collected", strconv.Itoa(it.Collected)})
	}
	// Labels already lifted into their own field are skipped here, so the
	// spec is printed once.
	lifted := map[string]bool{"成色": true, "品牌": true, "型号": true, "存储容量": true}
	for _, l := range it.Labels {
		if !lifted[l.Name] {
			rows = append(rows, []string{l.Name, l.Value})
		}
	}
	rows = append(rows, []string{"url", output.Dim(it.URL, color)})
	for _, l := range v.AgentLinks {
		cell := output.Dim(l.URL, color)
		if l.Note != "" {
			cell += "\n" + output.Dim(l.Note, color)
		}
		rows = append(rows, []string{"agent " + l.Agent, cell})
	}
	output.Table(w, color, nil, rows)
	rateHint(w, color, v.Rate)
	if it.Description != "" {
		fmt.Fprintln(w)
		fmt.Fprintln(w, it.Description)
	}
	if v.Seller != nil && v.Seller.Nick != "" {
		fmt.Fprintln(w)
		s := v.Seller
		bits := []string{"seller", s.Nick}
		if s.City != "" {
			bits = append(bits, s.City)
		}
		if s.Items > 0 {
			bits = append(bits, fmt.Sprintf("%d listings", s.Items))
		}
		if s.ReplyRatio > 0 {
			bits = append(bits, fmt.Sprintf("%.0f%% replies", s.ReplyRatio))
		}
		if s.Zhima {
			bits = append(bits, "zhima verified")
		}
		fmt.Fprintln(w, output.Dim(strings.Join(bits, " · "), color))
	}
}

func (a *App) itemCmd() *cobra.Command {
	var (
		seller bool
		guest  bool
		agents []string
	)
	cmd := &cobra.Command{
		Use:   "item ID",
		Short: "Show one listing",
		Long: `Show one listing's detail: the price of record, the original price, the
structured spec lines (condition, brand, model, storage...), the description,
the photos, the location, the delivery fee and the seller block.

shipping_fee is what delivery costs, and 0 is "包邮"; free_shipping says the
same thing as a boolean, so a script need not read the number. quantity is how
many units are for sale, video carries the clip's play_url and cover when the
listing has one, and appraised marks a listing sold through 验货宝.

--agent adds shopping-agent links to the output, for buying the item through a
forwarding agent; it takes the same names "xianyu agent" does and defaults to
the config's default_agent. The link is built locally, with no request.

The id is goofish's item id, the number in www.goofish.com/item?id=ID. Detail
is the only command that returns the numeric seller_id that "user show" and
"user items" take.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !guest {
				if err := a.requireSession(); err != nil {
					return err
				}
			} else if seller {
				return output.Usagef("--seller requires a signed-in profile")
			}
			id, err := itemID(args[0])
			if err != nil {
				return err
			}
			var it xianyu.Item
			var s *xianyu.Seller
			if guest {
				it, err = guestItem(cmd.Context(), id)
			} else {
				it, s, err = a.Client.Item(cmd.Context(), id)
			}
			if err != nil {
				return err
			}
			if !seller {
				// The seller block is only rendered on request; the item's
				// seller fields are already in the item.
				s = nil
			}
			if err := a.convertItem(cmd.Context(), &it); err != nil {
				return err
			}
			rate, err := a.rate(cmd.Context())
			if err != nil {
				return err
			}
			want, err := a.agentSelection(agents)
			if err != nil {
				return err
			}
			// No --agent and no default_agent means no links: `item` is a
			// detail command, and the whole roster belongs to `agent`.
			var links []agent.Link
			if len(want) > 0 {
				links, err = agent.Links(want, agent.Item{ID: it.ID, URL: it.URL})
				if err != nil {
					return err
				}
			}
			return a.Printer.Print(itemView{Item: it, Seller: s, AgentLinks: links, Rate: rate})
		},
	}
	cmd.Flags().BoolVar(&guest, "guest", false, "read the public title, price and photos from Fishgoo (requires Chrome or Chromium)")
	cmd.Flags().BoolVar(&seller, "seller", false, "show the seller block in pretty output")
	cmd.Flags().StringSliceVar(&agents, "agent", nil, "add these agents' buy links (repeatable or comma separated; default the config's default_agent)")
	_ = cmd.RegisterFlagCompletionFunc("agent", cobra.FixedCompletions(agent.IDs(), cobra.ShellCompDirectiveNoFileComp))
	return cmd
}

// itemID reads an item id from a bare number or a goofish item URL.
func itemID(arg string) (string, error) {
	arg = strings.TrimSpace(arg)
	if arg == "" {
		return "", output.Usagef("an item needs an id: xianyu item 1045171414271")
	}
	if i := strings.Index(arg, "id="); i >= 0 {
		arg = arg[i+3:]
		if j := strings.IndexAny(arg, "&#/"); j >= 0 {
			arg = arg[:j]
		}
	}
	if _, err := strconv.ParseInt(arg, 10, 64); err != nil {
		return "", output.Usagef("%q is not an item id (a number, or a www.goofish.com/item?id=... url)", arg)
	}
	return arg, nil
}

// userView is a seller profile as the command prints it. Listings marks a view
// that came from a listings page, so an empty page can say "0 results" instead
// of stopping after the seller rows.
type userView struct {
	xianyu.Seller
	Listings bool `json:"-"`
	// Rate is the conversion the prices were rendered with; omitted when they
	// stay in yuan.
	Rate *xianyu.Rate `json:"rate,omitempty"`
}

// StreamItems makes a listings page one item per line in jsonl. A profile
// (`user show`, `me show`) is one object and streams nothing.
func (v userView) StreamItems() []any {
	if !v.Listings || len(v.Lists) == 0 {
		return nil
	}
	out := make([]any, len(v.Lists))
	for i, it := range v.Lists {
		out[i] = it
	}
	return out
}

func (v userView) Pretty(w io.Writer, color bool) {
	s := &v.Seller
	rows := [][]string{{"id", s.ID}}
	if s.Nick != "" {
		rows = append(rows, []string{"nick", s.Nick})
	}
	if s.City != "" {
		rows = append(rows, []string{"city", s.City})
	}
	if s.Items > 0 {
		rows = append(rows, []string{"listings", strconv.Itoa(s.Items)})
	}
	if s.ReplyRatio > 0 {
		rows = append(rows, []string{"reply rate", fmt.Sprintf("%.0f%%", s.ReplyRatio)})
	}
	if s.Zhima {
		rows = append(rows, []string{"zhima", "verified"})
	}
	if len(s.Tags) > 0 {
		rows = append(rows, []string{"tags", strings.Join(s.Tags, ", ")})
	}
	if s.URL != "" {
		rows = append(rows, []string{"url", output.Dim(s.URL, color)})
	}
	output.Table(w, color, nil, rows)
	if len(s.Lists) > 0 {
		fmt.Fprintln(w)
		itemsPretty(w, color, s.Lists)
		rateHint(w, color, v.Rate)
		return
	}
	// Only a listings page claims a count: `user show` and `me show` have no
	// listings and must not print "0 results" under the profile.
	if v.Listings {
		fmt.Fprintln(w)
		fmt.Fprintln(w, output.Dim("0 results", color))
	}
}

func itemsPretty(w io.Writer, color bool, items []xianyu.Item) {
	rows := make([][]string, 0, len(items))
	for _, it := range items {
		state := it.Status
		if state == "" {
			state = "live"
		}
		rows = append(rows, []string{it.ID, priceCell(it), output.Truncate(state, 8), output.Truncate(it.Title, 50)})
	}
	output.Table(w, color, []string{"ID", "PRICE", "STATE", "TITLE"}, rows)
}

// pageFlags are the --page/--limit pair the paged list commands take. Both
// bound the page itself, not the total: --page 2 --limit 5 is rows 6 to 10.
type pageFlags struct {
	page  int
	limit int
}

func (f *pageFlags) bind(cmd *cobra.Command, what string) {
	cmd.Flags().IntVar(&f.page, "page", 1, "result page")
	cmd.Flags().IntVar(&f.limit, "limit", 20, what+" per page (the page size, not a total)")
}

// validate rejects a page below 1 and a page size outside 1..50, which is
// goofish's own bound.
func (f pageFlags) validate() error {
	if f.page < 1 {
		return output.Usagef("--page starts at 1")
	}
	if f.limit < 1 || f.limit > 50 {
		return output.Usagef("--limit is between 1 and 50")
	}
	return nil
}

func (a *App) userCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "user", Short: "Look at a seller"}
	var pages pageFlags
	itemsCmd := &cobra.Command{
		Use: "items ID", Short: "List a seller's live listings", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.requireSession(); err != nil {
				return err
			}
			if err := pages.validate(); err != nil {
				return err
			}
			s, err := a.Client.SellerItems(cmd.Context(), args[0], pages.page, pages.limit)
			if err != nil {
				return err
			}
			if len(s.Lists) > pages.limit {
				s.Lists = s.Lists[:pages.limit]
			}
			if err := a.convertItems(cmd.Context(), s.Lists); err != nil {
				return err
			}
			rate, err := a.rate(cmd.Context())
			if err != nil {
				return err
			}
			return a.Printer.Print(userView{Seller: *s, Listings: true, Rate: rate})
		},
	}
	pages.bind(itemsCmd, "listings")
	cmd.AddCommand(
		&cobra.Command{
			Use: "show ID", Short: "Show a seller's public profile", Args: cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				if err := a.requireSession(); err != nil {
					return err
				}
				s, err := a.Client.Seller(cmd.Context(), args[0])
				if err != nil {
					return err
				}
				return a.Printer.Print(userView{Seller: *s})
			},
		},
		itemsCmd,
	)
	return cmd
}

func (a *App) meCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "me", Short: "Your own account: profile, listings, favorites"}
	var listingPages, favoritePages pageFlags
	itemsCmd := &cobra.Command{
		Use: "listings", Short: "Your own listings", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.requireSession(); err != nil {
				return err
			}
			if err := listingPages.validate(); err != nil {
				return err
			}
			// The account's own id, resolved once at the session boundary: no
			// public profile round trip just to recover it.
			unb := a.Account.UserID()
			if unb == "" {
				return &xianyu.Error{Kind: xianyu.KindAuth, Reason: "session_missing", Msg: "the session has no user id (`unb` cookie). Run `xianyu auth login` again"}
			}
			s, err := a.Client.SellerItems(cmd.Context(), unb, listingPages.page, listingPages.limit)
			if err != nil {
				return err
			}
			if len(s.Lists) > listingPages.limit {
				s.Lists = s.Lists[:listingPages.limit]
			}
			if err := a.convertItems(cmd.Context(), s.Lists); err != nil {
				return err
			}
			rate, err := a.rate(cmd.Context())
			if err != nil {
				return err
			}
			return a.Printer.Print(userView{Seller: *s, Listings: true, Rate: rate})
		},
	}
	listingPages.bind(itemsCmd, "listings")
	favsCmd := &cobra.Command{
		Use: "favorites", Short: "Items you favorited", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.requireSession(); err != nil {
				return err
			}
			if err := favoritePages.validate(); err != nil {
				return err
			}
			items, err := a.Client.Favorites(cmd.Context(), favoritePages.page, favoritePages.limit)
			if err != nil {
				return err
			}
			if len(items.Items) > favoritePages.limit {
				items.Items = items.Items[:favoritePages.limit]
			}
			if err := a.convertItems(cmd.Context(), items.Items); err != nil {
				return err
			}
			rate, err := a.rate(cmd.Context())
			if err != nil {
				return err
			}
			return a.Printer.Print(itemsView{SearchPage: items, Rate: rate})
		},
	}
	favoritePages.bind(favsCmd, "items")
	cmd.AddCommand(
		&cobra.Command{
			Use: "show", Short: "Your profile", Args: cobra.NoArgs,
			RunE: func(cmd *cobra.Command, args []string) error {
				if err := a.requireSession(); err != nil {
					return err
				}
				me, err := a.Client.Me(cmd.Context())
				if err != nil {
					return err
				}
				return a.Printer.Print(userView{Seller: *me})
			},
		},
		itemsCmd,
		favsCmd,
	)
	return cmd
}
